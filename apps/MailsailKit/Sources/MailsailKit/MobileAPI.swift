import Foundation

/// What a server says about itself before anyone signs in.
public struct ServerInfo: Codable, Sendable, Equatable {
    public var name: String
    public var version: String
    public var jmapUrl: URL
    public var pushRelays: [URL]
}

/// Describes this device to the server; shown under Security in the web app.
public struct DeviceInput: Codable, Sendable, Equatable {
    public var name: String
    /// ios, android or macos.
    public var platform: String
    public var model: String
    public var appVersion: String

    public init(name: String, platform: String, model: String, appVersion: String) {
        self.name = name
        self.platform = platform
        self.model = model
        self.appVersion = appVersion
    }
}

public struct Device: Codable, Sendable, Equatable {
    public var id: String
    public var name: String
    public var platform: String
    public var push: Bool
}

public struct User: Codable, Sendable, Equatable {
    public var id: String
    public var email: String
    public var displayName: String?
    public var role: String?
}

/// The answer to a sign-in: the device key is shown only this once.
public struct SignIn: Codable, Sendable {
    public var token: String
    public var device: Device
    public var user: User
    public var jmapUrl: URL
}

public struct Workspace: Codable, Sendable, Equatable {
    public var id: String
    public var name: String
}

public struct Me: Codable, Sendable, Equatable {
    public var user: User
    public var workspace: Workspace?
    public var deviceId: String
}

/// A push registration as the server stores it.
public struct PushRegistration: Codable, Sendable, Equatable {
    public var platform: String
    /// The handle the relay sealed the device token into.
    public var token: String
    public var relayURL: URL
    /// The device's X25519 public key, base64.
    public var publicKey: String
    public var environment: String
    /// Left out when nil: servers from before quiet hours do not know it.
    public var quiet: QuietTime?

    public init(platform: String, token: String, relayURL: URL, publicKey: String, environment: String, quiet: QuietTime? = nil) {
        self.platform = platform
        self.token = token
        self.relayURL = relayURL
        self.publicKey = publicKey
        self.environment = environment
        self.quiet = quiet
    }
}

/// An error the server or relay returned.
public struct RemoteLabel: Codable, Sendable, Equatable {
    public var id: String
    public var name: String
    public var keyword: String
    public var color: String
    public var unread: Int
}

public struct APIError: Error, Equatable, LocalizedError {
    public var status: Int
    public var code: String
    public var message: String

    public init(status: Int, code: String, message: String) {
        self.status = status
        self.code = code
        self.message = message
    }

    /// The device was signed out (from the web, or the account is gone):
    /// the app must wipe what it stored.
    public var isSignedOut: Bool { status == 401 && (code == "device_signed_out" || code == "unauthorized") }
    public var errorDescription: String? { message }
}

enum Coding {
    static let decoder: JSONDecoder = {
        let d = JSONDecoder()
        d.keyDecodingStrategy = .convertFromSnakeCase
        d.dateDecodingStrategy = .custom { decoder in
            let s = try decoder.singleValueContainer().decode(String.self)
            if let date = parseDate(s) { return date }
            throw DecodingError.dataCorrupted(.init(codingPath: decoder.codingPath, debugDescription: "not a date: \(s)"))
        }
        return d
    }()

    static let encoder: JSONEncoder = {
        let e = JSONEncoder()
        e.keyEncodingStrategy = .convertToSnakeCase
        e.dateEncodingStrategy = .iso8601
        return e
    }()

    static func parseDate(_ s: String) -> Date? {
        let withFraction = Date.ISO8601FormatStyle(includingFractionalSeconds: true)
        return (try? withFraction.parse(s)) ?? (try? Date.ISO8601FormatStyle().parse(s))
    }
}

/// The server's API for apps (`/api/mobile/v1`). Everything else goes
/// through JMAP.
public final class MobileAPI: Sendable {
    public let server: URL
    let token: String?
    let http: URLSession

    public init(server: URL, token: String? = nil, http: URLSession = .shared) {
        self.server = server
        self.token = token
        self.http = http
    }

    public func authorized(_ token: String) -> MobileAPI { MobileAPI(server: server, token: token, http: http) }

    public func info() async throws -> ServerInfo { try await send("GET", "/info") }

    public func login(email: String, password: String, totpCode: String?, device: DeviceInput) async throws -> SignIn {
        struct Body: Encodable { var email, password: String; var totpCode: String?; var device: DeviceInput }
        return try await send("POST", "/login", Body(email: email, password: password, totpCode: totpCode, device: device))
    }

    public func pair(code: String, device: DeviceInput) async throws -> SignIn {
        struct Body: Encodable { var code: String; var device: DeviceInput }
        return try await send("POST", "/pair", Body(code: code, device: device))
    }

    public func me() async throws -> Me { try await send("GET", "/me") }

    /// Signs this device out: its key stops working and its push
    /// registration goes with it.
    public func signOut() async throws { let _: Empty = try await send("DELETE", "/device") }

    public func registerPush(_ r: PushRegistration) async throws { let _: Empty = try await send("PUT", "/push", r) }

    public func unregisterPush() async throws { let _: Empty = try await send("DELETE", "/push") }

    /// Deletes the signed-in user and their personal mailboxes.
    public func deleteAccount(password: String) async throws {
        struct Body: Encodable { var password: String }
        let _: Empty = try await send("POST", "/account/delete", Body(password: password))
    }

    /// A mailbox's labels (`id` is its JMAP account id).
    public func labels(mailbox: String) async throws -> [RemoteLabel] { try await send("GET", "/mailboxes/\(mailbox)/labels") }

    public func createLabel(mailbox: String, name: String, color: String = "gray") async throws -> RemoteLabel {
        struct Body: Encodable { var name, color: String }
        return try await send("POST", "/mailboxes/\(mailbox)/labels", Body(name: name, color: color))
    }

    struct Empty: Decodable {}

    func send<T: Decodable>(_ method: String, _ path: String, _ body: (some Encodable)? = Optional<Int>.none, query: [URLQueryItem] = []) async throws -> T {
        var url = server.appending(path: "api/mobile/v1" + path)
        if !query.isEmpty { url.append(queryItems: query) }
        var req = URLRequest(url: url)
        req.httpMethod = method
        req.timeoutInterval = 30
        if let token { req.setValue("Bearer \(token)", forHTTPHeaderField: "Authorization") }
        if let body {
            req.setValue("application/json", forHTTPHeaderField: "Content-Type")
            req.httpBody = try Coding.encoder.encode(body)
        }
        let (data, res) = try await http.data(for: req)
        let status = (res as? HTTPURLResponse)?.statusCode ?? 0
        guard (200..<300).contains(status) else { throw APIError.from(status: status, data: data) }
        if T.self == Empty.self || data.isEmpty || status == 204 {
            if let empty = Empty() as? T { return empty }
        }
        return try Coding.decoder.decode(T.self, from: data)
    }
}

extension APIError {
    static func from(status: Int, data: Data) -> APIError {
        struct Wrapper: Decodable { struct E: Decodable { var code: String; var message: String? }; var error: E }
        if let w = try? JSONDecoder().decode(Wrapper.self, from: data) {
            return APIError(status: status, code: w.error.code, message: w.error.message ?? w.error.code)
        }
        let code = status == 401 ? "unauthorized" : "http_\(status)"
        return APIError(status: status, code: code, message: HTTPURLResponse.localizedString(forStatusCode: status))
    }
}
