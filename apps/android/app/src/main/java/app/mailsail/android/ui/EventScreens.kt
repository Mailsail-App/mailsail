package app.mailsail.android.ui

import android.app.DatePickerDialog
import android.app.TimePickerDialog
import android.text.format.DateFormat
import android.text.format.DateUtils
import androidx.activity.compose.BackHandler
import androidx.compose.foundation.background
import androidx.compose.foundation.border
import androidx.compose.foundation.clickable
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.BoxWithConstraints
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.ColumnScope
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.RowScope
import androidx.compose.foundation.layout.fillMaxHeight
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.heightIn
import androidx.compose.foundation.layout.imePadding
import androidx.compose.foundation.layout.offset
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.layout.width
import androidx.compose.foundation.lazy.LazyColumn
import androidx.compose.foundation.lazy.items
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.foundation.text.KeyboardActions
import androidx.compose.foundation.text.KeyboardOptions
import androidx.compose.foundation.text.selection.SelectionContainer
import androidx.compose.foundation.verticalScroll
import androidx.compose.material.icons.Icons
import androidx.compose.material.icons.automirrored.filled.ArrowBack
import androidx.compose.material.icons.filled.Check
import androidx.compose.material.icons.filled.Close
import androidx.compose.material.icons.filled.Delete
import androidx.compose.material.icons.filled.Edit
import androidx.compose.material.icons.filled.MeetingRoom
import androidx.compose.material.icons.filled.Notifications
import androidx.compose.material.icons.filled.Place
import androidx.compose.material.icons.filled.Repeat
import androidx.compose.material.icons.filled.Schedule
import androidx.compose.material3.AlertDialog
import androidx.compose.material3.CircularProgressIndicator
import androidx.compose.material3.DropdownMenu
import androidx.compose.material3.DropdownMenuItem
import androidx.compose.material3.ExperimentalMaterial3Api
import androidx.compose.material3.HorizontalDivider
import androidx.compose.material3.Icon
import androidx.compose.material3.IconButton
import androidx.compose.material3.ListItem
import androidx.compose.material3.ListItemDefaults
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.OutlinedTextField
import androidx.compose.material3.Scaffold
import androidx.compose.material3.Switch
import androidx.compose.material3.Text
import androidx.compose.material3.TextButton
import androidx.compose.material3.TopAppBar
import androidx.compose.material3.TopAppBarDefaults
import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.produceState
import androidx.compose.runtime.remember
import androidx.compose.runtime.rememberCoroutineScope
import androidx.compose.runtime.saveable.rememberSaveable
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.graphics.vector.ImageVector
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.res.pluralStringResource
import androidx.compose.ui.res.stringResource
import androidx.compose.ui.semantics.clearAndSetSemantics
import androidx.compose.ui.semantics.contentDescription
import androidx.compose.ui.text.LinkAnnotation
import androidx.compose.ui.text.SpanStyle
import androidx.compose.ui.text.TextLinkStyles
import androidx.compose.ui.text.buildAnnotatedString
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.input.ImeAction
import androidx.compose.ui.text.input.KeyboardType
import androidx.compose.ui.text.style.TextDecoration
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.text.withLink
import androidx.compose.ui.unit.dp
import app.mailsail.android.R
import app.mailsail.android.core.Availability
import app.mailsail.android.core.CalendarEvent
import app.mailsail.android.core.EventDraft
import app.mailsail.android.core.EventPerson
import app.mailsail.android.core.MeetingRoom
import app.mailsail.android.core.findMeetingTime
import app.mailsail.android.core.repeatKind
import app.mailsail.android.core.repeatRules
import java.time.Duration
import java.time.Instant
import java.time.LocalDate
import java.time.LocalDateTime
import java.time.ZoneId
import java.time.format.TextStyle
import java.util.Locale
import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.delay
import kotlinx.coroutines.launch

@OptIn(ExperimentalMaterial3Api::class)
@Composable
private fun EventPage(title: Int, onClose: () -> Unit, actions: @Composable RowScope.() -> Unit, content: @Composable ColumnScope.() -> Unit) {
    Scaffold(
        containerColor = MaterialTheme.colorScheme.background,
        topBar = {
            TopAppBar(
                title = { Text(stringResource(title), fontWeight = FontWeight.SemiBold) },
                colors = TopAppBarDefaults.topAppBarColors(containerColor = MaterialTheme.colorScheme.background),
                navigationIcon = { IconButton(onClose, Modifier.testTag("back")) { Icon(Icons.AutoMirrored.Filled.ArrowBack, stringResource(R.string.back)) } },
                actions = actions,
            )
        },
    ) { pad ->
        Column(Modifier.padding(pad).imePadding().verticalScroll(rememberScrollState()).padding(16.dp), verticalArrangement = Arrangement.spacedBy(14.dp), content = content)
    }
}

@Composable
private fun Line() = HorizontalDivider(color = MaterialTheme.colorScheme.outlineVariant)

@Composable
private fun repeatName(rule: String) = stringResource(
    when (rule) {
        "" -> R.string.cal_never
        "FREQ=DAILY" -> R.string.cal_daily
        "FREQ=WEEKLY;BYDAY=MO,TU,WE,TH,FR" -> R.string.cal_weekdays
        "FREQ=WEEKLY" -> R.string.cal_weekly
        "FREQ=MONTHLY" -> R.string.cal_monthly
        "FREQ=YEARLY" -> R.string.cal_yearly
        else -> R.string.cal_custom
    },
)

@Composable
private fun reminderName(m: Int?): String = when {
    m == null -> stringResource(R.string.cal_no_reminder)
    m == 0 -> stringResource(R.string.cal_at_start)
    m % 1440 == 0 -> pluralStringResource(R.plurals.cal_days, m / 1440, m / 1440)
    m % 60 == 0 -> pluralStringResource(R.plurals.cal_hours, m / 60, m / 60)
    else -> pluralStringResource(R.plurals.cal_minutes, m, m)
}

// An event

private val link = Regex("https?://[^\\s<>\"]+")

/** Text with its links to tap, such as a meeting's address. */
@Composable
private fun Linked(text: String) {
    val style = TextLinkStyles(SpanStyle(color = MaterialTheme.colorScheme.primary, textDecoration = TextDecoration.Underline))
    SelectionContainer {
        Text(buildAnnotatedString {
            var from = 0
            for (m in link.findAll(text)) {
                // The end of the sentence is not part of it.
                val url = m.value.trimEnd('.', ',', ';', ':', '!', '?', ')', ']')
                append(text.substring(from, m.range.first))
                withLink(LinkAnnotation.Url(url, style)) { append(url) }
                from = m.range.first + url.length
            }
            append(text.substring(from))
        })
    }
}

@Composable
private fun Fact(icon: ImageVector, content: @Composable () -> Unit) =
    Row(horizontalArrangement = Arrangement.spacedBy(12.dp)) {
        Icon(icon, null, Modifier.size(20.dp), tint = MaterialTheme.colorScheme.onSurfaceVariant)
        content()
    }

/** One event, to read, change or delete. */
@Composable
internal fun EventScreen(data: CalendarData, e: CalendarEvent, onClose: () -> Unit, onEdit: () -> Unit, onDeleted: () -> Unit) {
    val context = LocalContext.current
    val scope = rememberCoroutineScope()
    var deleting by remember { mutableStateOf(false) }
    var busy by remember { mutableStateOf(false) }
    var failure by remember { mutableStateOf<String?>(null) }
    BackHandler(onBack = onClose)

    fun delete(only: Boolean) {
        deleting = false
        busy = true
        scope.launch {
            try {
                data.model.account.api.deleteEvent(e, only)
                onDeleted()
            } catch (x: CancellationException) {
                throw x
            } catch (x: Exception) {
                failure = problem(context, x)
            } finally {
                busy = false
            }
        }
    }

    EventPage(R.string.cal_event, onClose, actions = {
        if (data.canChange(e)) {
            IconButton({ deleting = true }, Modifier.testTag("deleteEvent"), enabled = !busy) { Icon(Icons.Default.Delete, stringResource(R.string.cal_delete)) }
            IconButton(onEdit, Modifier.testTag("editEvent"), enabled = !busy) { Icon(Icons.Default.Edit, stringResource(R.string.cal_change)) }
        }
    }) {
        Problem(failure)
        Text(eventTitle(e), style = MaterialTheme.typography.titleLarge, fontWeight = FontWeight.SemiBold)
        Fact(Icons.Default.Schedule) { Text(eventTime(context, e, data.model.zone, true)) }
        if (!e.rrule.isNullOrEmpty()) Fact(Icons.Default.Repeat) { Text(repeatName(e.repeatKind() ?: e.rrule), Modifier.testTag("eventRepeatText")) }
        if (e.location.isNotEmpty()) Fact(Icons.Default.Place) { Linked(e.location) }
        e.alarms.firstOrNull()?.let { m -> Fact(Icons.Default.Notifications) { Text(reminderName(m)) } }
        data.of(e)?.let { c ->
            Row(horizontalArrangement = Arrangement.spacedBy(16.dp), verticalAlignment = Alignment.CenterVertically, modifier = Modifier.padding(start = 4.dp)) {
                CalendarDot(c)
                Text(c.name)
            }
        }
        if (e.attendees.isNotEmpty()) {
            Text(stringResource(R.string.cal_guests), style = MaterialTheme.typography.titleSmall)
            Card {
                e.attendees.forEachIndexed { i, p ->
                    if (i > 0) Line()
                    Guest(p, p.email == e.organizer?.email)
                }
            }
        }
        if (e.description.isNotEmpty()) {
            Text(stringResource(R.string.cal_description), style = MaterialTheme.typography.titleSmall)
            Linked(e.description)
        }
    }
    if (deleting) AlertDialog(
        onDismissRequest = { deleting = false },
        title = { Text(stringResource(R.string.cal_delete_q)) },
        text = if (!e.isOccurrence) null else ({
            Column {
                TextButton({ delete(true) }, Modifier.testTag("deleteOnly")) { Text(stringResource(R.string.cal_only), color = MaterialTheme.colorScheme.error) }
                TextButton({ delete(false) }, Modifier.testTag("deleteSeries")) { Text(stringResource(R.string.cal_series), color = MaterialTheme.colorScheme.error) }
            }
        }),
        confirmButton = {
            if (!e.isOccurrence) TextButton({ delete(false) }, Modifier.testTag("confirmDeleteEvent")) { Text(stringResource(R.string.delete), color = MaterialTheme.colorScheme.error) }
        },
        dismissButton = { TextButton({ deleting = false }) { Text(stringResource(R.string.cancel)) } },
    )
}

@Composable
private fun Guest(p: EventPerson, organizer: Boolean) = ListItem(
    colors = ListItemDefaults.colors(containerColor = Color.Transparent),
    headlineContent = { Text(p.name?.ifEmpty { null } ?: p.email, maxLines = 1, overflow = TextOverflow.Ellipsis) },
    supportingContent = if (organizer) ({ Text(stringResource(R.string.cal_organizer)) }) else null,
    trailingContent = {
        when (p.status) {
            "ACCEPTED" -> Text(stringResource(R.string.cal_going), color = MaterialTheme.colorScheme.primary)
            "DECLINED" -> Text(stringResource(R.string.cal_not_going), color = MaterialTheme.colorScheme.error)
            "TENTATIVE" -> Text(stringResource(R.string.cal_maybe))
            else -> Text(stringResource(R.string.cal_no_answer))
        }
    },
)

// Writing one

/** A row that opens a menu of choices. */
@Composable
private fun <T> Choice(title: Int, chosen: T, all: List<T>, tag: String, name: @Composable (T) -> String, onPick: (T) -> Unit) {
    var open by remember { mutableStateOf(false) }
    Box {
        ListItem(
            colors = ListItemDefaults.colors(containerColor = Color.Transparent),
            headlineContent = { Text(stringResource(title)) },
            supportingContent = { Text(name(chosen)) },
            modifier = Modifier.clickable { open = true }.testTag(tag),
        )
        DropdownMenu(open, { open = false }) {
            all.forEach { v ->
                DropdownMenuItem({ Text(name(v)) }, { open = false; onPick(v) }, trailingIcon = if (v == chosen) ({ Icon(Icons.Default.Check, null) }) else null)
            }
        }
    }
}

/** A day, and a time unless it is for whole days, by the clock. */
@Composable
private fun TimeRow(title: Int, at: LocalDateTime, allDay: Boolean, tag: String, onPick: (LocalDateTime) -> Unit) {
    val context = LocalContext.current
    Row(Modifier.fillMaxWidth().padding(start = 16.dp, end = 4.dp), verticalAlignment = Alignment.CenterVertically) {
        Text(stringResource(title), Modifier.weight(1f), style = MaterialTheme.typography.bodyLarge)
        TextButton({
            DatePickerDialog(context, { _, y, m, d -> onPick(LocalDate.of(y, m + 1, d).atTime(at.toLocalTime())) }, at.year, at.monthValue - 1, at.dayOfMonth).show()
        }, Modifier.testTag("${tag}Date")) {
            Text(dateText(context, at.toLocalDate(), DateUtils.FORMAT_SHOW_DATE or DateUtils.FORMAT_SHOW_YEAR or DateUtils.FORMAT_SHOW_WEEKDAY or DateUtils.FORMAT_ABBREV_ALL))
        }
        if (!allDay) TextButton({
            TimePickerDialog(context, { _, h, m -> onPick(at.toLocalDate().atTime(h, m)) }, at.hour, at.minute, DateFormat.is24HourFormat(context)).show()
        }, Modifier.testTag("${tag}Time")) { Text(timeText(context, at.toLocalTime())) }
    }
}

private val reminders = listOf(null, 0, 5, 10, 30, 60, 1440)

/** Writes a new event, or changes one. */
@Composable
internal fun EventEditor(data: CalendarData, draft: EventDraft, onChange: (EventDraft) -> Unit, onClose: () -> Unit, onSaved: () -> Unit) {
    val context = LocalContext.current
    val scope = rememberCoroutineScope()
    val account = data.model.account
    val event = draft.event
    val occurrence = event?.isOccurrence == true
    // For an occurrence: change only this one.
    var only by rememberSaveable { mutableStateOf(true) }
    var typed by rememberSaveable { mutableStateOf("") }
    var zones by remember { mutableStateOf(false) }
    var saving by remember { mutableStateOf(false) }
    var failure by remember { mutableStateOf<String?>(null) }
    // Without rooms to offer, there is no button for them.
    val rooms by produceState(emptyList<MeetingRoom>(), account) { value = try { account.api.rooms() } catch (e: CancellationException) { throw e } catch (_: Exception) { emptyList() } }
    BackHandler { if (!saving) onClose() }

    /** The draft with the addresses typed so far. */
    fun withTyped(text: String): EventDraft = parseAddresses(text).fold(draft) { d, a -> d.withGuest(a.email) }

    fun save() {
        val rest = typed.split(',', ';', ' ').firstOrNull { it.isNotBlank() && !isAddress(it.trim()) }
        if (rest != null) {
            failure = context.getString(R.string.cal_not_address, rest)
            return
        }
        val d = withTyped(typed)
        typed = ""
        onChange(d)
        saving = true
        failure = null
        scope.launch {
            try {
                data.model.save(d, occurrence && only)
                onSaved()
            } catch (e: CancellationException) {
                throw e
            } catch (e: Exception) {
                failure = problem(context, e)
            } finally {
                saving = false
            }
        }
    }

    EventPage(if (event == null) R.string.cal_new else R.string.cal_edit, { if (!saving) onClose() }, actions = {
        TextButton(::save, Modifier.testTag("saveEvent"), enabled = !saving && !draft.endsBeforeItStarts) { Text(stringResource(R.string.save)) }
    }) {
        Problem(failure)
        val field = RoundedCornerShape(14.dp)
        OutlinedTextField(draft.summary, { onChange(draft.copy(summary = it)) }, Modifier.fillMaxWidth().testTag("eventTitle"), label = { Text(stringResource(R.string.cal_title)) }, singleLine = true, shape = field)
        Card {
            val writable = data.calendars.filter { it.isWritable }
            if (event == null && writable.size > 1) {
                Choice(R.string.calendar, draft.calendarId, writable.map { it.id }, "eventCalendar", { id -> writable.firstOrNull { it.id == id }?.name.orEmpty() }) { onChange(draft.copy(calendarId = it)) }
                Line()
            }
            if (occurrence) {
                Choice(R.string.cal_apply, only, listOf(true, false), "eventScope", { stringResource(if (it) R.string.cal_only else R.string.cal_series) }) { only = it }
                Line()
            }
            ListItem(
                colors = ListItemDefaults.colors(containerColor = Color.Transparent),
                headlineContent = { Text(stringResource(R.string.cal_all_day)) },
                trailingContent = { Switch(draft.allDay, { onChange(draft.withAllDay(it)) }, Modifier.testTag("eventAllDay")) },
            )
            TimeRow(R.string.cal_starts, draft.start, draft.allDay, "eventStart") { onChange(draft.movedTo(it)) }
            TimeRow(R.string.cal_ends, draft.end, draft.allDay, "eventEnd") { onChange(draft.copy(end = it)) }
            if (draft.endsBeforeItStarts) Text(stringResource(R.string.cal_order), Modifier.padding(horizontal = 16.dp, vertical = 6.dp), color = MaterialTheme.colorScheme.error, style = MaterialTheme.typography.bodySmall)
            if (!draft.allDay) {
                Line()
                ListItem(
                    colors = ListItemDefaults.colors(containerColor = Color.Transparent),
                    headlineContent = { Text(stringResource(R.string.cal_zone)) }, supportingContent = { Text(zoneName(draft.zone)) },
                    modifier = Modifier.clickable { zones = true }.testTag("eventZone"),
                )
            }
            if (!(occurrence && only)) {
                Line()
                // A rule made elsewhere stays to be chosen; one that spells out a simple rule shows as it.
                val rules = repeatRules + listOfNotNull(event?.rrule?.takeIf { it.isNotEmpty() && event.repeatKind() == null })
                val chosen = draft.repeatKind ?: draft.rule
                Choice(R.string.cal_repeat, chosen, rules, "eventRepeat", { repeatName(it) }) { if (it != chosen) onChange(draft.copy(rule = it)) }
            }
            Line()
            val choices = (reminders + event?.alarms?.firstOrNull()).distinct().sortedBy { it ?: -1 }
            Choice(R.string.cal_reminder, draft.reminder, choices, "eventReminder", { reminderName(it) }) { onChange(draft.copy(reminder = it)) }
        }
        OutlinedTextField(draft.location, { onChange(draft.copy(location = it)) }, Modifier.fillMaxWidth().testTag("eventLocation"), label = { Text(stringResource(R.string.cal_location)) }, singleLine = true, shape = field)

        Text(stringResource(R.string.cal_guests), style = MaterialTheme.typography.titleSmall)
        draft.guests.forEach { g ->
            val room = rooms.firstOrNull { it.address.equals(g, ignoreCase = true) }
            Row(verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(12.dp)) {
                if (room != null) Icon(Icons.Default.MeetingRoom, null, Modifier.size(28.dp), tint = MaterialTheme.colorScheme.onSurfaceVariant) else GmailAvatar("", g, 28.dp)
                Text(if (room != null) roomName(room) else g, Modifier.weight(1f), maxLines = 1, overflow = TextOverflow.Ellipsis)
                IconButton({ onChange(draft.copy(guests = draft.guests - g)) }) { Icon(Icons.Default.Close, stringResource(R.string.cal_remove)) }
            }
        }
        OutlinedTextField(
            typed, { t ->
                // A separator ends an address, as does picking a suggestion.
                if (t.isNotEmpty() && t.last() in ", ;\n" && parseAddresses(t).isNotEmpty() && parseAddresses(t).all { isAddress(it.email) }) {
                    onChange(withTyped(t))
                    typed = ""
                } else typed = t
            },
            Modifier.fillMaxWidth().testTag("eventGuests"), label = { Text(stringResource(R.string.cal_add_guests)) }, singleLine = true, shape = field,
            keyboardOptions = KeyboardOptions(keyboardType = KeyboardType.Email, autoCorrectEnabled = false, imeAction = ImeAction.Done),
            keyboardActions = KeyboardActions(onDone = {
                if (isAddress(typed.trim())) {
                    onChange(withTyped(typed))
                    typed = ""
                }
            }),
        )
        RecipientSuggestions(account, typed) { onChange(withTyped(it)); typed = "" }
        val free = rooms.filter { r -> draft.guests.none { it.equals(r.address, ignoreCase = true) } }
        if (free.isNotEmpty()) {
            var open by remember { mutableStateOf(false) }
            Box {
                TextButton({ open = true }, Modifier.testTag("eventRoom")) {
                    Icon(Icons.Default.MeetingRoom, null, Modifier.padding(end = 8.dp).size(20.dp))
                    Text(stringResource(R.string.cal_add_room))
                }
                DropdownMenu(open, { open = false }) { free.forEach { r -> DropdownMenuItem({ Text(roomName(r)) }, { open = false; onChange(draft.withGuest(r.address)) }) } }
            }
        }
        Hint(R.string.cal_guests_hint)
        if (!draft.allDay && !draft.endsBeforeItStarts && draft.guests.isNotEmpty()) {
            val organizer = event?.organizer?.email ?: data.calendars.firstOrNull { it.id == draft.calendarId }?.ownerEmail?.ifEmpty { null } ?: account.user.email
            AvailabilitySection(data, draft, organizer, onChange)
        }
        OutlinedTextField(draft.notes, { onChange(draft.copy(notes = it)) }, Modifier.fillMaxWidth().testTag("eventNotes"), label = { Text(stringResource(R.string.cal_description)) }, minLines = 3, shape = field)
    }
    if (zones) ZoneDialog(draft.zone, { zones = false }) { zones = false; onChange(draft.copy(zone = it)) }
}

@Composable
private fun roomName(r: MeetingRoom) =
    listOf(r.name, if (r.capacity > 0) pluralStringResource(R.plurals.cal_seats, r.capacity, r.capacity) else "", r.location).filter { it.isNotEmpty() }.joinToString(" · ")

private fun zoneName(id: String): String {
    val city = id.substringAfterLast('/').replace('_', ' ')
    return "$city (${ZoneId.of(id).getDisplayName(TextStyle.SHORT, Locale.getDefault())})"
}

@Composable
private fun ZoneDialog(zone: String, onDismiss: () -> Unit, onPick: (String) -> Unit) {
    var search by remember { mutableStateOf("") }
    // Places only, without the old names and the offsets.
    val all = remember {
        ZoneId.getAvailableZoneIds().filter { id -> id == "UTC" || ('/' in id && listOf("Etc/", "SystemV/", "US/").none { id.startsWith(it) }) }.sorted()
            .map { it to it.replace('_', ' ') + " " + ZoneId.of(it).getDisplayName(TextStyle.FULL, Locale.getDefault()) }
    }
    AlertDialog(
        onDismissRequest = onDismiss,
        title = { Text(stringResource(R.string.cal_zone)) },
        text = {
            Column {
                OutlinedTextField(search, { search = it }, Modifier.fillMaxWidth().testTag("zoneSearch"), singleLine = true, shape = RoundedCornerShape(14.dp))
                LazyColumn(Modifier.heightIn(max = 360.dp).padding(top = 8.dp)) {
                    items(all.filter { it.second.contains(search.trim(), ignoreCase = true) }, { it.first }) { (id, _) ->
                        Row(Modifier.fillMaxWidth().clickable { onPick(id) }.padding(vertical = 12.dp), verticalAlignment = Alignment.CenterVertically) {
                            Text(id.replace('_', ' '), Modifier.weight(1f))
                            if (id == zone) Icon(Icons.Default.Check, null, tint = MaterialTheme.colorScheme.primary)
                        }
                    }
                }
            }
        },
        confirmButton = {},
        dismissButton = { TextButton(onDismiss) { Text(stringResource(R.string.cancel)) } },
    )
}

// Who is free

private const val FIRST_HOUR = 7
private const val LAST_HOUR = 21
private const val SEARCH_DAYS = 14

/**
 * When each guest and room is busy on the event's day, and the next time that
 * suits everyone. Only times are shown, never what the events are.
 */
@Composable
private fun AvailabilitySection(data: CalendarData, draft: EventDraft, organizer: String, onChange: (EventDraft) -> Unit) {
    val context = LocalContext.current
    val scope = rememberCoroutineScope()
    val api = data.model.account.api
    val zone = ZoneId.of(draft.zone)
    val people = (listOf(organizer) + draft.guests).map { it.lowercase() }.filter { it.isNotEmpty() }.distinct()
    val day = draft.start.toLocalDate()
    var rows by remember { mutableStateOf<List<Availability>?>(null) }
    var searching by remember { mutableStateOf(false) }
    var nothingFound by remember { mutableStateOf(false) }
    var failure by remember { mutableStateOf<String?>(null) }

    LaunchedEffect(people, day, draft.zone) {
        delay(300)
        nothingFound = false
        try {
            rows = api.freeBusy(people, day.atStartOfDay(zone).toInstant(), day.plusDays(1).atStartOfDay(zone).toInstant(), draft.event?.uid)
            failure = null
        } catch (e: CancellationException) {
            throw e
        } catch (e: Exception) {
            failure = problem(context, e)
        }
    }

    /** Moves the event to the next time everyone is free. */
    fun find(clashing: Boolean) {
        searching = true
        nothingFound = false
        scope.launch {
            try {
                val from = maxOf(draft.startsAt, Instant.now())
                val until = from + Duration.ofDays(SEARCH_DAYS.toLong())
                val found = api.freeBusy(people, from, until, draft.event?.uid)
                // Where it already suits everyone, the time after that.
                val slot = findMeetingTime(found.filter { it.isKnown }.flatMap { it.busy }, if (clashing) from else from.plusSeconds(1800), until, Duration.between(draft.startsAt, draft.endsAt), zone)
                if (slot != null) onChange(draft.movedTo(slot.atZone(zone).toLocalDateTime())) else nothingFound = true
                failure = null
            } catch (e: CancellationException) {
                throw e
            } catch (e: Exception) {
                failure = problem(context, e)
            } finally {
                searching = false
            }
        }
    }

    Text(stringResource(R.string.cal_availability), style = MaterialTheme.typography.titleSmall)
    Problem(failure)
    val all = rows
    if (all == null) {
        if (failure == null) Loading()
        return
    }
    val known = all.any { it.isKnown }
    val clashes = all.count { it.isKnown && it.isBusy(draft.startsAt, draft.endsAt) }
    if (known) Text(
        if (clashes == 0) stringResource(R.string.cal_all_free) else pluralStringResource(R.plurals.cal_busy, clashes, clashes), Modifier.testTag("availability"),
        color = if (clashes == 0) MaterialTheme.colorScheme.primary else MaterialTheme.colorScheme.error, fontWeight = FontWeight.Medium,
    )
    all.forEach { BusyRow(it, draft, zone, day) }
    Row(verticalAlignment = Alignment.CenterVertically) {
        TextButton({ find(clashes > 0) }, Modifier.testTag("findTime"), enabled = known && !searching) { Text(stringResource(R.string.cal_find)) }
        if (searching) CircularProgressIndicator(Modifier.size(16.dp), strokeWidth = 2.dp)
    }
    if (nothingFound) Text(pluralStringResource(R.plurals.cal_no_time, SEARCH_DAYS, SEARCH_DAYS), style = MaterialTheme.typography.bodySmall)
    Hint(R.string.cal_busy_hint)
}

/** The working hours of the day, with what is taken and where the event is. */
@Composable
private fun BusyRow(a: Availability, draft: EventDraft, zone: ZoneId, day: LocalDate) {
    val scheme = MaterialTheme.colorScheme
    val name = a.name?.ifEmpty { null } ?: a.email
    val busy = a.isKnown && a.isBusy(draft.startsAt, draft.endsAt)
    val outside = stringResource(R.string.cal_outside)
    val spoken = if (!a.isKnown) "$name, $outside" else stringResource(if (busy) R.string.cal_is_busy else R.string.cal_is_free, name)
    Column(Modifier.clearAndSetSemantics { contentDescription = spoken }, verticalArrangement = Arrangement.spacedBy(5.dp)) {
        Text(name, style = MaterialTheme.typography.bodySmall, color = if (busy) scheme.error else scheme.onSurface, maxLines = 1, overflow = TextOverflow.Ellipsis)
        if (!a.isKnown) {
            Text(outside, style = MaterialTheme.typography.labelSmall, color = scheme.onSurfaceVariant)
            return@Column
        }
        val first = day.atTime(FIRST_HOUR, 0).atZone(zone).toEpochSecond()
        val span = day.atTime(LAST_HOUR, 0).atZone(zone).toEpochSecond() - first
        fun at(t: Instant) = ((t.epochSecond - first).toFloat() / span).coerceIn(0f, 1f)
        BoxWithConstraints(Modifier.fillMaxWidth().height(14.dp).clip(RoundedCornerShape(4.dp)).background(scheme.surfaceContainerHigh)) {
            val width = maxWidth
            a.busy.forEach { b -> Box(Modifier.offset(x = width * at(b.start)).width(width * (at(b.end) - at(b.start))).fillMaxHeight().background(scheme.onSurfaceVariant.copy(alpha = 0.6f))) }
            val from = at(draft.startsAt)
            Box(
                Modifier.offset(x = minOf(width - 4.dp, width * from)).width(maxOf(4.dp, width * (at(draft.endsAt) - from))).fillMaxHeight()
                    .border(2.dp, if (busy) scheme.error else scheme.primary, RoundedCornerShape(3.dp)),
            )
        }
    }
}
