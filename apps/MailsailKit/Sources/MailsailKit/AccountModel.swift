import Foundation
import LocalAuthentication
import Network
import Observation
import os

/// One signed-in account and everything the UI needs from it.
@MainActor
public final class Account {
    public let server: URL
    public let user: User
    public let api: MobileAPI
    public let store: Store
    public let sync: Sync

    init(server: URL, user: User, api: MobileAPI, store: Store, sync: Sync) {
        self.server = server
        self.user = user
        self.api = api
        self.store = store
        self.sync = sync
    }
}

/// The app's state: signed out, or signed in to one server. Shared by the
/// iOS and macOS apps.
@MainActor
@Observable
public final class AccountModel {
    public enum SignedOutReason: Equatable, Sendable {
        /// Signed out from another device, or the account was deleted.
        case revoked
        case signedOut
        case deleted
    }

    public private(set) var account: Account?
    public private(set) var signedOutReason: SignedOutReason?
    /// The first sync of the inbox is under way.
    public private(set) var syncing = false
    /// Mail from the last 30 days is still being fetched for offline use.
    public private(set) var backfilling = false
    public private(set) var online = true
    public private(set) var lastError: String?
    public private(set) var outboxCount = 0

    public let device: DeviceInput
    let keychain: any SecretStore
    let directory: URL
    let http: URLSession
    let log = Logger(subsystem: "app.mailsail", category: "account")
    let monitor = NWPathMonitor()
    var backfillTask: Task<Void, Never>?

    /// - Parameters:
    ///   - directory: where the encrypted store lives.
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

    var storeURL: URL { directory.appending(path: "mail.sqlite") }

    func restore() {
        guard let serverText = keychain.string(Keys.server), let server = URL(string: serverText),
              let token = keychain.string(Keys.deviceKey),
              let jmap = keychain.string(Keys.jmapURL).flatMap(URL.init(string:)),
              let userData = keychain.data(Keys.user),
              let user = try? JSONDecoder().decode(User.self, from: userData)
        else { return }
        do {
            try open(server: server, token: token, jmapURL: jmap, user: user)
        } catch {
            log.error("cannot open the store: \(error.localizedDescription, privacy: .public)")
            wipeLocal()
        }
    }

    func open(server: URL, token: String, jmapURL: URL, user: User) throws {
        let store = try Store(url: storeURL, key: try keychain.secret(Keys.storeKey))
        let client = JMAPClient(sessionURL: jmapURL, token: token, http: http)
        account = Account(server: server, user: user, api: MobileAPI(server: server, token: token, http: http),
                          store: store, sync: Sync(client: client, store: store))
        outboxCount = (try? store.outbox().count) ?? 0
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
        wipeLocal()
        try keychain.set(server.absoluteString, for: Keys.server)
        try keychain.set(s.token, for: Keys.deviceKey)
        try keychain.set(s.jmapUrl.absoluteString, for: Keys.jmapURL)
        try keychain.set(try JSONEncoder().encode(s.user), for: Keys.user)
        try open(server: server, token: s.token, jmapURL: s.jmapUrl, user: s.user)
        signedOutReason = nil
        Task { await refresh() }
    }

    // MARK: Signing out

    /// Signs this device out on the server and wipes it.
    public func signOut() async {
        if let account { try? await account.api.signOut() }
        wipe(.signedOut)
    }

    /// Deletes the user's account on the server, then wipes the device.
    public func deleteAccount(password: String) async throws {
        guard let account else { return }
        try await account.api.deleteAccount(password: password)
        wipe(.deleted)
    }

    /// Forgets the account and every message on this device.
    public func wipe(_ reason: SignedOutReason) {
        wipeLocal()
        signedOutReason = reason
    }

    func wipeLocal() {
        backfillTask?.cancel()
        backfillTask = nil
        if let account { try? account.store.db.close() }
        account = nil
        keychain.wipe()
        for suffix in ["", "-wal", "-shm"] {
            try? FileManager.default.removeItem(at: URL(filePath: storeURL.path + suffix))
        }
        outboxCount = 0
        lastError = nil
    }

    /// Every failure goes through here: a revoked device wipes itself.
    public func handle(_ error: Error) {
        if let e = error as? APIError, e.isSignedOut {
            log.info("device signed out by the server; wiping")
            wipe(.revoked)
            return
        }
        if (error as? URLError) != nil {
            online = false
            return
        }
        lastError = error.localizedDescription
    }

    // MARK: Sync

    /// Syncs, sends the outbox, and fills in the last 30 days.
    public func refresh() async {
        guard let account else { return }
        syncing = true
        defer { syncing = false }
        do {
            try await account.sync.sync()
            online = true
            lastError = nil
            try await account.sync.flushOutbox()
            outboxCount = (try? account.store.outbox().count) ?? 0
        } catch {
            handle(error)
            return
        }
        if backfillTask == nil {
            backfillTask = Task { [weak self] in
                self?.backfilling = true
                do { try await account.sync.backfill() } catch { self?.handle(error) }
                self?.backfilling = false
                self?.backfillTask = nil
            }
        }
    }

    func networkChanged(_ up: Bool) {
        let wasOffline = !online
        online = up
        if up && wasOffline { Task { await refresh() } }
    }

    // MARK: Sending

    /// Puts a message in the outbox and sends it if the network allows.
    public func send(account accountID: String, to: [Address], cc: [Address] = [], subject: String, body: String, inReplyTo: String? = nil) async throws {
        guard let account else { return }
        try account.store.enqueue(account: accountID, to: to, cc: cc, subject: subject, body: body, inReplyTo: inReplyTo)
        outboxCount = (try? account.store.outbox().count) ?? 0
        do {
            try await account.sync.flushOutbox()
        } catch {
            handle(error)
        }
        outboxCount = (try? account.store.outbox().count) ?? 0
    }

    // MARK: Push

    /// Registers this device for new-mail pushes through the server's first
    /// relay. app is ios, macos or android; token the APNs token.
    public func registerPush(app: String, token: Data, environment: String) async {
        guard let account else { return }
        do {
            let info = try await account.api.info()
            guard let relayURL = info.pushRelays.first else { return }
            let hex = token.map { String(format: "%02x", $0) }.joined()
            let reg = try await RelayClient(url: relayURL, http: http).register(app: app, token: hex, environment: environment)
            let key = try keychain.pushKey()
            try await account.api.registerPush(PushRegistration(platform: reg.platform, token: reg.handle, relayURL: relayURL,
                                                                publicKey: key.publicKey.rawRepresentation.base64EncodedString(),
                                                                environment: environment))
        } catch {
            handle(error)
        }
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
