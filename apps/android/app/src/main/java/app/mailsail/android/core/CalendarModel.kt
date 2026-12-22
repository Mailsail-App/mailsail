package app.mailsail.android.core

import java.time.LocalDate
import java.time.YearMonth
import java.time.ZoneId
import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.async
import kotlinx.coroutines.coroutineScope
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.flow.update
import kotlinx.serialization.KSerializer
import kotlinx.serialization.builtins.ListSerializer

/**
 * An account's calendars, read a few months at a time. What was seen last is
 * kept on the device, so the calendar opens at once and without a network.
 * Used from the main thread.
 */
class CalendarModel(val account: Account, val zone: ZoneId = ZoneId.systemDefault()) {
    val calendars = MutableStateFlow<List<EventCalendar>>(emptyList())
    /** The events of each day of the months read so far. */
    val months = MutableStateFlow<Map<YearMonth, Map<LocalDate, List<CalendarEvent>>>>(emptyMap())
    val loading = MutableStateFlow(false)
    /** Why the last read failed. */
    val failure = MutableStateFlow<Exception?>(null)
    /** Calendars the user turned off. */
    val hidden = MutableStateFlow<Set<String>>(emptySet())

    /** Months read from the server since they last changed. */
    private val fresh = HashSet<YearMonth>()
    /** Goes up with every change, so answers from before it are dropped. */
    private var version = 0
    private var reading = 0

    /** Reads a month and those around it, unless they are here. */
    suspend fun show(month: YearMonth) {
        if (calendars.value.isEmpty()) {
            hidden.value = account.mail.state(HIDDEN)?.split(' ')?.filter { it.isNotEmpty() }?.toSet().orEmpty()
            stored(LIST, EventCalendar.serializer())?.let { calendars.value = it }
        }
        val wanted = (-1L..1L).map(month::plusMonths)
        for (m in wanted) {
            if (m !in months.value) stored(MONTH + m, CalendarEvent.serializer())?.let { place(it, m) }
        }
        if (fresh.containsAll(wanted)) return
        val asked = version
        reading++
        loading.value = true
        try {
            val (cals, events) = coroutineScope {
                val list = async { account.api.calendars() }
                val found = async { account.api.events(wanted.first().atDay(1).atStartOfDay(zone).toInstant(), wanted.last().plusMonths(1).atDay(1).atStartOfDay(zone).toInstant()) }
                list.await() to found.await()
            }
            if (asked != version) return
            calendars.value = cals
            keep(LIST, EventCalendar.serializer(), cals)
            val now = YearMonth.now(zone)
            for (m in wanted) {
                place(events, m)
                fresh += m
                // Only the time around now is worth keeping.
                if (m >= now.minusMonths(2) && m <= now.plusMonths(6)) {
                    keep(MONTH + m, CalendarEvent.serializer(), months.value[m].orEmpty().values.flatten().distinctBy { it.id })
                }
            }
            account.mail.forgetMonths(MONTH + now.minusMonths(2))
            failure.value = null
        } catch (e: CancellationException) {
            throw e
        } catch (e: Exception) {
            failure.value = e
        } finally {
            reading--
            loading.value = reading > 0
        }
    }

    /** Reads again what a month's screen shows; the rest when it is shown. */
    suspend fun reload(month: YearMonth) {
        version++
        fresh.clear()
        show(month)
    }

    suspend fun setHidden(id: String, on: Boolean) {
        hidden.update { if (on) it + id else it - id }
        account.mail.setState(HIDDEN, hidden.value.joinToString(" "))
    }

    /** Adds or changes an event. [only] changes just this occurrence. */
    suspend fun save(draft: EventDraft, only: Boolean) {
        val e = draft.event
        if (e == null) account.api.createEvent(draft.calendarId, draft.input(false)) else account.api.updateEvent(e, only, draft.input(!only))
    }

    private fun place(events: List<CalendarEvent>, m: YearMonth) = months.update { it + (m to eventsByDay(events, m, zone)) }

    private suspend fun <T> stored(key: String, one: KSerializer<T>): List<T>? =
        account.mail.state(key)?.let { runCatching { apiJson.decodeFromString(ListSerializer(one), it) }.getOrNull() }

    private suspend fun <T> keep(key: String, one: KSerializer<T>, list: List<T>) =
        account.mail.setState(key, apiJson.encodeToString(ListSerializer(one), list))

    private companion object {
        const val LIST = "calendar:list"
        const val MONTH = "calendar:month:"
        /** Not under "calendar:": clearing the cache keeps the choice. */
        const val HIDDEN = "hiddenCalendars"
    }
}

/** Where new events go. */
fun List<EventCalendar>.forNewEvents() = firstOrNull { it.isWritable && it.isDefault && it.access == "owner" } ?: firstOrNull { it.isWritable }
