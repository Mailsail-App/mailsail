import Foundation
import GRDB

extension Sync {
    /// Sends what is waiting in the outbox. Safe to call at any time and
    /// again after a failure: a message whose send went through although
    /// the answer was lost is found by its Message-ID and not sent twice.
    /// Returns how many were sent.
    @discardableResult
    public func flushOutbox() async throws -> Int {
        var sent = 0
        for item in try store.outbox() {
            do {
                try await send(item)
                _ = try await store.db.write { try OutboxItem.deleteOne($0, key: item.id) }
                sent += 1
            } catch let e as JMAPError {
                // The server refused this message: keep it, with the reason,
                // and go on with the others.
                try await store.db.write { db in
                    try db.execute(sql: "UPDATE outbox SET attempts = attempts + 1, lastError = ? WHERE id = ?",
                                   arguments: [e.errorDescription, item.id])
                }
            }
            // Network and auth errors end the flush; the caller retries
            // when the network returns.
        }
        if sent > 0 { try? await sync() }
        return sent
    }

    func send(_ item: OutboxItem) async throws {
        let s = try await currentSession()
        let account = item.accountId
        guard let identity = try store.state("identity:\(account)") else {
            throw JMAPError(type: "forbidden", description: String(localized: "This mailbox cannot send.", bundle: .module))
        }
        let roles = try await store.db.read { db in
            try Row.fetchAll(db, sql: "SELECT id, role FROM mailbox WHERE accountId = ? AND role IN ('drafts', 'sent')", arguments: [account])
                .reduce(into: [String: String]()) { $0[$1["role"]] = $1["id"] }
        }
        guard let drafts = roles["drafts"] else {
            throw JMAPError(type: "notFound", description: String(localized: "The mailbox has no Drafts folder.", bundle: .module))
        }

        // Did an earlier try get through?
        let found = try client.result(try await client.call(s, [
            Invocation("Email/query", ["accountId": .string(account),
                                       "filter": ["header": ["Message-ID", .string(item.messageId)]]], id: "q"),
            Invocation("Email/get", ["accountId": .string(account), "properties": ["id", "mailboxIds", "keywords"],
                                     "#ids": ["resultOf": "q", "name": "Email/query", "path": "/ids"]], id: "g"),
        ]), "g")["list"]?.array ?? []
        if found.contains(where: { $0["keywords"]?["$draft"]?.bool != true }) {
            return // already sent
        }

        var onSuccess: JSON = ["keywords/$draft": .null, "mailboxIds/\(drafts)": .null]
        if let sentBox = roles["sent"] {
            onSuccess = ["keywords/$draft": .null, "mailboxIds/\(drafts)": .null, "mailboxIds/\(sentBox)": true]
        }
        var calls: [Invocation] = []
        let emailRef: String
        if let draft = found.first?["id"]?.string {
            emailRef = draft // created before, never submitted
        } else {
            let from: JSON = ["email": .string(try store.state("identityEmail:\(account)") ?? ""),
                              "name": .string(try store.state("identityName:\(account)") ?? "")]
            var email: JSON = [
                "mailboxIds": .object([drafts: true]),
                "keywords": ["$draft": true, "$seen": true],
                "from": [from],
                "to": try JSON.from(item.to),
                "subject": .string(item.subject),
                "messageId": [.string(item.messageId)],
                "bodyStructure": ["type": "text/plain", "partId": "1"],
                "bodyValues": ["1": ["value": .string(item.body)]],
            ]
            if !item.cc.isEmpty, case .object(var o) = email {
                o["cc"] = try JSON.from(item.cc)
                email = .object(o)
            }
            if let reply = item.inReplyTo, case .object(var o) = email {
                o["inReplyTo"] = [.string(reply)]
                o["references"] = [.string(reply)]
                email = .object(o)
            }
            calls.append(Invocation("Email/set", ["accountId": .string(account), "create": ["e": email]], id: "c"))
            emailRef = "#e"
        }
        calls.append(Invocation("EmailSubmission/set", [
            "accountId": .string(account),
            "create": ["s": ["identityId": .string(identity), "emailId": .string(emailRef)]],
            "onSuccessUpdateEmail": ["#s": onSuccess],
        ], id: "s"))
        let answers = try await client.call(s, calls)
        if emailRef == "#e" {
            let c = try client.result(answers, "c")
            try Sync.checkSet(c, "e")
        }
        try Sync.checkSet(try client.result(answers, "s"), "s")
    }
}
