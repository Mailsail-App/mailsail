import Foundation

/// Any JSON value: JMAP arguments are open-ended.
public enum JSON: Codable, Sendable, Equatable, ExpressibleByDictionaryLiteral, ExpressibleByArrayLiteral,
    ExpressibleByStringLiteral, ExpressibleByIntegerLiteral, ExpressibleByBooleanLiteral, ExpressibleByNilLiteral {
    case null
    case bool(Bool)
    case number(Double)
    case string(String)
    case array([JSON])
    case object([String: JSON])

    public init(dictionaryLiteral elements: (String, JSON)...) { self = .object(Dictionary(uniqueKeysWithValues: elements)) }
    public init(arrayLiteral elements: JSON...) { self = .array(elements) }
    public init(stringLiteral value: String) { self = .string(value) }
    public init(integerLiteral value: Int) { self = .number(Double(value)) }
    public init(booleanLiteral value: Bool) { self = .bool(value) }
    public init(nilLiteral: ()) { self = .null }

    public init(from decoder: Decoder) throws {
        let c = try decoder.singleValueContainer()
        if c.decodeNil() { self = .null }
        else if let b = try? c.decode(Bool.self) { self = .bool(b) }
        else if let n = try? c.decode(Double.self) { self = .number(n) }
        else if let s = try? c.decode(String.self) { self = .string(s) }
        else if let a = try? c.decode([JSON].self) { self = .array(a) }
        else { self = .object(try c.decode([String: JSON].self)) }
    }

    public func encode(to encoder: Encoder) throws {
        var c = encoder.singleValueContainer()
        switch self {
        case .null: try c.encodeNil()
        case .bool(let b): try c.encode(b)
        case .number(let n): try c.encode(n)
        case .string(let s): try c.encode(s)
        case .array(let a): try c.encode(a)
        case .object(let o): try c.encode(o)
        }
    }

    public subscript(key: String) -> JSON? {
        if case .object(let o) = self { return o[key] }
        return nil
    }

    public var string: String? { if case .string(let s) = self { s } else { nil } }
    public var array: [JSON]? { if case .array(let a) = self { a } else { nil } }
    public var bool: Bool? { if case .bool(let b) = self { b } else { nil } }
    public var int: Int? { if case .number(let n) = self { Int(n) } else { nil } }

    /// Encodes a Codable value as JSON.
    public static func from(_ value: some Encodable) throws -> JSON {
        try JSONDecoder().decode(JSON.self, from: JSONEncoder().encode(value))
    }

    /// Decodes JSON into a Codable value (JMAP's camelCase keys).
    public func decode<T: Decodable>(_: T.Type = T.self) throws -> T {
        let d = JSONDecoder()
        d.dateDecodingStrategy = .custom { decoder in
            let s = try decoder.singleValueContainer().decode(String.self)
            if let date = Coding.parseDate(s) { return date }
            throw DecodingError.dataCorrupted(.init(codingPath: decoder.codingPath, debugDescription: "not a date: \(s)"))
        }
        return try d.decode(T.self, from: JSONEncoder().encode(self))
    }
}

public struct JMAPSession: Decodable, Sendable {
    public struct Account: Decodable, Sendable {
        public var name: String
        public var isPersonal: Bool
        public var isReadOnly: Bool
    }

    public var apiUrl: URL
    public var downloadUrl: String
    public var uploadUrl: String
    public var accounts: [String: Account]
    public var primaryAccounts: [String: String]
    public var username: String
    public var state: String

    public var primaryMailAccount: String? { primaryAccounts[JMAPClient.capMail] }
}

/// A method error (RFC 8620 §3.6.2), or a request-level problem.
public struct JMAPError: Error, Equatable, LocalizedError {
    public var type: String
    public var description: String?
    public var errorDescription: String? { description ?? type }
}

/// One method call and its answer.
public struct Invocation: Sendable {
    public var name: String
    public var arguments: JSON
    public var id: String

    public init(_ name: String, _ arguments: JSON, id: String) {
        self.name = name
        self.arguments = arguments
        self.id = id
    }
}

/// Talks JMAP (RFC 8620, 8621) with a device key.
public final class JMAPClient: Sendable {
    public static let capCore = "urn:ietf:params:jmap:core"
    public static let capMail = "urn:ietf:params:jmap:mail"
    public static let capSubmission = "urn:ietf:params:jmap:submission"
    public static let capVacation = "urn:ietf:params:jmap:vacationresponse"

    public let sessionURL: URL
    let token: String
    let http: URLSession

    public init(sessionURL: URL, token: String, http: URLSession = .shared) {
        self.sessionURL = sessionURL
        self.token = token
        self.http = http
    }

    public func session() async throws -> JMAPSession {
        var req = URLRequest(url: sessionURL)
        req.setValue("Bearer \(token)", forHTTPHeaderField: "Authorization")
        let (data, res) = try await http.data(for: req)
        try check(res, data)
        return try JSONDecoder().decode(JMAPSession.self, from: data)
    }

    /// Sends calls in one request; answers come back by call id. A method
    /// error answers its call with an "error" invocation.
    public func call(_ session: JMAPSession, _ calls: [Invocation]) async throws -> [String: Invocation] {
        var using = [Self.capCore, Self.capMail, Self.capSubmission]
        if calls.contains(where: { $0.name.hasPrefix("VacationResponse/") }) { using.append(Self.capVacation) }
        let body: JSON = [
            "using": .array(using.map { .string($0) }),
            "methodCalls": .array(calls.map { [.string($0.name), $0.arguments, .string($0.id)] }),
        ]
        var req = URLRequest(url: session.apiUrl)
        req.httpMethod = "POST"
        req.timeoutInterval = 60
        req.setValue("Bearer \(token)", forHTTPHeaderField: "Authorization")
        req.setValue("application/json", forHTTPHeaderField: "Content-Type")
        req.httpBody = try JSONEncoder().encode(body)
        let (data, res) = try await http.data(for: req)
        try check(res, data)
        let out = try JSONDecoder().decode(JSON.self, from: data)
        var answers: [String: Invocation] = [:]
        for r in out["methodResponses"]?.array ?? [] {
            guard let a = r.array, a.count == 3, let name = a[0].string, let id = a[2].string else { continue }
            answers[id] = Invocation(name, a[1], id: id)
        }
        return answers
    }

    /// Uploads a file (RFC 8620 §6.1) to the session's upload URL, on the
    /// user's own server. Returns its blobId.
    public func upload(_ session: JMAPSession, accountId: String, data: Data, type: String) async throws -> String {
        let enc = accountId.addingPercentEncoding(withAllowedCharacters: .alphanumerics.union(CharacterSet(charactersIn: "-._~"))) ?? ""
        guard let url = URL(string: session.uploadUrl.replacingOccurrences(of: "{accountId}", with: enc), relativeTo: sessionURL)?.absoluteURL else {
            throw JMAPError(type: "invalidResponse", description: "Bad upload URL")
        }
        var req = URLRequest(url: url)
        req.httpMethod = "POST"
        req.timeoutInterval = 300
        req.setValue("Bearer \(token)", forHTTPHeaderField: "Authorization")
        req.setValue(type.isEmpty ? "application/octet-stream" : type, forHTTPHeaderField: "Content-Type")
        let (out, res) = try await http.upload(for: req, from: data)
        try check(res, out)
        guard let blobId = try JSONDecoder().decode(JSON.self, from: out)["blobId"]?.string else {
            throw JMAPError(type: "invalidResponse", description: "The upload has no blobId")
        }
        return blobId
    }

    /// Downloads a blob (RFC 8620 §6.2) from the session's download URL,
    /// which is on the user's own server.
    public func download(_ session: JMAPSession, accountId: String, blobId: String, name: String, type: String) async throws -> Data {
        func enc(_ s: String) -> String { s.addingPercentEncoding(withAllowedCharacters: .alphanumerics.union(CharacterSet(charactersIn: "-._~"))) ?? "" }
        let s = session.downloadUrl
            .replacingOccurrences(of: "{accountId}", with: enc(accountId))
            .replacingOccurrences(of: "{blobId}", with: enc(blobId))
            .replacingOccurrences(of: "{name}", with: enc(name.isEmpty ? "file" : name))
            .replacingOccurrences(of: "{type}", with: enc(type))
        guard let url = URL(string: s, relativeTo: sessionURL)?.absoluteURL else {
            throw JMAPError(type: "invalidResponse", description: "Bad download URL")
        }
        var req = URLRequest(url: url)
        req.timeoutInterval = 60
        req.setValue("Bearer \(token)", forHTTPHeaderField: "Authorization")
        let (data, res) = try await http.data(for: req)
        try check(res, data)
        return data
    }

    /// Fetches a sender picture (an email's `avatar`, a path on the user's
    /// own server). nil when the server has none (404).
    public func avatar(_ path: String) async throws -> Data? {
        guard path.hasPrefix("/jmap/avatar/"), let url = URL(string: path, relativeTo: sessionURL)?.absoluteURL,
              url.host == sessionURL.host, url.port == sessionURL.port, url.scheme == sessionURL.scheme else {
            throw JMAPError(type: "invalidResponse", description: "Bad avatar URL")
        }
        var req = URLRequest(url: url)
        req.timeoutInterval = 30
        req.setValue("Bearer \(token)", forHTTPHeaderField: "Authorization")
        let (data, res) = try await http.data(for: req)
        if (res as? HTTPURLResponse)?.statusCode == 404 { return nil }
        try check(res, data)
        return data
    }

    /// The arguments of a call's answer, or its error.
    public func result(_ answers: [String: Invocation], _ id: String) throws -> JSON {
        guard let a = answers[id] else { throw JMAPError(type: "missingResponse", description: "No answer to \(id)") }
        if a.name == "error" {
            throw JMAPError(type: a.arguments["type"]?.string ?? "serverFail", description: a.arguments["description"]?.string)
        }
        return a.arguments
    }

    func check(_ res: URLResponse, _ data: Data) throws {
        let status = (res as? HTTPURLResponse)?.statusCode ?? 0
        if !(200..<300).contains(status) { throw APIError.from(status: status, data: data) }
    }
}
