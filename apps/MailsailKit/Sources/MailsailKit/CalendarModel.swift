import Foundation
import GRDB
import Observation

/// An account's calendars, read a few months at a time. What was seen last
/// is kept on the device, so the calendar opens at once and without a network.
@MainActor @Observable
public final class CalendarModel {
    public let account: Account
    public let calendar: Calendar
    public private(set) var calendars: [EventCalendar] = []
    public private(set) var loading = false
    /// Why the last read failed.
    public private(set) var failure: (any Error)?
    /// Calendars the user turned off.
    public private(set) var hidden: Set<String>
    /// The events of each day of the months read so far.
    private var months: [String: [Day: [CalendarEvent]]] = [:]
    /// Months read from the server since they last changed.
    @ObservationIgnored private var fresh: Set<String> = []
    /// Goes up with every change, so answers from before it are dropped.
    @ObservationIgnored private var version = 0
    @ObservationIgnored private var reading = 0

    private var hiddenKey: String { "hiddenCalendars.\(account.id)" }

    public init(account: Account, calendar: Calendar = .events()) {
        self.account = account
        self.calendar = calendar
        hidden = Set(UserDefaults.standard.stringArray(forKey: "hiddenCalendars.\(account.id)") ?? [])
    }

    public var writable: [EventCalendar] { calendars.filter(\.isWritable) }

    /// Where new events go.
    public var defaultCalendar: EventCalendar? {
        writable.first { $0.isDefault && $0.access == "owner" } ?? writable.first
    }

    public func calendar(of e: CalendarEvent) -> EventCalendar? { calendars.first { $0.id == e.calendarId } }

    public func canChange(_ e: CalendarEvent) -> Bool { !e.readOnly && calendar(of: e)?.isWritable == true }

    /// A day's events in the calendars shown: whole days first.
    public func events(on day: Day) -> [CalendarEvent] {
        (months[day.monthKey]?[day] ?? []).filter { !hidden.contains($0.calendarId) }
    }

    /// Whether a day's month is known, on the device or from the server.
    public func knows(_ day: Day) -> Bool { months[day.monthKey] != nil }

    public func setHidden(_ id: String, _ on: Bool) {
        if on { hidden.insert(id) } else { hidden.remove(id) }
        UserDefaults.standard.set(Array(hidden), forKey: hiddenKey)
    }

    /// Reads the month of a day and those around it, unless they are here.
    public func show(_ day: Day) async {
        if calendars.isEmpty { calendars = Self.stored([EventCalendar].self, "calendar:list", account.store) ?? [] }
        let first = day.firstOfMonth
        let wanted = (-1...1).map { first.adding($0, .month, in: calendar) }
        for m in wanted where months[m.monthKey] == nil {
            if let kept = Self.stored([CalendarEvent].self, "calendar:month:" + m.monthKey, account.store) { place(kept, m) }
        }
        guard !wanted.allSatisfy({ fresh.contains($0.monthKey) }) else { return }
        let asked = version
        reading += 1
        loading = true
        defer {
            reading -= 1
            loading = reading > 0
        }
        do {
            let api = account.api
            let from = wanted[0].start(in: calendar), to = wanted[2].adding(1, .month, in: calendar).start(in: calendar)
            async let list = api.calendars()
            async let found = api.events(from: from, to: to)
            let (cals, events) = try await (list, found)
            guard asked == version else { return }
            calendars = cals
            keep(cals, "calendar:list")
            for m in wanted {
                let here = place(events, m)
                fresh.insert(m.monthKey)
                // Only the time around now is worth keeping.
                let today = Day(Date(), in: calendar).firstOfMonth
                if m >= today.adding(-2, .month, in: calendar), m <= today.adding(6, .month, in: calendar) { keep(here, "calendar:month:" + m.monthKey) }
            }
            forgetOldMonths()
            failure = nil
        } catch {
            if !Task.isCancelled, (error as? URLError)?.code != .cancelled, !(error is CancellationError) { failure = error }
        }
    }

    /// Reads again what a day's screen shows; the rest when it is shown.
    public func reload(_ day: Day) async {
        version += 1
        fresh = []
        await show(day)
    }

    /// Adds or changes an event. `only` changes just this occurrence.
    public func save(_ draft: EventDraft, only: Bool) async throws {
        if let e = draft.event {
            try await account.api.updateEvent(e, only: only, draft.input(series: !only))
        } else {
            try await account.api.createEvent(calendar: draft.calendarId, draft.input(series: false))
        }
    }

    public func delete(_ e: CalendarEvent, only: Bool) async throws {
        try await account.api.deleteEvent(e, only: only)
    }

    /// Files events under the days of a month they cover, and returns them.
    @discardableResult private func place(_ events: [CalendarEvent], _ month: Day) -> [CalendarEvent] {
        let days = Self.byDay(events, month: month, in: calendar)
        months[month.monthKey] = days
        var seen: Set<String> = []
        return days.sorted { $0.key < $1.key }.flatMap(\.value).filter { seen.insert($0.id).inserted }
    }

    nonisolated static func byDay(_ events: [CalendarEvent], month: Day, in calendar: Calendar) -> [Day: [CalendarEvent]] {
        let first = month.firstOfMonth
        let last = first.adding(1, .month, in: calendar).adding(-1, in: calendar)
        var out: [Day: [CalendarEvent]] = [:]
        for e in events where !e.isCancelled {
            let covered = e.days(in: calendar)
            var d = max(covered.first, first)
            let end = min(covered.last, last)
            while d <= end {
                out[d, default: []].append(e)
                d = d.adding(1, in: calendar)
            }
        }
        return out.mapValues { list in
            list.sorted {
                let a = $0.isLong(in: calendar), b = $1.isLong(in: calendar)
                return a != b ? a : ($0.start, $0.summary, $0.id) < ($1.start, $1.summary, $1.id)
            }
        }
    }

    // MARK: On the device

    private static func stored<T: Decodable>(_: T.Type, _ key: String, _ store: Store) -> T? {
        guard let text = (try? store.state(key)) ?? nil else { return nil }
        return try? Coding.decoder.decode(T.self, from: Data(text.utf8))
    }

    private func keep(_ value: some Encodable, _ key: String) {
        guard let data = try? Coding.encoder.encode(value) else { return }
        let store = account.store
        try? store.db.write { try store.setState($0, key, String(decoding: data, as: UTF8.self)) }
    }

    private func forgetOldMonths() {
        let oldest = "calendar:month:" + Day(Date(), in: calendar).firstOfMonth.adding(-2, .month, in: calendar).monthKey
        try? account.store.db.write {
            try $0.execute(sql: "DELETE FROM syncState WHERE key LIKE 'calendar:month:%' AND key < ?", arguments: [oldest])
        }
    }
}
