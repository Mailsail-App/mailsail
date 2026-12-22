import Foundation

/// A saved subject and body to start a message from.
public struct MailTemplate: Codable, Sendable, Equatable, Identifiable {
    /// Empty until it is saved.
    public var id = ""
    public var name = ""
    public var subject = ""
    public var body = ""
    /// One of the workspace's, which only admins change.
    public var shared = false

    public init() {}
}

/// An address, or a domain as "@example.com", whose mail goes to Junk.
public struct BlockedSender: Codable, Sendable, Equatable, Identifiable {
    public var id: String
    public var address: String
}

/// The answer sent to incoming mail while the user is away.
public struct AutoReply: Sendable, Equatable {
    public var enabled = false
    /// Any time on the first day it is sent.
    public var first: Date?
    /// Any time on the last day it is sent, which is covered whole.
    public var last: Date?
    public var subject = ""
    public var text = ""

    public init() {}

    /// Reads a VacationResponse. The server keeps the start of the first day
    /// and the end of the last.
    init(_ v: JSON) {
        enabled = v["isEnabled"]?.bool ?? false
        first = v["fromDate"]?.string.flatMap(Coding.parseDate)
        last = v["toDate"]?.string.flatMap(Coding.parseDate)?.addingTimeInterval(-1)
        subject = v["subject"]?.string ?? ""
        text = v["textBody"]?.string ?? ""
    }

    /// It would never be sent.
    public func endsBeforeItStarts(_ calendar: Calendar = .current) -> Bool {
        guard let first, let last else { return false }
        return calendar.startOfDay(for: last) < calendar.startOfDay(for: first)
    }

    /// What to change on the server, where it is `before`.
    func patch(from before: AutoReply, _ calendar: Calendar = .current) -> JSON {
        var out: [String: JSON] = ["isEnabled": .bool(enabled)]
        if first != before.first {
            out["fromDate"] = first.map { .string(Sync.utc(calendar.startOfDay(for: $0))) } ?? .null
        }
        if last != before.last {
            let end = last.flatMap { calendar.date(byAdding: .day, value: 1, to: calendar.startOfDay(for: $0)) }
            out["toDate"] = end.map { .string(Sync.utc($0)) } ?? .null
        }
        if subject != before.subject {
            let s = subject.trimmingCharacters(in: .whitespacesAndNewlines)
            out["subject"] = s.isEmpty ? .null : .string(s)
        }
        if text != before.text {
            out["textBody"] = .string(text)
            // Formatting from elsewhere would still say the old text.
            out["htmlBody"] = .null
        }
        return .object(out)
    }
}

extension MobileAPI {
    /// The user's templates and the workspace's.
    public func templates() async throws -> [MailTemplate] { try await send("GET", "/templates") }

    /// Adds a template, or changes it when it has an id.
    @discardableResult public func save(_ t: MailTemplate) async throws -> MailTemplate {
        struct Body: Encodable {
            var name, subject, body: String
            var shared: Bool
        }
        let body = Body(name: t.name, subject: t.subject, body: t.body, shared: t.shared)
        return try await t.id.isEmpty ? send("POST", "/templates", body) : send("PUT", "/templates/\(t.id)", body)
    }

    public func deleteTemplate(_ id: String) async throws { let _: Empty = try await send("DELETE", "/templates/\(id)") }

    /// Senders whose mail a mailbox files in Junk (`id` is its JMAP account id).
    public func blocked(mailbox id: String) async throws -> [BlockedSender] { try await send("GET", "/mailboxes/\(id)/blocked") }

    /// Blocks an address, or a domain ("example.com").
    @discardableResult public func block(mailbox id: String, _ address: String) async throws -> BlockedSender {
        struct Body: Encodable { var address: String }
        return try await send("POST", "/mailboxes/\(id)/blocked", Body(address: address))
    }

    public func unblock(mailbox id: String, _ entry: String) async throws {
        let _: Empty = try await send("DELETE", "/mailboxes/\(id)/blocked/\(entry)")
    }
}

extension Sync {
    /// A mail account's auto-reply.
    public func autoReply(account: String) async throws -> AutoReply {
        let s = try await currentSession()
        let r = try client.result(try await client.call(s, [Invocation("VacationResponse/get", ["accountId": .string(account)], id: "v")]), "v")
        return r["list"]?.array?.first.map(AutoReply.init) ?? AutoReply()
    }

    /// Saves what changed from `before`.
    public func setAutoReply(_ reply: AutoReply, from before: AutoReply, account: String) async throws {
        let s = try await currentSession()
        let r = try client.result(try await client.call(s, [Invocation("VacationResponse/set", [
            "accountId": .string(account), "update": ["singleton": reply.patch(from: before)],
        ], id: "v")]), "v")
        try Self.checkSet(r, "singleton")
    }
}

extension AccountModel {
    /// Files a sender's mail in Junk from now on, and these messages with
    /// it. Undo takes back both.
    public func block(_ address: String, mailbox: String, _ emails: [Email], in target: Account) async throws {
        let entry = try await target.api.block(mailbox: mailbox, address)
        let junk = try target.store.mailboxes(account: mailbox).first { $0.role == "junk" }?.id
        var moving: [Email] = []
        if let junk {
            moving = emails.filter { $0.accountId == mailbox && !$0.mailboxIds.contains(junk) && !$0.isDraft }
            if !moving.isEmpty { try await target.sync.move(moving, to: junk) }
        }
        offerUndo(.blocked, seconds: 6) { [moving] in
            try await target.api.unblock(mailbox: mailbox, entry.id)
            for e in moving { try await target.sync.putBack(e) }
        }
    }
}
