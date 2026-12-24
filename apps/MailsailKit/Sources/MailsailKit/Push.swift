import CryptoKit
import Foundation

/// The decrypted contents of a new-mail push.
public struct PushPreview: Codable, Sendable, Equatable {
    public var v: Int
    public var accountId: String
    public var emailId: String
    public var threadId: String
    public var fromName: String
    public var fromEmail: String
    public var subject: String
    public var preview: String
    public var receivedAt: Date
    /// Whom it is for, and the sender's picture on their server; not from older servers.
    public var userId: String?
    public var avatar: String?

    public var sender: String { fromName.isEmpty ? fromEmail : fromName }
}

/// Push previews are sealed on the server to this device's X25519 key with
/// HPKE (RFC 9180: DHKEM(X25519, HKDF-SHA256), HKDF-SHA256,
/// ChaCha20-Poly1305). The relay, Apple and Google carry only ciphertext.
public enum PushCrypto {
    public static let info = Data("mailsail push v1".utf8)
    static let suite = HPKE.Ciphersuite(kem: .Curve25519_HKDF_SHA256, kdf: .HKDF_SHA256, aead: .chaChaPoly)

    public enum Problem: Error { case notBase64, tooShort }

    /// Opens a payload: base64 of the encapsulated key (32 bytes) followed
    /// by the ciphertext.
    public static func open(_ payload: String, key: Curve25519.KeyAgreement.PrivateKey) throws -> PushPreview {
        guard let data = Data(base64Encoded: payload) else { throw Problem.notBase64 }
        guard data.count > 32 else { throw Problem.tooShort }
        var recipient = try HPKE.Recipient(privateKey: key, ciphersuite: suite, info: info, encapsulatedKey: data.prefix(32))
        let plain = try recipient.open(data.dropFirst(32))
        return try Coding.decoder.decode(PushPreview.self, from: plain)
    }

    /// Seals a payload as the server does (for tests and previews).
    public static func seal(_ preview: PushPreview, to key: Curve25519.KeyAgreement.PublicKey) throws -> String {
        var sender = try HPKE.Sender(recipientKey: key, ciphersuite: suite, info: info)
        let ct = try sender.seal(try Coding.encoder.encode(preview))
        return (sender.encapsulatedKey + ct).base64EncodedString()
    }
}

/// The relay the official apps register with (pushrelay/).
public struct RelayClient: Sendable {
    public var url: URL
    let http: URLSession

    public init(url: URL, http: URLSession = .shared) {
        self.url = url
        self.http = http
    }

    struct Answer: Decodable { var handle: String; var platform: String }

    /// Seals a device token into a handle only the relay can open.
    public func register(app: String, token: String, environment: String) async throws -> (handle: String, platform: String) {
        var req = URLRequest(url: url.appending(path: "v1/register"))
        req.httpMethod = "POST"
        req.setValue("application/json", forHTTPHeaderField: "Content-Type")
        req.httpBody = try JSONEncoder().encode(["app": app, "token": token, "environment": environment])
        let (data, res) = try await http.data(for: req)
        let status = (res as? HTTPURLResponse)?.statusCode ?? 0
        guard status == 200 else { throw APIError.from(status: status, data: data) }
        let a = try JSONDecoder().decode(Answer.self, from: data)
        return (a.handle, a.platform)
    }
}

/// What a new-mail notification shows, from an APNs payload's userInfo.
/// The Notification Service Extension uses this; nil means show the
/// stand-in text the push arrived with.
public struct PushNotificationContent: Equatable, Sendable {
    /// The notification category whose buttons the app defines.
    public static let category = "mail"

    public var title: String
    public var subtitle: String
    public var body: String
    public var threadIdentifier: String
    public var userInfo: [String: String]
    public var fromEmail: String
    /// The user it is for, and where on their server the sender's picture is.
    var login: String?
    var avatar: String?

    public init?(userInfo: [AnyHashable: Any], secrets: any SecretStore) {
        guard let sealed = userInfo["m"] as? String,
              let raw = secrets.data(Keys.pushKey),
              let key = try? Curve25519.KeyAgreement.PrivateKey(rawRepresentation: raw),
              let p = try? PushCrypto.open(sealed, key: key)
        else { return nil }
        title = p.sender
        subtitle = p.subject
        body = p.preview
        threadIdentifier = p.threadId
        fromEmail = p.fromEmail
        login = p.userId
        avatar = p.avatar
        self.userInfo = ["emailId": p.emailId, "accountId": p.accountId]
    }
}
