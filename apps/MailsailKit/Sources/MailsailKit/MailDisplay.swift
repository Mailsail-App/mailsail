import Foundation

/// How a message's date shows in a list or on its card.
public enum MailDateStyle: Equatable, Sendable {
    /// Today: the time.
    case time
    /// This year: month and day.
    case monthDay
    /// An earlier (or later) year: with the year, so "Oct 15" is not taken for this October.
    case withYear

    public static func of(_ date: Date, now: Date = Date(), calendar: Calendar = .current) -> MailDateStyle {
        if calendar.isDate(date, inSameDayAs: now) { return .time }
        return calendar.component(.year, from: date) == calendar.component(.year, from: now) ? .monthDay : .withYear
    }
}

public enum AddressText {
    /// An address that may wrap after "@" and "." but nowhere else: not at a
    /// hyphen of its own, and not hyphenated, either of which would read as
    /// part of the address.
    public static func breakable(_ address: String) -> String {
        address
            .replacingOccurrences(of: "-", with: "\u{2011}")
            .replacingOccurrences(of: "@", with: "@\u{200B}")
            .replacingOccurrences(of: ".", with: ".\u{200B}")
    }
}

extension Store {
    /// The address mail written in a mailbox goes out from: the mailbox's
    /// identity, which sending uses (`Outbox`). Before it is known, the
    /// mailbox's own address when its name is one, else `fallback` (the
    /// signed-in user's).
    public func senderAddress(account: String, mailboxName: String?, fallback: String) -> String {
        Self.senderAddress(identity: (try? state("identityEmail:\(account)")) ?? nil, mailboxName: mailboxName, fallback: fallback)
    }

    static func senderAddress(identity: String?, mailboxName: String?, fallback: String) -> String {
        if let identity, !identity.trimmingCharacters(in: .whitespaces).isEmpty { return identity }
        if let name = mailboxName?.trimmingCharacters(in: .whitespaces), name.contains("@") { return name }
        return fallback
    }
}
