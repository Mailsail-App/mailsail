import Foundation
import Testing
@testable import MailsailKit

@Suite struct EventTests {
    private let berlin = Calendar.events(in: TimeZone(identifier: "Europe/Berlin")!)
    private func at(_ s: String) -> Date { Coding.parseDate(s)! }

    private func event(_ name: String, _ start: String, _ end: String, allDay: Bool = false, zone: String = "Europe/Berlin") -> CalendarEvent {
        CalendarEvent(calendarId: "c", name: name, uid: name, start: at(start), end: at(end), allDay: allDay, timeZone: zone, summary: name, location: "",
                      description: "", status: "", recurring: false, attendees: [], alarms: [], readOnly: false)
    }

    @Test func remindersToCome() {
        var standup = event("standup", "2026-12-24T08:00:00Z", "2026-12-24T09:00:00Z")
        standup.alarms = [10, 60, 10]
        var holiday = event("holiday", "2026-12-25T00:00:00Z", "2026-12-26T00:00:00Z", allDay: true)
        holiday.alarms = [30]
        // The hour before has passed. A whole day starts at midnight in Berlin.
        let r = eventReminders([holiday, standup], account: "a", after: at("2026-12-24T07:00:00Z"), in: berlin)
        #expect(r.map(\.fire) == [at("2026-12-24T07:50:00Z"), at("2026-12-24T22:30:00Z")])
        #expect(r.first?.id == "event:a:\(standup.id):10")
    }

    @Test func remindsOnlyOfTheUsersOwnEvents() throws {
        let calendars = try Coding.decoder.decode([EventCalendar].self, from: Data("""
        [{"id":"c","name":"Mine","color":"","is_default":true,"access":"owner","owner_email":"me@example.com","owner_name":""},
         {"id":"team","name":"Team","color":"","is_default":false,"access":"write","owner_email":"ana@example.com","owner_name":""}]
        """.utf8))
        var mine = event("mine", "2026-12-24T08:00:00Z", "2026-12-24T09:00:00Z")
        mine.alarms = [10]
        var declined = mine
        declined.attendees = [EventPerson(email: "Me@example.com", name: nil, status: "DECLINED")]
        var shared = mine
        shared.calendarId = "team"
        var silent = mine
        silent.alarms = []
        #expect(eventsToRemind([mine, declined, shared, silent], calendars: calendars, me: "me@example.com") == [mine])
    }

    @Test func readsWhatTheServerSends() throws {
        let json = """
        [{"calendar_id":"c1","name":"x.ics","uid":"x","etag":"1","recurrence_id":"20261224T080000Z","start":"2026-12-24T08:00:00Z","end":"2026-12-24T09:00:00Z",
          "all_day":false,"time_zone":"Europe/Berlin","summary":"Standup","location":"","description":"","status":"CONFIRMED","recurring":true,
          "rrule":"FREQ=DAILY","series_start":"2026-06-01T07:00:00Z","organizer":{"email":"ana@example.com"},
          "attendees":[{"email":"ana@example.com","status":"ACCEPTED"},{"email":"bo@example.com","name":"Bo"}],"alarms":[10,60],"read_only":false}]
        """
        let e = try #require(try Coding.decoder.decode([CalendarEvent].self, from: Data(json.utf8)).first)
        #expect(e.isOccurrence && e.calendarId == "c1" && e.attendees.count == 2)
        // Kept on the device and read again.
        #expect(try Coding.decoder.decode(CalendarEvent.self, from: Coding.encoder.encode(e)) == e)

        var d = EventDraft(e)
        #expect(d.guests == ["bo@example.com"])
        #expect(d.input(series: false).start == e.start)
        #expect(d.input(series: false).alarms == [10, 60])
        d.reminder = 30
        #expect(d.input(series: false).alarms == [30])
        // The whole series moves by as much, at the same time by the clock
        // in summer as in winter.
        d.move(to: at("2026-12-24T09:30:00Z"))
        let all = d.input(series: true)
        #expect(all.start == at("2026-06-01T08:30:00Z"))
        #expect(all.end == at("2026-06-01T09:30:00Z"))
    }

    @Test func monthsAreWholeWeeks() {
        var c = berlin
        c.firstWeekday = 2
        let feb = Day(year: 2027, month: 2, day: 10).monthGrid(in: c)
        // February 2027 is exactly four weeks from a Monday.
        #expect(feb.count == 28)
        #expect(feb.first == Day(year: 2027, month: 2, day: 1))
        c.firstWeekday = 1
        let dec = Day(year: 2026, month: 12, day: 31).monthGrid(in: c)
        #expect(dec.count == 35)
        #expect(dec.first == Day(year: 2026, month: 11, day: 29))
        #expect(Day(year: 2026, month: 1, day: 31).adding(1, .month, in: c) == Day(year: 2026, month: 2, day: 28))
    }

    @Test func daysAnEventCovers() {
        // Ends at midnight in Berlin: one day.
        let late = event("late", "2026-12-24T21:00:00Z", "2026-12-24T23:00:00Z")
        let evening = late.days(in: berlin)
        #expect(evening.first == Day(year: 2026, month: 12, day: 24))
        #expect(evening.last == evening.first)
        // The same dates everywhere.
        let holiday = event("holiday", "2026-12-25T00:00:00Z", "2026-12-27T00:00:00Z", allDay: true, zone: "")
        for zone in ["America/Los_Angeles", "Pacific/Auckland"] {
            let d = holiday.days(in: .events(in: TimeZone(identifier: zone)!))
            #expect(d.first == Day(year: 2026, month: 12, day: 25))
            #expect(d.last == Day(year: 2026, month: 12, day: 26))
        }
        let trip = event("trip", "2026-12-30T10:00:00Z", "2027-01-02T10:00:00Z")
        let days = CalendarModel.byDay([late, holiday, trip], month: Day(year: 2027, month: 1, day: 9), in: berlin)
        #expect(days.keys.sorted() == [Day(year: 2027, month: 1, day: 1), Day(year: 2027, month: 1, day: 2)])
    }

    @Test func overlappingEventsShareTheWidth() {
        let list = [
            event("a", "2026-12-24T08:00:00Z", "2026-12-24T10:00:00Z"),
            event("b", "2026-12-24T09:00:00Z", "2026-12-24T09:30:00Z"),
            event("c", "2026-12-24T09:30:00Z", "2026-12-24T11:00:00Z"),
            event("d", "2026-12-24T22:00:00Z", "2026-12-24T23:00:00Z"),
        ]
        let p = Dictionary(uniqueKeysWithValues: PlacedEvent.layout(list, in: berlin).map { ($0.event.name, $0) })
        #expect(p["a"]?.top == 540 && p["a"]?.height == 120 && p["a"]?.column == 0 && p["a"]?.columns == 2)
        #expect(p["b"]?.column == 1 && p["c"]?.column == 1)
        // Alone, to the end of the day.
        #expect(p["d"]?.columns == 1 && p["d"]?.height == 60)
    }

    @Test func findsATimeThatSuitsEveryone() {
        // Thursday 16:40 to 17:40 is taken; an hour does not fit before 18:00.
        let busy = [Availability.Busy(start: at("2026-12-17T15:40:00Z"), end: at("2026-12-17T16:40:00Z")),
                    Availability.Busy(start: at("2026-12-18T07:00:00Z"), end: at("2026-12-18T08:15:00Z"))]
        let t = findMeetingTime(busy: busy, after: at("2026-12-17T15:10:00Z"), until: at("2026-12-24T00:00:00Z"), length: 3600, in: berlin)
        #expect(t == at("2026-12-18T08:30:00Z"))
        // Never at the weekend.
        let weekend = findMeetingTime(busy: [], after: at("2026-12-18T17:00:00Z"), until: at("2026-12-20T23:00:00Z"), length: 1800, in: berlin)
        #expect(weekend == nil)
    }

    @Test func wholeDaysAndZones() {
        let zone = TimeZone(identifier: "America/New_York")!
        var d = EventDraft(calendarId: "c", start: at("2026-12-25T01:00:00Z"), zone: zone)
        d.setAllDay(true)
        // The evening of the 24th in New York.
        #expect(d.input(series: false).start == at("2026-12-24T00:00:00Z"))
        #expect(d.input(series: false).end == at("2026-12-25T00:00:00Z"))
        #expect(d.input(series: false).timeZone.isEmpty)
        d.setAllDay(false)
        #expect(d.start == at("2026-12-24T14:00:00Z"))
        // Nine o'clock stays nine o'clock.
        d.setZone(berlin.timeZone)
        #expect(d.start == at("2026-12-24T08:00:00Z") && d.end == at("2026-12-24T09:00:00Z"))
        d.addGuest(" Bo@Example.com ")
        d.addGuest("bo@example.com")
        #expect(d.guests == ["bo@example.com"])
        let whole = EventDraft(event("holiday", "2026-12-25T00:00:00Z", "2026-12-27T00:00:00Z", allDay: true, zone: ""))
        #expect(whole.end == at("2026-12-26T00:00:00Z"))
        #expect(whole.input(series: false).end == at("2026-12-27T00:00:00Z"))
    }
}
