import Foundation

/// Loads sender pictures (an email's `avatar`) for one signed-in account,
/// with its device key, and keeps them in memory. A picture the server does
/// not have, or that fails to load, is remembered as missing for a while,
/// so the app draws initials without asking again for every message.
@MainActor
public final class AvatarLoader {
    let fetch: @Sendable (String) async throws -> Data?
    let now: () -> Date
    private var images: [String: Data] = [:]
    private var missing: [String: Date] = [:]
    private var loading: [String: Task<Data?, Never>] = [:]

    static let maxImages = 300
    static let missingFor: TimeInterval = 3600

    public convenience init(client: JMAPClient) {
        self.init(fetch: { try await client.avatar($0) })
    }

    init(fetch: @escaping @Sendable (String) async throws -> Data?, now: @escaping () -> Date = { Date() }) {
        self.fetch = fetch
        self.now = now
    }

    /// Forgets the pictures in memory; they load again when shown.
    public func clear() {
        images = [:]
        missing = [:]
    }

    /// The picture already in memory, if any (for drawing without a flash).
    public func cached(_ path: String) -> Data? { images[path] }

    /// The picture at path, or nil to draw initials.
    public func image(_ path: String) async -> Data? {
        if let data = images[path] { return data }
        if let until = missing[path], until > now() { return nil }
        if let task = loading[path] { return await task.value }
        let fetch = self.fetch
        let task = Task<Data?, Never> { try? await fetch(path) }
        loading[path] = task
        let data = await task.value
        loading[path] = nil
        if let data, !data.isEmpty {
            if images.count >= Self.maxImages { images.removeAll(keepingCapacity: true) }
            images[path] = data
        } else {
            if missing.count >= Self.maxImages * 4 { missing.removeAll(keepingCapacity: true) }
            missing[path] = now().addingTimeInterval(Self.missingFor)
        }
        return data
    }
}
