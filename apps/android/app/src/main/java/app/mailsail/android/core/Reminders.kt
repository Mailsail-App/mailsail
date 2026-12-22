package app.mailsail.android.core

import java.time.Duration
import java.time.Instant
import java.time.ZoneId
import kotlinx.coroutines.async
import kotlinx.coroutines.coroutineScope
import kotlinx.serialization.builtins.ListSerializer

/** A reminder of an event, some minutes before it starts. */
data class EventReminder(
    /** The signed-in account whose calendar it is in. */
    val accountId: String,
    val event: CalendarEvent,
    val minutes: Int,
    val fire: Instant,
    /** When the event starts, for the user. */
    val start: Instant,
) {
    val id get() = "$accountId:${event.id}:$minutes"

    /** Still worth showing: the event is ahead, or the reminder only a little late. */
    fun matters(now: Instant) = start > now || fire > now - Duration.ofMinutes(15)
}

/** The reminders after a time, the next one first. An all-day event starts at midnight where the user is. */
fun eventReminders(events: List<CalendarEvent>, account: String, after: Instant, zone: ZoneId): List<EventReminder> = events.flatMap { e ->
    val start = if (e.allDay) e.days(zone).start.atStartOfDay(zone).toInstant() else e.start
    e.alarms.distinct().map { EventReminder(account, e, it, start.minusSeconds(it * 60L), start) }
}.filter { it.fire > after }.sortedWith(compareBy({ it.fire }, { it.id }))

/**
 * The events a user is reminded of: those with reminders in calendars of
 * their own. Not a colleague's shared calendar, a subscription, or an
 * invitation they declined.
 */
fun eventsToRemind(events: List<CalendarEvent>, calendars: List<EventCalendar>, me: String): List<CalendarEvent> {
    val own = calendars.filter { it.access == "owner" && it.sourceUrl == null }.map { it.id }.toSet()
    return events.filter { e ->
        e.calendarId in own && e.alarms.isNotEmpty() && e.status != "CANCELLED" && e.attendees.none { it.email.equals(me, ignoreCase = true) && it.status == "DECLINED" }
    }
}

/** Not under "calendar:": clearing the cache keeps the reminders. */
private const val REMINDERS = "reminders"

/** Reads the events of the next five weeks and keeps those with reminders. */
suspend fun Account.readRemindedEvents() {
    val now = Instant.now()
    val kept = coroutineScope {
        val calendars = async { api.calendars() }
        // From yesterday, so that an event can still be opened from its reminder.
        val events = async { api.events(now - Duration.ofDays(1), now + Duration.ofDays(35)) }
        eventsToRemind(events.await(), calendars.await(), user.email)
    }
    mail.setState(REMINDERS, apiJson.encodeToString(ListSerializer(CalendarEvent.serializer()), kept))
}

/** The events last read with reminders. */
suspend fun Account.remindedEvents(): List<CalendarEvent> =
    mail.state(REMINDERS)?.let { runCatching { apiJson.decodeFromString(ListSerializer(CalendarEvent.serializer()), it) }.getOrNull() }.orEmpty()
