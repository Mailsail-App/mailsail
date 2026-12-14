import Foundation
import Testing

@testable import MailsailKit

/// Counts fetches; answers from a fixed table.
final class FakeAvatars: @unchecked Sendable {
    private let lock = NSLock()
    private var counts: [String: Int] = [:]
    let answers: [String: Data]

    init(_ answers: [String: Data]) { self.answers = answers }

    func fetch(_ path: String) async throws -> Data? {
        lock.withLock { counts[path, default: 0] += 1 }
        if path.contains("broken") { throw URLError(.badServerResponse) }
        return answers[path]
    }

    func count(_ path: String) -> Int { lock.withLock { counts[path] ?? 0 } }
}

@MainActor
@Suite struct AvatarTests {
    @Test func cachesPicturesAndMisses() async {
        let pic = Data([1, 2, 3])
        let fake = FakeAvatars(["/jmap/avatar/contact/1": pic])
        var clock = Date(timeIntervalSince1970: 0)
        let loader = AvatarLoader(fetch: { try await fake.fetch($0) }, now: { clock })

        #expect(loader.cached("/jmap/avatar/contact/1") == nil)
        #expect(await loader.image("/jmap/avatar/contact/1") == pic)
        #expect(await loader.image("/jmap/avatar/contact/1") == pic)
        #expect(loader.cached("/jmap/avatar/contact/1") == pic)
        #expect(fake.count("/jmap/avatar/contact/1") == 1)

        // A miss or a failure is not asked for again for an hour.
        #expect(await loader.image("/jmap/avatar/bimi/none.example") == nil)
        #expect(await loader.image("/jmap/avatar/bimi/broken.example") == nil)
        #expect(await loader.image("/jmap/avatar/bimi/none.example") == nil)
        #expect(await loader.image("/jmap/avatar/bimi/broken.example") == nil)
        #expect(fake.count("/jmap/avatar/bimi/none.example") == 1)
        #expect(fake.count("/jmap/avatar/bimi/broken.example") == 1)
        clock = clock.addingTimeInterval(AvatarLoader.missingFor + 1)
        _ = await loader.image("/jmap/avatar/bimi/none.example")
        #expect(fake.count("/jmap/avatar/bimi/none.example") == 2)
    }

    @Test func refusesOtherHosts() async throws {
        let client = JMAPClient(sessionURL: URL(string: "https://mail.example.com/.well-known/jmap")!, token: "t")
        for bad in ["https://evil.example/jmap/avatar/contact/1", "//evil.example/jmap/avatar/contact/1", "/jmap/download/x"] {
            await #expect(throws: JMAPError.self) { _ = try await client.avatar(bad) }
        }
    }

    @Test func syncReadsAvatar() throws {
        let json: JSON = ["id": "m1", "receivedAt": "2026-12-10T09:30:00Z", "avatar": "/jmap/avatar/bimi/shop.example?s=x"]
        #expect(try Sync.email(json, account: "a").avatar == "/jmap/avatar/bimi/shop.example?s=x")
        let none: JSON = ["id": "m2", "receivedAt": "2026-12-10T09:30:00Z", "avatar": nil]
        #expect(try Sync.email(none, account: "a").avatar == nil)
    }

    @Test func storeKeepsAvatar() throws {
        let url = FileManager.default.temporaryDirectory.appending(path: "mailsail-\(UUID().uuidString)/mail.sqlite")
        let store = try Store(url: url, key: Data(repeating: 7, count: 32))
        var e = Email(id: "1", accountId: "a", threadId: "1", receivedAt: Date(), fromName: nil, fromEmail: "news@shop.example",
                      to: [], cc: [], subject: "", preview: "", hasAttachment: false, isUnread: true, isFlagged: false,
                      mailboxIds: ["inbox"], bodyText: nil, bodyHTML: nil)
        e.avatar = "/jmap/avatar/bimi/shop.example?s=x"
        try store.db.write { db in try store.save(db, [e]) }
        let back = try store.db.read { db in try Email.fetchOne(db, key: "1") }
        #expect(back?.avatar == e.avatar)
    }
}
