import CryptoKit
import Foundation
import Security

/// Where the app keeps its secrets: the Keychain, or memory in tests.
public protocol SecretStore: Sendable {
    func data(_ key: String) -> Data?
    func set(_ data: Data, for key: String) throws
    func remove(_ key: String)
}

public enum Keys {
    public static let deviceKey = "device-key"
    public static let server = "server"
    public static let storeKey = "store-key"
    public static let pushKey = "push-key"
    public static let user = "user"
    public static let jmapURL = "jmap-url"
    public static let accounts = "accounts-v1"
    public static let activeAccount = "active-account"
    /// The app icon's unread count last shown (see UnreadBadge).
    public static let badgeCount = "badge-count"

    public static func deviceKey(for id: String) -> String { "acct.\(id).device-key" }
    public static func storeKey(for id: String) -> String { "acct.\(id).store-key" }

    static let all = [deviceKey, server, storeKey, pushKey, user, jmapURL, accounts, activeAccount, badgeCount]
}

private struct WipeAccountID: Decodable {
    var id: String
}

extension SecretStore {
    public func string(_ key: String) -> String? { data(key).flatMap { String(data: $0, encoding: .utf8) } }

    public func set(_ s: String, for key: String) throws { try set(Data(s.utf8), for: key) }

    /// Random bytes kept under a key, made on first use.
    public func secret(_ key: String, bytes: Int = 32) throws -> Data {
        if let d = data(key), d.count == bytes { return d }
        let d = SymmetricKey(size: .init(bitCount: bytes * 8)).withUnsafeBytes { Data($0) }
        try set(d, for: key)
        return d
    }

    /// The device's push key pair (made on first use).
    public func pushKey() throws -> Curve25519.KeyAgreement.PrivateKey {
        if let d = data(Keys.pushKey), let k = try? Curve25519.KeyAgreement.PrivateKey(rawRepresentation: d) { return k }
        let k = Curve25519.KeyAgreement.PrivateKey()
        try set(k.rawRepresentation, for: Keys.pushKey)
        return k
    }

    /// Forgets everything the app stored.
    public func wipe() {
        if let raw = data(Keys.accounts), let list = try? JSONDecoder().decode([WipeAccountID].self, from: raw) {
            for item in list {
                remove(Keys.deviceKey(for: item.id))
                remove(Keys.storeKey(for: item.id))
            }
        }
        for k in Keys.all { remove(k) }
    }
}

/// Secrets in memory, for tests and previews.
public final class MemorySecrets: SecretStore, @unchecked Sendable {
    var values: [String: Data] = [:]
    let lock = NSLock()

    public init() {}

    public func data(_ key: String) -> Data? { lock.withLock { values[key] } }
    public func set(_ data: Data, for key: String) throws { lock.withLock { values[key] = data } }
    public func remove(_ key: String) { _ = lock.withLock { values.removeValue(forKey: key) } }
}

/// The Keychain. Items are readable after the first unlock, so the
/// notification extension can open pushes while the phone is locked, and
/// never leave the device (no iCloud Keychain sync). Give the app and its
/// extension the same access group.
public struct Keychain: SecretStore {
    public var service: String
    public var accessGroup: String?

    public init(service: String = "app.mailsail", accessGroup: String? = nil) {
        self.service = service
        self.accessGroup = accessGroup
    }

    func query(_ key: String) -> [String: Any] {
        var q: [String: Any] = [kSecClass as String: kSecClassGenericPassword,
                                kSecAttrService as String: service,
                                kSecAttrAccount as String: key,
                                kSecUseDataProtectionKeychain as String: true]
        if let accessGroup { q[kSecAttrAccessGroup as String] = accessGroup }
        return q
    }

    public func data(_ key: String) -> Data? {
        var q = query(key)
        q[kSecReturnData as String] = true
        q[kSecMatchLimit as String] = kSecMatchLimitOne
        var out: CFTypeRef?
        guard SecItemCopyMatching(q as CFDictionary, &out) == errSecSuccess else { return nil }
        return out as? Data
    }

    public func set(_ data: Data, for key: String) throws {
        SecItemDelete(query(key) as CFDictionary)
        var q = query(key)
        q[kSecValueData as String] = data
        q[kSecAttrAccessible as String] = kSecAttrAccessibleAfterFirstUnlockThisDeviceOnly
        let status = SecItemAdd(q as CFDictionary, nil)
        guard status == errSecSuccess else { throw NSError(domain: NSOSStatusErrorDomain, code: Int(status)) }
    }

    public func remove(_ key: String) {
        SecItemDelete(query(key) as CFDictionary)
    }
}
