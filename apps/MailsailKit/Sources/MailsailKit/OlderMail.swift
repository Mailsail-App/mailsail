import Foundation
import GRDB
import Observation

/// Where the mail stored here of a mailbox ends: everything from `before` on
/// is here, and the server may have mail older than that.
public struct OlderMail: Sendable, Hashable {
    public var mailbox: String
    public var account: String
    public var before: Date
}

extension MailPage {
    /// What comes after the last row of a list.
    public struct End: Sendable, Hashable {
        /// How many messages were read for the page.
        public var messages = 0
        /// More is stored here than was asked for.
        public var more = false
        /// Mailboxes with older mail on the server.
        public var older: [OlderMail] = []

        public init() {}

        init(messages: Int, more: Bool, older: [OlderMail]) {
            self.messages = messages
            self.more = more
            self.older = older
        }

        public var isLast: Bool { !more && older.isEmpty }
    }

    /// Mail older than this may be missing from the page; nil when it is whole.
    public var cut: Date? {
        end.more ? conversations.last?.email.receivedAt : end.older.map(\.before).max()
    }
}

extension Store {
    /// The state kept once a mailbox is here to its first message.
    static let allHere = "done"

    /// Nil when all of the mailbox is here, or recent mail is still being
    /// downloaded.
    static func older(_ db: Database, mailbox: String, account: String) throws -> OlderMail? {
        func state(_ key: String) throws -> String? {
            try String.fetchOne(db, sql: "SELECT value FROM syncState WHERE key = ?", arguments: [key])
        }
        guard let text = try state("older:\(mailbox)") ?? state("backfilled:\(account)"),
              let before = try? Date(text, strategy: .iso8601) else { return nil }
        return OlderMail(mailbox: mailbox, account: account, before: before)
    }

    /// The account a mailbox, or the list of a label, belongs to.
    static func account(_ db: Database, ofMailbox id: String) throws -> String? {
        if let list = Store.label(ofList: id) { return list.account }
        return try String.fetchOne(db, sql: "SELECT accountId FROM mailbox WHERE id = ?", arguments: [id])
    }

    static func label(ofList id: String) -> (account: String, keyword: String)? {
        let parts = id.split(separator: ":", maxSplits: 2, omittingEmptySubsequences: false)
        guard parts.count == 3, parts[0] == "label" else { return nil }
        return (String(parts[1]), String(parts[2]))
    }

    /// Forgets how far back an account's mailboxes were downloaded.
    func forgetOlder(_ db: Database, account: String) throws {
        for id in try String.fetchAll(db, sql: "SELECT id FROM mailbox WHERE accountId = ?", arguments: [account]) {
            try setState(db, "older:\(id)", nil)
        }
        try db.execute(sql: "DELETE FROM syncState WHERE key LIKE ?", arguments: ["older:label:\(account):%"])
    }
}

extension Sync {
    static let olderPage = 100

    /// Downloads the next page of mail older than what is here. Does nothing
    /// when `older` is no longer where the stored mail ends.
    public func fetchOlder(_ older: OlderMail) async throws {
        func current() async throws -> Bool {
            try await store.db.read { try Store.older($0, mailbox: older.mailbox, account: older.account) } == older
        }
        guard try await current() else { return }
        var filter: [String: JSON] = ["before": .string(older.before.formatted(.iso8601))]
        if let label = Store.label(ofList: older.mailbox) {
            filter["hasKeyword"] = .string(label.keyword)
        } else {
            filter["inMailbox"] = .string(older.mailbox)
        }
        var position = 0
        while true {
            let p = try await page(account: older.account, filter: .object(filter), position: position, limit: Self.olderPage)
            position += p.emails.count
            let oldest = p.emails.map(\.receivedAt).min()
            // The filter knows whole seconds: the oldest one may have more mail.
            let before = oldest.map { Date(timeIntervalSince1970: $0.timeIntervalSince1970.rounded(.down) + 1) }
            let all = before == nil || position >= p.total
            let onwards = before.map { $0 < older.before } ?? false
            // The cache may have been cleared meanwhile.
            guard try await current() else { return }
            try await store.db.write { db in
                try self.store.save(db, p.emails)
                if all {
                    try self.store.setState(db, "older:\(older.mailbox)", Store.allHere)
                } else if onwards, let before {
                    try self.store.setState(db, "older:\(older.mailbox)", before.formatted(.iso8601))
                }
            }
            // A page all of one second: go on until an older one.
            if all || onwards { return }
        }
    }
}

/// Fetches older mail as the end of a list is reached.
@MainActor
@Observable
public final class OlderLoader {
    public private(set) var loading = false
    /// Accounts whose server could not be asked, by id.
    public private(set) var failed: Set<String> = []

    public init() {}

    public func retry() { failed = [] }

    /// Asks for the next page of the mailbox whose stored mail ends first.
    /// Runs on when the row that asked scrolls away.
    public func load(_ ends: [(account: Account, end: MailPage.End)]) {
        guard !loading else { return }
        let open = ends.filter { !failed.contains($0.account.id) }
        guard let next = open.flatMap(\.end.older).map(\.before).max() else { return }
        loading = true
        Task {
            for (account, end) in open {
                do {
                    for older in end.older where older.before == next { try await account.sync.fetchOlder(older) }
                } catch {
                    failed.insert(account.id)
                }
            }
            loading = false
        }
    }
}
