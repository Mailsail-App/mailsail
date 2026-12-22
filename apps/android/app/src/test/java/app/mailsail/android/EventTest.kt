package app.mailsail.android

import app.mailsail.android.core.Busy
import app.mailsail.android.core.CalendarEvent
import app.mailsail.android.core.EventCalendar
import app.mailsail.android.core.EventDraft
import app.mailsail.android.core.EventPerson
import app.mailsail.android.core.MobileApi
import app.mailsail.android.core.apiJson
import app.mailsail.android.core.eventReminders
import app.mailsail.android.core.eventsByDay
import app.mailsail.android.core.eventsToRemind
import app.mailsail.android.core.findMeetingTime
import app.mailsail.android.core.grid
import app.mailsail.android.core.layoutDay
import java.time.DayOfWeek
import java.time.Duration
import java.time.Instant
import java.time.LocalDate
import java.time.LocalDateTime
import java.time.YearMonth
import java.time.ZoneId
import kotlinx.coroutines.test.runTest
import okhttp3.mockwebserver.MockResponse
import okhttp3.mockwebserver.MockWebServer
import org.junit.Assert.assertEquals
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Test

class EventTest {
    private val berlin = ZoneId.of("Europe/Berlin")
    private fun at(s: String) = Instant.parse(s)
    private fun event(name: String, start: String, end: String, allDay: Boolean = false) =
        CalendarEvent("c", name, name, start = at(start), end = at(end), allDay = allDay, timeZone = if (allDay) "" else "Europe/Berlin", summary = name)

    private val standup = """{"calendar_id":"c1","name":"x y.ics","uid":"x","etag":"1","recurrence_id":"20261224T080000Z","start":"2026-12-24T08:00:00Z",
        "end":"2026-12-24T09:00:00Z","all_day":false,"time_zone":"Europe/Berlin","summary":"Standup","location":"","description":"","status":"CONFIRMED",
        "recurring":true,"rrule":"FREQ=DAILY","series_start":"2026-06-01T07:00:00Z","organizer":{"email":"ana@example.com"},
        "attendees":[{"email":"ana@example.com","status":"ACCEPTED"},{"email":"bo@example.com","name":"Bo"}],"alarms":[10,60],"read_only":false}"""

    @Test fun movesAWholeSeriesByTheClock() {
        val e = apiJson.decodeFromString(CalendarEvent.serializer(), standup)
        assertTrue(e.isOccurrence)
        // Kept on the device and read again.
        assertEquals(e, apiJson.decodeFromString(CalendarEvent.serializer(), apiJson.encodeToString(CalendarEvent.serializer(), e)))
        val d = EventDraft.of(e)
        assertEquals(d, apiJson.decodeFromString(EventDraft.serializer(), apiJson.encodeToString(EventDraft.serializer(), d)))
        assertEquals(listOf("bo@example.com"), d.guests)
        assertEquals(e.start, d.input(false).start)
        assertEquals(listOf(10, 60), d.input(false).alarms)
        assertEquals(listOf(30), d.copy(reminder = 30).input(false).alarms)
        assertEquals(emptyList<Int>(), d.copy(reminder = null).input(false).alarms)
        // At the same time by the clock in summer as in winter.
        val all = d.movedTo(LocalDateTime.parse("2026-12-24T10:30")).input(true)
        assertEquals(at("2026-06-01T08:30:00Z"), all.start)
        assertEquals(at("2026-06-01T09:30:00Z"), all.end)
    }

    @Test fun monthsAreWholeWeeks() {
        // February 2027 is exactly four weeks from a Monday.
        assertEquals(28, YearMonth.of(2027, 2).grid(DayOfWeek.MONDAY).size)
        val dec = YearMonth.of(2026, 12).grid(DayOfWeek.SUNDAY)
        assertEquals(35, dec.size)
        assertEquals(LocalDate.of(2026, 11, 29), dec.first())
    }

    @Test fun daysAnEventCovers() {
        val late = event("late", "2026-12-24T21:00:00Z", "2026-12-24T23:00:00Z")
        assertEquals(LocalDate.of(2026, 12, 24)..LocalDate.of(2026, 12, 24), late.days(berlin))
        val holiday = event("holiday", "2026-12-25T00:00:00Z", "2026-12-27T00:00:00Z", allDay = true)
        for (z in listOf("America/Los_Angeles", "Pacific/Auckland")) {
            assertEquals(LocalDate.of(2026, 12, 25)..LocalDate.of(2026, 12, 26), holiday.days(ZoneId.of(z)))
        }
        val trip = event("trip", "2026-12-30T10:00:00Z", "2027-01-02T10:00:00Z")
        val days = eventsByDay(listOf(late, holiday, trip), YearMonth.of(2027, 1), berlin)
        assertEquals(setOf(LocalDate.of(2027, 1, 1), LocalDate.of(2027, 1, 2)), days.keys)
    }

    @Test fun overlappingEventsShareTheWidth() {
        val p = layoutDay(listOf(
            event("a", "2026-12-24T08:00:00Z", "2026-12-24T10:00:00Z"), event("b", "2026-12-24T09:00:00Z", "2026-12-24T09:30:00Z"),
            event("c", "2026-12-24T09:30:00Z", "2026-12-24T11:00:00Z"), event("d", "2026-12-24T22:00:00Z", "2026-12-24T23:00:00Z"),
        ), berlin).associateBy { it.event.name }
        assertEquals(listOf(540, 120, 0, 2), p["a"]!!.let { listOf(it.top, it.height, it.column, it.columns) })
        assertEquals(1, p["b"]!!.column)
        assertEquals(1, p["c"]!!.column)
        // Alone, to the end of the day.
        assertEquals(listOf(60, 1), p["d"]!!.let { listOf(it.height, it.columns) })
    }

    @Test fun findsATimeThatSuitsEveryone() {
        val busy = listOf(Busy(at("2026-12-17T15:40:00Z"), at("2026-12-17T16:40:00Z")), Busy(at("2026-12-18T07:00:00Z"), at("2026-12-18T08:15:00Z")))
        assertEquals(at("2026-12-18T08:30:00Z"), findMeetingTime(busy, at("2026-12-17T15:10:00Z"), at("2026-12-24T00:00:00Z"), Duration.ofHours(1), berlin))
        // Never at the weekend.
        assertNull(findMeetingTime(emptyList(), at("2026-12-18T17:00:00Z"), at("2026-12-20T23:00:00Z"), Duration.ofMinutes(30), berlin))
    }

    @Test fun remindersToCome() {
        val standup = event("standup", "2026-12-24T08:00:00Z", "2026-12-24T09:00:00Z").copy(alarms = listOf(10, 60, 10))
        val holiday = event("holiday", "2026-12-25T00:00:00Z", "2026-12-26T00:00:00Z", allDay = true).copy(alarms = listOf(30))
        // The hour before has passed. A whole day starts at midnight in Berlin.
        val r = eventReminders(listOf(holiday, standup), "a", at("2026-12-24T07:00:00Z"), berlin)
        assertEquals(listOf(at("2026-12-24T07:50:00Z"), at("2026-12-24T22:30:00Z")), r.map { it.fire })
        // Late is better than never, until the event has begun.
        assertTrue(r[0].matters(at("2026-12-24T07:59:00Z")))
        assertTrue(!r[0].matters(at("2026-12-24T08:30:00Z")))
    }

    @Test fun remindsOnlyOfTheUsersOwnEvents() {
        val calendars = listOf(EventCalendar("c", access = "owner"), EventCalendar("team", access = "write"), EventCalendar("feed", access = "owner", sourceUrl = "https://x.org/a.ics"))
        val mine = event("mine", "2026-12-24T08:00:00Z", "2026-12-24T09:00:00Z").copy(alarms = listOf(10))
        val declined = mine.copy(attendees = listOf(EventPerson("Me@example.com", status = "DECLINED")))
        val others = listOf(declined, mine.copy(calendarId = "team"), mine.copy(calendarId = "feed"), mine.copy(alarms = emptyList()), mine.copy(status = "CANCELLED"))
        assertEquals(listOf(mine), eventsToRemind(others + mine, calendars, "me@example.com"))
    }

    @Test fun wholeDays() {
        val d = EventDraft.at("c", LocalDateTime.parse("2026-12-24T23:00"), ZoneId.of("America/New_York"))
        val whole = d.withAllDay(true)
        // Ending at midnight is not a day more.
        assertEquals(at("2026-12-24T00:00:00Z"), whole.input(false).start)
        assertEquals(at("2026-12-25T00:00:00Z"), whole.input(false).end)
        assertEquals("", whole.input(false).timeZone)
        assertEquals(at("2026-12-24T14:00:00Z"), whole.withAllDay(false).startsAt)
        assertEquals(listOf("bo@example.com"), d.withGuest(" Bo@Example.com ").withGuest("bo@example.com").guests)
        val holiday = EventDraft.of(event("holiday", "2026-12-25T00:00:00Z", "2026-12-27T00:00:00Z", allDay = true))
        assertEquals(LocalDate.of(2026, 12, 26), holiday.end.toLocalDate())
        assertEquals(at("2026-12-27T00:00:00Z"), holiday.input(false).end)
    }

    @Test fun talksToTheServer() = runTest {
        val server = MockWebServer()
        server.start()
        try {
            val api = MobileApi(server.url("/"), "key")
            val e = apiJson.decodeFromString(CalendarEvent.serializer(), standup)
            server.enqueue(MockResponse().setBody("[$standup]"))
            assertEquals(listOf(e), api.events(at("2026-12-01T00:00:00Z"), at("2027-01-01T00:00:00Z")))
            assertEquals("/api/mobile/v1/calendars/events?from=2026-12-01T00%3A00%3A00Z&to=2027-01-01T00%3A00%3A00Z", server.takeRequest().path)
            server.enqueue(MockResponse().setBody(standup))
            api.updateEvent(e, true, EventDraft.of(e).copy(rule = "").input(false))
            server.takeRequest().let {
                assertEquals("PATCH /api/mobile/v1/calendars/c1/events/x%20y.ics?recurrence_id=20261224T080000Z", "${it.method} ${it.path}")
                // Emptied fields are sent, so that they are cleared.
                val body = it.body.readUtf8()
                assertTrue(body, "\"rrule\":\"\"" in body && "\"attendees\":[{\"email\":\"bo@example.com\"}]" in body && "\"time_zone\":\"Europe/Berlin\"" in body)
            }
            server.enqueue(MockResponse().setResponseCode(204))
            api.deleteEvent(e, false)
            server.takeRequest().let { assertEquals("DELETE /api/mobile/v1/calendars/c1/events/x%20y.ics", "${it.method} ${it.path}") }
        } finally {
            server.shutdown()
        }
    }
}
