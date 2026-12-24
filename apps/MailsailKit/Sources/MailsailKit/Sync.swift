import Foundation
import GRDB

/// Keeps the store in step with the server over JMAP.
///
/// The first sync shows the newest 50 inbox messages after two requests,
/// then fills in the last 30 days (with bodies, for offline reading) page
/// by page. Later syncs ask only for changes (Mailbox/changes,
/// Email/changes).
public actor Sync {
    public static let offlineWindow: TimeInterval = 30 * 24 * 3600
    static let firstPage = 50
    static let pageSize = 250
    static let bodyBatch = 40

    let client: JMAPClient
    let store: Store
    var session: JMAPSession?
    var running = false
    /// Drafts being saved on the server, by outbox id.
    var pushing: [String: Task<Void, Error>] = [:]
    /// Outbox messages being sent.
    var sending: Set<String> = []
    /// Messages sent with a hold, until the app takes them to offer Undo.
    var held: [String: Held] = [:]

    public init(client: JMAPClient, store: Store) {
        self.client = client
        self.store = store
    }

    static let summaryProps: JSON = ["id", "threadId", "mailboxIds", "keywords", "receivedAt", "from", "to", "cc",
                                     "replyTo", "subject", "preview", "hasAttachment", "avatar"]
    static let summaryPropsWithoutAvatar: JSON = ["id", "threadId", "mailboxIds", "keywords", "receivedAt", "from", "to", "cc",
                                                  "replyTo", "subject", "preview", "hasAttachment"]

    /// Servers before sender pictures reject "avatar" as an unknown property.
    var serverHasAvatars = true
    var summaryProps: JSON { serverHasAvatars ? Self.summaryProps : Self.summaryPropsWithoutAvatar }

    /// Runs `body`, and once more without asking for "avatar" when the server
    /// does not know that property; messages then show initials.
    func withAvatarFallback<T: Sendable>(_ body: () async throws -> T) async throws -> T {
        do {
            return try await body()
        } catch let e as JMAPError where serverHasAvatars && e.type == "invalidArguments" && (e.description ?? "").contains("avatar") {
            serverHasAvatars = false
            return try await body()
        }
    }

    public func currentSession() async throws -> JMAPSession {
        if let session { return session }
        let s = try await client.session()
        session = s
        return s
    }

    /// The accounts to sync: every mail account the user can open.
    public func accounts() async throws -> [(id: String, account: JMAPSession.Account)] {
        let s = try await currentSession()
        return s.accounts.map { ($0.key, $0.value) }.sorted {
            ($0.id == s.primaryMailAccount ? 0 : 1, $0.account.name) < ($1.id == s.primaryMailAccount ? 0 : 1, $1.account.name)
        }
    }

    /// Brings every account up to date. Returns once the newest inbox mail
    /// is stored; `backfill` continues in the background.
    public func sync() async throws {
        if running { return }
        running = true
        defer { running = false }
        // Read anew each time: access to a shared mailbox comes and goes.
        session = try await client.session()
        let open = try await accounts()
        try await forgetAccounts(except: open.map(\.id))
        for (id, _) in open {
            if try store.state("email:\(id)") == nil {
                try await firstSync(account: id)
            } else {
                try await changes(account: id)
            }
        }
    }

    /// Drops the stored mail of mailboxes the user can no longer open.
    /// Messages waiting to be sent stay: they exist nowhere else.
    func forgetAccounts(except open: [String]) async throws {
        try await store.db.write { db in
            let stored = try String.fetchAll(db, sql: """
                SELECT accountId FROM mailbox UNION SELECT accountId FROM email UNION SELECT accountId FROM label
                """)
            for id in stored where !open.contains(id) {
                try Email.filter(Column("accountId") == id).deleteAll(db)
                try self.store.forgetOlder(db, account: id)
                try Mailbox.filter(Column("accountId") == id).deleteAll(db)
                try MailLabel.filter(Column("accountId") == id).deleteAll(db)
                for key in ["mailbox", "email", "identity", "identityEmail", "identityName", "backfilled", "labels"] {
                    try self.store.setState(db, "\(key):\(id)", nil)
                }
            }
        }
    }

    // MARK: First sync

    func firstSync(account: String) async throws {
        let s = try await currentSession()
        let answers = try await client.call(s, [
            Invocation("Mailbox/get", ["accountId": .string(account)], id: "m"),
            Invocation("Identity/get", ["accountId": .string(account)], id: "i"),
        ])
        let mailboxes = try client.result(answers, "m")
        // Who the user sends as; a read-only account has none.
        let identity = (try? client.result(answers, "i"))?["list"]?.array?.first
        try await store.db.write { db in
            try Mailbox.filter(Column("accountId") == account).deleteAll(db)
            for m in mailboxes["list"]?.array ?? [] { try Self.mailbox(m, account: account).save(db) }
            try self.store.setState(db, "mailbox:\(account)", mailboxes["state"]?.string)
            try self.store.setState(db, "identity:\(account)", identity?["id"]?.string)
            try self.store.setState(db, "identityEmail:\(account)", identity?["email"]?.string)
            try self.store.setState(db, "identityName:\(account)", identity?["name"]?.string)
        }
        let inbox = try await store.db.read { db in
            try String.fetchOne(db, sql: "SELECT id FROM mailbox WHERE accountId = ? AND role = 'inbox'", arguments: [account])
        }
        // The newest 50 in the inbox first: these show at once.
        var filter: JSON = [:]
        if let inbox { filter = ["inMailbox": .string(inbox)] }
        let first = try await page(account: account, filter: filter, position: 0, limit: Self.firstPage)
        try await store.db.write { db in
            try self.store.save(db, first.emails)
            try self.store.setState(db, "email:\(account)", first.state)
        }
    }

    /// Fills in the last 30 days of every mailbox, then their bodies.
    /// Mail older than that comes as a list is scrolled (`fetchOlder`).
    public func backfill() async throws {
        for (account, _) in try await accounts() {
            let since = Date.ISO8601FormatStyle().format(Date().addingTimeInterval(-Self.offlineWindow))
            if let done = try store.state("backfilled:\(account)") {
                // Versions before did not note how far back they went.
                if done == "1" { try await store.db.write { try self.store.setState($0, "backfilled:\(account)", since) } }
                continue
            }
            let filter: JSON = ["after": .string(since)]
            var position = 0
            while true {
                let p = try await page(account: account, filter: filter, position: position, limit: Self.pageSize)
                try await store.db.write { db in try self.store.save(db, p.emails) }
                position += p.emails.count
                if p.emails.isEmpty || position >= p.total { break }
            }
            try await fetchBodies(account: account)
            try await store.db.write { try self.store.setState($0, "backfilled:\(account)", since) }
        }
    }

    struct Page {
        var emails: [Email]
        var total: Int
        var state: String?
    }

    func page(account: String, filter: JSON, position: Int, limit: Int) async throws -> Page {
        try await withAvatarFallback { try await pageOnce(account: account, filter: filter, position: position, limit: limit) }
    }

    func pageOnce(account: String, filter: JSON, position: Int, limit: Int) async throws -> Page {
        let s = try await currentSession()
        let answers = try await client.call(s, [
            Invocation("Email/query", ["accountId": .string(account), "filter": filter,
                                       "sort": [["property": "receivedAt", "isAscending": false]],
                                       "position": .number(Double(position)), "limit": .number(Double(limit)),
                                       "calculateTotal": true], id: "q"),
            Invocation("Email/get", ["accountId": .string(account), "properties": summaryProps,
                                     "#ids": ["resultOf": "q", "name": "Email/query", "path": "/ids"]], id: "g"),
        ])
        let q = try client.result(answers, "q")
        let g = try client.result(answers, "g")
        return Page(emails: try (g["list"]?.array ?? []).map { try Self.email($0, account: account) },
                    total: q["total"]?.int ?? 0, state: g["state"]?.string)
    }

    /// Downloads one message, without syncing the rest: for a tapped
    /// notification. False when the server does not have it.
    public func fetchEmail(_ id: String, account: String) async throws -> Bool {
        let s = try await currentSession()
        let g = try await withAvatarFallback {
            try client.result(try await client.call(s, [Invocation("Email/get", [
                "accountId": .string(account), "ids": [.string(id)], "properties": summaryProps,
            ], id: "g")]), "g")
        }
        guard let e = g["list"]?.array?.first else { return false }
        let found = try Self.email(e, account: account)
        try await store.db.write { db in try self.store.save(db, [found]) }
        return true
    }

    /// Downloads bodies of recent mail that has none yet.
    public func fetchBodies(account: String) async throws {
        let since = Date().addingTimeInterval(-Self.offlineWindow)
        let s = try await currentSession()
        while true {
            let ids = try await store.db.read { db in
                try String.fetchAll(db, sql: """
                    SELECT id FROM email WHERE accountId = ? AND id NOT LIKE 'draft:%' AND receivedAt >= ?
                    AND ((bodyText IS NULL AND bodyHTML IS NULL) OR (hasAttachment AND files IS NULL AND NOT isDraft))
                    ORDER BY receivedAt DESC LIMIT ?
                    """, arguments: [account, since, Self.bodyBatch])
            }
            if ids.isEmpty { return }
            try await fetchBodies(account: account, ids: ids, session: s)
        }
    }

    /// Downloads one message's body whatever its age, for mail older than
    /// what is kept offline: to read it, or to quote it in a reply.
    public func fetchBody(_ email: Email) async throws {
        try await fetchBodies(account: email.accountId, ids: [email.id], session: try await currentSession())
    }

    /// Downloads the bodies of the given messages; those gone on the server
    /// are removed.
    func fetchBodies(account: String, ids: [String], session s: JMAPSession) async throws {
        let g = try client.result(try await client.call(s, [Invocation("Email/get", [
            "accountId": .string(account), "ids": .array(ids.map { .string($0) }),
            "properties": ["id", "textBody", "htmlBody", "bodyValues", "attachments"],
            "bodyProperties": ["partId", "blobId", "type", "name", "cid", "disposition", "size"],
            "fetchTextBodyValues": true, "fetchHTMLBodyValues": true, "maxBodyValueBytes": 262_144,
        ], id: "b")]), "b")
        let found = g["list"]?.array ?? []
        try await store.db.write { db in
            for e in found {
                guard let id = e["id"]?.string else { continue }
                let text = Self.body(e, "textBody") ?? ""
                let html = Self.body(e, "htmlBody")
                let files = (e["attachments"]?.array ?? []).compactMap(Self.part)
                let json = String(decoding: try JSONEncoder().encode(files), as: UTF8.self)
                try db.execute(sql: "UPDATE email SET bodyText = ?, bodyHTML = ?, files = ? WHERE id = ?",
                               arguments: [text, html == text ? nil : html, json, id])
            }
            // Gone on the server: mark them so the loop ends.
            let missing = Set(ids).subtracting(found.compactMap { $0["id"]?.string })
            for id in missing { try Email.deleteOne(db, key: id) }
        }
    }

    /// The Message-ID of `email`, for the In-Reply-To of a reply, so the
    /// reply joins its conversation and marks it answered.
    public func messageIdHeader(of email: Email) async throws -> String? {
        let s = try await currentSession()
        let g = try client.result(try await client.call(s, [Invocation("Email/get", [
            "accountId": .string(email.accountId), "ids": [.string(email.id)], "properties": ["id", "messageId"],
        ], id: "m")]), "m")
        return g["list"]?.array?.first?["messageId"]?.array?.first?.string
    }

    /// Fetches the whole conversation of `email` from the server, replies
    /// in Sent and older mail included, with the bodies it lacks here.
    public func loadConversation(_ email: Email) async throws {
        let s = try await currentSession()
        let account = email.accountId
        let emails = try await withAvatarFallback {
            let answers = try await client.call(s, [
                Invocation("Thread/get", ["accountId": .string(account), "ids": [.string(email.threadId)]], id: "t"),
                Invocation("Email/get", ["accountId": .string(account), "properties": summaryProps,
                                         "#ids": ["resultOf": "t", "name": "Thread/get", "path": "/list/*/emailIds"]], id: "g"),
            ])
            return try (client.result(answers, "g")["list"]?.array ?? []).map { try Self.email($0, account: account) }
        }
        try await store.db.write { db in try self.store.save(db, emails) }
        let missing = try await store.db.read { db in
            try String.fetchAll(db, sql: "SELECT id FROM email WHERE accountId = ? AND threadId = ? AND bodyText IS NULL AND bodyHTML IS NULL",
                                arguments: [account, email.threadId])
        }
        if !missing.isEmpty { try await fetchBodies(account: account, ids: missing, session: s) }
    }

    // MARK: Attachments

    /// An attachment or inline part of a message.
    public struct Part: Codable, Sendable, Hashable {
        public var blobId: String
        public var type: String
        public var name: String
        /// The Content-ID, without angle brackets.
        public var cid: String?
        public var disposition: String?
        public var size: Int

        /// A file to open or save, rather than an image shown in the text.
        public var isFile: Bool { cid == nil || disposition == "attachment" }
    }

    static func part(_ p: JSON) -> Part? {
        guard let blob = p["blobId"]?.string else { return nil }
        let cid = p["cid"]?.string?.trimmingCharacters(in: CharacterSet(charactersIn: "<> "))
        return Part(blobId: blob, type: (p["type"]?.string ?? "application/octet-stream").lowercased(),
                    name: p["name"]?.string ?? "", cid: cid?.isEmpty == false ? cid : nil,
                    disposition: p["disposition"]?.string, size: p["size"]?.int ?? 0)
    }

    /// The attachments (inline images included) of a message.
    public func attachments(of email: Email) async throws -> [Part] {
        try await attachments(account: email.accountId, email: email.id)
    }

    func attachments(account: String, email id: String) async throws -> [Part] {
        let s = try await currentSession()
        let g = try client.result(try await client.call(s, [Invocation("Email/get", [
            "accountId": .string(account), "ids": [.string(id)], "properties": ["attachments"],
            "bodyProperties": ["blobId", "type", "name", "cid", "disposition", "size"],
        ], id: "a")]), "a")
        let list = g["list"]?.array?.first?["attachments"]?.array ?? []
        return list.compactMap(Self.part)
    }

    /// Downloads a part from the user's own server.
    public func download(_ part: Part, accountId: String) async throws -> Data {
        try await client.download(try await currentSession(), accountId: accountId, blobId: part.blobId, name: part.name, type: part.type)
    }

    // MARK: Changes

    func refreshMailboxes(account: String) async throws {
        let s = try await currentSession()
        let mailboxes = try client.result(try await client.call(s, [
            Invocation("Mailbox/get", ["accountId": .string(account)], id: "m"),
        ]), "m")
        try await store.db.write { db in
            try Mailbox.filter(Column("accountId") == account).deleteAll(db)
            for m in mailboxes["list"]?.array ?? [] { try Self.mailbox(m, account: account).save(db) }
            try self.store.setState(db, "mailbox:\(account)", mailboxes["state"]?.string)
        }
    }

    func changes(account: String) async throws {
        let s = try await currentSession()
        // Mailboxes: few, so fetch them all when anything changed.
        let mstate = try store.state("mailbox:\(account)")
        let mc = try client.result(try await client.call(s, [Invocation("Mailbox/changes", [
            "accountId": .string(account), "sinceState": mstate.map { .string($0) } ?? .null,
        ], id: "c")]), "c")
        if mc["newState"]?.string != mstate {
            try await refreshMailboxes(account: account)
        }
        var since = try store.state("email:\(account)")
        while let state = since {
            let c: JSON, created: [Email], updated: [Email]
            do {
                (c, created, updated) = try await withAvatarFallback {
                    let answers = try await client.call(s, [
                        Invocation("Email/changes", ["accountId": .string(account), "sinceState": .string(state), "maxChanges": 500], id: "c"),
                        Invocation("Email/get", ["accountId": .string(account), "properties": summaryProps,
                                                 "#ids": ["resultOf": "c", "name": "Email/changes", "path": "/created"]], id: "n"),
                        Invocation("Email/get", ["accountId": .string(account), "properties": summaryProps,
                                                 "#ids": ["resultOf": "c", "name": "Email/changes", "path": "/updated"]], id: "u"),
                    ])
                    let c = try client.result(answers, "c")
                    let created = try (try client.result(answers, "n")["list"]?.array ?? []).map { try Self.email($0, account: account) }
                    let updated = try (try client.result(answers, "u")["list"]?.array ?? []).map { try Self.email($0, account: account) }
                    return (c, created, updated)
                }
            } catch let e as JMAPError where e.type == "cannotCalculateChanges" {
                try await resync(account: account)
                return
            }
            let destroyed = (c["destroyed"]?.array ?? []).compactMap(\.string)
            let saving = !pushing.isEmpty
            try await store.db.write { db in
                try self.store.save(db, created + updated)
                for id in destroyed {
                    try Email.deleteOne(db, key: id)
                    // A draft sent or deleted elsewhere, with nothing newer here.
                    if !saving {
                        try db.execute(sql: "DELETE FROM outbox WHERE isDraft AND draftEmailId = ? AND revision = pushedRevision", arguments: [id])
                    }
                }
                try self.store.setState(db, "email:\(account)", c["newState"]?.string)
            }
            since = c["hasMoreChanges"]?.bool == true ? c["newState"]?.string : nil
        }
        try await fetchBodies(account: account)
    }

    /// Starts an account over: the server cannot tell what changed.
    func resync(account: String) async throws {
        try await store.db.write { db in
            try db.execute(sql: "DELETE FROM email WHERE accountId = ? AND id NOT LIKE 'draft:%'", arguments: [account])
            try self.store.setState(db, "email:\(account)", nil)
            try self.store.setState(db, "backfilled:\(account)", nil)
            try self.store.forgetOlder(db, account: account)
        }
        try await firstSync(account: account)
    }

    // MARK: Actions

    /// Marks read or unread, on the server and then here.
    public func setUnread(_ email: Email, _ unread: Bool) async throws {
        try await update(email, ["keywords/$seen": unread ? .null : true])
        try await store.db.write { db in
            try db.execute(sql: "UPDATE email SET isUnread = ? WHERE id = ?", arguments: [unread, email.id])
        }
        // Badges observe mailbox totals, not the partially cached email list.
        try await refreshMailboxes(account: email.accountId)
    }

    /// Marks every unread message in a mailbox read: on the server, which
    /// also has mail not stored here, and then here. Returns how many.
    @discardableResult
    public func markAllRead(account: String, mailbox: String) async throws -> Int {
        let s = try await currentSession()
        var done = 0
        // Each round reads the unread mail left; the cap only guards against
        // a server that keeps answering with the same messages.
        for _ in 0..<1000 {
            let q = try client.result(try await client.call(s, [
                Invocation("Email/query", ["accountId": .string(account),
                                           "filter": ["inMailbox": .string(mailbox), "notKeyword": "$seen"],
                                           "limit": .number(Double(Self.readBatch))], id: "q"),
            ]), "q")
            let ids = (q["ids"]?.array ?? []).compactMap(\.string)
            if ids.isEmpty { break }
            var patch: [String: JSON] = [:]
            for id in ids { patch[id] = ["keywords/$seen": true] }
            let r = try client.result(try await client.call(s, [
                Invocation("Email/set", ["accountId": .string(account), "update": .object(patch)], id: "s"),
            ]), "s")
            for id in ids { try Self.checkSet(r, id) }
            done += ids.count
            if ids.count < Self.readBatch { break }
        }
        try await store.db.write { db in
            try db.execute(sql: """
                UPDATE email SET isUnread = 0 WHERE accountId = ? AND isUnread
                AND id IN (SELECT emailId FROM emailMailbox WHERE mailboxId = ?)
                """, arguments: [account, mailbox])
        }
        try await refreshMailboxes(account: account)
        return done
    }

    /// Messages marked read per request (the server takes up to 500).
    static let readBatch = 500

    public func setFlagged(_ email: Email, _ flagged: Bool) async throws {
        try await update(email, ["keywords/$flagged": flagged ? true : .null])
        try await store.db.write { db in
            try db.execute(sql: "UPDATE email SET isFlagged = ? WHERE id = ?", arguments: [flagged, email.id])
        }
    }

    /// Puts a label on a conversation's emails, or takes it off, on the
    /// server and then here.
    public func setLabel(_ emails: [Email], keyword: String, on: Bool) async throws {
        guard let accountId = emails.first?.accountId else { return }
        let path = "keywords/" + keyword.replacingOccurrences(of: "~", with: "~0").replacingOccurrences(of: "/", with: "~1")
        var update: [String: JSON] = [:]
        for e in emails { update[e.id] = .object([path: on ? true : .null]) }
        let s = try await currentSession()
        let r = try client.result(try await client.call(s, [Invocation("Email/set", ["accountId": .string(accountId), "update": .object(update)], id: "s")]), "s")
        for e in emails { try Self.checkSet(r, e.id) }
        try await store.db.write { db in
            var changed: [Email] = []
            for e in emails {
                guard var cur = try Email.fetchOne(db, key: e.id) else { continue }
                cur.labels = on ? Array(Set(cur.labels + [keyword])).sorted() : cur.labels.filter { $0 != keyword }
                changed.append(cur)
            }
            try self.store.save(db, changed)
        }
    }

    /// New replies in a muted conversation send no notifications.
    public func setMuted(_ emails: [Email], _ on: Bool) async throws {
        let changed = emails.filter { !$0.isDraft && $0.isMuted != on }
        if !changed.isEmpty { try await setLabel(changed, keyword: Email.muted, on: on) }
    }

    /// Stores the labels of every account from the server. A server too
    /// old to have labels leaves the list empty. The first time, it also
    /// reads the keywords of the mail stored before labels came.
    public func refreshLabels(api: MobileAPI) async throws {
        for (id, _) in try await accounts() {
            let list: [MailLabel]
            do {
                list = try await api.labels(mailbox: id).map {
                    MailLabel(id: $0.id, accountId: id, name: $0.name, keyword: $0.keyword, color: $0.color, unread: $0.unread)
                }
            } catch let e as APIError where e.status == 404 {
                list = []
            }
            try await store.db.write { db in try self.store.saveLabels(db, account: id, list) }
            if !list.isEmpty, try store.state("labels:\(id)") == nil {
                try await readKeywords(account: id)
                try await store.db.write { db in try self.store.setState(db, "labels:\(id)", "1") }
            }
        }
    }

    /// Reads the keywords of the account's stored mail again, in pages.
    func readKeywords(account: String) async throws {
        let ids = try await store.db.read { db in
            try String.fetchAll(db, sql: "SELECT id FROM email WHERE accountId = ?", arguments: [account])
        }
        let s = try await currentSession()
        var start = 0
        while start < ids.count {
            let page = Array(ids[start..<min(start + Self.pageSize, ids.count)])
            start += page.count
            let r = try client.result(try await client.call(s, [Invocation("Email/get", [
                "accountId": .string(account), "ids": .array(page.map { .string($0) }), "properties": ["id", "keywords"],
            ], id: "g")]), "g")
            var found: [String: [String]] = [:]
            for e in r["list"]?.array ?? [] {
                guard let id = e["id"]?.string else { continue }
                var labels: [String] = []
                if case .object(let o)? = e["keywords"] { labels = o.keys.filter { !$0.hasPrefix("$") || $0 == Email.muted }.sorted() }
                found[id] = labels
            }
            let read = found
            try await store.db.write { db in
                var changed: [Email] = []
                for (id, labels) in read {
                    guard var cur = try Email.fetchOne(db, key: id), cur.labels != labels else { continue }
                    cur.labels = labels
                    changed.append(cur)
                }
                try self.store.save(db, changed)
            }
        }
    }

    /// Moves an email into another mailbox on the server and updates local storage.
    public func move(_ email: Email, to mailboxId: String) async throws {
        let s = try await currentSession()
        let args: JSON = ["accountId": .string(email.accountId), "update": .object([email.id: ["mailboxIds": .object([mailboxId: true])]])]
        let r = try client.result(try await client.call(s, [Invocation("Email/set", args, id: "s")]), "s")
        try Self.checkSet(r, email.id)
        try await store.db.write { db in
            var moved = email
            moved.mailboxIds = [mailboxId]
            try self.store.save(db, [moved])
        }
    }

    /// Moves to Trash (or deletes for good when already there).
    public func trash(_ email: Email) async throws {
        // A draft goes from this device too; one never saved on the server
        // is only here.
        if let local = try store.localDraft(for: email) {
            if email.id.hasPrefix(Store.localDraftPrefix) { return try await discardDraft(local.item) }
            await waitForDraft(local.id)
            try store.forgetDraft(local.id)
        }
        let s = try await currentSession()
        let trash = try await store.db.read { db in
            try String.fetchOne(db, sql: "SELECT id FROM mailbox WHERE accountId = ? AND role = 'trash'", arguments: [email.accountId])
        }
        let args: JSON
        if let trash, !email.mailboxIds.contains(trash) {
            args = ["accountId": .string(email.accountId), "update": .object([email.id: ["mailboxIds": .object([trash: true])]])]
        } else {
            args = ["accountId": .string(email.accountId), "destroy": [.string(email.id)]]
        }
        let r = try client.result(try await client.call(s, [Invocation("Email/set", args, id: "s")]), "s")
        try Self.checkSet(r, email.id)
        try await store.db.write { db in
            if let trash, !email.mailboxIds.contains(trash) {
                var moved = email
                moved.mailboxIds = [trash]
                try self.store.save(db, [moved])
            } else {
                try Email.deleteOne(db, key: email.id)
            }
        }
    }

    /// Deletes for good all that is in a mailbox now, on the server and here.
    public func empty(_ mailbox: Mailbox) async throws {
        let s = try await currentSession(), account = JSON.string(mailbox.accountId)
        // Not what arrives while it is emptied.
        let filter: JSON = ["operator": "AND", "conditions": [["inMailbox": .string(mailbox.id)], ["before": .string(Self.utc(Date()))]]]
        while true {
            let ids = try client.result(try await client.call(s, [
                Invocation("Email/query", ["accountId": account, "filter": filter, "limit": 500], id: "q"),
            ]), "q")["ids"]?.array?.compactMap(\.string) ?? []
            if ids.isEmpty { break }
            let r = try client.result(try await client.call(s, [
                Invocation("Email/set", ["accountId": account, "destroy": .array(ids.map { .string($0) })], id: "s"),
            ]), "s")
            // One that cannot be deleted would come back for ever.
            for id in ids { try Self.checkSet(r, id) }
            _ = try await store.db.write { try Email.deleteAll($0, keys: ids) }
        }
        try await refreshMailboxes(account: mailbox.accountId)
    }

    func update(_ email: Email, _ patch: JSON) async throws {
        let s = try await currentSession()
        let r = try client.result(try await client.call(s, [Invocation("Email/set", [
            "accountId": .string(email.accountId), "update": .object([email.id: patch]),
        ], id: "s")]), "s")
        try Self.checkSet(r, email.id)
    }

    static func checkSet(_ r: JSON, _ id: String) throws {
        if let e = setError(r, id) { throw e }
    }

    /// The failure a /set response reports for one id, if any. Matched on
    /// the cases directly: chaining the optional subscripts here crashes
    /// the Swift 6.4 optimizer (CopyPropagation) in Release builds.
    static func setError(_ r: JSON, _ id: String) -> JMAPError? {
        guard case .object(let response) = r else { return nil }
        for key in ["notUpdated", "notDestroyed", "notCreated"] {
            guard case .object(let failures)? = response[key], case .object(let e)? = failures[id] else { continue }
            var type = "serverFail"
            if case .string(let t)? = e["type"] { type = t }
            var description: String?
            if case .string(let d)? = e["description"] { description = d }
            return JMAPError(type: type, description: description)
        }
        return nil
    }

    // MARK: Decoding

    static func mailbox(_ m: JSON, account: String) throws -> Mailbox {
        Mailbox(id: m["id"]?.string ?? "", accountId: account, name: m["name"]?.string ?? "",
                role: m["role"]?.string, parentId: m["parentId"]?.string, sortOrder: m["sortOrder"]?.int ?? 0,
                totalEmails: m["totalEmails"]?.int ?? 0, unreadEmails: m["unreadEmails"]?.int ?? 0)
    }

    static func addresses(_ j: JSON?) -> [Address] {
        (j?.array ?? []).compactMap { a in a["email"]?.string.map { Address(name: a["name"]?.string, email: $0) } }
    }

    static func email(_ e: JSON, account: String) throws -> Email {
        guard let id = e["id"]?.string, let received = e["receivedAt"]?.string.flatMap(Coding.parseDate) else {
            throw JMAPError(type: "invalidResponse", description: "An email without id or date")
        }
        let keywords = e["keywords"]
        let from = addresses(e["from"]).first
        var mailboxIds: [String] = []
        if case .object(let o)? = e["mailboxIds"] { mailboxIds = o.keys.sorted() }
        var labels: [String] = []
        if case .object(let o)? = keywords { labels = o.keys.filter { !$0.hasPrefix("$") || $0 == Email.muted }.sorted() }
        return Email(id: id, accountId: account, threadId: e["threadId"]?.string ?? id, receivedAt: received,
                     fromName: from?.name, fromEmail: from?.email, to: addresses(e["to"]), cc: addresses(e["cc"]),
                     subject: e["subject"]?.string ?? "", preview: e["preview"]?.string ?? "",
                     hasAttachment: e["hasAttachment"]?.bool ?? false,
                     isUnread: keywords?["$seen"]?.bool != true, isFlagged: keywords?["$flagged"]?.bool == true,
                     mailboxIds: mailboxIds, bodyText: nil, bodyHTML: nil, labels: labels,
                     avatar: e["avatar"]?.string, isAnswered: keywords?["$answered"]?.bool == true,
                     replyTo: addresses(e["replyTo"]), isDraft: keywords?["$draft"]?.bool == true)
    }

    static func body(_ e: JSON, _ key: String) -> String? {
        let parts = e[key]?.array ?? []
        if parts.isEmpty { return nil }
        let values = parts.compactMap { p in p["partId"]?.string.flatMap { e["bodyValues"]?[$0]?["value"]?.string } }
        return values.isEmpty ? nil : values.joined(separator: "\n")
    }
}
