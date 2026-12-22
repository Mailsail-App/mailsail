import Foundation
import GRDB

/// What the compose screen needs to go on where it was left: kept with a
/// draft written on this device, next to the message as it would be sent.
public struct ComposeState: Codable, Sendable, Equatable {
    /// An image among the text: which attachment, and its width in pixels.
    public struct Placed: Codable, Sendable, Equatable {
        public var id: String
        public var width: Int
        public init(id: String, width: Int) {
            self.id = id
            self.width = width
        }
    }

    /// The address fields as typed, unfinished addresses included.
    public var to: String
    public var cc: String
    public var bcc: String
    /// The text, with a `ComposeBody.placeholder` for each image.
    public var text: String
    public var images: [Placed]
    public var original: ComposeOriginal?
    /// The text with its formatting; drafts of older versions have none.
    public var rich: RichText?

    public init(to: String, cc: String, bcc: String, text: String, images: [Placed], original: ComposeOriginal?, rich: RichText? = nil) {
        self.to = to
        self.cc = cc
        self.bcc = bcc
        self.text = text
        self.images = images
        self.original = original
        self.rich = rich
    }

    /// The text to edit, given the images it shows, in order.
    public func content(_ images: [ComposeBody.InlineImage]) -> RichText {
        if let rich { return rich }
        var rest = images[...]
        return RichText(lines: RichText(plain: text).lines.map { line in
            var runs: [RichText.Run] = []
            for part in line.text.split(separator: ComposeBody.placeholder, omittingEmptySubsequences: false).enumerated() {
                if part.offset > 0, let image = rest.popFirst() { runs.append(RichText.Run("", image: image.shown)) }
                if !part.element.isEmpty { runs.append(RichText.Run(String(part.element))) }
            }
            return RichText.Line(runs)
        })
    }
}

/// The message a new one quotes: how it is shown, and how it is sent.
public struct ComposeOriginal: Codable, Sendable, Equatable {
    public var email: Email
    public var html: String
    public var quote: ComposeBody.Quote

    public init(email: Email, html: String, quote: ComposeBody.Quote) {
        self.email = email
        self.html = html
        self.quote = quote
    }
}

/// A draft with its files, to open in compose.
public struct OutboxDraft: Sendable, Equatable, Identifiable {
    public var item: OutboxItem
    public var attachments: [OutboxAttachment]
    public var id: String { item.id }

    public init(item: OutboxItem, attachments: [OutboxAttachment]) {
        self.item = item
        self.attachments = attachments
    }
}

extension Store {
    /// Ids of drafts the server does not have yet, in the list of emails.
    static let localDraftPrefix = "draft:"

    /// The id a draft is listed under.
    public static func draftRowId(_ item: OutboxItem) -> String { item.draftEmailId ?? localDraftPrefix + item.id }

    // MARK: Saving

    /// Writes the item and its files. A file already stored is not written
    /// again (it may be large) and keeps the blobId of its upload.
    func put(_ db: Database, _ item: OutboxItem, _ files: [OutboxAttachment]) throws {
        try item.save(db)
        let have = Set(try String.fetchAll(db, sql: "SELECT id FROM outboxAttachment WHERE outboxId = ?", arguments: [item.id]))
        for id in have.subtracting(files.map(\.id)) { _ = try OutboxAttachment.deleteOne(db, key: id) }
        for (i, var f) in files.enumerated() {
            if have.contains(f.id) {
                try db.execute(sql: "UPDATE outboxAttachment SET position = ?, cid = ? WHERE id = ?", arguments: [i, f.cid, f.id])
            } else {
                f.outboxId = item.id
                f.position = i
                try f.insert(db)
            }
        }
    }

    /// Keeps a message being written, and lists it in Drafts at once.
    /// `Sync.pushDraft` brings it to the server.
    public func saveDraft(_ draft: OutboxItem, attachments: [OutboxAttachment]) throws {
        try db.write { db in
            var item = draft
            item.isDraft = true
            item.hold = 0
            item.sendAt = nil
            if let old = try OutboxItem.fetchOne(db, key: item.id) {
                guard old.isDraft else { return } // on its way out already
                item.revision = old.revision
                item.pushedRevision = old.pushedRevision
                item.draftEmailId = old.draftEmailId ?? item.draftEmailId
            }
            item.revision += 1
            try put(db, item, attachments)
            try listDraft(db, item)
        }
    }

    /// Queues a message for sending; one that was a draft stops being one.
    public func queue(_ message: OutboxItem, attachments: [OutboxAttachment]) throws {
        try db.write { db in
            var item = message
            item.isDraft = false
            if let old = try OutboxItem.fetchOne(db, key: item.id) { item.draftEmailId = old.draftEmailId ?? item.draftEmailId }
            try put(db, item, attachments)
            try unlistDraft(db, item)
        }
    }

    /// Shows a draft in the Drafts mailbox as it is on this device.
    func listDraft(_ db: Database, _ item: OutboxItem, threadId: String? = nil) throws {
        guard let drafts = try String.fetchOne(db, sql: "SELECT id FROM mailbox WHERE accountId = ? AND role = 'drafts'", arguments: [item.accountId]) else { return }
        let id = item.draftEmailId ?? Self.localDraftPrefix + item.id
        var thread = threadId
        if thread == nil { thread = try Email.fetchOne(db, key: id)?.threadId }
        if thread == nil, let answered = item.replyEmailId { thread = try Email.fetchOne(db, key: answered)?.threadId }
        let name = try String.fetchOne(db, sql: "SELECT value FROM syncState WHERE key = ?", arguments: ["identityName:\(item.accountId)"])
        let address = try String.fetchOne(db, sql: "SELECT value FROM syncState WHERE key = ?", arguments: ["identityEmail:\(item.accountId)"])
        let preview = item.body.split(whereSeparator: \.isWhitespace).prefix(40).joined(separator: " ")
        let attached = try Int.fetchOne(db, sql: "SELECT COUNT(*) FROM outboxAttachment WHERE outboxId = ? AND cid IS NULL", arguments: [item.id]) ?? 0
        let row = Email(id: id, accountId: item.accountId, threadId: thread ?? id, receivedAt: Date(), fromName: name, fromEmail: address,
                        to: item.to, cc: item.cc, subject: item.subject, preview: preview, hasAttachment: attached > 0,
                        isUnread: false, isFlagged: false, mailboxIds: [drafts], bodyText: item.body, bodyHTML: item.bodyHTML, isDraft: true)
        try save(db, [row])
    }

    func unlistDraft(_ db: Database, _ item: OutboxItem) throws {
        _ = try Email.deleteOne(db, key: Self.localDraftPrefix + item.id)
        if let id = item.draftEmailId { _ = try Email.deleteOne(db, key: id) }
    }

    /// Forgets a draft on this device, and returns it as it was.
    @discardableResult
    public func forgetDraft(_ id: String) throws -> OutboxItem? {
        try db.write { db -> OutboxItem? in
            guard let item = try OutboxItem.fetchOne(db, key: id), item.isDraft else { return nil }
            _ = try OutboxItem.deleteOne(db, key: id)
            try unlistDraft(db, item)
            return item
        }
    }

    // MARK: Reading

    public func outboxItem(_ id: String) throws -> OutboxItem? {
        try db.read { try OutboxItem.fetchOne($0, key: id) }
    }

    /// The draft on this device behind an email of the Drafts mailbox.
    public func localDraft(for email: Email) throws -> OutboxDraft? {
        let item = try db.read { db -> OutboxItem? in
            if email.id.hasPrefix(Self.localDraftPrefix) {
                return try OutboxItem.fetchOne(db, key: String(email.id.dropFirst(Self.localDraftPrefix.count)))
            }
            return try OutboxItem.filter(Column("isDraft") == true && Column("draftEmailId") == email.id).fetchOne(db)
        }
        guard var item, item.isDraft else { return nil }
        // A quote read back from a draft shows its images from the draft,
        // whose copy on the server changes with every save.
        if item.compose?.original?.quote.whole == true { item.compose?.original?.email = email }
        return OutboxDraft(item: item, attachments: try attachments(ofOutbox: item.id))
    }

    /// Drafts with changes the server does not have.
    func unsavedDrafts() throws -> [String] {
        try db.read { try String.fetchAll($0, sql: "SELECT id FROM outbox WHERE isDraft AND revision <> pushedRevision ORDER BY createdAt") }
    }
}

extension Sync {
    // MARK: Drafts

    /// Brings every changed draft to the server. A draft the server refuses
    /// stays on the device.
    public func pushDrafts() async throws {
        for id in try store.unsavedDrafts() {
            do { try await pushDraft(id) } catch is JMAPError {}
        }
    }

    /// Saves a draft on the server in place of its last copy there.
    public func pushDraft(_ id: String) async throws {
        await waitForDraft(id)
        let task = Task { try await self.pushDraftNow(id) }
        pushing[id] = task
        defer { pushing[id] = nil }
        try await task.value
    }

    /// Waits until no save of this draft is under way.
    func waitForDraft(_ id: String) async {
        while let task = pushing[id] {
            _ = await task.result
            await Task.yield()
        }
    }

    private func pushDraftNow(_ id: String) async throws {
        guard let item = try store.outboxItem(id), item.isDraft, item.revision != item.pushedRevision else { return }
        let account = item.accountId
        let s = try await currentSession()
        let drafts = try await store.db.read { db in
            try String.fetchOne(db, sql: "SELECT id FROM mailbox WHERE accountId = ? AND role = 'drafts'", arguments: [account])
        }
        guard let drafts else { return }
        let files = try await uploadAttachments(of: item, session: s)
        var args: [String: JSON] = ["accountId": .string(account),
                                    "create": ["d": try await message(item, files: files, drafts: drafts, session: s, final: false)]]
        if let old = item.draftEmailId { args["destroy"] = [.string(old)] }
        let r = try client.result(try await client.call(s, [Invocation("Email/set", .object(args), id: "d")]), "d")
        if r["notCreated"]?["d"]?["type"]?.string == "blobNotFound" { try await forgetUploads(of: id) }
        try Self.checkSet(r, "d")
        guard let made = r["created"]?["d"], let newId = made["id"]?.string else { return }
        let threadId = made["threadId"]?.string
        let kept = try await store.db.write { db -> Bool in
            guard var now = try OutboxItem.fetchOne(db, key: id) else { return false }
            try self.store.unlistDraft(db, now)
            now.draftEmailId = newId
            now.pushedRevision = item.revision
            try now.update(db)
            if now.isDraft { try self.store.listDraft(db, now, threadId: threadId) }
            return true
        }
        // Discarded meanwhile: take the copy just made away again.
        if !kept {
            _ = try await client.call(s, [Invocation("Email/set", ["accountId": .string(account), "destroy": [.string(newId)]], id: "x")])
        } else if files.contains(where: { $0.data == nil }) {
            try await pointFiles(of: id, at: newId, account: account)
        }
    }

    /// Files taken from another message are named by their place in it. In
    /// a draft opened from the server that is its own last copy, which is
    /// gone once it is saved again: name them by their place in the new one.
    func pointFiles(of id: String, at emailId: String, account: String) async throws {
        var parts = try await attachments(account: account, email: emailId)
        var found: [String: String] = [:]
        for f in try store.attachments(ofOutbox: id) where f.data == nil {
            guard let i = parts.firstIndex(where: { f.cid != nil ? $0.cid == f.cid : $0.cid == nil && $0.name == f.name && $0.size == f.size }) else { continue }
            found[f.id] = parts.remove(at: i).blobId
        }
        let blobs = found
        try await store.db.write { db in
            for (file, blob) in blobs {
                try db.execute(sql: "UPDATE outboxAttachment SET blobId = ? WHERE id = ?", arguments: [blob, file])
            }
        }
    }

    /// A draft to go on writing: as left on this device, else as the server
    /// has it (written on the web or another device).
    public func draft(for email: Email) async throws -> OutboxDraft {
        if let local = try store.localDraft(for: email) { return local }
        let s = try await currentSession()
        let g = try client.result(try await client.call(s, [Invocation("Email/get", [
            "accountId": .string(email.accountId), "ids": [.string(email.id)],
            "properties": ["id", "to", "cc", "bcc", "subject", "inReplyTo", "textBody", "htmlBody", "bodyValues"],
            "fetchTextBodyValues": true, "fetchHTMLBodyValues": true,
        ], id: "g")]), "g")
        guard let e = g["list"]?.array?.first else {
            throw JMAPError(type: "notFound", description: String(localized: "This draft is no longer there.", bundle: .module))
        }
        let parts = try await attachments(of: email)
        var body = Self.body(e, "textBody") ?? ""
        body = body.replacingOccurrences(of: "\r\n", with: "\n")
        var html: String?
        if e["htmlBody"]?.array?.contains(where: { $0["type"]?.string == "text/html" }) == true { html = Self.body(e, "htmlBody") }
        if html == nil, EmailHTML.looksLikeHTML(body) { html = body }

        var rich = RichText(plain: body)
        var original: ComposeOriginal?
        var files: [OutboxAttachment] = []
        var placed: [ComposeState.Placed] = []
        var shown = Set<String>()
        if let html {
            let (typed, quote) = RichText.split(html)
            rich = RichText(html: typed)
            // The images among the text are fetched, to show and to keep:
            // the server's copy of the draft goes when it is saved again.
            for image in rich.images where shown.insert(image.cid.lowercased()).inserted {
                guard let part = parts.first(where: { $0.cid?.lowercased() == image.cid.lowercased() }) else { continue }
                let data = try await client.download(s, accountId: email.accountId, blobId: part.blobId, name: part.name, type: part.type)
                var file = OutboxAttachment(name: part.name, type: part.type, data: data)
                file.cid = image.cid
                files.append(file)
                placed.append(ComposeState.Placed(id: file.id, width: image.width ?? 640))
            }
            let have = Set(files.compactMap { $0.cid?.lowercased() })
            rich = rich.keepingImages { have.contains($0.cid.lowercased()) }
            if let quote {
                let cids = EmailHTML.sanitize(quote).cids
                let own = parts.compactMap { part -> OutboxAttachment? in
                    guard let cid = cids.first(where: { $0.lowercased() == part.cid?.lowercased() }), shown.insert(cid.lowercased()).inserted else { return nil }
                    var file = OutboxAttachment(forwarding: part)
                    file.cid = cid
                    return file
                }
                original = ComposeOriginal(email: email, html: quote, quote: ComposeBody.Quote(whole: quote, files: own))
                files += own
            }
        }
        files += parts.filter { p in p.cid.map { !shown.contains($0.lowercased()) } ?? true }.map { OutboxAttachment(forwarding: $0) }

        let to = Self.addresses(e["to"]), cc = Self.addresses(e["cc"]), bcc = Self.addresses(e["bcc"])
        var item = OutboxItem(id: UUID().uuidString.lowercased(), accountId: email.accountId, to: to, cc: cc, subject: e["subject"]?.string ?? "",
                              body: body, inReplyTo: e["inReplyTo"]?.array?.first?.string, createdAt: Date(), attempts: 0, lastError: nil)
        item.bcc = bcc
        item.isDraft = true
        item.draftEmailId = email.id
        item.compose = ComposeState(to: to.map(\.email).joined(separator: ", "), cc: cc.map(\.email).joined(separator: ", "),
                                    bcc: bcc.map(\.email).joined(separator: ", "), text: rich.text, images: placed, original: original, rich: rich)
        return OutboxDraft(item: item, attachments: files)
    }

    /// Deletes a draft here and on the server.
    public func discardDraft(_ draft: OutboxItem) async throws {
        await waitForDraft(draft.id)
        let stored = try store.forgetDraft(draft.id)
        guard let copy = stored?.draftEmailId ?? draft.draftEmailId else { return }
        _ = try await store.db.write { try Email.deleteOne($0, key: copy) }
        let s = try await currentSession()
        _ = try await client.call(s, [Invocation("Email/set", ["accountId": .string(draft.accountId), "destroy": [.string(copy)]], id: "x")])
    }

    // MARK: Undo

    /// A message sent with a hold: until it is over, sending can be undone.
    public struct Held: Sendable {
        public var draft: OutboxDraft
        var submissionId: String
        var emailId: String
    }

    /// The held message just sent, once.
    public func takeHeld(_ id: String) -> Held? { held.removeValue(forKey: id) }

    /// Stops a held message and makes it a draft again. Fails when it has
    /// left already.
    public func undoSend(_ h: Held) async throws -> OutboxDraft {
        let s = try await currentSession()
        let account = h.draft.item.accountId
        let r = try client.result(try await client.call(s, [Invocation("EmailSubmission/set", [
            "accountId": .string(account), "update": .object([h.submissionId: ["undoStatus": "canceled"]]),
        ], id: "u")]), "u")
        try Self.checkSet(r, h.submissionId)
        var draft = h.draft
        // A new id: the old one names the message that was stopped. Its copy
        // is replaced like any draft's when this one is saved.
        draft.item.id = UUID().uuidString.lowercased()
        draft.item.isDraft = true
        draft.item.hold = 0
        draft.item.draftEmailId = h.emailId
        draft.item.revision = 0
        draft.item.pushedRevision = 0
        try store.saveDraft(draft.item, attachments: draft.attachments)
        // Stopped and kept here: what follows can wait for the network.
        try? await pointFiles(of: draft.item.id, at: h.emailId, account: account)
        try? await pushDraft(draft.item.id)
        try? await sync()
        return try store.outboxItem(draft.item.id).map { OutboxDraft(item: $0, attachments: draft.attachments) } ?? draft
    }

    /// Puts an email back in the mailboxes it was in before it was moved.
    public func putBack(_ email: Email) async throws {
        try await update(email, ["mailboxIds": .object(Dictionary(uniqueKeysWithValues: email.mailboxIds.map { ($0, JSON.bool(true)) }))])
        try await store.db.write { db in try self.store.save(db, [email]) }
        try await refreshMailboxes(account: email.accountId)
    }
}
