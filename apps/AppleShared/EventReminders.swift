import MailsailKit
import SwiftUI
import UserNotifications

/// An event to show in the calendar, from a tapped reminder.
struct CalendarLink: Equatable {
    let id = UUID()
    /// The signed-in account it belongs to.
    var account: String
    /// Nil when it is no longer known: the calendar opens on today.
    var event: CalendarEvent?
}

/// Notifies of events before they start. The device schedules these itself
/// from the events it has read, so they come without a network and the
/// server and Apple's push service have no part in them.
@MainActor
final class EventReminders {
    static let key = "eventReminders"
    static var isOn: Bool { UserDefaults.standard.object(forKey: key) as? Bool ?? true }
    private(set) static weak var shared: EventReminders?

    private static let prefix = "event:"
    /// The system keeps 64 for an app.
    private static let limit = 60
    private let model: AccountModel
    /// When each account's events were last read.
    private var read: [String: Date] = [:]

    init(model: AccountModel) {
        self.model = model
        Self.shared = self
    }

    /// Schedules what is known, and again whenever an account is added or removed.
    func start() {
        withObservationTracking {
            _ = model.accounts.map(\.id)
        } onChange: { [weak self] in
            Task { @MainActor in self?.start() }
        }
        Task { await refresh() }
    }

    /// Reads the coming events, unless that was just done, and schedules
    /// their reminders. What was read before stays when the server cannot be
    /// reached.
    func refresh(now: Bool = false) async {
        if Self.isOn {
            for a in model.accounts where now || Date().timeIntervalSince(read[a.id] ?? .distantPast) > 600 {
                do {
                    try await a.readRemindedEvents()
                    read[a.id] = Date()
                } catch {
                    // An older server, or none: the next refresh tries again.
                }
            }
        }
        await schedule()
    }

    private func schedule() async {
        let center = UNUserNotificationCenter.current()
        // Answers on a thread of its own.
        let all = await withCheckedContinuation { answer in
            center.getPendingNotificationRequests { @Sendable list in answer.resume(returning: list.map(\.identifier)) }
        }
        let waiting = all.filter { $0.hasPrefix(Self.prefix) }
        let coming = !Self.isOn ? [] : model.accounts.flatMap { a in
            eventReminders(a.remindedEvents(), account: a.id, after: Date(), in: .events())
        }
        .sorted { $0.fire < $1.fire }
        .prefix(Self.limit)
        let wanted = Set(coming.map(\.id))
        center.removePendingNotificationRequests(withIdentifiers: waiting.filter { !wanted.contains($0) })
        for r in coming {
            let content = UNMutableNotificationContent()
            content.title = r.event.title
            // The day too, when it is not the day of the reminder.
            let sameDay = !r.event.allDay && Calendar.current.isDate(r.fire, inSameDayAs: r.event.start)
            content.body = [sameDay ? r.event.hours : r.event.when, r.event.location].filter { !$0.isEmpty }.joined(separator: " · ")
            content.sound = .default
            content.threadIdentifier = "events"
            content.userInfo = ["event": r.event.id, "login": r.accountID]
            // A moment, wherever the user travels.
            let utc = Calendar.events(in: .gmt)
            var at = utc.dateComponents([.year, .month, .day, .hour, .minute, .second], from: r.fire)
            at.calendar = utc
            at.timeZone = .gmt
            // One already waiting under the same identifier is replaced.
            let trigger = UNCalendarNotificationTrigger(dateMatching: at, repeats: false)
            center.add(UNNotificationRequest(identifier: r.id, content: content, trigger: trigger), withCompletionHandler: nil)
        }
    }

    /// What a tapped notification shows, when it is a reminder: its account
    /// becomes the active one.
    func link(for info: [AnyHashable: Any]) -> CalendarLink? {
        guard let id = info["event"] as? String, let login = info["login"] as? String else { return nil }
        guard let account = model.accounts.first(where: { $0.id == login }) else { return nil }
        if model.account?.id != login { model.selectAccount(login) }
        return CalendarLink(account: login, event: account.remindedEvents().first { $0.id == id })
    }

    static func isReminder(_ info: [AnyHashable: Any]) -> Bool { info["event"] != nil }
}
