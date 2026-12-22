import Foundation
import GRDB

/// A meeting invitation, reply or cancellation in a message.
public struct Invitation: Codable, Sendable, Equatable {
    public struct Person: Codable, Sendable, Equatable {
        public var name: String?
        public var email: String?
        public var status: String?
        public var display: String { name?.isEmpty == false ? name! : email ?? "" }
    }

    public enum Answer: String, Sendable, CaseIterable {
        case accepted = "ACCEPTED", tentative = "TENTATIVE", declined = "DECLINED"
    }

    /// REQUEST, REPLY, CANCEL and the like.
    public var method: String
    public var summary: String
    public var location: String
    public var start: Date?
    public var end: Date?
    public var allDay: Bool
    public var recurring: Bool
    public var organizer: Person
    /// The reader's address among the attendees; empty when not invited.
    public var me: String
    public var status: String
    public var cancelled: Bool
    public var outdated: Bool
    public var reply: Person?

    public var canAnswer: Bool { method == "REQUEST" && !cancelled && !me.isEmpty }
}

/// A sender whose mail offers a way to unsubscribe.
public struct MailSubscription: Codable, Sendable, Equatable, Identifiable {
    public var id: String
    public var sender: String
    public var senderName: String
    public var unsubscribedAt: Date?
}

/// How an unsubscribe went: done, asked for by mail, or `url` to finish on.
public struct UnsubscribeResult: Codable, Sendable, Equatable {
    public var method: String
    public var url: String?
}

extension MobileAPI {
    /// Contacts whose name or address starts with `text`.
    public func suggest(_ text: String) async throws -> [Address] {
        struct Found: Decodable { var name, email: String }
        let found: [Found] = try await send("GET", "/contacts/suggest", query: [URLQueryItem(name: "q", value: text), URLQueryItem(name: "limit", value: "8")])
        return found.map { Address(name: $0.name, email: $0.email) }
    }

    /// The invitation in a message; nil when it has none.
    public func invitation(message id: String) async throws -> Invitation? {
        do { return try await send("GET", "/messages/\(id)/invitation") } catch let e as APIError where e.status == 404 { return nil }
    }

    /// Answers an invitation: it goes into the calendar and the organizer is told.
    public func answer(message id: String, _ answer: Invitation.Answer) async throws -> Invitation {
        struct Body: Encodable { var status: String }
        return try await send("POST", "/messages/\(id)/invitation", Body(status: answer.rawValue))
    }

    /// The senders a mailbox can unsubscribe from (`id` is its JMAP account id).
    public func subscriptions(mailbox id: String) async throws -> [MailSubscription] { try await send("GET", "/mailboxes/\(id)/subscriptions") }

    public func unsubscribe(mailbox id: String, _ subscription: String) async throws -> UnsubscribeResult {
        struct Body: Encodable { var archive = false; var block = false }
        return try await send("POST", "/mailboxes/\(id)/subscriptions/\(subscription)/unsubscribe", Body())
    }
}

extension Email {
    /// It carries a calendar part: ask for its `Invitation`.
    public var mayInvite: Bool { (files ?? []).contains { $0.type.hasPrefix("text/calendar") || $0.type == "application/ics" } }
}

extension Store {
    /// People in stored mail whose name or address starts with `text`, those
    /// written with most first.
    public func people(matching text: String, limit: Int = 8) throws -> [Address] {
        let escaped = text.replacingOccurrences(of: "\\", with: "\\\\").replacingOccurrences(of: "%", with: "\\%").replacingOccurrences(of: "_", with: "\\_")
        return try db.read { db in
            // People the user wrote to count more than those who only write.
            let rows = try Row.fetchAll(db, sql: """
                SELECT MAX(name) AS name, email, SUM(weight) AS weight FROM (
                    SELECT json_extract(p.value, '$.name') AS name, lower(json_extract(p.value, '$.email')) AS email, 5 AS weight
                    FROM email JOIN emailMailbox ON emailMailbox.emailId = email.id JOIN mailbox ON mailbox.id = emailMailbox.mailboxId AND mailbox.role = 'sent',
                         json_each(email."to") AS p
                    UNION ALL
                    SELECT fromName, lower(fromEmail), 1 FROM email WHERE fromEmail IS NOT NULL
                ) WHERE email LIKE :start ESCAPE '\\' OR name LIKE :start ESCAPE '\\' OR name LIKE :word ESCAPE '\\'
                GROUP BY email ORDER BY SUM(weight) DESC LIMIT :limit
                """, arguments: ["start": "\(escaped)%", "word": "% \(escaped)%", "limit": limit])
            return rows.compactMap { r in (r["email"] as String?).map { Address(name: r["name"], email: $0) } }
        }
    }

    /// The signature of the user's address in a mail account.
    public func signature(account: String) -> String { ((try? state("signature:\(account)")) ?? nil) ?? "" }

    /// The signature as it goes into a new message, like on the web: two
    /// line breaks, "-- " and the text.
    public func signatureBlock(account: String) -> String {
        let text = signature(account: account).trimmingCharacters(in: .whitespacesAndNewlines)
        if text.isEmpty { return "" }
        return "\n\n" + (text.hasPrefix("-- ") ? text : "-- \n" + text)
    }

    /// The same with the formatting it was given on the web, unless its text
    /// was changed in an app since.
    public func richSignature(account: String) -> RichText {
        let text = signature(account: account).trimmingCharacters(in: .whitespacesAndNewlines)
        if text.isEmpty { return RichText(plain: "") }
        var sign = RichText(plain: text)
        if let html = (try? state("signatureHTML:\(account)")) ?? nil {
            let formatted = RichText(html: html).keepingImages { _ in false }
            func words(_ s: String) -> [Substring] { s.split(whereSeparator: \.isWhitespace) }
            if words(formatted.plain) == words(text) { sign = formatted }
        }
        if !text.hasPrefix("-- ") { sign.lines.insert(RichText.Line([RichText.Run("-- ")]), at: 0) }
        for i in sign.lines.indices { sign.lines[i].format.signature = true }
        return RichText(lines: [RichText.Line(), RichText.Line()] + sign.lines)
    }
}

extension Sync {
    /// Reads who the user sends as, and the signature, which can change on the web.
    public func refreshIdentities() async throws {
        let s = try await currentSession()
        for (account, _) in try await accounts() {
            let list = try? client.result(try await client.call(s, [Invocation("Identity/get", ["accountId": .string(account)], id: "i")]), "i")["list"]
            guard let identity = list?.array?.first else { continue }
            try await store.db.write { db in
                try self.store.setState(db, "identity:\(account)", identity["id"]?.string)
                try self.store.setState(db, "identityEmail:\(account)", identity["email"]?.string)
                try self.store.setState(db, "identityName:\(account)", identity["name"]?.string)
                try self.store.setState(db, "signature:\(account)", identity["textSignature"]?.string)
                try self.store.setState(db, "signatureHTML:\(account)", identity["htmlSignature"]?.string)
            }
        }
    }

    public func setSignature(_ text: String, account: String) async throws {
        guard let identity = try store.state("identity:\(account)") else { return }
        let s = try await currentSession()
        let r = try client.result(try await client.call(s, [Invocation("Identity/set", [
            "accountId": .string(account), "update": .object([identity: ["textSignature": .string(text)]]),
        ], id: "s")]), "s")
        try Self.checkSet(r, identity)
        try await store.db.write { db in try self.store.setState(db, "signature:\(account)", text) }
    }

    /// Puts messages away until `date`, when they come back to where they were.
    public func snooze(_ emails: [Email], until date: Date?) async throws {
        guard !emails.isEmpty else { return }
        try await setAll(emails, ["snoozedUntil": date.map { .string(Self.utc($0)) } ?? .null])
        // The server moved them: read where they are now.
        try await sync()
    }
}

extension AccountModel {
    /// Puts messages away until a time, and offers to undo it.
    public func snooze(_ emails: [Email], until date: Date, in target: Account) async throws {
        try await target.sync.snooze(emails, until: date)
        offerUndo(.snoozed, seconds: 6) { try await target.sync.snooze(emails, until: nil) }
    }

    /// Files messages in Junk, or takes them out to the inbox, from which
    /// the server's filter learns.
    public func markJunk(_ emails: [Email], _ junk: Bool, in target: Account) async throws {
        guard let account = emails.first?.accountId,
              let box = try target.store.mailboxes(account: account).first(where: { $0.role == (junk ? "junk" : "inbox") })?.id else { return }
        let moving = emails.filter { !$0.mailboxIds.contains(box) && !$0.isDraft }
        try await target.sync.move(moving, to: box)
        guard !moving.isEmpty else { return }
        offerUndo(junk ? .junk : .notJunk, seconds: 6) {
            for e in moving { try await target.sync.putBack(e) }
        }
    }
}
