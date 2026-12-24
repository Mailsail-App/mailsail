import Foundation
@_exported import GRDB

public struct Mailbox: Codable, Sendable, Hashable, Identifiable, FetchableRecord, PersistableRecord {
    public static let databaseTableName = "mailbox"
    public var id: String
    public var accountId: String
    public var name: String
    public var role: String?
    public var parentId: String?
    public var sortOrder: Int
    public var totalEmails: Int
    public var unreadEmails: Int
}

public struct Address: Codable, Sendable, Equatable, Hashable {
    public var name: String?
    public var email: String

    public init(name: String? = nil, email: String) {
        self.name = name
        self.email = email
    }

    public var display: String { (name?.isEmpty == false ? name : nil) ?? email }
}

public struct Email: Codable, Sendable, Hashable, Identifiable, FetchableRecord, PersistableRecord {
    public static let databaseTableName = "email"
    public var id: String
    public var accountId: String
    public var threadId: String
    public var receivedAt: Date
    public var fromName: String?
    public var fromEmail: String?
    public var to: [Address]
    public var cc: [Address]
    public var subject: String
    public var preview: String
    public var hasAttachment: Bool
    public var isUnread: Bool
    public var isFlagged: Bool
    public var mailboxIds: [String]
    /// Filled in the background for the last 30 days, so mail reads offline.
    public var bodyText: String?
    public var bodyHTML: String?
    /// The keywords of the mailbox's labels it carries (not `$seen` and the like), and `$muted`.
    public var labels: [String] = []
    /// Path on the server of the sender's picture (a contact photo or BIMI
    /// logo); nil when the app draws initials. Load it with `AvatarLoader`.
    public var avatar: String? = nil
    /// Replied to (the `$answered` keyword).
    public var isAnswered: Bool = false
    /// Where the sender asks for replies to go (the Reply-To header).
    /// Empty when there is none, and for mail stored before it was synced.
    public var replyTo: [Address] = []
    /// Being written, not sent (the `$draft` keyword).
    public var isDraft: Bool = false
    /// Its attachments and inline parts, read with its body; nil before.
    public var files: [Sync.Part]? = nil

    public var from: Address? { fromEmail.map { Address(name: fromName, email: $0) } }
}

/// A label of a mailbox: a name and colour for a keyword its messages carry.
public struct MailLabel: Codable, Sendable, Hashable, Identifiable, FetchableRecord, PersistableRecord {
    public static let databaseTableName = "label"
    public var id: String
    public var accountId: String
    public var name: String
    public var keyword: String
    public var color: String
    /// Conversations with the label that have unread mail, outside Trash and Junk.
    public var unread: Int

    public init(id: String, accountId: String, name: String, keyword: String, color: String, unread: Int) {
        self.id = id
        self.accountId = accountId
        self.name = name
        self.keyword = keyword
        self.color = color
        self.unread = unread
    }

    /// The id under which the label's mail is listed, like a mailbox's.
    public var listId: String { Store.labelListId(account: accountId, keyword: keyword) }

    /// The label as a mailbox to list: its mail outside Trash and Junk.
    public var asMailbox: Mailbox {
        Mailbox(id: listId, accountId: accountId, name: name, role: "label", parentId: nil, sortOrder: 0, totalEmails: 0, unreadEmails: unread)
    }
}

/// A message written in the app, waiting to be sent.
public struct OutboxItem: Codable, Sendable, Equatable, Identifiable, FetchableRecord, PersistableRecord {
    public static let databaseTableName = "outbox"
    public var id: String
    public var accountId: String
    public var to: [Address]
    public var cc: [Address]
    public var subject: String
    public var body: String
    /// The same as HTML, for a message with images among its text or a
    /// formatted quote; nil when it is only plain text.
    public var bodyHTML: String? = nil
    public var inReplyTo: String?
    /// The id of the message this replies to. Its Message-ID and
    /// References are read from the server when it is sent, so the reply
    /// joins the conversation in every mail app.
    public var replyEmailId: String? = nil
    public var createdAt: Date
    public var attempts: Int
    public var lastError: String?
    public var bcc: [Address] = []
    /// Still being written: kept here, not sent.
    public var isDraft: Bool = false
    /// The draft's copy on the server, replaced when it is saved again and
    /// deleted when it is sent.
    public var draftEmailId: String? = nil
    /// What compose needs to open it again.
    public var compose: ComposeState? = nil
    /// Counts the saves here; `pushedRevision` is the last the server has.
    public var revision: Int = 0
    public var pushedRevision: Int = 0
    /// Seconds the server waits before it sends, so sending can be undone.
    public var hold: Int = 0
    /// When to send it; nil for now. Until then it waits in Scheduled, on
    /// the server.
    public var sendAt: Date? = nil

    /// The Message-ID it is sent with: lets a retry find a send that went
    /// through although the answer was lost.
    public var messageId: String { "\(id)@app.mailsail" }
}

extension OutboxItem {
    /// A message being written.
    public init(id: String, account: String, to: [Address], cc: [Address], bcc: [Address], subject: String, body: String, bodyHTML: String?,
                inReplyTo: String?, replyEmailId: String?, draftEmailId: String?, compose: ComposeState?) {
        self.init(id: id, accountId: account, to: to, cc: cc, subject: subject, body: body, bodyHTML: bodyHTML, inReplyTo: inReplyTo,
                  replyEmailId: replyEmailId, createdAt: Date(), attempts: 0, lastError: nil, bcc: bcc, draftEmailId: draftEmailId, compose: compose)
    }
}

/// A file sent with an outbox message. A new file is kept here, in the
/// encrypted store, until it is sent; one forwarded from another message
/// only names that message's part by its blobId.
public struct OutboxAttachment: Codable, Sendable, Equatable, Identifiable, FetchableRecord, PersistableRecord {
    public static let databaseTableName = "outboxAttachment"
    /// The most a message's files may add up to: the server takes messages
    /// up to 25 MB, and base64 makes files about a third larger.
    public static let maxTotalSize = 18 * 1024 * 1024

    public var id: String
    public var outboxId: String
    public var position: Int
    public var name: String
    public var type: String
    public var size: Int
    /// The file, for one picked on the device.
    public var data: Data?
    /// The server's blob: set once the file is uploaded, or from the start
    /// for a file forwarded from another message.
    public var blobId: String?
    /// The Content-ID the HTML body shows it by; nil for an attachment.
    public var cid: String?

    /// A file picked on the device.
    public init(name: String, type: String, data: Data) {
        self.init(id: UUID().uuidString.lowercased(), outboxId: "", position: 0, name: name, type: type, size: data.count, data: data, blobId: nil)
    }

    /// A file of another message, forwarded without downloading it.
    public init(forwarding part: Sync.Part) {
        self.init(id: UUID().uuidString.lowercased(), outboxId: "", position: 0, name: part.name, type: part.type, size: part.size, data: nil, blobId: part.blobId)
    }

    public init(id: String, outboxId: String, position: Int, name: String, type: String, size: Int, data: Data?, blobId: String?, cid: String? = nil) {
        self.id = id
        self.outboxId = outboxId
        self.position = position
        self.name = name
        self.type = type
        self.size = size
        self.data = data
        self.blobId = blobId
        self.cid = cid
    }
}

/// The local cache: an SQLCipher database, so mail on the device is
/// encrypted at rest with a key kept in the Keychain.
public final class Store: Sendable {
    public let db: DatabasePool
    public let url: URL

    /// Opens (or creates) the store. A wrong key fails here.
    public init(url: URL, key: Data) throws {
        var config = Configuration()
        config.prepareDatabase { db in
            try db.usePassphrase(key)
        }
        self.url = url
        try FileManager.default.createDirectory(at: url.deletingLastPathComponent(), withIntermediateDirectories: true)
        db = try DatabasePool(path: url.path, configuration: config)
        try Self.migrator.migrate(db)
    }

    static var migrator: DatabaseMigrator {
        var m = DatabaseMigrator()
        m.registerMigration("v1") { db in
            try db.create(table: "mailbox") { t in
                t.primaryKey("id", .text)
                t.column("accountId", .text).notNull().indexed()
                t.column("name", .text).notNull()
                t.column("role", .text)
                t.column("parentId", .text)
                t.column("sortOrder", .integer).notNull()
                t.column("totalEmails", .integer).notNull()
                t.column("unreadEmails", .integer).notNull()
            }
            try db.create(table: "email") { t in
                t.primaryKey("id", .text)
                t.column("accountId", .text).notNull()
                t.column("threadId", .text).notNull()
                t.column("receivedAt", .datetime).notNull().indexed()
                t.column("fromName", .text)
                t.column("fromEmail", .text)
                t.column("to", .jsonText).notNull()
                t.column("cc", .jsonText).notNull()
                t.column("subject", .text).notNull()
                t.column("preview", .text).notNull()
                t.column("hasAttachment", .boolean).notNull()
                t.column("isUnread", .boolean).notNull()
                t.column("isFlagged", .boolean).notNull()
                t.column("mailboxIds", .jsonText).notNull()
                t.column("bodyText", .text)
                t.column("bodyHTML", .text)
            }
            try db.create(table: "emailMailbox") { t in
                t.column("emailId", .text).notNull().references("email", onDelete: .cascade)
                t.column("mailboxId", .text).notNull()
                t.primaryKey(["mailboxId", "emailId"])
            }
            try db.create(index: "emailMailbox_email", on: "emailMailbox", columns: ["emailId"])
            try db.create(table: "outbox") { t in
                t.primaryKey("id", .text)
                t.column("accountId", .text).notNull()
                t.column("to", .jsonText).notNull()
                t.column("cc", .jsonText).notNull()
                t.column("subject", .text).notNull()
                t.column("body", .text).notNull()
                t.column("inReplyTo", .text)
                t.column("createdAt", .datetime).notNull()
                t.column("attempts", .integer).notNull()
                t.column("lastError", .text)
            }
            try db.create(table: "syncState") { t in
                t.primaryKey("key", .text)
                t.column("value", .text).notNull()
            }
        }
        m.registerMigration("v2-labels") { db in
            try db.create(table: "label") { t in
                t.primaryKey("id", .text)
                t.column("accountId", .text).notNull().indexed()
                t.column("name", .text).notNull()
                t.column("keyword", .text).notNull()
                t.column("color", .text).notNull()
                t.column("unread", .integer).notNull()
            }
            try db.alter(table: "email") { t in
                t.add(column: "labels", .jsonText).notNull().defaults(to: "[]")
            }
        }
        m.registerMigration("v3-avatar") { db in
            try db.alter(table: "email") { t in
                t.add(column: "avatar", .text)
            }
        }
        m.registerMigration("v4-answered") { db in
            try db.alter(table: "email") { t in
                t.add(column: "isAnswered", .boolean).notNull().defaults(to: false)
            }
        }
        m.registerMigration("v5-replies") { db in
            try db.alter(table: "email") { t in
                t.add(column: "replyTo", .jsonText).notNull().defaults(to: "[]")
            }
            try db.alter(table: "outbox") { t in
                t.add(column: "replyEmailId", .text)
            }
        }
        m.registerMigration("v6-attachments") { db in
            try db.create(table: "outboxAttachment") { t in
                t.primaryKey("id", .text)
                t.column("outboxId", .text).notNull().indexed().references("outbox", onDelete: .cascade)
                t.column("position", .integer).notNull()
                t.column("name", .text).notNull()
                t.column("type", .text).notNull()
                t.column("size", .integer).notNull()
                t.column("data", .blob)
                t.column("blobId", .text)
            }
        }
        m.registerMigration("v7-html") { db in
            try db.alter(table: "outbox") { t in
                t.add(column: "bodyHTML", .text)
            }
            try db.alter(table: "outboxAttachment") { t in
                t.add(column: "cid", .text)
            }
        }
        m.registerMigration("v8-drafts") { db in
            try db.alter(table: "email") { t in
                t.add(column: "isDraft", .boolean).notNull().defaults(to: false)
            }
            try db.execute(sql: """
                UPDATE email SET isDraft = 1 WHERE id IN
                (SELECT emailId FROM emailMailbox JOIN mailbox ON mailbox.id = emailMailbox.mailboxId WHERE mailbox.role = 'drafts')
                """)
            try db.alter(table: "outbox") { t in
                t.add(column: "bcc", .jsonText).notNull().defaults(to: "[]")
                t.add(column: "isDraft", .boolean).notNull().defaults(to: false)
                t.add(column: "draftEmailId", .text)
                t.add(column: "compose", .jsonText)
                t.add(column: "revision", .integer).notNull().defaults(to: 0)
                t.add(column: "pushedRevision", .integer).notNull().defaults(to: 0)
                t.add(column: "hold", .integer).notNull().defaults(to: 0)
                t.add(column: "sendAt", .datetime)
            }
        }
        m.registerMigration("v9-conversations") { db in
            try db.alter(table: "email") { t in
                t.add(column: "files", .jsonText)
            }
            try db.create(index: "email_thread", on: "email", columns: ["threadId", "receivedAt"])
        }
        return m
    }

    /// The list id of a label's mail, kept in emailMailbox next to real mailboxes.
    public static func labelListId(account: String, keyword: String) -> String { "label:\(account):\(keyword)" }

    // MARK: Sync state

    /// The addresses the person sends from in this store's mailboxes,
    /// their own and shared ones: left out of the recipients of a reply.
    public func myAddresses() throws -> [String] {
        try db.read { db in
            try String.fetchAll(db, sql: "SELECT value FROM syncState WHERE key LIKE 'identityEmail:%' AND value <> ''")
        }
    }

    public func state(_ key: String) throws -> String? {
        try db.read { try String.fetchOne($0, sql: "SELECT value FROM syncState WHERE key = ?", arguments: [key]) }
    }

    func setState(_ db: Database, _ key: String, _ value: String?) throws {
        if let value {
            try db.execute(sql: "INSERT OR REPLACE INTO syncState(key, value) VALUES (?, ?)", arguments: [key, value])
        } else {
            try db.execute(sql: "DELETE FROM syncState WHERE key = ?", arguments: [key])
        }
    }

    // MARK: Writes from sync

    func save(_ db: Database, _ emails: [Email], keepBodies: Bool = true) throws {
        // Labelled mail in Trash or Junk is not listed under its labels.
        let away = Set(try String.fetchAll(db, sql: "SELECT id FROM mailbox WHERE role IN ('trash', 'junk')"))
        for var e in emails {
            if keepBodies, e.bodyText == nil, e.bodyHTML == nil,
               let old = try Email.fetchOne(db, key: e.id) {
                e.bodyText = old.bodyText
                e.bodyHTML = old.bodyHTML
                e.files = old.files
            }
            try e.save(db)
            try db.execute(sql: "DELETE FROM emailMailbox WHERE emailId = ?", arguments: [e.id])
            for m in e.mailboxIds {
                try db.execute(sql: "INSERT OR IGNORE INTO emailMailbox(emailId, mailboxId) VALUES (?, ?)", arguments: [e.id, m])
            }
            if !e.mailboxIds.contains(where: away.contains) {
                for k in e.labels {
                    try db.execute(sql: "INSERT OR IGNORE INTO emailMailbox(emailId, mailboxId) VALUES (?, ?)",
                                   arguments: [e.id, Self.labelListId(account: e.accountId, keyword: k)])
                }
            }
        }
    }

    /// Replaces an account's labels with the server's list.
    func saveLabels(_ db: Database, account: String, _ labels: [MailLabel]) throws {
        try MailLabel.filter(Column("accountId") == account).deleteAll(db)
        for l in labels { try l.insert(db) }
    }

    public func labels(account: String) throws -> [MailLabel] {
        try db.read { try MailLabel.filter(Column("accountId") == account).order(Column("name").collating(.localizedCaseInsensitiveCompare)).fetchAll($0) }
    }

    /// The emails of a conversation stored here.
    /// The conversation `email` belongs to, oldest first: the messages of
    /// its thread stored here, other than those in Trash, Junk or Drafts
    /// (unless that is `email` itself).
    public func conversation(of email: Email) throws -> [Email] {
        try db.read { try Self.conversation($0, of: email) }
    }

    /// `conversation(of:)` in a read, to observe it.
    public static func conversation(_ db: Database, of email: Email) throws -> [Email] {
        let hidden = Set(try String.fetchAll(db, sql: "SELECT id FROM mailbox WHERE accountId = ? AND role IN ('trash', 'junk', 'drafts')",
                                             arguments: [email.accountId]))
        let all = try Email.filter(Column("accountId") == email.accountId && Column("threadId") == email.threadId)
            .order(Column("receivedAt")).fetchAll(db)
        let shown = all.filter { $0.id == email.id || $0.mailboxIds.contains { !hidden.contains($0) } }
        return shown.contains { $0.id == email.id } ? shown : (shown + [email]).sorted { $0.receivedAt < $1.receivedAt }
    }

    public func thread(account: String, threadId: String) throws -> [Email] {
        try db.read { try Email.filter(Column("accountId") == account && Column("threadId") == threadId)
            .order(Column("receivedAt")).fetchAll($0) }.filter { !$0.id.hasPrefix(Self.localDraftPrefix) }
    }

    // MARK: Reads for the UI

    public func mailboxes(account: String) throws -> [Mailbox] {
        try db.read { try Self.mailboxRequest(account: account).fetchAll($0) }
    }

    public static func mailboxRequest(account: String) -> QueryInterfaceRequest<Mailbox> {
        Mailbox.filter(Column("accountId") == account).order(Column("sortOrder"), Column("name"))
    }

    public func emails(mailbox: String, limit: Int = 200) throws -> [Email] {
        try db.read { try Self.emailRequest(mailbox: mailbox, limit: limit).fetchAll($0) }
    }

    /// Mail from `since` on, and drafts only on this device.
    public static func emailRequest(mailbox: String, limit: Int, since: Date? = nil) -> SQLRequest<Email> {
        SQLRequest<Email>(sql: """
            SELECT email.* FROM email JOIN emailMailbox ON emailMailbox.emailId = email.id
            WHERE emailMailbox.mailboxId = ? AND (email.receivedAt >= ? OR email.id LIKE 'draft:%')
            ORDER BY email.receivedAt DESC LIMIT ?
            """, arguments: [mailbox, since ?? .distantPast, limit])
    }

    /// Every email sitting in any `inbox`-role mailbox in this store, newest first.
    public static func allInboxEmailsRequest(limit: Int, since: Date? = nil) -> SQLRequest<Email> {
        SQLRequest<Email>(sql: """
            SELECT DISTINCT email.* FROM email
            JOIN emailMailbox ON emailMailbox.emailId = email.id
            JOIN mailbox ON mailbox.id = emailMailbox.mailboxId
            WHERE mailbox.role = 'inbox' AND email.receivedAt >= ?
            ORDER BY email.receivedAt DESC
            LIMIT ?
            """, arguments: [since ?? .distantPast, limit])
    }

    /// Total unread count across every `inbox`-role mailbox in this store.
    public static func inboxUnreadCountRequest() -> SQLRequest<Int> {
        SQLRequest<Int>(sql: "SELECT COALESCE(SUM(unreadEmails), 0) FROM mailbox WHERE role = 'inbox'")
    }

    public func email(_ id: String) throws -> Email? {
        try db.read { try Email.fetchOne($0, key: id) }
    }

    public func emailCount() throws -> Int {
        try db.read { try Email.fetchCount($0) }
    }

    // MARK: Cache

    /// The bytes the store takes on disk, its write-ahead log included.
    public func diskSize() -> Int64 {
        ["", "-wal", "-shm"].reduce(into: Int64(0)) { total, suffix in
            let path = url.path + suffix
            if let size = (try? FileManager.default.attributesOfItem(atPath: path))?[.size] as? NSNumber {
                total += size.int64Value
            }
        }
    }

    /// Erases the stored mail and gives the space back, so the next sync
    /// starts over. Messages waiting to be sent, mailboxes, labels and who
    /// the person sends as stay.
    public func clearMail() throws {
        try db.write { db in
            try db.execute(sql: "DELETE FROM emailMailbox WHERE emailId NOT LIKE 'draft:%'")
            try db.execute(sql: "DELETE FROM email WHERE id NOT LIKE 'draft:%'")
            try db.execute(sql: "DELETE FROM syncState WHERE key LIKE 'email:%' OR key LIKE 'backfilled:%' OR key LIKE 'older:%' OR key LIKE 'calendar:%'")
        }
        try db.writeWithoutTransaction { db in
            try db.execute(sql: "VACUUM")
            try db.execute(sql: "PRAGMA wal_checkpoint(TRUNCATE)")
        }
    }

    // MARK: Outbox

    @discardableResult
    public func enqueue(account: String, to: [Address], cc: [Address] = [], subject: String, body: String, bodyHTML: String? = nil, inReplyTo: String? = nil,
                        replyEmailId: String? = nil, attachments: [OutboxAttachment] = []) throws -> OutboxItem {
        let item = OutboxItem(id: UUID().uuidString.lowercased(), accountId: account, to: to, cc: cc, subject: subject, body: body, bodyHTML: bodyHTML,
                              inReplyTo: inReplyTo, replyEmailId: replyEmailId, createdAt: Date(), attempts: 0, lastError: nil)
        try db.write { db in try put(db, item, attachments) }
        return item
    }

    /// The files of an outbox message, in the order they were added.
    public func attachments(ofOutbox id: String) throws -> [OutboxAttachment] {
        try db.read { try OutboxAttachment.filter(Column("outboxId") == id).order(Column("position")).fetchAll($0) }
    }

    /// The messages waiting to be sent.
    public func outbox() throws -> [OutboxItem] {
        try db.read { try OutboxItem.filter(Column("isDraft") == false).order(Column("createdAt")).fetchAll($0) }
    }
}
