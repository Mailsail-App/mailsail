import Foundation

/// A reminder of an event, some minutes before it starts.
public struct EventReminder: Sendable, Equatable, Identifiable {
    /// The signed-in account whose calendar it is in.
    public let accountID: String
    public let event: CalendarEvent
    public let minutes: Int
    public let fire: Date

    /// The same when the event moves, so that its reminder moves with it.
    public var id: String { "event:\(accountID):\(event.id):\(minutes)" }
}

/// The reminders still to come, the next one first. An all-day event starts
/// at midnight where the user is.
public func eventReminders(_ events: [CalendarEvent], account: String, after: Date, in calendar: Calendar) -> [EventReminder] {
    events.flatMap { e in
        let start = e.allDay ? e.days(in: calendar).first.start(in: calendar) : e.start
        return Set(e.alarms).map { EventReminder(accountID: account, event: e, minutes: $0, fire: start.addingTimeInterval(TimeInterval(-60 * $0))) }
    }
    .filter { $0.fire > after }
    .sorted { ($0.fire, $0.id) < ($1.fire, $1.id) }
}

/// The events a user is reminded of: those with reminders in calendars of
/// their own. Not a colleague's shared calendar, a subscription, or an
/// invitation they declined.
func eventsToRemind(_ events: [CalendarEvent], calendars: [EventCalendar], me: String) -> [CalendarEvent] {
    let own = Set(calendars.filter { $0.access == "owner" && $0.sourceUrl == nil }.map(\.id))
    return events.filter { e in
        own.contains(e.calendarId) && !e.alarms.isEmpty && !e.isCancelled
            && !e.attendees.contains { $0.email.lowercased() == me.lowercased() && $0.status == "DECLINED" }
    }
}

extension Account {
    /// Not under "calendar:": clearing the cache keeps the reminders.
    private nonisolated static let remindersKey = "reminders"

    /// Reads the events of the next five weeks and keeps those with reminders.
    public func readRemindedEvents() async throws {
        let api = api, now = Date()
        async let calendars = api.calendars()
        // From yesterday, so that an event can still be opened from its reminder.
        async let events = api.events(from: now.addingTimeInterval(-86_400), to: now.addingTimeInterval(35 * 86_400))
        let kept = try await eventsToRemind(events, calendars: calendars, me: user.email)
        let data = try Coding.encoder.encode(kept)
        let store = store
        try await store.db.write { try store.setState($0, Self.remindersKey, String(decoding: data, as: UTF8.self)) }
    }

    /// The events last read with reminders.
    public func remindedEvents() -> [CalendarEvent] {
        guard let text = (try? store.state(Self.remindersKey)) ?? nil else { return [] }
        return (try? Coding.decoder.decode([CalendarEvent].self, from: Data(text.utf8))) ?? []
    }
}
