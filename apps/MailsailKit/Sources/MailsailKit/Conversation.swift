import Foundation
import GRDB
import Observation

/// A row of a message list: a conversation, named by its newest message in
/// the listed mailbox, or one message on its own (drafts, search results).
public struct Conversation: Identifiable, Sendable, Hashable {
    public var id: String
    /// The newest message of it in the listed mailbox.
    public var email: Email
    /// Its messages in the same mailbox, `email` among them: what
    /// archiving or deleting the row takes away.
    public var memberIds: [String]
    /// How many messages it has, replies in Sent and drafts included.
    public var count: Int
    public var isUnread: Bool
    public var isFlagged: Bool
    /// Its new replies send no notifications.
    public var isMuted: Bool
    /// A reply to it is being written.
    public var hasDraft: Bool
    /// Who wrote in it, oldest first, each once.
    public var senders: [Address]
    /// The files that came with it, as far as they are known here.
    public var files: [Sync.Part]

    /// One message on its own.
    public init(_ email: Email) {
        id = email.id
        self.email = email
        memberIds = [email.id]
        count = 1
        isUnread = email.isUnread
        isFlagged = email.isFlagged
        isMuted = email.isMuted
        hasDraft = email.isDraft
        senders = email.from.map { [$0] } ?? []
        files = email.attachedFiles
    }
}

/// What a list shows of a mailbox.
public struct MailPage: Sendable {
    public var conversations: [Conversation]
    public var end = End()
}

extension Email {
    /// Marks the messages of a muted conversation; later replies do not carry it.
    static let muted = "$muted"
    public var isMuted: Bool { labels.contains(Self.muted) }

    /// The files to offer for opening: not the images shown in the text.
    public var attachedFiles: [Sync.Part] { (files ?? []).filter(\.isFile) }
}

extension Store {
    /// The newest messages of a mailbox, as conversations. Older mail stored
    /// here by chance (found by a search, say) is left out until the mail
    /// between has been downloaded.
    public static func page(_ db: Database, mailbox id: String, limit: Int) throws -> MailPage {
        let older = try Store.account(db, ofMailbox: id).flatMap { try Store.older(db, mailbox: id, account: $0) }
        let emails = try emailRequest(mailbox: id, limit: limit, since: older?.before).fetchAll(db)
        // Each draft and each message waiting for its time is a row of its own.
        let role = try String.fetchOne(db, sql: "SELECT role FROM mailbox WHERE id = ?", arguments: [id])
        let single = role == "drafts" || role == "scheduled"
        return MailPage(conversations: single ? emails.map { Conversation($0) } : try conversations(db, emails),
                        end: .init(messages: emails.count, more: emails.count >= limit, older: older.map { [$0] } ?? []))
    }

    public func page(mailbox id: String, limit: Int) throws -> MailPage {
        try db.read { try Self.page($0, mailbox: id, limit: limit) }
    }

    /// The newest messages of every inbox, as conversations.
    public static func inboxPage(_ db: Database, limit: Int) throws -> MailPage {
        let older = try Mailbox.filter(Column("role") == "inbox").fetchAll(db).compactMap { try Store.older(db, mailbox: $0.id, account: $0.accountId) }
        let emails = try allInboxEmailsRequest(limit: limit, since: older.map(\.before).max()).fetchAll(db)
        return MailPage(conversations: try conversations(db, emails),
                        end: .init(messages: emails.count, more: emails.count >= limit, older: older))
    }

    /// Joins messages, newest first, into the conversations they belong to.
    static func conversations(_ db: Database, _ emails: [Email]) throws -> [Conversation] {
        struct Key: Hashable {
            var account, thread: String
        }
        var newest: [Email] = []
        var seen = Set<Key>()
        for e in emails where seen.insert(Key(account: e.accountId, thread: e.threadId)).inserted { newest.append(e) }

        let away = Set(try String.fetchAll(db, sql: "SELECT id FROM mailbox WHERE role IN ('trash', 'junk')"))
        var members: [Key: [Email]] = [:]
        let threads = Array(Set(newest.map(\.threadId)))
        for start in stride(from: 0, to: threads.count, by: 500) {
            let some = Array(threads[start..<min(start + 500, threads.count)])
            // Without the bodies, which a list does not need.
            let marks = databaseQuestionMarks(count: some.count)
            let rows = try Email.fetchAll(db, sql: """
                SELECT id, accountId, threadId, receivedAt, fromName, fromEmail, "to", cc, subject, preview, hasAttachment, isUnread, isFlagged,
                       mailboxIds, NULL AS bodyText, NULL AS bodyHTML, labels, avatar, isAnswered, replyTo, isDraft, files
                FROM email WHERE threadId IN (\(marks)) ORDER BY receivedAt
                """, arguments: StatementArguments(some))
            for r in rows { members[Key(account: r.accountId, thread: r.threadId), default: []].append(r) }
        }

        return newest.map { e in
            let here = Set(e.mailboxIds)
            let all = (members[Key(account: e.accountId, thread: e.threadId)] ?? []).filter { m in
                m.id == e.id || !here.isDisjoint(with: m.mailboxIds) || !m.mailboxIds.allSatisfy(away.contains)
            }
            guard all.count > 1 else {
                var row = Conversation(e)
                row.id = "\(e.accountId)/\(e.threadId)"
                return row
            }
            let listed = all.filter { !here.isDisjoint(with: $0.mailboxIds) }
            var row = Conversation(e)
            row.id = "\(e.accountId)/\(e.threadId)"
            row.memberIds = listed.map(\.id)
            row.count = all.count
            row.isUnread = listed.contains(where: \.isUnread)
            row.isFlagged = all.contains(where: \.isFlagged)
            row.isMuted = all.contains(where: \.isMuted)
            row.hasDraft = all.contains(where: \.isDraft)
            var known = Set<String>()
            row.senders = all.filter { !$0.isDraft }.compactMap(\.from).filter { known.insert($0.email.lowercased()).inserted }
            row.files = all.filter { !$0.isDraft }.flatMap(\.attachedFiles)
            return row
        }
    }

    /// The messages with these ids stored here, oldest first.
    public func emails(ids: [String]) throws -> [Email] {
        try db.read { try Email.filter(ids.contains(Column("id"))).order(Column("receivedAt")).fetchAll($0) }
    }

    /// `conversation(_:of:)` with the replies being written.
    public static func conversationWithDrafts(_ db: Database, of email: Email) throws -> [Email] {
        let sent = try conversation(db, of: email)
        let known = Set(sent.map(\.id))
        let drafts = try Email.filter(Column("accountId") == email.accountId && Column("threadId") == email.threadId && Column("isDraft") == true)
            .fetchAll(db).filter { !known.contains($0.id) }
        return (sent + drafts).sorted { $0.receivedAt < $1.receivedAt }
    }

    // MARK: Search

    /// Mail stored here that matches, newest first: in `folder`, or
    /// anywhere but Trash and Junk.
    public func search(account: String, text: String, folder: String? = nil, limit: Int = 100) throws -> [Email] {
        let query = SearchQuery(text)
        guard let folder = try place(query, account: account, folder: folder) else { return [] }
        let place = folder.isEmpty
            ? "NOT EXISTS (SELECT 1 FROM emailMailbox JOIN mailbox ON mailbox.id = emailMailbox.mailboxId WHERE emailMailbox.emailId = email.id AND mailbox.role IN ('trash', 'junk'))"
            : "EXISTS (SELECT 1 FROM emailMailbox WHERE emailMailbox.emailId = email.id AND emailMailbox.mailboxId = ?)"
        let match = query.sql
        let arguments: [any DatabaseValueConvertible] = [account] + (folder.isEmpty ? [] : [folder]) + match.arguments
        let sql = "SELECT * FROM email WHERE \((["accountId = ?", place] + match.conditions).joined(separator: " AND ")) ORDER BY receivedAt DESC LIMIT \(limit)"
        return try db.read { try Email.fetchAll($0, sql: sql, arguments: StatementArguments(arguments)) }
    }

    /// The folder to look in: the one named with in:, or `folder`; "" is
    /// all mail, and nil a folder this account does not have.
    func place(_ query: SearchQuery, account: String, folder: String?) throws -> String? {
        guard let role = query.role else { return folder ?? "" }
        return try mailboxes(account: account).first { $0.role == role }?.id
    }
}

extension Sync {
    /// A page of the server's full-text search, which reads all mail and
    /// its text. What it finds is stored, so it opens like any message.
    public func search(account: String, text: String, folder: String? = nil, from position: Int = 0, limit: Int = 50) async throws -> (emails: [Email], more: Bool) {
        let s = try await currentSession()
        let query = SearchQuery(text)
        guard !query.isEmpty, let place = try store.place(query, account: account, folder: folder) else { return ([], false) }
        let folder = place.isEmpty ? nil : place
        let filter = query.filter(folder: folder)
        let (emails, count) = try await withAvatarFallback {
            let answers = try await client.call(s, [
                Invocation("Email/query", ["accountId": .string(account), "filter": filter,
                                           "sort": [["property": "receivedAt", "isAscending": false]],
                                           "position": .number(Double(position)), "limit": .number(Double(limit))], id: "q"),
                Invocation("Email/get", ["accountId": .string(account), "properties": summaryProps,
                                         "#ids": ["resultOf": "q", "name": "Email/query", "path": "/ids"]], id: "g"),
            ])
            let ids = try client.result(answers, "q")["ids"]?.array?.count ?? 0
            return (try (client.result(answers, "g")["list"]?.array ?? []).map { try Self.email($0, account: account) }, ids)
        }
        try await store.db.write { db in try self.store.save(db, emails) }
        let away = folder == nil ? Set(try store.mailboxes(account: account).filter { $0.role == "trash" || $0.role == "junk" }.map(\.id)) : []
        let shown = emails.filter { e in e.mailboxIds.isEmpty || !e.mailboxIds.allSatisfy(away.contains) }
        return (try store.emails(ids: shown.map(\.id)), count >= limit)
    }

    // MARK: Several messages at once

    func setAll(_ emails: [Email], _ patch: JSON) async throws {
        let s = try await currentSession()
        for (account, some) in Dictionary(grouping: emails, by: \.accountId) {
            var changes: [String: JSON] = [:]
            for e in some { changes[e.id] = patch }
            let r = try client.result(try await client.call(s, [
                Invocation("Email/set", ["accountId": .string(account), "update": .object(changes)], id: "s"),
            ]), "s")
            for e in some { try Self.checkSet(r, e.id) }
        }
    }

    /// Moves messages to a mailbox of their account.
    public func move(_ emails: [Email], to mailboxId: String) async throws {
        guard !emails.isEmpty else { return }
        try await setAll(emails, ["mailboxIds": .object([mailboxId: true])])
        let moved = emails.map { e in
            var m = e
            m.mailboxIds = [mailboxId]
            return m
        }
        try await store.db.write { db in try self.store.save(db, moved) }
        for account in Set(emails.map(\.accountId)) { try await refreshMailboxes(account: account) }
    }

    /// Moves messages to Trash; drafts and those in Trash already are deleted.
    public func trash(_ emails: [Email]) async throws {
        for (account, some) in Dictionary(grouping: emails, by: \.accountId) {
            let bin = try store.mailboxes(account: account).first { $0.role == "trash" }?.id
            let movable = some.filter { e in bin.map { !e.mailboxIds.contains($0) } == true && !e.isDraft }
            if let bin { try await move(movable, to: bin) }
            let moved = Set(movable.map(\.id))
            for e in some where !moved.contains(e.id) { try await trash(e) }
        }
    }

    public func setUnread(_ emails: [Email], _ unread: Bool) async throws {
        let changed = emails.filter { $0.isUnread != unread && !$0.id.hasPrefix(Store.localDraftPrefix) }
        guard !changed.isEmpty else { return }
        try await setAll(changed, ["keywords/$seen": unread ? .null : true])
        let ids = changed.map(\.id)
        try await store.db.write { db in
            try db.execute(sql: "UPDATE email SET isUnread = ? WHERE id IN (\(databaseQuestionMarks(count: ids.count)))",
                           arguments: [unread] + StatementArguments(ids))
        }
        for account in Set(changed.map(\.accountId)) { try await refreshMailboxes(account: account) }
    }

    public func setFlagged(_ emails: [Email], _ flagged: Bool) async throws {
        let changed = emails.filter { $0.isFlagged != flagged && !$0.id.hasPrefix(Store.localDraftPrefix) }
        guard !changed.isEmpty else { return }
        try await setAll(changed, ["keywords/$flagged": flagged ? true : .null])
        let ids = changed.map(\.id)
        try await store.db.write { db in
            try db.execute(sql: "UPDATE email SET isFlagged = ? WHERE id IN (\(databaseQuestionMarks(count: ids.count)))",
                           arguments: [flagged] + StatementArguments(ids))
        }
    }
}

/// A search over one or more accounts: what is stored here at once, then
/// what the server finds.
@MainActor
@Observable
public final class MailSearch {
    /// Where to look: the mail accounts of a sign-in, or one folder.
    public struct Target {
        public var account: Account
        public var mailAccounts: [String]
        public var folder: String?

        public init(account: Account, mailAccounts: [String], folder: String? = nil) {
            self.account = account
            self.mailAccounts = mailAccounts
            self.folder = folder
        }
    }

    public struct Hit: Identifiable {
        public var account: Account
        public var email: Email
        public var id: String { "\(account.id)::\(email.id)" }
    }

    public private(set) var hits: [Hit] = []
    /// Waiting for the server.
    public private(set) var searching = false
    /// The server could not be asked: only mail stored here was searched.
    public private(set) var localOnly = false

    @ObservationIgnored private var text = ""
    @ObservationIgnored private var targets: [Target] = []
    /// Where the next page starts, by mail account; none when there are no more.
    @ObservationIgnored private var next: [String: Int] = [:]
    @ObservationIgnored private var loading = false
    @ObservationIgnored private var generation = 0

    public init() {}

    /// Searches again for what was typed. Cancel the task when it changes.
    public func run(_ typed: String, in targets: [Target]) async {
        generation += 1
        let now = generation
        text = typed.trimmingCharacters(in: .whitespacesAndNewlines)
        self.targets = targets
        next = [:]
        loading = false
        localOnly = false
        guard !text.isEmpty else {
            hits = []
            searching = false
            return
        }
        searching = true
        var found: [Hit] = []
        for t in targets {
            for id in t.mailAccounts {
                next[key(t, id)] = 0
                found += ((try? t.account.store.search(account: id, text: text, folder: t.folder)) ?? []).map { Hit(account: t.account, email: $0) }
            }
        }
        hits = found.sorted { $0.email.receivedAt > $1.email.receivedAt }
        // Not for every letter typed.
        try? await Task.sleep(for: .milliseconds(350))
        guard !Task.isCancelled, now == generation else { return }
        await loadMore()
        // Kept once the typing has stopped, also when a message is opened meanwhile.
        Task {
            try? await Task.sleep(for: .seconds(2))
            guard now == generation else { return }
            for t in targets { t.account.store.rememberSearch(text) }
        }
    }

    /// Asks the server for the next page.
    public func loadMore() async {
        guard !loading, !next.isEmpty, !text.isEmpty else { return }
        let now = generation
        loading = true
        searching = true
        for t in targets {
            for id in t.mailAccounts {
                guard let position = next[key(t, id)] else { continue }
                do {
                    let page = try await t.account.sync.search(account: id, text: text, folder: t.folder, from: position)
                    guard now == generation else { return }
                    next[key(t, id)] = page.more ? position + 50 : nil
                    add(page.emails.map { Hit(account: t.account, email: $0) })
                } catch {
                    guard now == generation else { return }
                    next[key(t, id)] = nil
                    if !(error is CancellationError) { localOnly = true }
                }
            }
        }
        loading = false
        searching = false
    }

    /// Reads the messages found again, after one was changed or deleted.
    public func reload() {
        hits = hits.compactMap { h in
            guard let fresh = try? h.account.store.email(h.email.id) else { return nil }
            return Hit(account: h.account, email: fresh)
        }
    }

    private func key(_ t: Target, _ mailAccount: String) -> String { "\(t.account.id)::\(mailAccount)" }

    private func add(_ more: [Hit]) {
        var byId = Dictionary(hits.map { ($0.id, $0) }, uniquingKeysWith: { a, _ in a })
        for h in more { byId[h.id] = h }
        hits = byId.values.sorted { $0.email.receivedAt > $1.email.receivedAt }
    }
}
