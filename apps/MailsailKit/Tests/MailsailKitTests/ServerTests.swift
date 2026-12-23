import Foundation
import GRDB
import Testing

@testable import MailsailKit

/// Runs against a real server: apps/scripts/with-test-server.sh swift test
let testServer = ProcessInfo.processInfo.environment["MAILSAIL_TEST_SERVER"].flatMap(URL.init(string:))
let password = "correct horse battery staple"
let device = DeviceInput(name: "Test Mac", platform: "macos", model: "Mac", appVersion: "test")

func tempStore() throws -> Store {
    try Store(url: FileManager.default.temporaryDirectory.appending(path: "mailsail-\(UUID().uuidString)/mail.sqlite"),
              key: Data(repeating: 3, count: 32))
}

func signedIn(_ email: String) async throws -> (SignIn, Sync, Store) {
    let s = try await MobileAPI(server: testServer!).login(email: email, password: password, totpCode: nil, device: device)
    let store = try tempStore()
    return (s, Sync(client: JMAPClient(sessionURL: s.jmapUrl, token: s.token), store: store), store)
}

func inbox(_ store: Store) throws -> String {
    try #require(try store.db.read { try String.fetchOne($0, sql: "SELECT id FROM mailbox WHERE role = 'inbox'") })
}

/// The workspace's owner on the web app's API, signed in with a session cookie.
struct Admin {
    let http = URLSession(configuration: .ephemeral)

    init() async throws {
        try await send("POST", "/auth/login", ["email": "owner@northquay.co", "password": password])
    }

    @discardableResult
    func send(_ method: String, _ path: String, _ body: [String: String]? = nil) async throws -> JSON? {
        var req = URLRequest(url: testServer!.appending(path: "/api/v1" + path))
        req.httpMethod = method
        req.setValue(testServer!.absoluteString, forHTTPHeaderField: "Origin")
        if let body {
            req.setValue("application/json", forHTTPHeaderField: "Content-Type")
            req.httpBody = try JSONEncoder().encode(body)
        }
        let (data, res) = try await http.data(for: req)
        let status = (res as! HTTPURLResponse).statusCode
        try #require(200..<300 ~= status, "\(method) \(path): \(status)")
        return data.isEmpty ? nil : try JSONDecoder().decode(JSON.self, from: data)
    }

    func userID(_ email: String) async throws -> String {
        let all = try #require(try await send("GET", "/admin/members")?.array)
        return try #require(all.first { $0["email"]?.string == email }?["id"]?.string)
    }

    /// Creates a shared mailbox nobody can open yet, and returns its id.
    func sharedMailbox() async throws -> String {
        let address = "team-\(UUID().uuidString.prefix(6).lowercased())@northquay.co"
        return try #require(try await send("POST", "/admin/mailboxes", ["address": address, "display_name": "Team", "type": "shared"])?["id"]?.string)
    }
}

func eventually(_ what: Comment, timeout: TimeInterval = 20, _ check: () async throws -> Bool) async throws {
    let end = Date().addingTimeInterval(timeout)
    while Date() < end {
        if try await check() { return }
        try await Task.sleep(for: .milliseconds(250))
    }
    Issue.record(what)
}

@Suite(.serialized, .enabled(if: testServer != nil, "set MAILSAIL_TEST_SERVER (apps/scripts/with-test-server.sh)"))
struct ServerTests {
    @Test func signInWrongPasswordAndInfo() async throws {
        let api = MobileAPI(server: testServer!)
        let info = try await api.info()
        #expect(info.name == "Mailsail")
        await #expect(throws: APIError.self) {
            try await api.login(email: "ana@northquay.co", password: "nope", totpCode: nil, device: device)
        }
    }

    /// M6: on first sync of a large mailbox (100,000 messages here), the
    /// newest 50 are stored and ready to show within 3 seconds.
    @Test func firstFiftyOfALargeMailboxQuickly() async throws {
        let (_, sync, store) = try await signedIn("lee@northquay.co")
        let start = ContinuousClock.now
        try await sync.sync()
        let took = ContinuousClock.now - start
        let shown = try store.emails(mailbox: try inbox(store), limit: 50)
        #expect(shown.count == 50)
        #expect(shown.map(\.receivedAt) == shown.map(\.receivedAt).sorted(by: >))
        #expect(took < .seconds(3), "first 50 took \(took)")
        print("first sync of 100,000 messages: 50 shown after \(took)")
    }

    /// Access to a shared mailbox given and taken away while signed in.
    @Test func sharedMailboxComesAndGoes() async throws {
        let (_, sync, store) = try await signedIn("ana@northquay.co")
        try await sync.sync()
        let own = try #require(try await sync.accounts().first?.id)
        let admin = try await Admin()
        let shared = try await admin.sharedMailbox()
        let ana = try await admin.userID("ana@northquay.co")

        try await admin.send("PUT", "/admin/mailboxes/\(shared)/members/\(ana)", ["permission": "read"])
        try await sync.sync()
        #expect(try await sync.accounts().map(\.id) == [own, shared])
        #expect(try store.mailboxes(account: shared).contains { $0.role == "inbox" })

        try await admin.send("DELETE", "/admin/mailboxes/\(shared)/members/\(ana)")
        try await sync.sync()
        #expect(try store.mailboxes(account: shared).isEmpty)
        #expect(try store.state("email:\(shared)") == nil)
        #expect(try !store.mailboxes(account: own).isEmpty)
        try await admin.send("DELETE", "/admin/mailboxes/\(shared)")
    }

    @Test func readActionsRefreshUnreadCountsWithoutFullSync() async throws {
        let (_, sync, store) = try await signedIn("lee@northquay.co")
        try await sync.sync()
        let inboxId = try inbox(store)
        let email = try #require(try store.emails(mailbox: inboxId).first(where: \.isUnread))
        let before = try #require(try store.mailboxes(account: email.accountId).first { $0.id == inboxId })
        let emailState = try store.state("email:\(email.accountId)")
        // The server knows more unread mail than the newest 50 cached here.
        #expect(before.unreadEmails > (try store.emailCount()))
        try await store.db.write { db in
            try Mailbox(id: "other-inbox", accountId: "other-account", name: "Other inbox", role: "inbox",
                        parentId: nil, sortOrder: 0, totalEmails: 9, unreadEmails: 7).insert(db)
        }
        let totalBefore = try #require(try await store.db.read { try Store.inboxUnreadCountRequest().fetchOne($0) })

        for unread in [false, false, true, true] {
            // Reuse the stale row to catch double-decrementing on repeat reads.
            try await sync.setUnread(email, unread)
            let after = try #require(try store.mailboxes(account: email.accountId).first { $0.id == inboxId })
            #expect(try store.email(email.id)?.isUnread == unread)
            #expect(after.unreadEmails == before.unreadEmails - (unread ? 0 : 1))
            #expect(after.totalEmails == before.totalEmails)
            #expect(try await store.db.read { try Store.inboxUnreadCountRequest().fetchOne($0) } == totalBefore - (unread ? 0 : 1))
            #expect(try store.mailboxes(account: "other-account").first?.unreadEmails == 7)
            #expect(try store.state("email:\(email.accountId)") == emailState)
            #expect(try store.emailCount() == 50)
        }

        var missing = email
        missing.id = UUID().uuidString
        await #expect(throws: JMAPError.self) { try await sync.setUnread(missing, false) }
        #expect(try store.mailboxes(account: email.accountId).first { $0.id == inboxId }?.unreadEmails == before.unreadEmails)
    }

    /// Mail written offline waits in the outbox, goes out when the network
    /// is back, and a retry after a lost answer does not send it twice.
    @Test func outboxSendsWhenBackOnline() async throws {
        let (ana, sync, store) = try await signedIn("ana@northquay.co")
        try await sync.sync()
        let account = try #require(try await sync.accounts().first?.id)
        let subject = "Offline \(UUID().uuidString.prefix(8))"
        let item = try store.enqueue(account: account, to: [Address(name: "Harriet", email: "harriet@northquay.co")],
                                     subject: subject, body: "Written on the train.")

        // No network: a server address nobody answers.
        let offline = Sync(client: JMAPClient(sessionURL: URL(string: "http://127.0.0.1:9/.well-known/jmap")!, token: ana.token), store: store)
        await #expect(throws: URLError.self) { try await offline.flushOutbox() }
        #expect(try store.outbox().count == 1)

        #expect(try await sync.flushOutbox() == 1)
        #expect(try store.outbox().isEmpty)
        // The answer was lost and the app tries again: nothing new goes out.
        try await sync.send(item)

        let (_, hsync, hstore) = try await signedIn("owner@northquay.co")
        try await eventually("Harriet gets it once") {
            try await hsync.sync()
            return try await hstore.db.read { try Email.filter(Column("subject") == subject).fetchCount($0) } == 1
        }
        try await sync.sync()
        let sent = try await store.db.read { db in
            try Email.filter(Column("subject") == subject).fetchAll(db)
        }
        #expect(sent.count == 1)
        let sentBox = try await store.db.read { try String.fetchOne($0, sql: "SELECT id FROM mailbox WHERE role = 'sent'") }
        #expect(sent.first?.mailboxIds == [sentBox!])
    }

    /// A file picked on the device is uploaded and arrives as an attachment;
    /// forwarding that message passes the file on without downloading it.
    @Test func attachmentsAreSentAndForwarded() async throws {
        let (_, sync, store) = try await signedIn("ana@northquay.co")
        try await sync.sync()
        let account = try #require(try await sync.accounts().first?.id)
        let subject = "Files \(UUID().uuidString.prefix(8))"
        let pdf = Data("%PDF-1.4 plan".utf8)
        try store.enqueue(account: account, to: [Address(email: "harriet@northquay.co")], subject: subject, body: "The plan.",
                          attachments: [OutboxAttachment(name: "plan.pdf", type: "application/pdf", data: pdf)])
        #expect(try await sync.flushOutbox() == 1)

        let (_, hsync, hstore) = try await signedIn("owner@northquay.co")
        let hacct = try #require(try await hsync.accounts().first?.id)
        var got: Email?
        try await eventually("Harriet gets the file") {
            try await hsync.sync()
            got = try await hstore.db.read { try Email.filter(Column("subject") == subject).fetchOne($0) }
            return got != nil
        }
        let received = try #require(got)
        #expect(received.hasAttachment)
        let parts = try await hsync.attachments(of: received)
        #expect(parts.map(\.name) == ["plan.pdf"])
        #expect(try await hsync.download(parts[0], accountId: received.accountId) == pdf)

        // Harriet forwards it on: the file goes with it.
        let fwd = "Fwd: \(subject)"
        try hstore.enqueue(account: hacct, to: [Address(email: "ana@northquay.co")], subject: fwd, body: "See below.",
                           attachments: parts.map(OutboxAttachment.init(forwarding:)))
        #expect(try await hsync.flushOutbox() == 1)
        var forwarded: Email?
        try await eventually("Ana gets the forward") {
            try await sync.sync()
            forwarded = try await store.db.read { try Email.filter(Column("subject") == fwd).fetchOne($0) }
            return forwarded != nil
        }
        let again = try await sync.attachments(of: try #require(forwarded))
        #expect(again.map(\.name) == ["plan.pdf"])
        #expect(try await sync.download(again[0], accountId: forwarded!.accountId) == pdf)
    }

    /// A reply carries In-Reply-To and References read from the message
    /// answered, so it joins the sender's conversation.
    @Test func replyJoinsTheThread() async throws {
        let (_, hsync, hstore) = try await signedIn("owner@northquay.co")
        let (_, async_, astore) = try await signedIn("ana@northquay.co")
        let hacct = try #require(try await hsync.accounts().first?.id)
        let aacct = try #require(try await async_.accounts().first?.id)
        try await hsync.sync()
        try await async_.sync()
        let subject = "Thread \(UUID().uuidString.prefix(8))"
        try hstore.enqueue(account: hacct, to: [Address(email: "ana@northquay.co")], subject: subject, body: "Lunch on Friday?")
        #expect(try await hsync.flushOutbox() == 1)

        var original: Email?
        try await eventually("Ana gets the question") {
            try await async_.sync()
            original = try await astore.db.read { try Email.filter(Column("subject") == subject).fetchOne($0) }
            return original != nil
        }
        try astore.enqueue(account: aacct, to: [Address(email: "harriet@northquay.co")], subject: "Re: \(subject)",
                           body: "Yes.", replyEmailId: original!.id)
        #expect(try await async_.flushOutbox() == 1)

        try await eventually("The reply lands in the owner's conversation") {
            try await hsync.sync()
            return try await hstore.db.read { db in
                let sent = try Email.filter(Column("subject") == subject).fetchOne(db)
                let reply = try Email.filter(Column("subject") == "Re: \(subject)").fetchOne(db)
                return sent != nil && reply?.threadId == sent?.threadId
            }
        }
    }

    /// A reply from the app joins the conversation and marks the message it
    /// answers; the conversation shows the reply next to the question.
    @Test func replyJoinsConversationAndMarksAnswered() async throws {
        let (_, osync, ostore) = try await signedIn("owner@northquay.co")
        try await osync.sync()
        let owner = try #require(try await osync.accounts().first?.id)
        let subject = "Question \(UUID().uuidString.prefix(8))"
        _ = try ostore.enqueue(account: owner, to: [Address(email: "ana@northquay.co")], subject: subject, body: "Are you coming?")
        #expect(try await osync.flushOutbox() == 1)

        let (_, sync, store) = try await signedIn("ana@northquay.co")
        var asked: Email?
        try await eventually("Ana gets the question") {
            try await sync.sync()
            asked = try await store.db.read { try Email.filter(Column("subject") == subject).fetchOne($0) }
            return asked != nil
        }
        let question = try #require(asked)
        #expect(!question.isAnswered)
        let header = try #require(try await sync.messageIdHeader(of: question))
        _ = try store.enqueue(account: question.accountId, to: [Address(email: "harriet@northquay.co")],
                              subject: "Re: " + subject, body: "Yes.", inReplyTo: header)
        #expect(try await sync.flushOutbox() == 1)
        try await eventually("the question is marked answered") {
            try await sync.sync()
            return try store.email(question.id)?.isAnswered == true
        }

        try await sync.loadConversation(question)
        let conversation = try store.conversation(of: question)
        #expect(conversation.map(\.subject) == [subject, "Re: " + subject])
        #expect(conversation.allSatisfy { $0.bodyText != nil })
    }

    /// Recent mail has its body stored, so it reads without a network, and
    /// later changes arrive incrementally.
    @Test func offlineBodiesAndChanges() async throws {
        let (_, hsync, hstore) = try await signedIn("owner@northquay.co")
        let (_, async_, astore) = try await signedIn("ana@northquay.co")
        try await async_.sync()
        let account = try #require(try await hsync.accounts().first?.id)
        try await hsync.sync()
        let subject = "Body \(UUID().uuidString.prefix(8))"
        try hstore.enqueue(account: account, to: [Address(email: "ana@northquay.co")], subject: subject, body: "Read me on a plane.")
        #expect(try await hsync.flushOutbox() == 1)

        var got: Email?
        try await eventually("Ana gets it through Email/changes") {
            try await async_.sync()
            got = try await astore.db.read { try Email.filter(Column("subject") == subject).fetchOne($0) }
            return got?.bodyText != nil
        }
        #expect(got?.bodyText?.contains("Read me on a plane.") == true)
        #expect(got?.isUnread == true)

        try await async_.setUnread(got!, false)
        try await async_.setFlagged(got!, true)
        try await async_.sync()
        let after = try astore.email(got!.id)
        #expect(after?.isUnread == false)
        #expect(after?.isFlagged == true)
        try await async_.trash(after!)
        try await async_.sync()
        let trash = try await astore.db.read { try String.fetchOne($0, sql: "SELECT id FROM mailbox WHERE role = 'trash'") }
        #expect(try astore.email(got!.id)?.mailboxIds == [trash!])

        try await async_.backfill()
        #expect(try astore.state("backfilled:\(try #require(try await async_.accounts().first?.id))") == "1")
    }

    /// Mark all as read reaches mail the device has not stored, and the
    /// counts follow without a full sync.
    @Test func markAllRead() async throws {
        let (_, hsync, hstore) = try await signedIn("owner@northquay.co")
        let (_, sync, store) = try await signedIn("ana@northquay.co")
        try await sync.sync()
        try await hsync.sync()
        let account = try #require(try await hsync.accounts().first?.id)
        let subject = "Unread \(UUID().uuidString.prefix(8))"
        for i in 0..<3 {
            try hstore.enqueue(account: account, to: [Address(email: "ana@northquay.co")], subject: "\(subject) \(i)", body: "Later.")
        }
        #expect(try await hsync.flushOutbox() == 3)
        let own = try #require(try await sync.accounts().first?.id)
        let inboxId = try inbox(store)
        try await eventually("Ana gets them") {
            try await sync.sync()
            return try await store.db.read { try Email.filter(Column("subject").like("\(subject)%") && Column("isUnread") == true).fetchCount($0) } == 3
        }
        // One of them is not stored here.
        let gone = try #require(try await store.db.read { try Email.filter(Column("subject") == "\(subject) 0").fetchOne($0) })
        try await store.db.write { db in _ = try Email.deleteOne(db, key: gone.id) }

        #expect(try await sync.markAllRead(account: own, mailbox: inboxId) >= 3)
        #expect(try store.mailboxes(account: own).first { $0.id == inboxId }?.unreadEmails == 0)
        #expect(try await store.db.read { try Email.filter(Column("isUnread") == true).fetchCount($0) } == 0)
        try await sync.sync()
        #expect(try await store.db.read { try Email.filter(Column("subject") == "\(subject) 0").fetchOne($0)?.isUnread } != true)
        #expect(try await sync.markAllRead(account: own, mailbox: inboxId) == 0)
    }

    /// A label made in the app goes on a conversation, lists its mail
    /// under the label, and another device that synced before reads it.
    @Test func labels() async throws {
        let (ana, sync, store) = try await signedIn("ana@northquay.co")
        let (_, other, otherStore) = try await signedIn("ana@northquay.co")
        let api = MobileAPI(server: testServer!, token: ana.token)
        try await sync.sync()
        try await other.sync()
        let account = try #require(try await sync.accounts().first?.id)
        let subject = "Label \(UUID().uuidString.prefix(8))"
        try store.enqueue(account: account, to: [Address(email: "ana@northquay.co")], subject: subject, body: "Keep this.")
        #expect(try await sync.flushOutbox() == 1)
        let inboxId = try inbox(store)
        var got: Email?
        try await eventually("Ana gets it") {
            try await sync.sync()
            got = try await store.db.read { db in
                try Email.filter(Column("subject") == subject).fetchAll(db).first { $0.mailboxIds.contains(inboxId) }
            }
            return got != nil
        }
        let email = try #require(got)

        let name = "Trips \(UUID().uuidString.prefix(4))"
        let made = try await api.createLabel(mailbox: account, name: name, color: "teal")
        try await sync.refreshLabels(api: api)
        let label = try #require(try store.labels(account: account).first { $0.id == made.id })
        #expect(label.name == name && label.color == "teal")

        try await sync.setLabel([email], keyword: label.keyword, on: true)
        #expect(try store.email(email.id)?.labels.contains(label.keyword) == true)
        #expect(try store.emails(mailbox: label.listId, limit: 50).map(\.id).contains(email.id))

        // The other device learns the label and finds it on mail it had.
        try await other.sync()
        try await other.refreshLabels(api: api)
        try await other.sync()
        #expect(try otherStore.email(email.id)?.labels.contains(label.keyword) == true)
        #expect(try otherStore.emails(mailbox: label.listId, limit: 50).map(\.id).contains(email.id))

        try await sync.setLabel([email], keyword: label.keyword, on: false)
        #expect(try store.emails(mailbox: label.listId, limit: 50).isEmpty)
    }

    /// Tapping a notification for mail of another signed-in account, before
    /// that mail is on the device, syncs that account and switches to it.
    @MainActor @Test func notificationOpensOtherAccount() async throws {
        let dir = FileManager.default.temporaryDirectory.appending(path: "mailsail-\(UUID().uuidString)")
        let model = AccountModel(device: device, keychain: MemorySecrets(), directory: dir)
        try await model.signIn(server: testServer!, email: "ana@northquay.co", password: password, totpCode: nil)
        await model.refresh()
        let ana = try #require(model.account)
        try await model.signIn(server: testServer!, email: "lee@northquay.co", password: password, totpCode: nil)
        await model.refresh()
        let lee = try #require(model.account)
        #expect(lee.id != ana.id)
        model.selectAccount(ana.id)

        // Mail for Lee arrives; the model has not synced it.
        let (_, hsync, hstore) = try await signedIn("owner@northquay.co")
        let (_, lsync, lstore) = try await signedIn("lee@northquay.co")
        let from = try #require(try await hsync.accounts().first?.id)
        let leeMailbox = try #require(try await lsync.accounts().first?.id)
        try await hsync.sync()
        let subject = "Tap \(UUID().uuidString.prefix(8))"
        try hstore.enqueue(account: from, to: [Address(email: "lee@northquay.co")], subject: subject, body: "Open me.")
        #expect(try await hsync.flushOutbox() == 1)
        var id: String?
        for _ in 0..<80 where id == nil {
            try await lsync.sync()
            id = try await lstore.db.read { try String.fetchOne($0, sql: "SELECT id FROM email WHERE subject = ?", arguments: [subject]) }
            if id == nil { try await Task.sleep(for: .milliseconds(250)) }
        }
        let emailId = try #require(id, "Lee gets it")
        #expect(try lee.store.email(emailId) == nil)

        #expect(model.owner(ofEmail: emailId, mailbox: leeMailbox)?.id == lee.id)
        #expect(model.owner(ofEmail: emailId, mailbox: nil) == nil)
        #expect(await model.prepareToOpen(email: emailId, mailbox: leeMailbox) == .ready)
        #expect(model.account?.id == lee.id)
        #expect(try lee.store.email(emailId) != nil)
        #expect(await model.prepareToOpen(email: UUID().uuidString.lowercased(), mailbox: leeMailbox) == .notFound)
    }

    /// The icon's count is the unread mail of every account's inboxes, and
    /// follows mail read in the app.
    @MainActor @Test func unreadBadgeCountsEveryAccount() async throws {
        let dir = FileManager.default.temporaryDirectory.appending(path: "mailsail-\(UUID().uuidString)")
        let secrets = MemorySecrets()
        let model = AccountModel(device: device, keychain: secrets, directory: dir)
        var shown: [Int] = []
        let none = Task { await model.watchUnreadTotal { shown.append($0) } }
        await none.value
        #expect(shown == [0])

        try await model.signIn(server: testServer!, email: "lee@northquay.co", password: password, totpCode: nil)
        await model.refresh()
        try await model.signIn(server: testServer!, email: "ana@northquay.co", password: password, totpCode: nil)
        await model.refresh()
        let lee = try #require(model.accounts.first { $0.user.email == "lee@northquay.co" })
        let leeUnread = try await lee.store.db.read { try Store.inboxUnreadCountRequest().fetchOne($0) ?? 0 }
        let ana = try #require(model.account)
        let anaUnread = try await ana.store.db.read { try Store.inboxUnreadCountRequest().fetchOne($0) ?? 0 }
        #expect(leeUnread > 0)

        shown = []
        let watch = Task { await model.watchUnreadTotal { shown.append($0) } }
        for _ in 0..<40 where shown.last != leeUnread + anaUnread { try await Task.sleep(for: .milliseconds(100)) }
        #expect(shown.last == leeUnread + anaUnread)
        #expect(UnreadBadge.last(in: secrets) == leeUnread + anaUnread)

        // Reading one of Lee's messages takes one off.
        let inboxId = try #require(try await lee.store.db.read { try String.fetchOne($0, sql: "SELECT id FROM mailbox WHERE role = 'inbox'") })
        let unread = try #require(try lee.store.emails(mailbox: inboxId, limit: 50).first { $0.isUnread })
        try await lee.sync.setUnread(unread, false)
        for _ in 0..<40 where shown.last != leeUnread + anaUnread - 1 { try await Task.sleep(for: .milliseconds(100)) }
        #expect(shown.last == leeUnread + anaUnread - 1)
        watch.cancel()
    }

    /// Signing the device out elsewhere makes the next request fail with
    /// 401, and the app wipes the account, its keys and its mail.
    @MainActor @Test func revokedDeviceWipesItself() async throws {
        let secrets = MemorySecrets()
        let dir = FileManager.default.temporaryDirectory.appending(path: "mailsail-\(UUID().uuidString)")
        let model = AccountModel(device: device, keychain: secrets, directory: dir)
        try await model.signIn(server: testServer!, email: "ana@northquay.co", password: password, totpCode: nil)
        await model.refresh()
        let account = try #require(model.account)
        #expect(try account.store.emailCount() > 0)
        #expect(FileManager.default.fileExists(atPath: dir.appending(path: "mail.sqlite").path))

        // Restoring after a restart finds the same account.
        let again = AccountModel(device: device, keychain: secrets, directory: dir)
        #expect(again.account?.user.email == "ana@northquay.co")

        // The web signs the device out (same effect: its key stops working).
        try await MobileAPI(server: testServer!, token: secrets.string(Keys.deviceKey)).signOut()
        await model.refresh()
        #expect(model.account == nil)
        #expect(model.signedOutReason == .revoked)
        #expect(secrets.data(Keys.deviceKey) == nil)
        #expect(secrets.data(Keys.storeKey) == nil)
        #expect(!FileManager.default.fileExists(atPath: dir.appending(path: "mail.sqlite").path))
    }
}
