import CryptoKit
import Foundation

/// An account the share sheet can send from.
public struct ShareLogin: Identifiable, Hashable, Sendable {
    public let id: String
    public let email: String

    /// The accounts signed in to the app, the one last shown first.
    public static func all(in secrets: any SecretStore) -> [ShareLogin] {
        let active = secrets.string(Keys.activeAccount)
        let list = stored(in: secrets).map { ShareLogin(id: $0.id, email: $0.user.email) }
        return list.filter { $0.id == active } + list.filter { $0.id != active }
    }

    static func stored(in secrets: any SecretStore) -> [StoredAccount] {
        secrets.data(Keys.accounts).flatMap { try? JSONDecoder().decode([StoredAccount].self, from: $0) } ?? []
    }
}

/// Sends one message from the share extension. The extension cannot open
/// the app's store, so it works in an encrypted one of its own that is
/// deleted when the sheet closes.
@MainActor
public final class ShareSender {
    private let account: Account
    private let directory: URL
    /// What was last tried: the same message again must not go out twice.
    private var tried: (content: [String], id: String)?

    public init(_ login: ShareLogin, secrets: any SecretStore, http: URLSession = .shared) throws {
        guard let saved = ShareLogin.stored(in: secrets).first(where: { $0.id == login.id }),
              let token = secrets.string(Keys.deviceKey(for: saved.id)) ?? (saved.legacyStore ? secrets.string(Keys.deviceKey) : nil)
        else { throw URLError(.userAuthenticationRequired) }
        directory = Self.folder.appending(path: UUID().uuidString)
        try FileManager.default.createDirectory(at: directory, withIntermediateDirectories: true)
        let store = try Store(url: directory.appending(path: "mail.sqlite"), key: SymmetricKey(size: .bits256).withUnsafeBytes { Data($0) })
        let client = JMAPClient(sessionURL: saved.jmapURL, token: token, http: http)
        account = Account(id: saved.id, server: saved.server, jmapURL: saved.jmapURL, user: saved.user,
                          api: MobileAPI(server: saved.server, token: token, http: http),
                          store: store, sync: Sync(client: client, store: store), avatars: AvatarLoader(client: client), legacyStore: false)
    }

    private static var folder: URL { FileManager.default.temporaryDirectory.appending(path: "share") }

    /// Deletes what a sheet left behind that the system closed.
    public static func cleanUp() {
        let old = Date(timeIntervalSinceNow: -86400)
        for url in (try? FileManager.default.contentsOfDirectory(at: folder, includingPropertiesForKeys: [.creationDateKey])) ?? [] {
            if let made = try? url.resourceValues(forKeys: [.creationDateKey]).creationDate, made < old { try? FileManager.default.removeItem(at: url) }
        }
    }

    public func close() {
        try? account.store.db.close()
        try? FileManager.default.removeItem(at: directory)
    }

    /// The user's contacts that match what is being typed.
    public func suggest(_ text: String) async -> [Address] { (try? await account.api.suggest(text)) ?? [] }

    /// Returns once the server has taken the message.
    public func send(to: [Address], subject: String, text: String, files: [OutboxAttachment]) async throws {
        guard let mailbox = try await account.sync.currentSession().primaryMailAccount else { throw URLError(.userAuthenticationRequired) }
        if try account.store.mailboxes(account: mailbox).isEmpty { try await account.sync.refreshMailboxes(account: mailbox) }
        if try account.store.state("identity:\(mailbox)") == nil { try await account.sync.refreshIdentities() }
        let content = to.map(\.email) + [subject, text] + files.map(\.id)
        let id = tried?.content == content ? tried?.id ?? UUID().uuidString.lowercased() : UUID().uuidString.lowercased()
        tried = (content, id)
        let typed = RichText(plain: text) + account.store.richSignature(account: mailbox)
        let item = OutboxItem(id: id, account: mailbox, to: to, cc: [], bcc: [], subject: subject, body: ComposeBody.text(typed),
                              bodyHTML: ComposeBody.html(typed), inReplyTo: nil, replyEmailId: nil, draftEmailId: nil, compose: nil)
        try account.store.queue(item, attachments: files)
        try await account.sync.send(item)
    }
}
