import Foundation
import LocalAuthentication
import Network
import Observation
import os

/// One signed-in account and everything the UI needs from it.
@MainActor
public final class Account: Identifiable {
    public let id: String
    public let server: URL
    public let user: User
    public let api: MobileAPI
    public let store: Store
    public let sync: Sync
    /// Loads the sender pictures of this account's mail.
    public let avatars: AvatarLoader
    let jmapURL: URL
    let legacyStore: Bool

    init(id: String, server: URL, jmapURL: URL, user: User, api: MobileAPI, store: Store, sync: Sync, avatars: AvatarLoader, legacyStore: Bool) {
        self.id = id
        self.server = server
        self.jmapURL = jmapURL
        self.user = user
        self.api = api
        self.store = store
        self.sync = sync
        self.avatars = avatars
        self.legacyStore = legacyStore
    }
}

struct StoredAccount: Codable, Sendable, Equatable {
    var id: String
    var server: URL
    var jmapURL: URL
    var user: User
    var legacyStore: Bool
}

/// The app's state: signed out, or signed in to one or more servers/accounts.
/// Shared by the iOS and macOS apps.
@MainActor
@Observable
public final class AccountModel {
    public enum SignedOutReason: Equatable, Sendable {
        /// Signed out from another device, or the account was deleted.
        case revoked
        case signedOut
        case deleted
    }

    public private(set) var accounts: [Account] = []
    public private(set) var activeAccountID: String?
    public var account: Account? {
        accounts.first { $0.id == activeAccountID } ?? accounts.first
    }

    public private(set) var signedOutReason: SignedOutReason?
    /// A sync is under way for the active account.
    public private(set) var syncing = false
    /// Mail from the last 30 days is still being fetched for offline use.
    public private(set) var backfilling = false
    public private(set) var online = true
    public private(set) var lastError: String?
    public private(set) var outboxCount = 0
    /// What can be taken back right now.
    public private(set) var undoOffer: UndoOffer?
    @ObservationIgnored var undoAction: (@MainActor () async throws -> Void)?
    /// A message whose sending was undone: the app opens it and clears this.
    public var reopened: ReopenedDraft?
    /// Unread mail in every account's inbox, while keepUnreadBadge runs.
    public internal(set) var unreadTotal = 0
    var showBadge: (@MainActor (Int) -> Void)?

    public let device: DeviceInput
    let keychain: any SecretStore
    let directory: URL
    let http: URLSession
    let log = Logger(subsystem: "app.mailsail", category: "account")
    let monitor = NWPathMonitor()
    var backfillTasks: [String: Task<Void, Never>] = [:]
    var lastPushToken: (app: String, token: Data, environment: String)?

    /// - Parameters:
    ///   - directory: where the encrypted stores live.
    public init(device: DeviceInput, keychain: any SecretStore, directory: URL, http: URLSession = .shared) {
        self.device = device
        self.keychain = keychain
        self.directory = directory
        self.http = http
        restore()
        monitor.pathUpdateHandler = { [weak self] path in
            let up = path.status == .satisfied
            Task { @MainActor in self?.networkChanged(up) }
        }
        monitor.start(queue: DispatchQueue(label: "app.mailsail.network"))
    }

    func storeURL(for id: String, legacy: Bool) -> URL {
        if legacy { return directory.appending(path: "mail.sqlite") }
        return directory.appending(path: "accounts/\(id)/mail.sqlite")
    }

    func restore() {
        if let raw = keychain.data(Keys.accounts),
           let stored = try? JSONDecoder().decode([StoredAccount].self, from: raw),
           !stored.isEmpty {
            var opened: [Account] = []
            for item in stored {
                guard let token = keychain.string(Keys.deviceKey(for: item.id)) ?? (item.legacyStore ? keychain.string(Keys.deviceKey) : nil) else {
                    continue
                }
                do {
                    opened.append(try openAccount(id: item.id, server: item.server, token: token, jmapURL: item.jmapURL, user: item.user, legacyStore: item.legacyStore))
                } catch {
                    log.error("cannot open store for \(item.user.email, privacy: .public): \(error.localizedDescription, privacy: .public)")
                }
            }
            accounts = opened
            let preferred = keychain.string(Keys.activeAccount)
            activeAccountID = opened.first { $0.id == preferred }?.id ?? opened.first?.id
            updateOutboxCount()
            return
        }

        // Migrate an existing single-account install seamlessly.
        guard let serverText = keychain.string(Keys.server), let server = URL(string: serverText),
              let token = keychain.string(Keys.deviceKey),
              let jmap = keychain.string(Keys.jmapURL).flatMap(URL.init(string:)),
              let userData = keychain.data(Keys.user),
              let user = try? JSONDecoder().decode(User.self, from: userData)
        else { return }

        let id = "default"
        do {
            let acct = try openAccount(id: id, server: server, token: token, jmapURL: jmap, user: user, legacyStore: true)
            accounts = [acct]
            activeAccountID = acct.id
            try? keychain.set(token, for: Keys.deviceKey(for: id))
            persistAccountList()
            updateOutboxCount()
        } catch {
            log.error("cannot open the store: \(error.localizedDescription, privacy: .public)")
            wipeLocal()
        }
    }

    func openAccount(id: String, server: URL, token: String, jmapURL: URL, user: User, legacyStore: Bool) throws -> Account {
        let url = storeURL(for: id, legacy: legacyStore)
        try FileManager.default.createDirectory(at: url.deletingLastPathComponent(), withIntermediateDirectories: true)
        let keyName = legacyStore ? Keys.storeKey : Keys.storeKey(for: id)
        let store = try Store(url: url, key: try keychain.secret(keyName))
        let client = JMAPClient(sessionURL: jmapURL, token: token, http: http)
        return Account(id: id, server: server, jmapURL: jmapURL, user: user,
                       api: MobileAPI(server: server, token: token, http: http),
                       store: store, sync: Sync(client: client, store: store), avatars: AvatarLoader(client: client),
                       legacyStore: legacyStore)
    }

    func persistAccountList() {
        let stored = accounts.map {
            StoredAccount(id: $0.id, server: $0.server, jmapURL: $0.jmapURL, user: $0.user, legacyStore: $0.legacyStore)
        }
        if stored.isEmpty {
            keychain.remove(Keys.accounts)
            keychain.remove(Keys.activeAccount)
            return
        }
        if let data = try? JSONEncoder().encode(stored) {
            try? keychain.set(data, for: Keys.accounts)
        }
        if let active = activeAccountID ?? accounts.first?.id {
            try? keychain.set(active, for: Keys.activeAccount)
        }
    }

    func updateOutboxCount() {
        outboxCount = (try? account?.store.outbox().count) ?? 0
    }

    // MARK: Switching accounts

    public func selectAccount(_ id: String) {
        guard accounts.contains(where: { $0.id == id }) else { return }
        activeAccountID = id
        try? keychain.set(id, for: Keys.activeAccount)
        lastError = nil
        updateOutboxCount()
        backfilling = backfillTasks[id] != nil
        Task { await refresh() }
    }

    // MARK: Signing in

    public func info(server: URL) async throws -> ServerInfo {
        try await MobileAPI(server: server, http: http).info()
    }

    public func signIn(server: URL, email: String, password: String, totpCode: String?) async throws {
        let s = try await MobileAPI(server: server, http: http).login(email: email, password: password, totpCode: totpCode, device: device)
        try finishSignIn(server: server, s)
    }

    public func pair(_ link: PairingLink) async throws {
        let s = try await MobileAPI(server: link.server, http: http).pair(code: link.code, device: device)
        try finishSignIn(server: link.server, s)
    }

    func finishSignIn(server: URL, _ s: SignIn) throws {
        // Re-signing in to an already added account updates its credentials in place.
        let existing = accounts.first {
            $0.server.absoluteString.lowercased() == server.absoluteString.lowercased() && $0.user.id == s.user.id
        }
        let id = existing?.id ?? UUID().uuidString
        let legacyStore = existing?.legacyStore ?? false

        if let existing {
            backfillTasks[existing.id]?.cancel()
            backfillTasks[existing.id] = nil
            try? existing.store.db.close()
        }

        try keychain.set(s.token, for: Keys.deviceKey(for: id))
        let opened = try openAccount(id: id, server: server, token: s.token, jmapURL: s.jmapUrl, user: s.user, legacyStore: legacyStore)

        if let idx = accounts.firstIndex(where: { $0.id == id }) {
            accounts[idx] = opened
        } else {
            accounts.append(opened)
        }
        activeAccountID = opened.id
        signedOutReason = nil
        lastError = nil
        persistAccountList()
        updateOutboxCount()

        Task {
            await refresh(opened)
            if let push = lastPushToken {
                await registerPush(for: opened, app: push.app, token: push.token, environment: push.environment)
            }
        }
    }

    // MARK: Signing out

    /// Signs one account (default: the active account) out on the server and removes its local copy.
    public func signOut(_ target: Account? = nil) async {
        guard let target = target ?? account else { return }
        try? await target.api.signOut()
        removeAccount(target.id, reason: .signedOut)
    }

    /// Signs every account out on the server and wipes all local data.
    public func signOutAll() async {
        for acct in accounts {
            try? await acct.api.signOut()
        }
        wipe(.signedOut)
    }

    /// Deletes the user's account on the server, then removes its local copy.
    public func deleteAccount(password: String, target: Account? = nil) async throws {
        guard let target = target ?? account else { return }
        try await target.api.deleteAccount(password: password)
        removeAccount(target.id, reason: .deleted)
    }

    /// Forgets every account and message on this device.
    public func wipe(_ reason: SignedOutReason) {
        wipeLocal()
        signedOutReason = reason
    }

    func removeAccount(_ id: String, reason: SignedOutReason) {
        guard let idx = accounts.firstIndex(where: { $0.id == id }) else { return }
        let removed = accounts.remove(at: idx)
        forgetNotifiedSenders()
        backfillTasks[id]?.cancel()
        backfillTasks[id] = nil
        try? removed.store.db.close()

        keychain.remove(Keys.deviceKey(for: id))
        if removed.legacyStore {
            for k in [Keys.deviceKey, Keys.server, Keys.storeKey, Keys.user, Keys.jmapURL] {
                keychain.remove(k)
            }
        } else {
            keychain.remove(Keys.storeKey(for: id))
        }

        let url = storeURL(for: id, legacy: removed.legacyStore)
        for suffix in ["", "-wal", "-shm"] {
            try? FileManager.default.removeItem(at: URL(filePath: url.path + suffix))
        }
        if !removed.legacyStore {
            try? FileManager.default.removeItem(at: url.deletingLastPathComponent())
        }

        if accounts.isEmpty {
            activeAccountID = nil
            persistAccountList()
            outboxCount = 0
            lastError = nil
            backfilling = false
            signedOutReason = reason
        } else {
            if activeAccountID == id {
                activeAccountID = accounts.first?.id
            }
            persistAccountList()
            updateOutboxCount()
            backfilling = activeAccountID.flatMap { backfillTasks[$0] } != nil
        }
    }

    func wipeLocal() {
        forgetNotifiedSenders()
        for task in backfillTasks.values { task.cancel() }
        backfillTasks.removeAll()
        for acct in accounts { try? acct.store.db.close() }
        accounts = []
        activeAccountID = nil
        keychain.wipe()
        for suffix in ["", "-wal", "-shm"] {
            try? FileManager.default.removeItem(at: URL(filePath: directory.appending(path: "mail.sqlite").path + suffix))
        }
        try? FileManager.default.removeItem(at: directory.appending(path: "accounts"))
        outboxCount = 0
        lastError = nil
        backfilling = false
    }

    /// Every failure goes through here: a revoked device removes that account.
    public func handle(_ error: Error, for target: Account? = nil) {
        if let e = error as? APIError, e.isSignedOut {
            log.info("device signed out by the server; removing account")
            if let acct = target ?? account {
                removeAccount(acct.id, reason: .revoked)
            } else {
                wipe(.revoked)
            }
            return
        }
        if (error as? URLError) != nil {
            online = false
            return
        }
        lastError = error.localizedDescription
    }

    // MARK: Sync

    /// Syncs the active (or specified) account, sends its outbox, and fills in the last 30 days.
    public func refresh(_ target: Account? = nil) async {
        guard let acct = target ?? account else { return }
        let isActive = acct.id == account?.id
        if isActive { syncing = true }
        defer { if acct.id == account?.id { syncing = false } }
        do {
            try await acct.sync.sync()
            online = true
            // Labels come from the REST API; mail still works without them.
            try? await acct.sync.refreshLabels(api: acct.api)
            try? await acct.sync.refreshIdentities()
            if acct.id == account?.id { lastError = nil }
            try await acct.sync.flushOutbox()
            try await acct.sync.pushDrafts()
            if acct.id == account?.id { updateOutboxCount() }
        } catch {
            handle(error, for: acct)
            return
        }
        if backfillTasks[acct.id] == nil {
            let id = acct.id
            backfillTasks[id] = Task { [weak self] in
                if self?.account?.id == id { self?.backfilling = true }
                do { try await acct.sync.backfill() } catch { self?.handle(error, for: acct) }
                self?.backfillTasks[id] = nil
                if self?.account?.id == id { self?.backfilling = false }
            }
        }
    }

    // MARK: Cache

    /// The space mail stored on this device takes, for every account, with
    /// what the system keeps of the app's downloads.
    public func cacheSize() -> Int64 {
        accounts.reduce(Int64(URLCache.shared.currentDiskUsage)) { $0 + $1.store.diskSize() }
    }

    /// Erases the mail stored on this device for every account, then
    /// downloads recent mail again. Messages waiting to be sent are kept.
    public func clearCache() async throws {
        // A background download would put mail back while it is erased.
        for (id, task) in backfillTasks {
            task.cancel()
            await task.value
            backfillTasks[id] = nil
        }
        backfilling = false
        for acct in accounts {
            try acct.store.clearMail()
            acct.avatars.clear()
        }
        URLCache.shared.removeAllCachedResponses()
        await refreshAll()
    }

    /// Refreshes all signed-in accounts.
    public func refreshAll() async {
        for acct in accounts {
            await refresh(acct)
        }
    }

    /// The signed-in account a notification's mail belongs to: one that
    /// already has the mail, else one that syncs its mailbox (the push's
    /// `accountId`, a JMAP account), the active account first.
    public func owner(ofEmail emailId: String, mailbox jmapAccountId: String?) -> Account? {
        let ordered = accounts.filter { $0.id == account?.id } + accounts.filter { $0.id != account?.id }
        if let a = ordered.first(where: { (try? $0.store.email(emailId)) != nil }) { return a }
        guard let jmapAccountId, !jmapAccountId.isEmpty else { return nil }
        return ordered.first { !((try? $0.store.mailboxes(account: jmapAccountId)) ?? []).isEmpty }
    }

    /// Whether a tapped notification's mail can be shown.
    public enum OpenResult: Sendable { case ready, notFound, unreachable }

    /// Gets ready to open a tapped notification's mail: downloads it alone
    /// when it is not on the device yet, as a whole sync can take long, and
    /// switches to the account it belongs to.
    @discardableResult
    public func prepareToOpen(email emailId: String, mailbox jmapAccountId: String?) async -> OpenResult {
        let (owner, result) = await locate(email: emailId, mailbox: jmapAccountId)
        if let owner, owner.id != account?.id { selectAccount(owner.id) }
        return result
    }

    /// The account a notification's mail belongs to, with the mail stored
    /// here; nil unless the result is `ready`.
    public func locate(email emailId: String, mailbox jmapAccountId: String?) async -> (owner: Account?, result: OpenResult) {
        let owner = owner(ofEmail: emailId, mailbox: jmapAccountId)
        if let owner, (try? owner.store.email(emailId)) != nil { return (owner, .ready) }
        var result = OpenResult.notFound
        // A connection kept from before the device slept can hang: try again soon.
        for seconds in [8.0, 15.0] {
            result = .notFound
            for candidate in owner.map({ [$0] }) ?? accounts {
                do {
                    let sync = candidate.sync
                    let found = try await Self.within(seconds: seconds) {
                        var mailboxes = [String]()
                        if let jmapAccountId, !jmapAccountId.isEmpty { mailboxes = [jmapAccountId] }
                        if mailboxes.isEmpty { mailboxes = try await sync.accounts().map(\.id) }
                        for id in mailboxes {
                            if try await sync.fetchEmail(emailId, account: id) { return true }
                        }
                        return false
                    }
                    if found { return (candidate, .ready) }
                } catch is JMAPError {
                    // Not a mailbox of this account.
                } catch let error as URLError {
                    result = .unreachable
                    if error.code != .timedOut { handle(error, for: candidate) }
                } catch {
                    handle(error, for: candidate)
                }
            }
            if result == .notFound { break }
        }
        return (nil, result)
    }

    /// Runs `body`, giving up after some seconds.
    private static func within<T: Sendable>(seconds: Double, _ body: @escaping @Sendable () async throws -> T) async throws -> T {
        try await withThrowingTaskGroup(of: T.self) { group in
            group.addTask { try await body() }
            group.addTask {
                try await Task.sleep(for: .seconds(seconds))
                throw URLError(.timedOut)
            }
            defer { group.cancelAll() }
            guard let first = try await group.next() else { throw URLError(.timedOut) }
            return first
        }
    }

    func networkChanged(_ up: Bool) {
        let wasOffline = !online
        online = up
        if up && wasOffline { Task { await refreshAll() } }
    }

    // MARK: Sending

    /// Puts a message in the outbox and sends it if the network allows.
    /// `replyTo` is the message answered, so the reply joins its thread.
    public func send(account accountID: String, loginAccountId: String? = nil, to: [Address], cc: [Address] = [], subject: String, body: String,
                     bodyHTML: String? = nil, inReplyTo: String? = nil, replyTo: Email? = nil, attachments: [OutboxAttachment] = []) async throws {
        guard let target = (loginAccountId.flatMap { id in accounts.first { $0.id == id } }) ?? account else { return }
        try target.store.enqueue(account: accountID, to: to, cc: cc, subject: subject, body: body, bodyHTML: bodyHTML, inReplyTo: inReplyTo, replyEmailId: replyTo?.id,
                                 attachments: attachments)
        await flush(target)
    }

    private func flush(_ target: Account) async {
        if target.id == account?.id { updateOutboxCount() }
        do {
            try await target.sync.flushOutbox()
        } catch {
            handle(error, for: target)
        }
        if target.id == account?.id { updateOutboxCount() }
    }

    /// How long sending can be undone.
    public static let undoSendSeconds = 10

    /// Sends a message written in compose. The server holds it for a few
    /// seconds, in which `undoOffer` can take it back.
    public func queue(_ message: OutboxItem, attachments: [OutboxAttachment], from target: Account) throws {
        var item = message
        item.hold = item.sendAt == nil ? Self.undoSendSeconds : 0
        try target.store.queue(item, attachments: attachments)
        let id = item.id
        Task { await sendQueued(id, from: target) }
    }

    private func sendQueued(_ id: String, from target: Account) async {
        await flush(target)
        guard let held = await target.sync.takeHeld(id) else { return }
        offerUndo(.sent, seconds: Self.undoSendSeconds - 1) { [weak self] in
            let draft = try await target.sync.undoSend(held)
            self?.reopened = ReopenedDraft(accountId: target.id, draft: draft)
        }
    }

    // MARK: Drafts

    /// Keeps a message being written on the device, then on the server.
    public func saveDraft(_ item: OutboxItem, attachments: [OutboxAttachment], in target: Account) async {
        do {
            try target.store.saveDraft(item, attachments: attachments)
            try await target.sync.pushDraft(item.id)
        } catch let e as JMAPError {
            log.error("draft not saved on the server: \(e.localizedDescription, privacy: .public)")
        } catch {
            handle(error, for: target)
        }
    }

    public func discardDraft(_ draft: OutboxItem, in target: Account) async {
        do { try await target.sync.discardDraft(draft) } catch { handle(error, for: target) }
    }

    /// A message whose sending was undone, to open in compose again.
    public struct ReopenedDraft: Identifiable, Sendable {
        public var accountId: String
        public var draft: OutboxDraft
        public var id: String { draft.id }
    }

    // MARK: Undo

    public struct UndoOffer: Identifiable, Equatable, Sendable {
        public enum Kind: Sendable { case archived, trashed, sent, snoozed, junk, notJunk, moved, blocked }
        public let id = UUID()
        public var kind: Kind
    }

    func offerUndo(_ kind: UndoOffer.Kind, seconds: Int, _ action: @escaping @MainActor () async throws -> Void) {
        let offer = UndoOffer(kind: kind)
        undoOffer = offer
        undoAction = action
        Task { [weak self] in
            try? await Task.sleep(for: .seconds(seconds))
            if self?.undoOffer?.id == offer.id { self?.dismissUndo() }
        }
    }

    public func dismissUndo() {
        undoOffer = nil
        undoAction = nil
    }

    /// Takes back what `undoOffer` names.
    public func undo() async {
        guard let action = undoAction, let target = account else { return }
        dismissUndo()
        do { try await action() } catch { handle(error, for: target) }
    }

    /// Moves an email to the Archive mailbox, and offers to undo it.
    public func archive(_ email: Email, to mailboxId: String, in target: Account) async throws {
        try await archive([email], to: mailboxId, in: target)
    }

    public func archive(_ emails: [Email], to mailboxId: String, in target: Account) async throws {
        try await move(emails, to: mailboxId, as: .archived, in: target)
    }

    /// Moves messages to another mailbox of their account, and offers to undo it.
    public func move(_ emails: [Email], to mailboxId: String, as kind: UndoOffer.Kind = .moved, in target: Account) async throws {
        let moving = emails.filter { !$0.mailboxIds.contains(mailboxId) && !$0.isDraft }
        guard !moving.isEmpty else { return }
        try await target.sync.move(moving, to: mailboxId)
        offerUndo(kind, seconds: 6) {
            for e in moving { try await target.sync.putBack(e) }
        }
    }

    /// Moves an email to Trash, and offers to undo it unless it was there
    /// already (then it is gone) or is a draft.
    public func trash(_ email: Email, in target: Account) async throws {
        try await trash([email], in: target)
    }

    public func trash(_ emails: [Email], in target: Account) async throws {
        var back: [Email] = []
        for (account, some) in Dictionary(grouping: emails, by: \.accountId) {
            guard let bin = try target.store.mailboxes(account: account).first(where: { $0.role == "trash" })?.id else { continue }
            back += some.filter { !$0.mailboxIds.contains(bin) && !$0.isDraft }
        }
        try await target.sync.trash(emails)
        guard !back.isEmpty else { return }
        let moved = back
        offerUndo(.trashed, seconds: 6) {
            for e in moved { try await target.sync.putBack(e) }
        }
    }

    // MARK: Push

    /// Registers this device for new-mail pushes across every signed-in account.
    public func registerPush(app: String, token: Data, environment: String) async {
        lastPushToken = (app, token, environment)
        for acct in accounts {
            await registerPush(for: acct, app: app, token: token, environment: environment)
        }
    }

    func registerPush(for acct: Account, app: String, token: Data, environment: String) async {
        let notices = acct.store.notices()
        guard notices.on else { return }
        do {
            try await register(acct, app: app, token: token, environment: environment, notices: notices)
        } catch {
            handle(error, for: acct)
        }
    }

    /// Changes one account's notifications on this device: on the server, then here.
    public func setNotices(_ notices: Notices, for acct: Account) async throws {
        if !notices.on {
            try await acct.api.unregisterPush()
        } else if let push = lastPushToken {
            try await register(acct, app: push.app, token: push.token, environment: push.environment, notices: notices)
        }
        try acct.store.setNotices(notices)
    }

    private func register(_ acct: Account, app: String, token: Data, environment: String, notices: Notices) async throws {
        let info = try await acct.api.info()
        guard let relayURL = info.pushRelays.first else { return }
        let hex = token.map { String(format: "%02x", $0) }.joined()
        let reg = try await RelayClient(url: relayURL, http: http).register(app: app, token: hex, environment: environment)
        let key = try keychain.pushKey()
        try await acct.api.registerPush(PushRegistration(platform: reg.platform, token: reg.handle, relayURL: relayURL,
                                                         publicKey: key.publicKey.rawRepresentation.base64EncodedString(),
                                                         environment: environment, quiet: notices.quiet()))
    }
}

/// Face ID / Touch ID lock. Off until the user turns it on.
@MainActor
@Observable
public final class AppLock {
    public var enabled: Bool {
        didSet { defaults.set(enabled, forKey: "lock.enabled") }
    }
    public private(set) var locked: Bool
    let defaults: UserDefaults
    var authenticate: (String) async -> Bool

    public init(defaults: UserDefaults = .standard, authenticate: ((String) async -> Bool)? = nil) {
        self.defaults = defaults
        let on = defaults.bool(forKey: "lock.enabled")
        enabled = on
        locked = on
        self.authenticate = authenticate ?? { reason in
            let ctx = LAContext()
            return (try? await ctx.evaluatePolicy(.deviceOwnerAuthentication, localizedReason: reason)) ?? false
        }
    }

    /// Locks when the app leaves the screen.
    public func lock() { if enabled { locked = true } }

    public func unlock(reason: String) async {
        if !enabled {
            locked = false
            return
        }
        if await authenticate(reason) { locked = false }
    }
}
