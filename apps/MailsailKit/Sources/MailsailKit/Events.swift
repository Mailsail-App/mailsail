import Foundation

/// A calendar of the user's, or one shared with them.
public struct EventCalendar: Codable, Sendable, Equatable, Identifiable {
    public var id: String
    public var ownerEmail: String
    public var ownerName: String
    public var name: String
    /// #RRGGBB, sometimes with an alpha.
    public var color: String
    public var isDefault: Bool
    /// Where a subscription is read from.
    public var sourceUrl: String?
    /// owner, write or read.
    public var access: String

    public var isWritable: Bool { access != "read" && sourceUrl == nil }
}

public struct EventPerson: Codable, Sendable, Equatable {
    public var email: String
    public var name: String?
    /// ACCEPTED, DECLINED, TENTATIVE or NEEDS-ACTION.
    public var status: String?

    public init(email: String, name: String? = nil, status: String? = nil) {
        self.email = email
        self.name = name
        self.status = status
    }
}

/// One occurrence of an event. An all-day event starts and ends at midnight
/// UTC on its dates, the end exclusive.
public struct CalendarEvent: Codable, Sendable, Equatable, Identifiable {
    public var calendarId: String
    /// Identifies the event in its calendar.
    public var name: String
    public var uid: String
    /// Identifies the occurrence of a recurring event.
    public var recurrenceId: String?
    public var start: Date
    public var end: Date
    public var allDay: Bool
    public var timeZone: String
    public var summary: String
    public var location: String
    public var description: String
    public var status: String
    public var recurring: Bool
    public var rrule: String?
    /// When a recurring series begins.
    public var seriesStart: Date?
    public var organizer: EventPerson?
    public var attendees: [EventPerson]
    /// Reminders, in minutes before the start.
    public var alarms: [Int]
    public var readOnly: Bool

    public var id: String { "\(calendarId)/\(name)/\(recurrenceId ?? "")" }
    /// One of several that can be changed by itself.
    public var isOccurrence: Bool { recurring && recurrenceId?.isEmpty == false }
    public var isCancelled: Bool { status == "CANCELLED" }

    /// What its repeat rule means, nil for a custom rule (or none at all).
    public var repeatKind: EventDraft.Repeat? {
        guard let rrule, !rrule.isEmpty else { return nil }
        return EventDraft.Repeat.matching(rrule, start: seriesStart ?? start, zone: allDay ? .gmt : TimeZone(identifier: timeZone) ?? .current)
    }
}

/// A new or changed event, as the server takes it.
public struct EventInput: Codable, Sendable, Equatable {
    public var summary: String
    public var location: String
    public var description: String
    public var start: Date
    public var end: Date
    public var allDay: Bool
    public var timeZone: String
    public var rrule: String
    public var attendees: [EventPerson]
    public var alarms: [Int]
}

/// A meeting room: inviting its address books it.
public struct MeetingRoom: Codable, Sendable, Equatable, Identifiable {
    public var id: String
    public var address: String
    public var name: String
    public var capacity: Int
    public var location: String
}

/// When a person or room is busy.
public struct Availability: Codable, Sendable, Equatable {
    public struct Busy: Codable, Sendable, Equatable {
        public var start: Date
        public var end: Date

        public init(start: Date, end: Date) {
            self.start = start
            self.end = end
        }
    }

    public var email: String
    /// person, room, or unknown for an address outside the workspace.
    public var kind: String
    public var name: String?
    public var busy: [Busy]

    public var isKnown: Bool { kind != "unknown" }

    public func isBusy(from start: Date, to end: Date) -> Bool { busy.contains { $0.start < end && $0.end > start } }
}

extension MobileAPI {
    public func calendars() async throws -> [EventCalendar] { try await send("GET", "/calendars") }

    /// What happens between two times, in every calendar.
    public func events(from: Date, to: Date) async throws -> [CalendarEvent] {
        try await send("GET", "/calendars/events", query: [URLQueryItem(name: "from", value: Date.ISO8601FormatStyle().format(from)), URLQueryItem(name: "to", value: Date.ISO8601FormatStyle().format(to))])
    }

    public func createEvent(calendar: String, _ event: EventInput) async throws {
        let _: CalendarEvent = try await send("POST", "/calendars/\(calendar)/events", event)
    }

    /// Changes an event: the whole series, or one occurrence.
    public func updateEvent(_ e: CalendarEvent, only occurrence: Bool, _ input: EventInput) async throws {
        let _: CalendarEvent = try await send("PATCH", "/calendars/\(e.calendarId)/events/\(e.name)", input, query: Self.occurrence(e, occurrence))
    }

    public func deleteEvent(_ e: CalendarEvent, only occurrence: Bool) async throws {
        let _: Empty = try await send("DELETE", "/calendars/\(e.calendarId)/events/\(e.name)", query: Self.occurrence(e, occurrence))
    }

    private static func occurrence(_ e: CalendarEvent, _ only: Bool) -> [URLQueryItem] {
        only && e.isOccurrence ? [URLQueryItem(name: "recurrence_id", value: e.recurrenceId)] : []
    }

    public func rooms() async throws -> [MeetingRoom] { try await send("GET", "/calendar/rooms") }

    /// When people and rooms are busy, leaving out the event being changed.
    public func freeBusy(_ emails: [String], from: Date, to: Date, skipping uid: String?) async throws -> [Availability] {
        struct Body: Encodable { var emails: [String]; var from, to: Date; var skipUid: String }
        return try await send("POST", "/calendar/free-busy", Body(emails: emails, from: from, to: to, skipUid: uid ?? ""))
    }
}

// MARK: - Days

/// A date without a time.
public struct Day: Hashable, Comparable, Sendable {
    public var year: Int
    public var month: Int
    public var day: Int

    public init(year: Int, month: Int, day: Int) {
        self.year = year
        self.month = month
        self.day = day
    }

    public init(_ date: Date, in calendar: Calendar) {
        let c = calendar.dateComponents([.year, .month, .day], from: date)
        self.init(year: c.year ?? 1970, month: c.month ?? 1, day: c.day ?? 1)
    }

    public static func < (a: Day, b: Day) -> Bool { (a.year, a.month, a.day) < (b.year, b.month, b.day) }

    /// Its first moment.
    public func start(in calendar: Calendar) -> Date {
        calendar.startOfDay(for: calendar.date(from: DateComponents(year: year, month: month, day: day, hour: 12)) ?? .distantPast)
    }

    public func adding(_ n: Int, _ unit: Calendar.Component = .day, in calendar: Calendar) -> Day {
        let noon = calendar.date(from: DateComponents(year: year, month: month, day: day, hour: 12)) ?? .distantPast
        return Day(calendar.date(byAdding: unit, value: n, to: noon) ?? noon, in: calendar)
    }

    public var firstOfMonth: Day { Day(year: year, month: month, day: 1) }
    public var monthKey: String { String(format: "%04d-%02d", year, month) }

    /// The first day of its week.
    public func startOfWeek(in calendar: Calendar) -> Day {
        let weekday = calendar.component(.weekday, from: start(in: calendar))
        return adding(-((weekday - calendar.firstWeekday + 7) % 7), in: calendar)
    }

    /// The whole weeks its month is shown in.
    public func monthGrid(in calendar: Calendar) -> [Day] {
        let first = firstOfMonth.startOfWeek(in: calendar)
        let next = firstOfMonth.adding(1, .month, in: calendar)
        var out: [Day] = []
        while out.isEmpty || out.count % 7 != 0 || first.adding(out.count, in: calendar) < next {
            out.append(first.adding(out.count, in: calendar))
        }
        return out
    }
}

extension Calendar {
    /// The Gregorian calendar the server counts in, in a time zone, with the
    /// user's first weekday.
    public static func events(in zone: TimeZone = .current) -> Calendar {
        var c = Calendar(identifier: .gregorian)
        c.timeZone = zone
        c.locale = .current
        c.firstWeekday = Calendar.current.firstWeekday
        return c
    }

    static let utcEvents: Calendar = events(in: .gmt)
}

extension CalendarEvent {
    /// The first and last day it covers. One that ends at midnight does not
    /// reach into the next day.
    public func days(in calendar: Calendar) -> (first: Day, last: Day) {
        let c = allDay ? Calendar.utcEvents : calendar
        let first = Day(start, in: c)
        guard end > start else { return (first, first) }
        return (first, max(first, Day(end.addingTimeInterval(-1), in: c)))
    }

    /// Shown above the hours: all day, or over several days.
    public func isLong(in calendar: Calendar) -> Bool {
        let d = days(in: calendar)
        return allDay || d.first != d.last
    }
}

/// Where an event goes in a day's column.
public struct PlacedEvent: Sendable, Equatable, Identifiable {
    public var event: CalendarEvent
    /// Minutes from midnight.
    public var top: Int
    public var height: Int
    /// Its place among events at the same time.
    public var column: Int
    public var columns: Int
    public var id: String { event.id }

    /// Lays out one day's events, side by side where they overlap. None is
    /// drawn shorter than `minimum` minutes.
    public static func layout(_ events: [CalendarEvent], minimum: Int = 30, in calendar: Calendar) -> [PlacedEvent] {
        func minutes(_ d: Date) -> Int {
            let c = calendar.dateComponents([.hour, .minute], from: d)
            return (c.hour ?? 0) * 60 + (c.minute ?? 0)
        }
        var out: [PlacedEvent] = [], cluster: [PlacedEvent] = [], bottom = -1
        func flush() {
            let columns = (cluster.map(\.column).max() ?? 0) + 1
            out += cluster.map { p in var p = p; p.columns = columns; return p }
            cluster = []
        }
        let spans = events.map { e -> PlacedEvent in
            let top = minutes(e.start)
            // Midnight at the end is the bottom of the day.
            let end = Day(e.end, in: calendar) == Day(e.start, in: calendar) ? minutes(e.end) : 24 * 60
            return PlacedEvent(event: e, top: top, height: max(minimum, end - top), column: 0, columns: 1)
        }.sorted { ($0.top, -$0.height, $0.id) < ($1.top, -$1.height, $1.id) }
        for var s in spans {
            if s.top >= bottom, !cluster.isEmpty { flush() }
            let used = Set(cluster.filter { $0.top + $0.height > s.top }.map(\.column))
            while used.contains(s.column) { s.column += 1 }
            cluster.append(s)
            bottom = max(bottom, s.top + s.height)
        }
        if !cluster.isEmpty { flush() }
        return out
    }
}

/// The first time a meeting of a length fits, Monday to Friday between 8:00
/// and 18:00, when nobody is busy: in steps of half an hour.
public func findMeetingTime(busy: [Availability.Busy], after: Date, until: Date, length: TimeInterval, in calendar: Calendar) -> Date? {
    let step: TimeInterval = 30 * 60
    var t = Date(timeIntervalSince1970: (after.timeIntervalSince1970 / step).rounded(.up) * step)
    while t.addingTimeInterval(length) <= until {
        defer { t = t.addingTimeInterval(step) }
        let c = calendar.dateComponents([.weekday, .hour, .minute], from: t)
        guard let weekday = c.weekday, weekday != 1, weekday != 7 else { continue }
        let begin = TimeInterval((c.hour ?? 0) * 3600 + (c.minute ?? 0) * 60)
        guard begin >= 8 * 3600, begin + length <= 18 * 3600 else { continue }
        let end = t.addingTimeInterval(length)
        if !busy.contains(where: { $0.start < end && $0.end > t }) { return t }
    }
    return nil
}

// MARK: - Editing

/// An event being written or changed.
public struct EventDraft: Sendable, Equatable {
    public enum Repeat: String, CaseIterable, Sendable {
        case never = ""
        case daily = "FREQ=DAILY"
        case weekdays = "FREQ=WEEKLY;BYDAY=MO,TU,WE,TH,FR"
        case weekly = "FREQ=WEEKLY"
        case monthly = "FREQ=MONTHLY"
        case yearly = "FREQ=YEARLY"

        /// Which of these a rule means for an event starting at `start`
        /// (read in `zone`), also when it spells out what is implied: a
        /// weekly rule on the start's own weekday, a monthly one on its day of
        /// the month, `INTERVAL=1` or `WKST`. nil for any other rule.
        public static func matching(_ rule: String, start: Date, zone: TimeZone) -> Repeat? {
            if let exact = Repeat(rawValue: rule) { return exact }
            var parts: [String: String] = [:]
            for p in rule.split(separator: ";") {
                let kv = p.split(separator: "=", maxSplits: 1).map { $0.trimmingCharacters(in: .whitespaces).uppercased() }
                guard kv.count == 2, !kv[1].isEmpty, parts[kv[0]] == nil else { return nil }
                parts[kv[0]] = kv[1]
            }
            parts["WKST"] = nil
            if parts["INTERVAL"] == "1" { parts["INTERVAL"] = nil }
            guard let freq = parts.removeValue(forKey: "FREQ") else { return nil }
            var c = Calendar(identifier: .gregorian)
            c.timeZone = zone
            let day = c.dateComponents([.weekday, .day, .month], from: start)
            let weekday = ["SU", "MO", "TU", "WE", "TH", "FR", "SA"][(day.weekday ?? 1) - 1]
            switch freq {
            case "DAILY":
                return parts.isEmpty ? .daily : nil
            case "WEEKLY":
                guard let by = parts.removeValue(forKey: "BYDAY") else { return parts.isEmpty ? .weekly : nil }
                guard parts.isEmpty else { return nil }
                let days = Set(by.split(separator: ",").map(String.init))
                if days == [weekday] { return .weekly }
                return days == ["MO", "TU", "WE", "TH", "FR"] ? .weekdays : nil
            case "MONTHLY":
                if parts.removeValue(forKey: "BYMONTHDAY").map({ Int($0) == day.day }) == false { return nil }
                return parts.isEmpty ? .monthly : nil
            case "YEARLY":
                if parts.removeValue(forKey: "BYMONTH").map({ Int($0) == day.month }) == false { return nil }
                if parts.removeValue(forKey: "BYMONTHDAY").map({ Int($0) == day.day }) == false { return nil }
                return parts.isEmpty ? .yearly : nil
            default:
                return nil
            }
        }
    }

    /// What the rule means for this event, nil for a custom rule.
    public var repeatKind: Repeat? { Repeat.matching(rule, start: start, zone: editingZone) }

    /// The event it changes; nil for a new one.
    public let event: CalendarEvent?
    public var calendarId: String
    public var summary = ""
    public private(set) var allDay = false
    /// An all-day event's days are midnights UTC, and `end` is its last day.
    public private(set) var start: Date
    public var end: Date
    public private(set) var zone: TimeZone
    /// The repeat rule; one of `Repeat` or a rule made elsewhere.
    public var rule = ""
    public var location = ""
    public var notes = ""
    public var guests: [String] = []
    /// Minutes before the start.
    public var reminder: Int?

    /// A new event of an hour.
    public init(calendarId: String, start: Date, zone: TimeZone = .current) {
        event = nil
        self.calendarId = calendarId
        self.start = start
        end = start.addingTimeInterval(3600)
        self.zone = zone
        reminder = 10
    }

    public init(_ e: CalendarEvent) {
        event = e
        calendarId = e.calendarId
        summary = e.summary
        allDay = e.allDay
        start = e.start
        end = e.allDay ? max(e.start, e.end.addingTimeInterval(-86_400)) : e.end
        zone = TimeZone(identifier: e.timeZone) ?? .current
        rule = e.rrule ?? ""
        location = e.location
        notes = e.description
        guests = e.attendees.map(\.email).filter { $0 != e.organizer?.email }
        reminder = e.alarms.first
    }

    /// The zone its times are read and set in.
    public var editingZone: TimeZone { allDay ? .gmt : zone }
    public var endsBeforeItStarts: Bool { end < start }

    /// Moves the event, keeping its length.
    public mutating func move(to date: Date) {
        end = date.addingTimeInterval(max(0, end.timeIntervalSince(start)))
        start = date
    }

    /// Keeps the time on the clock and changes where it is read.
    public mutating func setZone(_ z: TimeZone) {
        if !allDay {
            start = Self.instant(Self.wall(start, zone), z)
            end = Self.instant(Self.wall(end, zone), z)
        }
        zone = z
    }

    /// Whole days, or from nine to ten on the first of them.
    public mutating func setAllDay(_ on: Bool) {
        guard on != allDay else { return }
        if on {
            let utc = Calendar.utcEvents
            // Ending at midnight is not a day more.
            let last = end > start ? end.addingTimeInterval(-1) : end
            start = utc.startOfDay(for: Self.wall(start, zone))
            end = max(start, utc.startOfDay(for: Self.wall(last, zone)))
        } else {
            start = Self.instant(start.addingTimeInterval(9 * 3600), zone)
            end = start.addingTimeInterval(3600)
        }
        allDay = on
    }

    public mutating func addGuest(_ email: String) {
        let e = email.trimmingCharacters(in: .whitespacesAndNewlines).lowercased()
        if !e.isEmpty, !guests.contains(where: { $0.lowercased() == e }) { guests.append(e) }
    }

    /// What to send: for the series when `series`, where the first occurrence
    /// moves by as much as this one did.
    public func input(series: Bool) -> EventInput {
        var from = start
        var to = allDay ? max(start, end).addingTimeInterval(86_400) : end
        if let e = event, series, e.isOccurrence, let first = e.seriesStart {
            let z = editingZone, length = to.timeIntervalSince(from)
            // By the clock, so that the series keeps its time across a change
            // to or from summer time.
            let moved = Self.wall(from, z).timeIntervalSince(Self.wall(e.start, z))
            from = Self.instant(Self.wall(first, z).addingTimeInterval(moved), z)
            to = from.addingTimeInterval(length)
        }
        // Reminders this screen does not show are kept.
        let alarms = reminder == event?.alarms.first ? event?.alarms ?? [] : reminder.map { [$0] } ?? []
        return EventInput(summary: summary.trimmingCharacters(in: .whitespacesAndNewlines), location: location, description: notes, start: from, end: to,
                          allDay: allDay, timeZone: allDay ? "" : zone.identifier, rrule: rule, attendees: guests.map { EventPerson(email: $0) },
                          alarms: event == nil ? reminder.map { [$0] } ?? [] : alarms)
    }

    /// The time on the clock in a zone, as if it were UTC.
    static func wall(_ d: Date, _ z: TimeZone) -> Date { d.addingTimeInterval(TimeInterval(z.secondsFromGMT(for: d))) }

    /// When a clock in a zone shows a time.
    static func instant(_ wall: Date, _ z: TimeZone) -> Date {
        let guess = wall.addingTimeInterval(-TimeInterval(z.secondsFromGMT(for: wall)))
        return wall.addingTimeInterval(-TimeInterval(z.secondsFromGMT(for: guess)))
    }
}
