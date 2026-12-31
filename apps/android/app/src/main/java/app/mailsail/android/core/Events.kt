package app.mailsail.android.core

import java.time.DayOfWeek
import java.time.Duration
import java.time.Instant
import java.time.LocalDate
import java.time.LocalDateTime
import java.time.LocalTime
import java.time.YearMonth
import java.time.ZoneId
import java.time.ZoneOffset
import java.time.temporal.ChronoUnit
import java.time.temporal.TemporalAdjusters
import kotlinx.serialization.KSerializer
import kotlinx.serialization.Serializable
import kotlinx.serialization.descriptors.PrimitiveKind
import kotlinx.serialization.descriptors.PrimitiveSerialDescriptor
import kotlinx.serialization.encoding.Decoder
import kotlinx.serialization.encoding.Encoder

/** A time as RFC 3339 text. */
object InstantText : KSerializer<Instant> {
    override val descriptor = PrimitiveSerialDescriptor("Instant", PrimitiveKind.STRING)
    override fun serialize(encoder: Encoder, value: Instant) = encoder.encodeString(value.toString())
    override fun deserialize(decoder: Decoder): Instant = decoder.decodeString().let { s ->
        Sync.parseDate(s)?.let(Instant::ofEpochMilli) ?: throw IllegalArgumentException("not a date: $s")
    }
}

object LocalText : KSerializer<LocalDateTime> {
    override val descriptor = PrimitiveSerialDescriptor("LocalDateTime", PrimitiveKind.STRING)
    override fun serialize(encoder: Encoder, value: LocalDateTime) = encoder.encodeString(value.toString())
    override fun deserialize(decoder: Decoder): LocalDateTime = LocalDateTime.parse(decoder.decodeString())
}

/** A calendar of the user's, or one shared with them. */
@Serializable
data class EventCalendar(
    val id: String,
    val ownerEmail: String = "",
    val ownerName: String = "",
    val name: String = "",
    /** #RRGGBB, sometimes with an alpha. */
    val color: String = "",
    val isDefault: Boolean = false,
    /** Where a subscription is read from. */
    val sourceUrl: String? = null,
    /** owner, write or read. */
    val access: String = "read",
) {
    val isWritable get() = access != "read" && sourceUrl == null
}

@Serializable
data class EventPerson(
    val email: String,
    val name: String? = null,
    /** ACCEPTED, DECLINED, TENTATIVE or NEEDS-ACTION. */
    val status: String? = null,
)

/**
 * One occurrence of an event. An all-day event starts and ends at midnight
 * UTC on its dates, the end exclusive.
 */
@Serializable
data class CalendarEvent(
    val calendarId: String,
    /** Identifies the event in its calendar. */
    val name: String,
    val uid: String,
    /** Identifies the occurrence of a recurring event. */
    val recurrenceId: String? = null,
    @Serializable(InstantText::class) val start: Instant,
    @Serializable(InstantText::class) val end: Instant,
    val allDay: Boolean = false,
    val timeZone: String = "",
    val summary: String = "",
    val location: String = "",
    val description: String = "",
    val status: String = "",
    val recurring: Boolean = false,
    val rrule: String? = null,
    /** When a recurring series begins. */
    @Serializable(InstantText::class) val seriesStart: Instant? = null,
    val organizer: EventPerson? = null,
    val attendees: List<EventPerson> = emptyList(),
    /** Reminders, in minutes before the start. */
    val alarms: List<Int> = emptyList(),
    val readOnly: Boolean = false,
) {
    val id get() = "$calendarId/$name/${recurrenceId.orEmpty()}"

    /** One of several that can be changed by itself. */
    val isOccurrence get() = recurring && !recurrenceId.isNullOrEmpty()

    /**
     * The first and last day it covers. One that ends at midnight does not
     * reach into the next day.
     */
    fun days(zone: ZoneId): ClosedRange<LocalDate> {
        val z = if (allDay) ZoneOffset.UTC else zone
        val first = start.atZone(z).toLocalDate()
        return first..(if (end > start) maxOf(first, end.minusMillis(1).atZone(z).toLocalDate()) else first)
    }

    /** Shown above the hours: all day, or over several days. */
    fun isLong(zone: ZoneId) = allDay || days(zone).let { it.start != it.endInclusive }
}

/** A new or changed event, as the server takes it. */
@Serializable
data class EventInput(
    val summary: String,
    val location: String,
    val description: String,
    @Serializable(InstantText::class) val start: Instant,
    @Serializable(InstantText::class) val end: Instant,
    val allDay: Boolean,
    val timeZone: String,
    val rrule: String,
    val attendees: List<EventPerson>,
    val alarms: List<Int>,
)

/** A meeting room: inviting its address books it. */
@Serializable
data class MeetingRoom(val id: String, val address: String, val name: String, val capacity: Int = 0, val location: String = "")

@Serializable
data class Busy(@Serializable(InstantText::class) val start: Instant, @Serializable(InstantText::class) val end: Instant)

/** When a person or room is busy. */
@Serializable
data class Availability(
    val email: String,
    /** person, room, or unknown for an address outside the workspace. */
    val kind: String,
    val name: String? = null,
    val busy: List<Busy> = emptyList(),
) {
    val isKnown get() = kind != "unknown"
    fun isBusy(from: Instant, to: Instant) = busy.any { it.start < to && it.end > from }
}

// Days

/** The whole weeks a month is shown in. */
fun YearMonth.grid(firstDay: DayOfWeek): List<LocalDate> {
    val first = atDay(1).with(TemporalAdjusters.previousOrSame(firstDay))
    val weeks = (ChronoUnit.DAYS.between(first, atEndOfMonth()) / 7 + 1).toInt()
    return List(weeks * 7) { first.plusDays(it.toLong()) }
}

/** Files events under the days of a month they cover: whole days first, then by time. */
fun eventsByDay(events: List<CalendarEvent>, month: YearMonth, zone: ZoneId): Map<LocalDate, List<CalendarEvent>> {
    val out = HashMap<LocalDate, MutableList<CalendarEvent>>()
    // Lists are keyed by the id.
    for (e in events.distinctBy { it.id }) {
        if (e.status == "CANCELLED") continue
        val covered = e.days(zone)
        var d = maxOf(covered.start, month.atDay(1))
        val last = minOf(covered.endInclusive, month.atEndOfMonth())
        while (d <= last) {
            out.getOrPut(d) { mutableListOf() } += e
            d = d.plusDays(1)
        }
    }
    val order = compareBy<CalendarEvent>({ !it.isLong(zone) }, { it.start }, { it.summary }, { it.id })
    return out.mapValues { it.value.sortedWith(order) }
}

/** Where an event goes in a day's column, in minutes from midnight. */
data class PlacedEvent(val event: CalendarEvent, val top: Int, val height: Int, val column: Int = 0, val columns: Int = 1)

/** Lays out one day's events, side by side where they overlap. None is drawn shorter than [minimum] minutes. */
fun layoutDay(events: List<CalendarEvent>, zone: ZoneId, minimum: Int = 30): List<PlacedEvent> {
    val spans = events.map { e ->
        val from = e.start.atZone(zone)
        val to = e.end.atZone(zone)
        val top = from.toLocalTime().toSecondOfDay() / 60
        // Midnight at the end is the bottom of the day.
        val bottom = if (from.toLocalDate() == to.toLocalDate()) to.toLocalTime().toSecondOfDay() / 60 else 24 * 60
        PlacedEvent(e, top, maxOf(minimum, bottom - top))
    }.sortedWith(compareBy({ it.top }, { -it.height }, { it.event.id }))
    val out = mutableListOf<PlacedEvent>()
    val cluster = mutableListOf<PlacedEvent>()
    var bottom = -1
    fun flush() {
        val columns = (cluster.maxOfOrNull { it.column } ?: 0) + 1
        cluster.mapTo(out) { it.copy(columns = columns) }
        cluster.clear()
    }
    for (s in spans) {
        if (s.top >= bottom) flush()
        val used = cluster.filter { it.top + it.height > s.top }.map { it.column }.toSet()
        cluster += s.copy(column = generateSequence(0) { it + 1 }.first { it !in used })
        bottom = maxOf(bottom, s.top + s.height)
    }
    flush()
    return out
}

/**
 * The first time a meeting of a length fits, Monday to Friday between 8:00
 * and 18:00, when nobody is busy: in steps of half an hour.
 */
fun findMeetingTime(busy: List<Busy>, after: Instant, until: Instant, length: Duration, zone: ZoneId): Instant? {
    val step = 30 * 60L
    var t = Instant.ofEpochSecond(Math.floorDiv(after.epochSecond + step - 1, step) * step)
    while (t + length <= until) {
        val local = t.atZone(zone)
        val end = t + length
        val begins = Duration.between(LocalTime.MIDNIGHT, local.toLocalTime())
        if (local.dayOfWeek <= DayOfWeek.FRIDAY && begins >= Duration.ofHours(8) && begins + length <= Duration.ofHours(18) &&
            busy.none { it.start < end && it.end > t }
        ) return t
        t = t.plusSeconds(step)
    }
    return null
}

// Editing

/** The simple repeat rules; anything else was made elsewhere. */
val repeatRules = listOf("", "FREQ=DAILY", "FREQ=WEEKLY;BYDAY=MO,TU,WE,TH,FR", "FREQ=WEEKLY", "FREQ=MONTHLY", "FREQ=YEARLY")

/**
 * Which of [repeatRules] a rule means for an event whose series starts on
 * [day], also when it spells out what is implied: a weekly rule on that
 * day's own weekday, a monthly one on its day of the month, `INTERVAL=1` or
 * `WKST`. Null for any other rule.
 */
fun matchingRepeat(rule: String, day: LocalDate): String? {
    if (rule in repeatRules) return rule
    val parts = mutableMapOf<String, String>()
    for (p in rule.split(';')) {
        val kv = p.split('=', limit = 2).map { it.trim().uppercase() }
        if (kv.size != 2 || kv[1].isEmpty() || kv[0] in parts) return null
        parts[kv[0]] = kv[1]
    }
    parts.remove("WKST")
    if (parts["INTERVAL"] == "1") parts.remove("INTERVAL")
    val freq = parts.remove("FREQ") ?: return null
    val weekday = listOf("MO", "TU", "WE", "TH", "FR", "SA", "SU")[day.dayOfWeek.value - 1]
    return when (freq) {
        "DAILY" -> "FREQ=DAILY".takeIf { parts.isEmpty() }
        "WEEKLY" -> {
            val by = parts.remove("BYDAY") ?: return "FREQ=WEEKLY".takeIf { parts.isEmpty() }
            if (parts.isNotEmpty()) return null
            val days = by.split(',').toSet()
            when (days) {
                setOf(weekday) -> "FREQ=WEEKLY"
                setOf("MO", "TU", "WE", "TH", "FR") -> "FREQ=WEEKLY;BYDAY=MO,TU,WE,TH,FR"
                else -> null
            }
        }
        "MONTHLY" -> {
            if (parts.remove("BYMONTHDAY")?.let { it.toIntOrNull() == day.dayOfMonth } == false) return null
            "FREQ=MONTHLY".takeIf { parts.isEmpty() }
        }
        "YEARLY" -> {
            if (parts.remove("BYMONTH")?.let { it.toIntOrNull() == day.monthValue } == false) return null
            if (parts.remove("BYMONTHDAY")?.let { it.toIntOrNull() == day.dayOfMonth } == false) return null
            "FREQ=YEARLY".takeIf { parts.isEmpty() }
        }
        else -> null
    }
}

/** [matchingRepeat] for a series starting at [start], read by the clock in [zone]. */
fun matchingRepeat(rule: String, start: Instant, zone: ZoneId): String? = matchingRepeat(rule, start.atZone(zone).toLocalDate())

/** Which of [repeatRules] its rule means; null for a custom rule or none at all. */
fun CalendarEvent.repeatKind(device: ZoneId = ZoneId.systemDefault()): String? {
    val rule = rrule?.takeIf { it.isNotEmpty() } ?: return null
    val zone = if (allDay) ZoneOffset.UTC else runCatching { ZoneId.of(timeZone) }.getOrNull() ?: device
    return matchingRepeat(rule, seriesStart ?: start, zone)
}

/** An event being written or changed. */
@Serializable
data class EventDraft(
    /** The event it changes; null for a new one. */
    val event: CalendarEvent? = null,
    val calendarId: String,
    val summary: String = "",
    val allDay: Boolean = false,
    /** By the clock in [zone]. For whole days only the dates count, and the last one is part of it. */
    @Serializable(LocalText::class) val start: LocalDateTime,
    @Serializable(LocalText::class) val end: LocalDateTime,
    val zone: String,
    val rule: String = "",
    val location: String = "",
    val notes: String = "",
    val guests: List<String> = emptyList(),
    /** Minutes before the start; null for none. */
    val reminder: Int? = null,
) {
    private val zoneId get() = ZoneId.of(zone)
    val startsAt: Instant get() = start.atZone(zoneId).toInstant()
    val endsAt: Instant get() = end.atZone(zoneId).toInstant()
    val endsBeforeItStarts get() = if (allDay) end.toLocalDate() < start.toLocalDate() else endsAt < startsAt

    /** Which of [repeatRules] the rule means; null for a custom one. */
    val repeatKind: String? get() = matchingRepeat(rule, (event?.seriesStart?.atZone(if (allDay) ZoneOffset.UTC else zoneId)?.toLocalDate()) ?: start.toLocalDate())

    /** Moves the event, keeping its length. */
    fun movedTo(to: LocalDateTime) = copy(start = to, end = to + Duration.between(start, end).coerceAtLeast(Duration.ZERO))

    /** Whole days, or from nine to ten on the first of them. */
    fun withAllDay(on: Boolean): EventDraft = when {
        on == allDay -> this
        // Ending at midnight is not a day more.
        on -> copy(allDay = true, end = if (end > start) end.minusNanos(1) else end)
        else -> start.toLocalDate().atTime(9, 0).let { copy(allDay = false, start = it, end = it.plusHours(1)) }
    }

    fun withGuest(email: String): EventDraft {
        val e = email.trim().lowercase()
        return if (e.isEmpty() || guests.any { it.lowercase() == e }) this else copy(guests = guests + e)
    }

    /** What to send: for the series when [series], where the first occurrence moves by as much as this one did. */
    fun input(series: Boolean): EventInput {
        val z = if (allDay) ZoneOffset.UTC else zoneId
        var from = if (allDay) start.toLocalDate().atStartOfDay() else start
        var to = if (allDay) maxOf(start, end).toLocalDate().plusDays(1).atStartOfDay() else end
        val first = event?.seriesStart
        if (event != null && series && event.isOccurrence && first != null) {
            // By the clock, so that the series keeps its time across a change to or from summer time.
            val length = Duration.between(from, to)
            from = first.atZone(z).toLocalDateTime() + Duration.between(event.start.atZone(z).toLocalDateTime(), from)
            to = from + length
        }
        // Reminders this screen does not show are kept.
        val alarms = if (event != null && reminder == event.alarms.firstOrNull()) event.alarms else listOfNotNull(reminder)
        return EventInput(summary.trim(), location, notes, from.atZone(z).toInstant(), to.atZone(z).toInstant(), allDay, if (allDay) "" else zone, rule,
            guests.map { EventPerson(it) }, alarms)
    }

    companion object {
        /** A new event of an hour. */
        fun at(calendarId: String, start: LocalDateTime, zone: ZoneId = ZoneId.systemDefault()) =
            EventDraft(calendarId = calendarId, start = start, end = start.plusHours(1), zone = zone.id, reminder = 10)

        fun of(e: CalendarEvent, device: ZoneId = ZoneId.systemDefault()): EventDraft {
            val zone = runCatching { ZoneId.of(e.timeZone) }.getOrNull() ?: device
            val z = if (e.allDay) ZoneOffset.UTC else zone
            val start = e.start.atZone(z).toLocalDateTime()
            val end = e.end.atZone(z).toLocalDateTime()
            return EventDraft(
                event = e, calendarId = e.calendarId, summary = e.summary, allDay = e.allDay, start = start,
                end = if (e.allDay) maxOf(start, end.minusDays(1)) else end, zone = zone.id, rule = e.rrule.orEmpty(), location = e.location, notes = e.description,
                guests = e.attendees.map { it.email }.filter { it != e.organizer?.email }, reminder = e.alarms.firstOrNull(),
            )
        }
    }
}
