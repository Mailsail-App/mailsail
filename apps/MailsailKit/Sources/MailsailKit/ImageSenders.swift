import Foundation
import GRDB

/// Senders whose remote images are shown without asking, kept in the
/// encrypted store of the account they write to.
extension Store {
    private static let imagesFrom = "images:"

    private static func key(_ address: String) -> String { imagesFrom + address.trimmingCharacters(in: .whitespaces).lowercased() }

    /// Not in Junk, where a sender's name proves the least.
    public func showsImages(of email: Email) -> Bool {
        guard let from = email.fromEmail, !from.isEmpty, (try? state(Self.key(from))) != nil else { return false }
        let junk = ((try? mailboxes(account: email.accountId)) ?? []).filter { $0.role == "junk" }.map(\.id)
        return !email.mailboxIds.contains(where: junk.contains)
    }

    public func setShowsImages(from address: String, _ on: Bool) throws {
        try db.write { try setState($0, Self.key(address), on ? "1" : nil) }
    }

    public func imageSenders() throws -> [String] {
        try db.read {
            try String.fetchAll($0, sql: "SELECT substr(key, ?) FROM syncState WHERE key LIKE ? ORDER BY key",
                                arguments: [Self.imagesFrom.count + 1, Self.imagesFrom + "%"])
        }
    }
}
