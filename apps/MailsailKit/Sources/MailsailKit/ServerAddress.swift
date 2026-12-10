import Foundation

/// Turns what someone types ("mail.example.com") into a server URL.
public enum ServerAddress {
    public enum Problem: Error, Equatable, LocalizedError {
        case empty
        case invalid
        /// Plain HTTP is allowed only to this machine (for development).
        case insecure

        public var errorDescription: String? {
            switch self {
            case .empty: String(localized: "Enter your server's address.", bundle: .module)
            case .invalid: String(localized: "That is not a server address.", bundle: .module)
            case .insecure: String(localized: "The server must use HTTPS.", bundle: .module)
            }
        }
    }

    public static func parse(_ text: String) throws(Problem) -> URL {
        var s = text.trimmingCharacters(in: .whitespacesAndNewlines)
        if s.isEmpty { throw .empty }
        if !s.contains("://") { s = "https://" + s }
        guard var c = URLComponents(string: s), let host = c.host, !host.isEmpty, !host.contains(" ") else { throw .invalid }
        c.scheme = c.scheme?.lowercased()
        c.host = host.lowercased()
        switch c.scheme {
        case "https": break
        case "http" where isLoopback(host): break
        case "http": throw .insecure
        default: throw .invalid
        }
        c.path = ""
        c.query = nil
        c.fragment = nil
        c.user = nil
        c.password = nil
        guard let url = c.url else { throw .invalid }
        return url
    }

    static func isLoopback(_ host: String) -> Bool {
        ["localhost", "127.0.0.1", "::1", "[::1]"].contains(host.lowercased())
    }
}

/// The link in the web app's QR code: mailsail://pair?code=…&server=…
public struct PairingLink: Equatable, Sendable {
    public var server: URL
    public var code: String

    public init?(_ url: URL) {
        guard url.scheme == "mailsail", url.host() == "pair",
              let items = URLComponents(url: url, resolvingAgainstBaseURL: false)?.queryItems,
              let code = items.first(where: { $0.name == "code" })?.value, !code.isEmpty,
              let server = items.first(where: { $0.name == "server" })?.value,
              let parsed = try? ServerAddress.parse(server)
        else { return nil }
        self.server = parsed
        self.code = code
    }
}
