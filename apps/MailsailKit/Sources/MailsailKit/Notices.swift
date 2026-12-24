import Foundation

/// When the server is not to push to this device, on the device's clock.
/// Minutes after midnight.
public struct QuietTime: Codable, Sendable, Equatable {
    public var from: Int
    public var to: Int
    public var weekends: Bool
    public var timeZone: String
}

/// One account's new-mail notifications on this device.
public struct Notices: Codable, Sendable, Equatable {
    public var on = true
    public var hours = false
    public var from = 22 * 60
    public var to = 7 * 60
    public var weekends = false

    public init() {}

    /// For the server; nil when no time is quiet.
    public func quiet(zone: String = TimeZone.current.identifier) -> QuietTime? {
        guard hours || weekends else { return nil }
        return QuietTime(from: hours ? from : 0, to: hours ? to : 0, weekends: weekends, timeZone: zone)
    }
}

extension Store {
    private static let noticesKey = "notifications"

    public func notices() -> Notices {
        guard let text = try? state(Self.noticesKey), let n = try? JSONDecoder().decode(Notices.self, from: Data(text.utf8)) else { return Notices() }
        return n
    }

    func setNotices(_ n: Notices) throws {
        let text = String(decoding: try JSONEncoder().encode(n), as: UTF8.self)
        try db.write { try setState($0, Self.noticesKey, text) }
    }
}
