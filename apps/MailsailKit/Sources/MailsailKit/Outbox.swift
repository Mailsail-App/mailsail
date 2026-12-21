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
            // Another flush may be at it, or have sent it since the list was read.
            guard try store.outboxItem(item.id) != nil, sending.insert(item.id).inserted else { continue }
            defer { sending.remove(item.id) }
            do {
                try await send(item)
                _ = try await store.db.write { try OutboxItem.filter(Column("id") == item.id && Column("isDraft") == false).deleteAll($0) }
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

    func send(_ queued: OutboxItem) async throws {
        // A save of it as a draft may be under way, and change its copy.
        await waitForDraft(queued.id)
        let item = try store.outboxItem(queued.id) ?? queued
        let s = try await currentSession()
        let account = item.accountId
        guard let identity = try store.state("identity:\(account)") else {
            throw JMAPError(type: "forbidden", description: String(localized: "This mailbox cannot send.", bundle: .module))
        }
        let roles = try await store.db.read { db in
            try Row.fetchAll(db, sql: "SELECT id, role FROM mailbox WHERE accountId = ? AND role IN ('drafts', 'sent', 'scheduled')", arguments: [account])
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

        // A time that passed while the device was offline means now.
        let later = item.sendAt.flatMap { $0 > Date() ? $0 : nil }
        if later != nil, roles["scheduled"] == nil {
            throw JMAPError(type: "notFound", description: String(localized: "This mailbox cannot send at a set time.", bundle: .module))
        }
        var onSuccess: JSON = ["keywords/$draft": .null, "mailboxIds/\(drafts)": .null]
        if let sentBox = later == nil ? roles["sent"] : roles["scheduled"] {
            onSuccess = ["keywords/$draft": .null, "mailboxIds/\(drafts)": .null, "mailboxIds/\(sentBox)": true]
        }
        var calls: [Invocation] = []
        let emailRef: String
        if let draft = found.first?["id"]?.string {
            emailRef = draft // created before, never submitted
        } else {
            let files = try await uploadAttachments(of: item, session: s)
            var made = try await message(item, files: files, drafts: drafts, session: s, final: true)
            if let later, case .object(var o) = made {
                // Dated when it goes out.
                o["sentAt"] = .string(Self.utc(later))
                o["receivedAt"] = .string(Self.utc(later))
                made = .object(o)
            }
            var args: [String: JSON] = ["accountId": .string(account), "create": ["e": made]]
            if let draft = item.draftEmailId { args["destroy"] = [.string(draft)] }
            calls.append(Invocation("Email/set", .object(args), id: "c"))
            emailRef = "#e"
        }
        var submission: [String: JSON] = ["identityId": .string(identity), "emailId": .string(emailRef)]
        if later != nil || item.hold > 0 {
            let hold: JSON = later.map { ["HOLDUNTIL": .string(Self.utc($0))] } ?? ["HOLDFOR": .string(String(item.hold))]
            var seen = Set<String>()
            let rcpt = (item.to + item.cc + item.bcc).filter { seen.insert($0.email.lowercased()).inserted }
            submission["envelope"] = [
                "mailFrom": ["email": .string(try store.state("identityEmail:\(account)") ?? ""), "parameters": hold],
                "rcptTo": .array(rcpt.map { ["email": .string($0.email)] }),
            ]
        }
        calls.append(Invocation("EmailSubmission/set", [
            "accountId": .string(account),
            "create": ["s": .object(submission)],
            "onSuccessUpdateEmail": ["#s": onSuccess],
        ], id: "s"))
        let answers = try await client.call(s, calls)
        if emailRef == "#e" {
            let c = try client.result(answers, "c")
            if c["notCreated"]?["e"]?["type"]?.string == "blobNotFound" {
                try await forgetUploads(of: item.id)
            }
            try Sync.checkSet(c, "e")
        }
        let sent = try client.result(answers, "s")
        try Sync.checkSet(sent, "s")
        if later == nil, item.hold > 0, let submissionId = sent["created"]?["s"]?["id"]?.string {
            var made: String? = emailRef
            if emailRef == "#e" { made = try client.result(answers, "c")["created"]?["e"]?["id"]?.string }
            if let made {
                held[item.id] = Held(draft: OutboxDraft(item: item, attachments: try store.attachments(ofOutbox: item.id)), submissionId: submissionId, emailId: made)
            }
        }
    }

    static func utc(_ d: Date) -> String { Date.ISO8601FormatStyle().format(d) }

    /// An upload the server no longer keeps: send the files again next time.
    func forgetUploads(of id: String) async throws {
        try await store.db.write { db in
            try db.execute(sql: "UPDATE outboxAttachment SET blobId = NULL WHERE outboxId = ? AND data IS NOT NULL", arguments: [id])
        }
    }

    /// The JMAP Email for a message: a draft, or `final`, the one sent.
    func message(_ item: OutboxItem, files: [OutboxAttachment], drafts: String, session s: JMAPSession, final: Bool) async throws -> JSON {
        let account = item.accountId
        let from: JSON = ["email": .string(try store.state("identityEmail:\(account)") ?? ""),
                          "name": .string(try store.state("identityName:\(account)") ?? "")]
        var values: [String: JSON] = ["1": ["value": .string(item.body)]]
        if let html = item.bodyHTML { values["2"] = ["value": .string(html)] }
        var email: JSON = [
            "mailboxIds": .object([drafts: true]),
            "keywords": ["$draft": true, "$seen": true],
            "from": [from],
            "subject": .string(item.subject),
            "bodyValues": .object(values),
        ]
        if case .object(var o) = email {
            if files.isEmpty, item.bodyHTML == nil {
                o["bodyStructure"] = ["type": "text/plain", "partId": "1"]
            } else {
                o["textBody"] = [["type": "text/plain", "partId": "1"]]
                if item.bodyHTML != nil { o["htmlBody"] = [["type": "text/html", "partId": "2"]] }
                o["attachments"] = .array(files.map { a -> JSON in
                    var part: [String: JSON] = ["blobId": .string(a.blobId ?? ""), "type": .string(a.type), "name": .string(a.name),
                                                "disposition": "attachment"]
                    if let cid = a.cid {
                        part["disposition"] = "inline"
                        part["cid"] = .string(cid)
                    }
                    return .object(part)
                })
            }
            email = .object(o)
        }
        if case .object(var o) = email {
            if !item.to.isEmpty { o["to"] = try JSON.from(item.to) }
            if !item.cc.isEmpty { o["cc"] = try JSON.from(item.cc) }
            if !item.bcc.isEmpty { o["bcc"] = try JSON.from(item.bcc) }
            // Names the send, so only the message that is sent has it.
            if final { o["messageId"] = [.string(item.messageId)] }
            email = .object(o)
        }
        var thread = ReplyThread(inReplyTo: item.inReplyTo.map { [$0] } ?? [], references: item.inReplyTo.map { [$0] } ?? [])
        if let original = item.replyEmailId, let headers = try await replyThread(original, account: account, session: s) {
            thread = headers
        }
        if !thread.inReplyTo.isEmpty, case .object(var o) = email {
            o["inReplyTo"] = .array(thread.inReplyTo.map { .string($0) })
            o["references"] = .array(thread.references.map { .string($0) })
            email = .object(o)
        }
        return email
    }

    /// The message's files, each uploaded unless the server has it already;
    /// a blobId is kept as soon as it is known, so a retry does not upload
    /// the file again.
    func uploadAttachments(of item: OutboxItem, session s: JMAPSession) async throws -> [OutboxAttachment] {
        var files = try store.attachments(ofOutbox: item.id)
        for i in files.indices where files[i].blobId == nil {
            guard let data = files[i].data else { continue }
            let blobId = try await client.upload(s, accountId: item.accountId, data: data, type: files[i].type)
            files[i].blobId = blobId
            let id = files[i].id
            try await store.db.write { db in
                try db.execute(sql: "UPDATE outboxAttachment SET blobId = ? WHERE id = ?", arguments: [blobId, id])
            }
        }
        return files.filter { $0.blobId != nil }
    }

    /// The In-Reply-To and References a reply carries (RFC 5322 §3.6.4).
    struct ReplyThread: Equatable {
        var inReplyTo: [String]
        var references: [String]

        /// A reply to a message with these Message-IDs and References: it
        /// answers the message, and its References are the message's own
        /// followed by the message, without repeats.
        init(replyingTo messageIds: [String], references: [String]) {
            inReplyTo = messageIds
            var seen = Set<String>()
            self.references = (references + messageIds).filter { seen.insert($0).inserted }
        }

        init(inReplyTo: [String], references: [String]) {
            self.inReplyTo = inReplyTo
            self.references = references
        }
    }

    /// The thread headers for a reply to the message `id`, from the server.
    /// nil when the message is gone or has no Message-ID: the reply is sent
    /// all the same, as a message of its own.
    func replyThread(_ id: String, account: String, session s: JMAPSession) async throws -> ReplyThread? {
        let g: JSON
        do {
            g = try client.result(try await client.call(s, [Invocation("Email/get", [
                "accountId": .string(account), "ids": [.string(id)], "properties": ["id", "messageId", "references"],
            ], id: "r")]), "r")
        } catch is JMAPError {
            return nil
        }
        guard let e = g["list"]?.array?.first else { return nil }
        let ids = (e["messageId"]?.array ?? []).compactMap(\.string)
        if ids.isEmpty { return nil }
        return ReplyThread(replyingTo: ids, references: (e["references"]?.array ?? []).compactMap(\.string))
    }
}
