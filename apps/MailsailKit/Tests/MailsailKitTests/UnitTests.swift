import CryptoKit
import Foundation
import GRDB
import Testing

@testable import MailsailKit

@Suite struct ServerAddressTests {
    @Test func normalizes() throws {
        #expect(try ServerAddress.parse("  Mail.Example.com ").absoluteString == "https://mail.example.com")
        #expect(try ServerAddress.parse("https://mail.example.com/some/path?x=1").absoluteString == "https://mail.example.com")
        #expect(try ServerAddress.parse("mail.example.com:8443").absoluteString == "https://mail.example.com:8443")
        #expect(try ServerAddress.parse("http://127.0.0.1:8765").absoluteString == "http://127.0.0.1:8765")
    }

    @Test func refuses() {
        #expect(throws: ServerAddress.Problem.empty) { try ServerAddress.parse("  ") }
        #expect(throws: ServerAddress.Problem.insecure) { try ServerAddress.parse("http://mail.example.com") }
        #expect(throws: ServerAddress.Problem.invalid) { try ServerAddress.parse("ftp://mail.example.com") }
        #expect(throws: ServerAddress.Problem.invalid) { try ServerAddress.parse("not a host") }
    }

    @Test func pairingLinks() throws {
        let link = try #require(PairingLink(URL(string: "mailsail://pair?code=ABCD-1234&server=https%3A%2F%2Fmail.example.com")!))
        #expect(link.code == "ABCD-1234")
        #expect(link.server.absoluteString == "https://mail.example.com")
        #expect(PairingLink(URL(string: "mailsail://pair?code=X&server=http%3A%2F%2Fevil.example")!) == nil)
        #expect(PairingLink(URL(string: "https://pair?code=X&server=mail.example.com")!) == nil)
        #expect(PairingLink(URL(string: "mailsail://pair?server=mail.example.com")!) == nil)
    }
}

@Suite struct PushCryptoTests {
    static let key = try! Curve25519.KeyAgreement.PrivateKey(rawRepresentation: Data(repeating: 1, count: 32))

    /// Sealed by the server's Go code (go run ./apps/scripts/pushpayload
    /// -key pOCSkrZRwni5dyxWn1+puxPZBrRqtoyd+dwrRAn4ogk= -format raw
    /// -subject 'Vector 你好' -from Pat -preview 'From Go').
    static let fromGo = "NMl/1zK1Bayqjy+dpd2WjQ9hgORTfSSuMnwoabehZxRVrinIblSRJte3TossG+ucFxQ8CogYMcrHSZ583y5roThC8e3OiNI6b9nmlgoSXZzC38m9Pk/iL+RwLhYYIPoXtMVBLvXdRT+l5hhiWv4JbryQY0WpwYHJbFoUJM74bp4S97oHQI0wDIHMGKmHkvdaHRRvnBbdHF8w25tGRWh4QrUnE9mHmFv1c0OFORfig9Bic5SxjaZDxui077bCbrl/H6BjejiAg2L8NVq5Jgr7oa7XDD5vihvWcJGaIJUCcszlnzhIDIrCpg6SSL8lg1RbO4+G0LSKE2gwCXmpXpy2J4SvcI1j/JX1a33PQmiCca9mHSqZ2t9zMG4QQouGLAe9IVyme0hrR2tvwU7XCxn7K1SCt29KddskFDj9Iy4wy3l1qSJaR1VtBRAOVucpoCsI0Mh00feCInjFWxw="

    @Test func opensWhatTheServerSeals() throws {
        #expect(Self.key.publicKey.rawRepresentation.base64EncodedString() == "pOCSkrZRwni5dyxWn1+puxPZBrRqtoyd+dwrRAn4ogk=")
        let p = try PushCrypto.open(Self.fromGo, key: Self.key)
        #expect(p.subject == "Vector 你好")
        #expect(p.fromName == "Pat")
        #expect(p.preview == "From Go")
        #expect(p.sender == "Pat")
    }

    @Test func otherKeysCannotOpen() throws {
        let other = Curve25519.KeyAgreement.PrivateKey()
        #expect(throws: (any Error).self) { try PushCrypto.open(Self.fromGo, key: other) }
        #expect(throws: (any Error).self) { try PushCrypto.open("not base64!", key: Self.key) }
        var tampered = Data(base64Encoded: Self.fromGo)!
        tampered[tampered.count - 1] ^= 1
        #expect(throws: (any Error).self) { try PushCrypto.open(tampered.base64EncodedString(), key: Self.key) }
    }

    /// What the Notification Service Extension does with an APNs push
    /// shaped like the relay's (pushrelay/apns.go).
    @Test func notificationContent() throws {
        let secrets = MemorySecrets()
        let apns: [AnyHashable: Any] = ["aps": ["alert": ["title": "Mailsail", "body": "New mail"], "mutable-content": 1], "m": Self.fromGo]
        #expect(PushNotificationContent(userInfo: apns, secrets: secrets) == nil) // no key yet: stand-in
        try secrets.set(Self.key.rawRepresentation, for: Keys.pushKey)
        let shown = try #require(PushNotificationContent(userInfo: apns, secrets: secrets))
        #expect(shown.title == "Pat")
        #expect(shown.subtitle == "Vector 你好")
        #expect(shown.body == "From Go")
        #expect(shown.userInfo["emailId"]?.isEmpty == false)
        #expect(PushNotificationContent(userInfo: ["m": "garbage"], secrets: secrets) == nil)
    }

    @Test func drawsSenderPictures() throws {
        let letter = try #require(SenderPicture.initial(name: "", email: "pat@example.org"))
        // A PNG, and it can be cropped again.
        #expect(letter.starts(with: [0x89, 0x50, 0x4E, 0x47]))
        #expect(SenderPicture.square(letter) != nil)
        #expect(SenderPicture.square(Data("not a picture".utf8)) == nil)
    }

    @Test func noPictureWithoutTheAccount() async throws {
        let secrets = MemorySecrets()
        try secrets.set(Self.key.rawRepresentation, for: Keys.pushKey)
        var p = PushPreview(v: 1, accountId: "a", emailId: "e", threadId: "t", fromName: "", fromEmail: "x@example.org",
                            subject: "S", preview: "P", receivedAt: Date(timeIntervalSince1970: 1_800_000_000))
        p.userId = "u"
        p.avatar = "/jmap/avatar/bimi/example.org?s=x"
        let shown = try #require(PushNotificationContent(userInfo: ["m": try PushCrypto.seal(p, to: Self.key.publicKey)], secrets: secrets))
        #expect(shown.login == "u" && shown.avatar == p.avatar && shown.fromEmail == "x@example.org")
        #expect(await shown.picture(secrets: secrets) == nil)
    }

    @Test func roundTrip() throws {
        let p = PushPreview(v: 1, accountId: "a", emailId: "e", threadId: "t", fromName: "", fromEmail: "x@example.org",
                            subject: "S", preview: "P", receivedAt: Date(timeIntervalSince1970: 1_800_000_000))
        let sealed = try PushCrypto.seal(p, to: Self.key.publicKey)
        #expect(try PushCrypto.open(sealed, key: Self.key) == p)
        #expect(p.sender == "x@example.org")
    }
}

@Suite struct UnreadBadgeTests {
    /// The notification extension adds one to the count the app last showed.
    @Test func extensionCountsOnFromTheApp() {
        let secrets = MemorySecrets()
        #expect(UnreadBadge.last(in: secrets) == 0)
        #expect(UnreadBadge.next(in: secrets) == 1)
        UnreadBadge.remember(7, in: secrets)
        #expect(UnreadBadge.next(in: secrets) == 8)
        #expect(UnreadBadge.next(in: secrets) == 9)
        UnreadBadge.remember(-3, in: secrets)
        #expect(UnreadBadge.last(in: secrets) == 0)
    }
}

@Suite struct StoreTests {
    func tempURL() -> URL {
        FileManager.default.temporaryDirectory.appending(path: "mailsail-\(UUID().uuidString)/mail.sqlite")
    }

    func email(_ id: String, mailbox: String, at: Date, body: String? = nil) -> Email {
        Email(id: id, accountId: "a", threadId: id, receivedAt: at, fromName: "Pat", fromEmail: "pat@example.org", to: [], cc: [],
              subject: "Subject \(id)", preview: "Secret words", hasAttachment: false, isUnread: true, isFlagged: false,
              mailboxIds: [mailbox], bodyText: body, bodyHTML: nil)
    }

    @Test func encryptedAtRest() throws {
        let url = tempURL()
        let key = Data((0..<32).map { UInt8($0) })
        do {
            let store = try Store(url: url, key: key)
            try store.db.write { db in try store.save(db, [email("1", mailbox: "inbox", at: Date(), body: "Secret words")]) }
            try store.db.close()
        }
        let raw = try Data(contentsOf: url)
        #expect(!raw.starts(with: Data("SQLite format 3".utf8)))
        #expect(raw.range(of: Data("Secret words".utf8)) == nil)
        #expect(throws: (any Error).self) { try Store(url: url, key: Data(repeating: 9, count: 32)) }
        let again = try Store(url: url, key: key)
        #expect(try again.email("1")?.bodyText == "Secret words")
    }

    @Test func listsAndKeepsBodies() throws {
        let store = try Store(url: tempURL(), key: Data(repeating: 1, count: 32))
        let now = Date()
        try store.db.write { db in
            try store.save(db, [self.email("old", mailbox: "inbox", at: now.addingTimeInterval(-60), body: "kept"),
                                self.email("new", mailbox: "inbox", at: now),
                                self.email("other", mailbox: "archive", at: now)])
            // A later summary update must not drop the body.
            try store.save(db, [self.email("old", mailbox: "inbox", at: now.addingTimeInterval(-60))])
        }
        #expect(try store.emails(mailbox: "inbox").map(\.id) == ["new", "old"])
        #expect(try store.email("old")?.bodyText == "kept")
        let item = try store.enqueue(account: "a", to: [Address(email: "x@example.org")], subject: "Hi", body: "Body")
        #expect(try store.outbox().map(\.id) == [item.id])
        #expect(item.messageId.hasSuffix("@app.mailsail"))
    }

    /// Files wait with their message in the outbox, in order, and go
    /// with it once it is sent.
    @Test func outboxKeepsAttachmentsWithTheirMessage() throws {
        let store = try Store(url: tempURL(), key: Data(repeating: 3, count: 32))
        let photo = OutboxAttachment(name: "photo.jpg", type: "image/jpeg", data: Data(repeating: 7, count: 1200))
        let part = Sync.Part(blobId: "b1", type: "application/pdf", name: "plan.pdf", cid: nil, disposition: "attachment", size: 4096)
        let item = try store.enqueue(account: "a", to: [Address(email: "x@example.org")], subject: "Files", body: "Here.",
                                     attachments: [photo, OutboxAttachment(forwarding: part)])
        let files = try store.attachments(ofOutbox: item.id)
        #expect(files.map(\.name) == ["photo.jpg", "plan.pdf"])
        #expect(files[0].size == 1200 && files[0].data?.count == 1200 && files[0].blobId == nil)
        #expect(files[1].data == nil && files[1].blobId == "b1" && files[1].size == 4096)
        _ = try store.db.write { try OutboxItem.deleteOne($0, key: item.id) }
        #expect(try store.attachments(ofOutbox: item.id).isEmpty)
    }

    @Test func outboxKeepsTheHTMLAndItsImages() throws {
        let store = try Store(url: tempURL(), key: Data(repeating: 4, count: 32))
        let image = ComposeBody.InlineImage(file: OutboxAttachment(name: "a.png", type: "image/png", data: Data([1, 2])), width: 20)
        let item = try store.enqueue(account: "a", to: [Address(email: "x@example.org")], subject: "S", body: "[a.png]", bodyHTML: "<p>x</p>",
                                     attachments: [image.file])
        #expect(try store.outbox().first?.bodyHTML == "<p>x</p>")
        #expect(try store.attachments(ofOutbox: item.id).first?.cid == image.file.cid)
    }

    @Test func draftsAreKeptListedAndQueued() throws {
        let store = try Store(url: tempURL(), key: Data(repeating: 5, count: 32))
        try store.db.write { db in
            try Mailbox(id: "drafts", accountId: "a", name: "Drafts", role: "drafts", parentId: nil, sortOrder: 0, totalEmails: 0, unreadEmails: 0).save(db)
        }
        let state = ComposeState(to: "x@example.org, unfinis", cc: "", bcc: "b@example.org", text: "Hi", images: [], original: nil)
        var item = OutboxItem(id: "d1", account: "a", to: [Address(email: "x@example.org")], cc: [], bcc: [Address(email: "b@example.org")],
                              subject: "Plan", body: "Hi", bodyHTML: nil, inReplyTo: nil, replyEmailId: nil, draftEmailId: nil, compose: state)
        var file = OutboxAttachment(name: "a.txt", type: "text/plain", data: Data([1, 2, 3]))
        try store.saveDraft(item, attachments: [file])
        // Listed in Drafts, not in what is waiting to be sent.
        #expect(try store.outbox().isEmpty)
        let row = try #require(try store.emails(mailbox: "drafts").first)
        #expect(row.isDraft && row.subject == "Plan" && row.hasAttachment)
        #expect(try store.localDraft(for: row)?.item.compose == state)
        #expect(try store.unsavedDrafts() == ["d1"])
        // Saved again: one draft, and an upload already made is kept.
        try store.db.write { try $0.execute(sql: "UPDATE outboxAttachment SET blobId = 'up'") }
        item.subject = "Plan B"
        file.blobId = nil
        try store.saveDraft(item, attachments: [file])
        #expect(try store.emails(mailbox: "drafts").map(\.subject) == ["Plan B"])
        #expect(try store.attachments(ofOutbox: "d1").map(\.blobId) == ["up"])
        // Clearing the cache does not lose it.
        try store.clearMail()
        #expect(try store.emails(mailbox: "drafts").count == 1)
        try store.queue(item, attachments: [file])
        #expect(try store.outbox().map(\.bcc) == [[Address(email: "b@example.org")]])
        #expect(try store.emails(mailbox: "drafts").isEmpty)
        // On its way out: a late save changes nothing.
        try store.saveDraft(item, attachments: [])
        #expect(try store.outboxItem("d1")?.isDraft == false)
        #expect(try store.attachments(ofOutbox: "d1").count == 1)
    }

    @Test func aDiscardedDraftIsGone() throws {
        let store = try Store(url: tempURL(), key: Data(repeating: 6, count: 32))
        try store.db.write { db in
            try Mailbox(id: "drafts", accountId: "a", name: "Drafts", role: "drafts", parentId: nil, sortOrder: 0, totalEmails: 0, unreadEmails: 0).save(db)
        }
        let item = OutboxItem(id: "d2", account: "a", to: [], cc: [], bcc: [], subject: "", body: "x", bodyHTML: nil, inReplyTo: nil,
                              replyEmailId: nil, draftEmailId: "server1", compose: nil)
        try store.saveDraft(item, attachments: [])
        #expect(try store.emails(mailbox: "drafts").map(\.id) == ["server1"])
        #expect(try store.forgetDraft("d2")?.draftEmailId == "server1")
        #expect(try store.emails(mailbox: "drafts").isEmpty)
        #expect(try store.outboxItem("d2") == nil)
    }

    @Test func conversationLeavesOutTrashJunkAndDrafts() throws {
        let store = try Store(url: tempURL(), key: Data(repeating: 2, count: 32))
        let now = Date()
        func inThread(_ id: String, _ mailbox: String, _ minutes: Double) -> Email {
            var e = email(id, mailbox: mailbox, at: now.addingTimeInterval(minutes * 60))
            e.threadId = "t"
            return e
        }
        let asked = inThread("asked", "inbox", 0)
        try store.db.write { db in
            for (id, role) in [("inbox", "inbox"), ("sent", "sent"), ("trash", "trash"), ("junk", "junk"), ("drafts", "drafts")] {
                try Mailbox(id: id, accountId: "a", name: id, role: role, parentId: nil, sortOrder: 0, totalEmails: 0, unreadEmails: 0).save(db)
            }
            try store.save(db, [asked, inThread("reply", "sent", 1), inThread("binned", "trash", 2),
                                inThread("spam", "junk", 3), inThread("draft", "drafts", 4), inThread("again", "inbox", 5),
                                self.email("other", mailbox: "inbox", at: now)])
        }
        #expect(try store.conversation(of: asked).map(\.id) == ["asked", "reply", "again"])
        // Opened from Trash, the message itself still shows.
        let binned = try #require(try store.email("binned"))
        #expect(try store.conversation(of: binned).map(\.id) == ["asked", "reply", "binned", "again"])
    }

    @Test func aListShowsConversations() throws {
        let store = try Store(url: tempURL(), key: Data(repeating: 7, count: 32))
        let now = Date()
        func made(_ id: String, _ thread: String, _ mailbox: String, _ minutes: Double, from: String) -> Email {
            var e = email(id, mailbox: mailbox, at: now.addingTimeInterval(minutes * 60))
            e.threadId = thread
            e.fromName = from
            e.fromEmail = "\(from.lowercased())@example.org"
            e.isUnread = false
            return e
        }
        var asked = made("asked", "t", "inbox", 0, from: "Ann")
        asked.isUnread = true
        asked.files = [Sync.Part(blobId: "b", type: "application/pdf", name: "plan.pdf", cid: nil, disposition: "attachment", size: 3),
                       Sync.Part(blobId: "c", type: "image/png", name: "logo.png", cid: "x", disposition: "inline", size: 3)]
        var draft = made("draft", "t", "drafts", 9, from: "Me")
        draft.isDraft = true
        let emails = [asked, made("reply", "t", "sent", 1, from: "Me"), made("again", "t", "inbox", 2, from: "Bob"),
                      made("binned", "t", "trash", 3, from: "Eve"), draft, made("other", "u", "inbox", 1.5, from: "Cid")]
        try store.db.write { db in
            for (id, role) in [("inbox", "inbox"), ("sent", "sent"), ("trash", "trash"), ("drafts", "drafts")] {
                try Mailbox(id: id, accountId: "a", name: id, role: role, parentId: nil, sortOrder: 0, totalEmails: 0, unreadEmails: 0).save(db)
            }
            try store.save(db, emails)
        }
        let page = try store.page(mailbox: "inbox", limit: 10)
        #expect(page.end.messages == 3 && page.end.isLast)
        #expect(page.conversations.map(\.email.id) == ["again", "other"])
        let row = try #require(page.conversations.first)
        #expect(row.count == 4 && row.isUnread && row.hasDraft)
        #expect(row.memberIds == ["asked", "again"])
        #expect(row.senders.map(\.display) == ["Ann", "Me", "Bob"])
        #expect(row.files.map(\.name) == ["plan.pdf"])
        // Drafts are rows of their own.
        #expect(try store.page(mailbox: "drafts", limit: 10).conversations.map(\.count) == [1])
        #expect(try store.db.read { try Store.conversationWithDrafts($0, of: asked) }.map(\.id) == ["asked", "reply", "again", "draft"])
    }

    @MainActor @Test func shareSheetOffersTheAppsAccounts() throws {
        let secrets = MemorySecrets()
        #expect(ShareLogin.all(in: secrets).isEmpty)
        let url = URL(string: "https://mail.example.org")!
        let list = ["one", "two"].map {
            StoredAccount(id: $0, server: url, jmapURL: url, user: User(id: $0, email: "\($0)@example.org", displayName: ""), legacyStore: false)
        }
        try secrets.set(JSONEncoder().encode(list), for: Keys.accounts)
        try secrets.set("two", for: Keys.activeAccount)
        #expect(ShareLogin.all(in: secrets).map(\.email) == ["two@example.org", "one@example.org"])
        // Signed out of it meanwhile: there is no key to send with.
        #expect(throws: URLError.self) { try ShareSender(ShareLogin.all(in: secrets)[0], secrets: secrets) }
    }

    @Test func imagesFromSendersChosen() throws {
        let store = try tempStore()
        try store.db.write { db in
            try Mailbox(id: "junk", accountId: "a", name: "Junk", role: "junk", parentId: nil, sortOrder: 0, totalEmails: 0, unreadEmails: 0).save(db)
        }
        let good = email("1", mailbox: "inbox", at: Date()), bad = email("2", mailbox: "junk", at: Date())
        #expect(!store.showsImages(of: good))
        try store.setShowsImages(from: "Pat@Example.org ", true)
        #expect(store.showsImages(of: good) && !store.showsImages(of: bad))
        #expect(try store.imageSenders() == ["pat@example.org"])
        // Clearing the cache keeps the choice.
        try store.clearMail()
        #expect(store.showsImages(of: good))
        try store.setShowsImages(from: "pat@example.org", false)
        #expect(try store.imageSenders().isEmpty && !store.showsImages(of: good))
    }

    @Test func hidesMailWithAGapBefore() throws {
        let store = try tempStore()
        let day: TimeInterval = 86_400
        // Whole seconds, as the server's dates.
        let now = Date(timeIntervalSince1970: 1_798_000_000)
        try store.db.write { db in
            for (id, role) in [("inbox", "inbox"), ("other", "inbox")] {
                try Mailbox(id: id, accountId: "a", name: id, role: role, parentId: nil, sortOrder: 0, totalEmails: 0, unreadEmails: 0).save(db)
            }
            try store.save(db, [email("new", mailbox: "inbox", at: now), email("edge", mailbox: "inbox", at: now - 30 * day),
                                email("old", mailbox: "inbox", at: now - 90 * day), email("draft:x", mailbox: "inbox", at: now - 90 * day),
                                email("second", mailbox: "other", at: now - 40 * day)])
        }
        func state(_ key: String, _ value: String?) throws { try store.db.write { try store.setState($0, key, value) } }
        func shown() throws -> Set<String> { Set(try store.page(mailbox: "inbox", limit: 10).conversations.map(\.email.id)) }

        // Recent mail is still coming, or an older version did not note how far it went.
        #expect(try shown() == ["new", "edge", "old", "draft:x"])
        try state("backfilled:a", "1")
        #expect(try store.page(mailbox: "inbox", limit: 10).end.isLast)

        try state("backfilled:a", (now - 30 * day).formatted(.iso8601))
        #expect(try shown() == ["new", "edge", "draft:x"])
        let end = try store.page(mailbox: "inbox", limit: 10).end
        #expect(end.older == [OlderMail(mailbox: "inbox", account: "a", before: now - 30 * day)] && !end.more)
        // Further back, then whole. The other inbox still ends sooner.
        try state("older:inbox", Store.allHere)
        #expect(try shown() == ["new", "edge", "old", "draft:x"])
        let inboxes = try store.db.read { try Store.inboxPage($0, limit: 10) }
        #expect(inboxes.conversations.map(\.email.id) == ["new", "edge"])
        #expect(inboxes.end.older.map(\.mailbox) == ["other"] && inboxes.cut == now - 30 * day)

        #expect(try store.page(mailbox: "inbox", limit: 2).end.more)
        #expect(Store.label(ofList: Store.labelListId(account: "a", keyword: "x:y"))?.keyword == "x:y")
        try store.db.write { try store.forgetOlder($0, account: "a") }
        #expect(try shown() == ["new", "edge", "draft:x"])
        try store.clearMail()
        #expect(try store.page(mailbox: "inbox", limit: 10).end.isLast)
    }

    @Test func suggestsPeopleWrittenTo() throws {
        let store = try Store(url: tempURL(), key: Data(repeating: 9, count: 32))
        var sent = email("s", mailbox: "sent", at: Date())
        sent.fromName = "Me"
        sent.fromEmail = "me@example.org"
        sent.to = [Address(name: "Paula Dean", email: "Paula@example.org")]
        try store.db.write { db in
            try Mailbox(id: "sent", accountId: "a", name: "Sent", role: "sent", parentId: nil, sortOrder: 0, totalEmails: 0, unreadEmails: 0).save(db)
            try store.save(db, [sent, self.email("p", mailbox: "inbox", at: Date())])
            try store.setState(db, "signature:a", "Me, Northquay")
        }
        #expect(try store.people(matching: "pa").map(\.email) == ["paula@example.org", "pat@example.org"])
        #expect(try store.people(matching: "dea").map(\.email) == ["paula@example.org"])
        #expect(try store.people(matching: "%").isEmpty)
        #expect(store.signatureBlock(account: "a") == "\n\n-- \nMe, Northquay")
        #expect(store.signatureBlock(account: "b").isEmpty)
        #expect(store.richSignature(account: "a").text == "\n\n-- \nMe, Northquay")
        #expect(store.richSignature(account: "b").text.isEmpty)
        // Formatted on the web; not once an app changed what it says.
        try store.db.write { try store.setState($0, "signatureHTML:a", "<div><b>Me</b>, Northquay</div>") }
        #expect(store.richSignature(account: "a").html.contains("<strong>Me</strong>"))
        try store.db.write { try store.setState($0, "signature:a", "Someone else") }
        #expect(store.richSignature(account: "a").text == "\n\n-- \nSomeone else")
    }

    @Test func readsAnInvitation() throws {
        let json = """
            {"method":"REQUEST","uid":"u","summary":"Plan","location":"","description":"","start":"2026-12-22T10:00:00Z","end":null,"all_day":false,
             "time_zone":"UTC","recurring":false,"organizer":{"name":"","email":"pat@example.org"},"attendees":[],"me":"me@example.org",
             "status":"NEEDS-ACTION","in_calendar":false,"calendar_id":null,"cancelled":false,"outdated":false}
            """
        let v = try Coding.decoder.decode(Invitation.self, from: Data(json.utf8))
        #expect(v.canAnswer && v.organizer.display == "pat@example.org" && v.start != nil)
    }

    @Test func searchesStoredMail() throws {
        let store = try Store(url: tempURL(), key: Data(repeating: 8, count: 32))
        var body = email("body", mailbox: "inbox", at: Date())
        body.bodyText = "The invoice is 100% paid"
        var binned = email("binned", mailbox: "trash", at: Date())
        binned.bodyText = body.bodyText
        try store.db.write { db in
            for id in ["inbox", "trash"] {
                try Mailbox(id: id, accountId: "a", name: id, role: id, parentId: nil, sortOrder: 0, totalEmails: 0, unreadEmails: 0).save(db)
            }
            try store.save(db, [body, binned])
        }
        #expect(try store.search(account: "a", text: "INVOICE").map(\.id) == ["body"])
        #expect(try store.search(account: "a", text: "100%").map(\.id) == ["body"])
        #expect(try store.search(account: "a", text: "1_0").isEmpty)
        #expect(try store.search(account: "a", text: "invoice", folder: "trash").map(\.id) == ["binned"])
        #expect(try store.search(account: "a", text: "invoice in:trash").map(\.id) == ["binned"])
        #expect(try store.search(account: "a", text: "invoice in:junk").isEmpty)
        #expect(try store.search(account: "a", text: "after:2020-01-01 invoice").map(\.id) == ["body"])
        #expect(try store.search(account: "a", text: "before:2020-01-01").isEmpty)
        #expect(try store.search(account: "a", text: "has:attachment invoice").isEmpty)
    }

    @Test func knowsMutedConversations() throws {
        let store = try Store(url: tempURL(), key: Data(repeating: 8, count: 32))
        var first = email("first", mailbox: "inbox", at: Date(timeIntervalSinceNow: -60)), reply = email("reply", mailbox: "inbox", at: Date())
        first.threadId = "t"
        reply.threadId = "t"
        first.labels = [Email.muted]
        try store.db.write { db in
            try Mailbox(id: "inbox", accountId: "a", name: "Inbox", role: "inbox", parentId: nil, sortOrder: 0, totalEmails: 0, unreadEmails: 0).save(db)
            try store.save(db, [first, reply])
        }
        let row = try #require(try store.page(mailbox: "inbox", limit: 10).conversations.first)
        #expect(row.email.id == "reply" && !row.email.isMuted && row.isMuted)
    }

    @Test func keepsNoticesAndQuietTimes() throws {
        let store = try Store(url: tempURL(), key: Data(repeating: 9, count: 32))
        var n = store.notices()
        #expect(n.on && n.quiet() == nil)
        n.weekends = true
        #expect(n.quiet(zone: "UTC") == QuietTime(from: 0, to: 0, weekends: true, timeZone: "UTC"))
        n.hours = true
        try store.setNotices(n)
        try store.clearMail()
        #expect(store.notices() == n)
        var r = PushRegistration(platform: "apns", token: "t", relayURL: URL(string: "https://push.example")!, publicKey: "k", environment: "production")
        #expect(!String(decoding: try Coding.encoder.encode(r), as: UTF8.self).contains("quiet"))
        r.quiet = n.quiet(zone: "UTC")
        let sent = try #require(try JSONSerialization.jsonObject(with: Coding.encoder.encode(r)) as? [String: Any])
        let quiet = try #require(sent["quiet"] as? [String: Any])
        #expect(quiet["from"] as? Int == 1320 && quiet["to"] as? Int == 420 && quiet["time_zone"] as? String == "UTC")
    }

    @Test func judgesSenders() {
        func check(_ dmarc: String, _ policy: String) -> SenderCheck { SenderCheck(spf: "none", dkim: "none", dmarc: dmarc, policy: policy) }
        #expect(check("pass", "reject").verdict == .verified && !check("pass", "reject").isSuspicious)
        #expect(check("none", "").verdict == .unproven && check("temperror", "reject").verdict == .unproven)
        #expect(check("fail", "reject").isSuspicious && check("fail", "quarantine").isSuspicious)
        #expect(check("fail", "none").verdict == .failed && !check("fail", "none").isSuspicious)
    }

    @Test func readsSearchConditions() {
        let q = SearchQuery("from:ana subject:\"q3 plan\" has:attachment is:unread after:2026-11-01 before:2026-12-01 budget 预算")
        #expect(q.filter(folder: "box") == ["operator": "AND", "conditions": [
            ["from": "ana"], ["subject": "q3 plan"], ["hasAttachment": true], ["notKeyword": "$seen"],
            ["after": "2026-11-02T00:00:00Z"], ["before": "2026-12-01T00:00:00Z"], ["text": "budget 预算"], ["inMailbox": "box"],
        ]])
        #expect(SearchQuery("label:x before:soon").filter(folder: nil) == ["text": "label:x before:soon"])
        #expect(SearchQuery("  ").isEmpty)
        #expect(SearchQuery.toggling("is:unread", in: "from:\"Ana Lee\" hi") == "from:\"Ana Lee\" hi is:unread ")
        #expect(SearchQuery.toggling("is:unread", in: "is:unread hi") == "hi ")
        #expect(SearchQuery.setting("from", to: "Ana Lee", in: "from:bo hi") == "hi from:\"Ana Lee\" ")
        #expect(SearchQuery.value(of: "from", in: "hi from:\"Ana Lee\"") == "Ana Lee")
        #expect(SearchQuery.after(days: 7, now: Date(timeIntervalSince1970: 1_798_070_400)) == "2026-12-17")
    }

    @Test func remembersSearches() throws {
        let store = try Store(url: tempURL(), key: Data(repeating: 8, count: 32))
        for q in ["inv", "invoice", "x", "is:unread ", "invoice"] { store.rememberSearch(q) }
        #expect(store.recentSearches() == ["invoice", "is:unread"])
        try store.forgetSearches()
        #expect(store.recentSearches().isEmpty)
    }

    @Test func noticesForgottenAttachments() {
        for text in ["See the attached file", "Im Anhang die Rechnung", "Te adjunto el informe", "ci-joint le devis", "In allegato", "Segue em anexo", "Файл во вложении", "Dosya ektedir, ekte", "详见附件", "添付します", "첨부합니다"] {
            #expect(AttachmentReminder.mentions(text), "\(text)")
        }
        for text in ["I am very attachable", "Hello there", "bereits erledigt"] { #expect(!AttachmentReminder.mentions(text), "\(text)") }
    }

    @Test func readsAnswered() throws {
        let json: JSON = ["id": "1", "receivedAt": "2026-12-21T10:00:00Z", "keywords": ["$seen": true, "$answered": true]]
        #expect(try Sync.email(json, account: "a").isAnswered)
        #expect(try !Sync.email(["id": "2", "receivedAt": "2026-12-21T10:00:00Z"], account: "a").isAnswered)
    }
}

@MainActor
@Suite struct AppLockTests {
    @Test func locksOnlyWhenEnabled() async {
        let defaults = UserDefaults(suiteName: "lock-\(UUID().uuidString)")!
        var answer = false
        let lock = AppLock(defaults: defaults, authenticate: { _ in answer })
        #expect(!lock.locked)
        lock.lock()
        #expect(!lock.locked)
        lock.enabled = true
        lock.lock()
        #expect(lock.locked)
        await lock.unlock(reason: "test")
        #expect(lock.locked)
        answer = true
        await lock.unlock(reason: "test")
        #expect(!lock.locked)
        // A new launch starts locked.
        #expect(AppLock(defaults: defaults, authenticate: { _ in false }).locked)
    }
}

@Suite struct EmailHTMLTests {
    @Test func stripsActiveContent() {
        let r = EmailHTML.sanitize("""
            <html><head><meta http-equiv="refresh" content="0;url=https://evil.example"><title>T</title>
            <link rel="stylesheet" href="https://evil.example/a.css"><base href="https://evil.example/">
            <script>alert(1)</script><style>@import url(https://evil.example/x.css); p{color:red}</style></head>
            <body onload="alert(2)"><p onclick="alert(3)" style="color:blue">Hi</p>
            <a href="javascript:alert(4)">x</a><a href="jav&#x61;script:alert(5)">y</a><a href="https://ok.example/" target="_blank">ok</a>
            <iframe src="https://evil.example"></iframe><form action="https://evil.example"><input name=p><button>Go</button></form>
            <object data="x"><embed src="y"></object><svg><script>alert(6)</script></svg><SCRIPT>alert(7)</SCRIPT>
            </body></html>
            """)
        for bad in ["<script", "alert(", "onclick", "onload", "javascript", "<iframe", "<form", "<input", "<meta", "<link",
                    "<base", "@import", "<object", "<embed", "<svg", "target=", "<title"] {
            #expect(!r.html.lowercased().contains(bad.lowercased()), "\(bad) in \(r.html)")
        }
        #expect(r.html.contains("<p style=\"color:blue\">Hi</p>"))
        #expect(r.html.contains("<a href=\"https://ok.example/\">ok</a>"))
        #expect(r.html.contains("Go"))
        #expect(r.html.contains("p{color:red}"))
        #expect(r.html.contains("<div class=\"ms-body\">"))
    }

    @Test func imagesAndRemoteCount() {
        let r = EmailHTML.sanitize("""
            <img src="https://t.example/p.gif" width=1><img src="//cdn.example/a.png"><img src="cid:logo@x">
            <img src="data:image/png;base64,AAAA"><img src="file:///etc/passwd">
            <td background="http://bg.example/b.jpg" style="background-image:url('https://bg.example/c.jpg')">
            <div style="background:url(cid:bg%40x)">
            """)
        #expect(r.remoteImages == 4)
        #expect(r.cids == ["logo@x", "bg@x"])
        #expect(r.html.contains("src=\"mailsail-cid://part/logo%40x\""))
        #expect(r.html.contains("src=\"https://cdn.example/a.png\""))
        #expect(r.html.contains("data:image/png;base64,AAAA"))
        #expect(!r.html.contains("file:"))
        #expect(EmailHTML.cid(from: URL(string: "mailsail-cid://part/logo%40x")!) == "logo@x")
    }

    @Test func richness() {
        #expect(!EmailHTML.sanitize("<p>Hello <b>there</b></p>").isRich)
        #expect(!EmailHTML.sanitize("<div style=\"background: transparent\">x</div>").isRich)
        #expect(EmailHTML.sanitize("<body bgcolor=\"#f4f4f4\">x</body>").isRich)
        #expect(EmailHTML.sanitize("<table width=\"600\"><tr><td>x</td></tr></table>").isRich)
        #expect(EmailHTML.sanitize("<style>.a{background-color:#fff}</style>").isRich)
        #expect(EmailHTML.looksLikeHTML("<div>Hi</div>"))
        #expect(!EmailHTML.looksLikeHTML("a </ b"))
    }
}

@Suite struct ReplyTests {
    func email(from: Address, to: [Address], cc: [Address] = [], replyTo: [Address] = []) -> Email {
        Email(id: "1", accountId: "a", threadId: "t", receivedAt: Date(), fromName: from.name, fromEmail: from.email, to: to, cc: cc,
              subject: "Plans", preview: "", hasAttachment: false, isUnread: false, isFlagged: false, mailboxIds: ["inbox"],
              bodyText: nil, bodyHTML: nil, replyTo: replyTo)
    }

    let me = Address(name: "Ana", email: "ana@northquay.co")
    let pat = Address(name: "Pat", email: "pat@example.org")
    let lee = Address(email: "lee@example.org")
    let kim = Address(email: "kim@example.org")

    @Test func replyGoesToTheSender() {
        let r = Reply.recipients(email(from: pat, to: [me, lee], cc: [kim]), mine: ["ANA@northquay.co"], all: false)
        #expect(r.to.map(\.email) == ["pat@example.org"])
        #expect(r.cc.isEmpty)
    }

    @Test func replyToHeaderWins() {
        let list = Address(email: "list@example.org")
        let r = Reply.recipients(email(from: pat, to: [me], replyTo: [list]), mine: [me.email], all: false)
        #expect(r.to.map(\.email) == ["list@example.org"])
    }

    @Test func replyAllCopiesEveryoneElseOnce() {
        let r = Reply.recipients(email(from: pat, to: [me, lee, pat], cc: [kim, lee]), mine: [me.email], all: true)
        #expect(r.to.map(\.email) == ["pat@example.org"])
        #expect(r.cc.map(\.email) == ["lee@example.org", "kim@example.org"])
        #expect(Reply.hasOthers(email(from: pat, to: [me, lee]), mine: [me.email]))
        #expect(!Reply.hasOthers(email(from: pat, to: [me]), mine: [me.email]))
    }

    @Test func replyingToYourOwnMessageGoesToItsRecipients() {
        let r = Reply.recipients(email(from: me, to: [pat], cc: [lee]), mine: [me.email], all: true)
        #expect(r.to.map(\.email) == ["pat@example.org"])
        #expect(r.cc.map(\.email) == ["lee@example.org"])
    }

    @Test func quotes() {
        #expect(Reply.quote("Hi\n\n> earlier\nBye\n\n") == "> Hi\n> \n>> earlier\n> Bye")
        #expect(Reply.body(quoting: "Hi", header: "On Mon, Pat wrote:") == "\n\nOn Mon, Pat wrote:\n> Hi\n")
        #expect(Reply.body(quoting: "  \n", header: "On Mon, Pat wrote:") == "")
    }

    @Test func threadHeaders() {
        let t = Sync.ReplyThread(replyingTo: ["b@x"], references: ["a@x", "b@x"])
        #expect(t.inReplyTo == ["b@x"])
        #expect(t.references == ["a@x", "b@x"])
        #expect(Sync.ReplyThread(replyingTo: ["a@x"], references: []).references == ["a@x"])
    }

    @Test func storesReplyToAndTheMessageAnswered() throws {
        let store = try Store(url: FileManager.default.temporaryDirectory.appending(path: "mailsail-\(UUID().uuidString)/mail.sqlite"),
                              key: Data(repeating: 2, count: 32))
        let list = Address(name: "List", email: "list@example.org")
        try store.db.write { db in
            try store.save(db, [email(from: pat, to: [me], replyTo: [list])])
            try store.setState(db, "identityEmail:a", "ana@northquay.co")
            try store.setState(db, "identityEmail:shared", "team@northquay.co")
        }
        #expect(try store.email("1")?.replyTo == [list])
        #expect(Set(try store.myAddresses()) == ["ana@northquay.co", "team@northquay.co"])
        let item = try store.enqueue(account: "a", to: [pat], subject: "Re: Plans", body: "Yes.", replyEmailId: "1")
        #expect(try store.outbox().first { $0.id == item.id }?.replyEmailId == "1")
    }
}

@Suite struct CacheTests {
    @Test func clearingKeepsWhatCannotBeDownloadedAgain() throws {
        let store = try Store(url: FileManager.default.temporaryDirectory.appending(path: "mailsail-\(UUID().uuidString)/mail.sqlite"),
                              key: Data(repeating: 3, count: 32))
        let big = String(repeating: "Long message body. ", count: 20_000)
        try store.db.write { db in
            try Mailbox(id: "inbox", accountId: "a", name: "Inbox", role: "inbox", parentId: nil, sortOrder: 0, totalEmails: 50, unreadEmails: 1).save(db)
            try store.save(db, (0..<50).map { i in
                Email(id: "m\(i)", accountId: "a", threadId: "t\(i)", receivedAt: Date(), fromName: nil, fromEmail: "pat@example.org", to: [], cc: [],
                      subject: "Subject \(i)", preview: "", hasAttachment: false, isUnread: false, isFlagged: false, mailboxIds: ["inbox"],
                      bodyText: big, bodyHTML: nil)
            })
            try store.setState(db, "email:a", "s1")
            try store.setState(db, "backfilled:a", "1")
            try store.setState(db, "identity:a", "id1")
        }
        let item = try store.enqueue(account: "a", to: [Address(email: "pat@example.org")], subject: "Later", body: "Not sent yet.")
        let before = store.diskSize()

        try store.clearMail()

        #expect(try store.emailCount() == 0)
        #expect(try store.outbox().map(\.id) == [item.id])
        #expect(try store.state("email:a") == nil)
        #expect(try store.state("backfilled:a") == nil)
        #expect(try store.state("identity:a") == "id1")
        #expect(try store.mailboxes(account: "a").map(\.id) == ["inbox"])
        #expect(store.diskSize() < before / 2)
    }
}

@Suite struct MailSettingsTests {
    private var shanghai: Calendar {
        var c = Calendar(identifier: .gregorian)
        c.timeZone = TimeZone(identifier: "Asia/Shanghai")!
        return c
    }

    @Test func theLastDayIsCoveredWhole() {
        let r = AutoReply(["isEnabled": true, "fromDate": "2026-12-23T16:00:00Z", "toDate": "2026-12-31T16:00:00Z", "subject": nil, "textBody": "Away"])
        #expect(r.enabled && r.subject.isEmpty && r.text == "Away")
        #expect(shanghai.dateComponents([.month, .day], from: r.first!) == DateComponents(month: 12, day: 24))
        #expect(shanghai.dateComponents([.month, .day], from: r.last!) == DateComponents(month: 12, day: 31))
        // Set anew, the days become the same moments.
        let p = r.patch(from: AutoReply(), shanghai)
        #expect(p["fromDate"]?.string == "2026-12-23T16:00:00Z")
        #expect(p["toDate"]?.string == "2026-12-31T16:00:00Z")
    }

    @Test func onlyWhatChangedIsSaved() {
        var before = AutoReply()
        before.first = Date(timeIntervalSince1970: 1_767_225_600)
        before.subject = "Away"
        before.text = "Back soon"
        var r = before
        r.enabled = true
        #expect(r.patch(from: before) == ["isEnabled": true])
        r = before
        r.first = nil
        r.subject = " "
        #expect(r.patch(from: before) == ["isEnabled": false, "fromDate": nil, "subject": nil])
        r = before
        r.text = "New"
        #expect(r.patch(from: before) == ["isEnabled": false, "textBody": "New", "htmlBody": nil])
    }

    @Test func daysInTheWrongOrder() {
        var r = AutoReply()
        r.last = Date(timeIntervalSince1970: 1_767_225_600)
        #expect(!r.endsBeforeItStarts(shanghai))
        r.first = r.last
        #expect(!r.endsBeforeItStarts(shanghai))
        r.first = r.last?.addingTimeInterval(86_400)
        #expect(r.endsBeforeItStarts(shanghai))
    }
}

@Suite struct MailDisplayTests {
    static var utc: Calendar {
        var c = Calendar(identifier: .gregorian)
        c.timeZone = TimeZone(identifier: "UTC")!
        return c
    }

    static func date(_ s: String) -> Date { ISO8601DateFormatter().date(from: s)! }

    @Test func showsTheYearOfOldMail() {
        let now = Self.date("2026-12-24T15:00:00Z")
        #expect(MailDateStyle.of(Self.date("2026-12-24T08:00:00Z"), now: now, calendar: Self.utc) == .time)
        #expect(MailDateStyle.of(Self.date("2026-12-23T23:59:00Z"), now: now, calendar: Self.utc) == .monthDay)
        #expect(MailDateStyle.of(Self.date("2026-01-01T00:00:00Z"), now: now, calendar: Self.utc) == .monthDay)
        #expect(MailDateStyle.of(Self.date("2025-12-31T23:59:00Z"), now: now, calendar: Self.utc) == .withYear)
        #expect(MailDateStyle.of(Self.date("2021-10-15T09:00:00Z"), now: now, calendar: Self.utc) == .withYear)
        // A wrong clock on the sender's side: next year shows its year too.
        #expect(MailDateStyle.of(Self.date("2027-01-02T09:00:00Z"), now: now, calendar: Self.utc) == .withYear)
    }

    @Test func addressesBreakOnlyAfterAtAndDot() {
        let shown = AddressText.breakable("newsletter@weekly-byte.example")
        #expect(shown == "newsletter@\u{200B}weekly\u{2011}byte.\u{200B}example")
        #expect(!shown.contains("-"))
        // Reads as the same address once the invisible breaks are gone.
        #expect(shown.replacingOccurrences(of: "\u{200B}", with: "").replacingOccurrences(of: "\u{2011}", with: "-") == "newsletter@weekly-byte.example")
    }

    @Test func composeShowsTheMailboxIdentity() throws {
        let store = try tempStore()
        try store.db.write { db in
            try store.setState(db, "identityEmail:own", "me@example.com")
            try store.setState(db, "identityEmail:shared", "sales@example.com")
        }
        // A shared mailbox sends as itself, not as the signed-in user.
        #expect(store.senderAddress(account: "shared", mailboxName: nil, fallback: "me@example.com") == "sales@example.com")
        #expect(store.senderAddress(account: "own", mailboxName: nil, fallback: "login@example.com") == "me@example.com")
        // Not read yet: the mailbox's address when its name is one, else the user's.
        #expect(store.senderAddress(account: "new", mailboxName: "hello@example.com", fallback: "me@example.com") == "hello@example.com")
        #expect(store.senderAddress(account: "new", mailboxName: "Sales", fallback: "me@example.com") == "me@example.com")
        try store.db.write { try store.setState($0, "identityEmail:blank", "") }
        #expect(store.senderAddress(account: "blank", mailboxName: nil, fallback: "me@example.com") == "me@example.com")
    }
}

@Suite struct RepeatNameTests {
    /// Monday 28 December 2026, 09:30 in Los Angeles (17:30 UTC).
    static let monday = ISO8601DateFormatter().date(from: "2026-12-28T17:30:00Z")!
    static let la = TimeZone(identifier: "America/Los_Angeles")!

    func kind(_ rule: String, zone: TimeZone = la) -> EventDraft.Repeat? {
        EventDraft.Repeat.matching(rule, start: Self.monday, zone: zone)
    }

    @Test func readsRulesThatSpellOutWhatIsImplied() {
        #expect(kind("FREQ=WEEKLY") == .weekly)
        #expect(kind("FREQ=WEEKLY;BYDAY=MO") == .weekly)
        #expect(kind("FREQ=WEEKLY;WKST=SU;INTERVAL=1;BYDAY=MO") == .weekly)
        #expect(kind("freq=weekly;byday=mo") == .weekly)
        #expect(kind("FREQ=WEEKLY;BYDAY=FR,MO,TU,WE,TH") == .weekdays)
        #expect(kind("FREQ=DAILY;INTERVAL=1") == .daily)
        #expect(kind("FREQ=MONTHLY;BYMONTHDAY=28") == .monthly)
        #expect(kind("FREQ=YEARLY;BYMONTH=12;BYMONTHDAY=28") == .yearly)
        #expect(kind("") == .never)
    }

    @Test func keepsOtherRulesCustom() {
        #expect(kind("FREQ=WEEKLY;BYDAY=TU") == nil)
        #expect(kind("FREQ=WEEKLY;BYDAY=MO,WE") == nil)
        #expect(kind("FREQ=WEEKLY;INTERVAL=2;BYDAY=MO") == nil)
        #expect(kind("FREQ=WEEKLY;BYDAY=MO;COUNT=10") == nil)
        #expect(kind("FREQ=MONTHLY;BYMONTHDAY=1") == nil)
        #expect(kind("FREQ=MONTHLY;BYDAY=-1MO") == nil)
        #expect(kind("FREQ=DAILY;UNTIL=20270101T000000Z") == nil)
        // In Tokyo the same moment is already Tuesday.
        #expect(kind("FREQ=WEEKLY;BYDAY=MO", zone: TimeZone(identifier: "Asia/Tokyo")!) == nil)
    }

    @Test func anEventKnowsItsRepeat() {
        let e = CalendarEvent(calendarId: "c", name: "n", uid: "n", start: Self.monday, end: Self.monday.addingTimeInterval(900), allDay: false,
                              timeZone: "America/Los_Angeles", summary: "Standup", location: "", description: "", status: "",
                              recurring: true, rrule: "FREQ=WEEKLY;BYDAY=MO", organizer: nil, attendees: [], alarms: [], readOnly: false)
        #expect(e.repeatKind == .weekly)
        // The rule is kept as it was.
        #expect(EventDraft(e).rule == "FREQ=WEEKLY;BYDAY=MO")
        #expect(EventDraft(e).repeatKind == .weekly)
    }
}
