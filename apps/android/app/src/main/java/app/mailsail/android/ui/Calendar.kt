package app.mailsail.android.ui

import android.content.Context
import android.text.format.DateUtils
import androidx.compose.foundation.background
import androidx.compose.foundation.clickable
import androidx.compose.foundation.gestures.detectHorizontalDragGestures
import androidx.compose.foundation.gestures.detectTapGestures
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.BoxWithConstraints
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.PaddingValues
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.fillMaxHeight
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.heightIn
import androidx.compose.foundation.layout.offset
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.layout.width
import androidx.compose.foundation.lazy.LazyColumn
import androidx.compose.foundation.lazy.LazyListState
import androidx.compose.foundation.lazy.items
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.foundation.verticalScroll
import androidx.compose.material.icons.Icons
import androidx.compose.material.icons.automirrored.filled.KeyboardArrowLeft
import androidx.compose.material.icons.automirrored.filled.KeyboardArrowRight
import androidx.compose.material.icons.filled.Add
import androidx.compose.material.icons.filled.CalendarMonth
import androidx.compose.material.icons.filled.CalendarViewDay
import androidx.compose.material.icons.filled.CalendarViewWeek
import androidx.compose.material.icons.filled.Check
import androidx.compose.material.icons.filled.Checklist
import androidx.compose.material.icons.filled.Repeat
import androidx.compose.material.icons.filled.ViewAgenda
import androidx.compose.material3.AlertDialog
import androidx.compose.material3.Checkbox
import androidx.compose.material3.CircularProgressIndicator
import androidx.compose.material3.DropdownMenu
import androidx.compose.material3.DropdownMenuItem
import androidx.compose.material3.ExperimentalMaterial3Api
import androidx.compose.material3.FloatingActionButton
import androidx.compose.material3.HorizontalDivider
import androidx.compose.material3.Icon
import androidx.compose.material3.IconButton
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.Scaffold
import androidx.compose.material3.Text
import androidx.compose.material3.TextButton
import androidx.compose.material3.TopAppBar
import androidx.compose.material3.TopAppBarDefaults
import androidx.compose.material3.VerticalDivider
import androidx.compose.material3.pulltorefresh.PullToRefreshBox
import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.collectAsState
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableIntStateOf
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.produceState
import androidx.compose.runtime.remember
import androidx.compose.runtime.rememberCoroutineScope
import androidx.compose.runtime.rememberUpdatedState
import androidx.compose.runtime.saveable.Saver
import androidx.compose.runtime.saveable.rememberSaveable
import androidx.compose.runtime.setValue
import androidx.compose.runtime.snapshotFlow
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.graphics.vector.ImageVector
import androidx.compose.ui.input.pointer.pointerInput
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.platform.LocalDensity
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.res.pluralStringResource
import androidx.compose.ui.res.stringResource
import androidx.compose.ui.semantics.clearAndSetSemantics
import androidx.compose.ui.semantics.contentDescription
import androidx.compose.ui.semantics.selected
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.semantics.stateDescription
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.style.TextAlign
import androidx.compose.ui.text.style.TextDecoration
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.Dp
import androidx.compose.ui.unit.dp
import androidx.lifecycle.compose.LifecycleResumeEffect
import androidx.navigation.NavHostController
import app.mailsail.android.MainActivity
import app.mailsail.android.R
import app.mailsail.android.core.Account
import app.mailsail.android.core.AccountModel
import app.mailsail.android.core.ApiError
import app.mailsail.android.core.CalendarEvent
import app.mailsail.android.core.CalendarModel
import app.mailsail.android.core.EventCalendar
import app.mailsail.android.core.EventDraft
import app.mailsail.android.core.apiJson
import app.mailsail.android.core.forNewEvents
import app.mailsail.android.core.grid
import app.mailsail.android.core.layoutDay
import app.mailsail.android.core.remindedEvents
import app.mailsail.android.mailsail
import java.time.LocalDate
import java.time.LocalDateTime
import java.time.LocalTime
import java.time.YearMonth
import java.time.ZoneId
import java.time.ZoneOffset
import java.time.format.TextStyle as DayStyle
import java.time.temporal.ChronoUnit
import java.time.temporal.TemporalAdjusters
import java.time.temporal.WeekFields
import java.util.Formatter
import java.util.Locale
import kotlinx.coroutines.delay
import kotlinx.coroutines.launch

// Words for dates

/** A calendar's colour: #RRGGBB, without the alpha some apps add. */
internal fun calendarColor(hex: String?): Color =
    Color(0xFF000000L or ((hex.orEmpty().drop(1).take(6).takeIf { it.length == 6 }?.toLongOrNull(16)) ?: 0x2563EBL))

private const val DATE = DateUtils.FORMAT_SHOW_DATE

/** A date in the user's language. Dates have no time zone. */
internal fun dateText(context: Context, day: LocalDate, flags: Int = DATE or DateUtils.FORMAT_SHOW_WEEKDAY or DateUtils.FORMAT_NO_YEAR): String {
    val at = day.atStartOfDay(ZoneOffset.UTC).toInstant().toEpochMilli()
    return DateUtils.formatDateRange(context, Formatter(), at, at, flags, "UTC").toString()
}

/** A time of day the way the user's clock shows it. */
internal fun timeText(context: Context, time: LocalTime, flags: Int = 0): String {
    val at = LocalDate.EPOCH.atTime(time).toInstant(ZoneOffset.UTC).toEpochMilli()
    return DateUtils.formatDateRange(context, Formatter(), at, at, DateUtils.FORMAT_SHOW_TIME or flags, "UTC").toString()
}

/** When an event is: in full, or just its hours for a row under its day. */
internal fun eventTime(context: Context, e: CalendarEvent, zone: ZoneId, full: Boolean): String {
    val days = e.days(zone)
    val date = DATE or DateUtils.FORMAT_SHOW_WEEKDAY or DateUtils.FORMAT_SHOW_YEAR
    if (e.allDay) {
        if (!full) return context.getString(R.string.cal_all_day)
        val first = dateText(context, days.start, date)
        return if (days.start == days.endInclusive) first else first + " – " + dateText(context, days.endInclusive, date)
    }
    val flags = DateUtils.FORMAT_SHOW_TIME or when {
        full -> date
        days.start != days.endInclusive -> DATE or DateUtils.FORMAT_NO_YEAR or DateUtils.FORMAT_ABBREV_MONTH
        else -> 0
    }
    return DateUtils.formatDateRange(context, Formatter(), e.start.toEpochMilli(), maxOf(e.start, e.end).toEpochMilli(), flags, zone.id).toString()
}

@Composable
internal fun eventTitle(e: CalendarEvent) = e.summary.ifEmpty { stringResource(R.string.no_title) }

private fun firstDayOfWeek() = WeekFields.of(Locale.getDefault()).firstDayOfWeek

// The calendar

private enum class CalendarMode(val title: Int, val icon: ImageVector) {
    AGENDA(R.string.cal_agenda, Icons.Default.ViewAgenda),
    DAY(R.string.cal_day, Icons.Default.CalendarViewDay),
    WEEK(R.string.cal_week, Icons.Default.CalendarViewWeek),
    MONTH(R.string.cal_month, Icons.Default.CalendarMonth),
}

private val eventSaver = Saver<CalendarEvent?, String>(
    { e -> e?.let { apiJson.encodeToString(CalendarEvent.serializer(), it) } }, { apiJson.decodeFromString(CalendarEvent.serializer(), it) },
)
private val draftSaver = Saver<EventDraft?, String>(
    { d -> d?.let { apiJson.encodeToString(EventDraft.serializer(), it) } }, { apiJson.decodeFromString(EventDraft.serializer(), it) },
)

/** What the screens of the calendar draw from. */
internal class CalendarData(val model: CalendarModel, val calendars: List<EventCalendar>, private val months: Map<YearMonth, Map<LocalDate, List<CalendarEvent>>>, private val hidden: Set<String>) {
    private val me = model.account.user.email

    fun on(day: LocalDate): List<CalendarEvent> = months[YearMonth.from(day)]?.get(day).orEmpty().filter { it.calendarId !in hidden }
    fun knows(day: LocalDate) = YearMonth.from(day) in months
    fun of(e: CalendarEvent) = calendars.firstOrNull { it.id == e.calendarId }
    fun color(e: CalendarEvent) = calendarColor(of(e)?.color)
    fun canChange(e: CalendarEvent) = !e.readOnly && of(e)?.isWritable == true
    /** The user answered no. */
    fun declined(e: CalendarEvent) = e.attendees.any { it.email.equals(me, ignoreCase = true) && it.status == "DECLINED" }
}

/** An account's calendar: a month, a week, a day, or what comes next. */
@Composable
fun CalendarScreen(account: Account, accounts: AccountModel, activity: MainActivity, nav: NavHostController) {
    val context = LocalContext.current
    val prefs = remember { context.getSharedPreferences("calendar", Context.MODE_PRIVATE) }
    val model = remember(account) { CalendarModel(account) }
    val months by model.months.collectAsState()
    val calendars by model.calendars.collectAsState()
    val hidden by model.hidden.collectAsState()
    val failure by model.failure.collectAsState()
    val data = remember(months, calendars, hidden) { CalendarData(model, calendars, months, hidden) }
    val scope = rememberCoroutineScope()

    var dayNumber by rememberSaveable { mutableStateOf(LocalDate.now(model.zone).toEpochDay()) }
    val day = LocalDate.ofEpochDay(dayNumber)
    var mode by remember { mutableStateOf(CalendarMode.entries.firstOrNull { it.name == prefs.getString("mode", null) } ?: CalendarMode.MONTH) }
    var opened by rememberSaveable(stateSaver = eventSaver) { mutableStateOf<CalendarEvent?>(null) }
    var writing by rememberSaveable(stateSaver = draftSaver) { mutableStateOf<EventDraft?>(null) }
    val link by activity.openEvent.collectAsState()
    LaunchedEffect(link) {
        val l = link?.takeIf { it.login == account.id } ?: return@LaunchedEffect
        val e = account.remindedEvents().firstOrNull { it.id == l.event }
        dayNumber = (e?.days(model.zone)?.start ?: LocalDate.now(model.zone)).toEpochDay()
        // Under an event being written.
        opened = e
        // Last: a new value ends this effect.
        activity.openEvent.value = null
    }
    // The week shown can reach into another month.
    val firstOfWeek = day.with(TemporalAdjusters.previousOrSame(firstDayOfWeek()))

    LaunchedEffect(model, YearMonth.from(day)) { model.show(YearMonth.from(day)) }
    LaunchedEffect(model, mode, firstOfWeek) { if (mode == CalendarMode.WEEK) model.show(YearMonth.from(firstOfWeek)) }
    val reload = rememberUpdatedState { scope.launch { model.reload(YearMonth.from(day)) } }
    fun changed() {
        reload.value()
        accounts.scope.launch { context.mailsail.reminders.refresh(now = true) }
    }
    var visited by remember(model) { mutableStateOf(false) }
    LifecycleResumeEffect(model) {
        // The first time is read above.
        if (visited) reload.value()
        visited = true
        onPauseOrDispose {}
    }
    // Signed out from elsewhere: the app wipes the account.
    LaunchedEffect(failure) { (failure as? ApiError)?.takeIf { it.isSignedOut }?.let { accounts.handle(it, account) } }

    fun step(n: Int) {
        val today = LocalDate.now(model.zone)
        dayNumber = when (mode) {
            CalendarMode.AGENDA, CalendarMode.DAY -> day.plusDays(n.toLong())
            CalendarMode.WEEK -> day.plusWeeks(n.toLong())
            // This month opens on today, another on its first day.
            CalendarMode.MONTH -> YearMonth.from(day).plusMonths(n.toLong()).let { if (it == YearMonth.from(today)) today else it.atDay(1) }
        }.toEpochDay()
    }

    /** Starts an event at a time, or at the next hour of the day shown. */
    fun write(at: LocalDateTime?) {
        val calendar = calendars.forNewEvents() ?: return
        val next = LocalDateTime.now(model.zone).truncatedTo(ChronoUnit.HOURS).plusHours(1)
        val today = LocalDate.now(model.zone)
        writing = EventDraft.at(calendar.id, at ?: if (day == today) next else day.atTime(9, 0), model.zone)
    }

    val draft = writing
    val event = opened
    when {
        draft != null -> EventEditor(data, draft, { writing = it }, onClose = { writing = null }) {
            writing = null
            opened = null
            changed()
        }
        event != null -> EventScreen(data, event, onClose = { opened = null }, onEdit = { writing = EventDraft.of(event, model.zone) }) {
            opened = null
            changed()
        }
        else -> CalendarHome(
            data, day, mode, failure, nav,
            onMode = { mode = it; prefs.edit().putString("mode", it.name).apply() },
            onDay = { dayNumber = it.toEpochDay() },
            onStep = ::step, onOpen = { opened = it }, onWrite = ::write, onReload = { model.reload(YearMonth.from(day)) },
        )
    }
}

@OptIn(ExperimentalMaterial3Api::class)
@Composable
private fun CalendarHome(
    data: CalendarData, day: LocalDate, mode: CalendarMode, failure: Exception?, nav: NavHostController,
    onMode: (CalendarMode) -> Unit, onDay: (LocalDate) -> Unit, onStep: (Int) -> Unit, onOpen: (CalendarEvent) -> Unit,
    onWrite: (LocalDateTime?) -> Unit, onReload: suspend () -> Unit,
) {
    val context = LocalContext.current
    val scope = rememberCoroutineScope()
    val loading by data.model.loading.collectAsState()
    var menu by remember { mutableStateOf(false) }
    var choosing by remember { mutableStateOf(false) }
    val today = LocalDate.now(data.model.zone)
    // In the agenda, the month of the first day in view.
    var agendaTop by remember(day, mode) { mutableStateOf<LocalDate?>(null) }
    val title = if (mode == CalendarMode.DAY) dateText(context, day)
    else dateText(context, (if (mode == CalendarMode.AGENDA) agendaTop else null) ?: day, DATE or DateUtils.FORMAT_NO_MONTH_DAY or DateUtils.FORMAT_SHOW_YEAR)

    Scaffold(
        containerColor = MaterialTheme.colorScheme.background,
        topBar = {
            TopAppBar(
                title = { Text(stringResource(R.string.calendar), fontWeight = FontWeight.SemiBold) },
                colors = TopAppBarDefaults.topAppBarColors(containerColor = MaterialTheme.colorScheme.background),
                navigationIcon = { BackButton(nav) },
                actions = {
                    TextButton({ onDay(today) }, Modifier.testTag("calendarToday")) { Text(stringResource(R.string.cal_today)) }
                    Box {
                        IconButton({ menu = true }, Modifier.testTag("calendarView")) { Icon(mode.icon, stringResource(R.string.cal_view)) }
                        DropdownMenu(menu, { menu = false }) {
                            CalendarMode.entries.forEach { m ->
                                DropdownMenuItem(
                                    { Text(stringResource(m.title)) }, { menu = false; onMode(m) }, Modifier.testTag("view-${m.name}").semantics { selected = m == mode },
                                    leadingIcon = { Icon(m.icon, null) }, trailingIcon = if (m == mode) ({ Icon(Icons.Default.Check, null) }) else null,
                                )
                            }
                            HorizontalDivider()
                            DropdownMenuItem({ Text(stringResource(R.string.cal_calendars)) }, { menu = false; choosing = true }, leadingIcon = { Icon(Icons.Default.Checklist, null) })
                        }
                    }
                },
            )
        },
        floatingActionButton = {
            if (data.calendars.forNewEvents() != null) {
                FloatingActionButton({ onWrite(null) }, Modifier.testTag("newEvent"), containerColor = MaterialTheme.colorScheme.primaryContainer) {
                    Icon(Icons.Default.Add, stringResource(R.string.cal_new))
                }
            }
        },
    ) { pad ->
        Column(Modifier.padding(pad).fillMaxSize()) {
            Row(Modifier.fillMaxWidth().padding(start = 16.dp, end = 4.dp), verticalAlignment = Alignment.CenterVertically) {
                Row(Modifier.weight(1f), verticalAlignment = Alignment.CenterVertically) {
                    Text(title, Modifier.weight(1f, fill = false).testTag("calendarPeriod"), style = MaterialTheme.typography.titleMedium, fontWeight = FontWeight.SemiBold, maxLines = 1, overflow = TextOverflow.Ellipsis)
                    if (loading) CircularProgressIndicator(Modifier.padding(start = 10.dp).size(16.dp), strokeWidth = 2.dp)
                }
                if (mode != CalendarMode.AGENDA) {
                    IconButton({ onStep(-1) }, Modifier.testTag("calendarPrevious")) { Icon(Icons.AutoMirrored.Filled.KeyboardArrowLeft, stringResource(R.string.cal_previous)) }
                    IconButton({ onStep(1) }, Modifier.testTag("calendarNext")) { Icon(Icons.AutoMirrored.Filled.KeyboardArrowRight, stringResource(R.string.cal_next)) }
                }
            }
            if (failure != null) {
                Row(Modifier.padding(start = 16.dp, end = 8.dp), verticalAlignment = Alignment.CenterVertically) {
                    Text(problem(context, failure) ?: "", Modifier.weight(1f), style = MaterialTheme.typography.bodySmall, color = MaterialTheme.colorScheme.onSurfaceVariant)
                    TextButton({ scope.launch { onReload() } }) { Text(stringResource(R.string.try_again)) }
                }
            }
            when (mode) {
                CalendarMode.AGENDA -> Refreshable(onReload) { AgendaList(data, day, failure != null, onOpen) { agendaTop = it } }
                CalendarMode.DAY -> Box(Modifier.swipe(onStep)) { TimeGrid(data, listOf(day), onOpen, onWrite) {} }
                CalendarMode.WEEK -> {
                    val first = day.with(TemporalAdjusters.previousOrSame(firstDayOfWeek()))
                    Box(Modifier.swipe(onStep)) {
                        TimeGrid(data, List(7) { first.plusDays(it.toLong()) }, onOpen, onWrite) { onDay(it); onMode(CalendarMode.DAY) }
                    }
                }
                CalendarMode.MONTH -> {
                    Box(Modifier.swipe(onStep)) { MonthGrid(data, day, onDay) }
                    HorizontalDivider(Modifier.padding(top = 6.dp), color = MaterialTheme.colorScheme.outlineVariant)
                    Refreshable(onReload) {
                        val events = data.on(day)
                        LazyColumn(Modifier.fillMaxSize(), contentPadding = PaddingValues(start = 16.dp, end = 16.dp, bottom = 96.dp)) {
                            item { DayTitle(day, false) }
                            items(events, { it.id }) { EventRow(data, it, onOpen) }
                            if (events.isEmpty() && data.knows(day)) item { Nothing() }
                        }
                    }
                }
            }
        }
    }
    if (choosing) CalendarsDialog(data) { choosing = false }
}

/** To the next or previous days with a flick to the side. */
@Composable
private fun Modifier.swipe(onStep: (Int) -> Unit): Modifier {
    val step by rememberUpdatedState(onStep)
    return pointerInput(Unit) {
        var moved = 0f
        detectHorizontalDragGestures(onDragStart = { moved = 0f }, onDragEnd = { if (kotlin.math.abs(moved) > 60.dp.toPx()) step(if (moved < 0) 1 else -1) }) { change, x ->
            change.consume()
            moved += x
        }
    }
}

@OptIn(ExperimentalMaterial3Api::class)
@Composable
private fun Refreshable(onReload: suspend () -> Unit, content: @Composable () -> Unit) {
    var refreshing by remember { mutableStateOf(false) }
    val scope = rememberCoroutineScope()
    PullToRefreshBox(refreshing, {
        refreshing = true
        scope.launch { try { onReload() } finally { refreshing = false } }
    }, Modifier.fillMaxSize()) { content() }
}

// Rows

@Composable
private fun DayTitle(day: LocalDate, today: Boolean) = Text(
    dateText(LocalContext.current, day), Modifier.padding(top = 14.dp, bottom = 4.dp), style = MaterialTheme.typography.titleSmall,
    color = if (today) MaterialTheme.colorScheme.primary else MaterialTheme.colorScheme.onSurfaceVariant,
)

@Composable
private fun Nothing() = Text(stringResource(R.string.cal_nothing), Modifier.padding(vertical = 12.dp), color = MaterialTheme.colorScheme.onSurfaceVariant)

@Composable
private fun EventRow(data: CalendarData, e: CalendarEvent, onOpen: (CalendarEvent) -> Unit) {
    val small = MaterialTheme.typography.bodySmall
    val faint = MaterialTheme.colorScheme.onSurfaceVariant
    Row(
        Modifier.fillMaxWidth().clickable { onOpen(e) }.padding(vertical = 8.dp).testTag("event"),
        verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(12.dp),
    ) {
        Box(Modifier.width(4.dp).height(38.dp).background(data.color(e), RoundedCornerShape(2.dp)))
        Column(Modifier.weight(1f)) {
            Text(eventTitle(e), maxLines = 2, overflow = TextOverflow.Ellipsis, textDecoration = if (data.declined(e)) TextDecoration.LineThrough else null)
            Text(eventTime(LocalContext.current, e, data.model.zone, false), style = small, color = faint)
            if (e.location.isNotEmpty()) Text(e.location, style = small, color = faint, maxLines = 1, overflow = TextOverflow.Ellipsis)
        }
        if (e.recurring) Icon(Icons.Default.Repeat, null, Modifier.size(16.dp), tint = faint)
    }
}

/** What comes from a day on, up to a year ahead. */
@Composable
private fun AgendaList(data: CalendarData, from: LocalDate, failed: Boolean, onOpen: (CalendarEvent) -> Unit, onTop: (LocalDate) -> Unit = {}) {
    // Months shown after the first.
    var more by remember(from) { mutableIntStateOf(1) }
    val days = remember(data, from, more) {
        val end = YearMonth.from(from).plusMonths(more + 1L).atDay(1)
        generateSequence(from) { it.plusDays(1) }.takeWhile { it < end }.map { it to data.on(it) }.filter { it.second.isNotEmpty() }.toList()
    }
    val today = LocalDate.now(data.model.zone)
    val list = remember(from) { LazyListState() }
    LaunchedEffect(list) {
        // Rows are keyed by their day: "day-2026-12-30", or "2026-12-30 <event>".
        snapshotFlow { list.layoutInfo.visibleItemsInfo.firstOrNull()?.key as? String }.collect { key ->
            key?.removePrefix("day-")?.take(10)?.let { runCatching { LocalDate.parse(it) }.getOrNull() }?.let(onTop)
        }
    }
    LazyColumn(Modifier.fillMaxSize().testTag("agenda"), state = list, contentPadding = PaddingValues(start = 16.dp, end = 16.dp, bottom = 96.dp)) {
        days.forEach { (d, events) ->
            item("day-$d") { DayTitle(d, d == today) }
            items(events, { "$d ${it.id}" }) { EventRow(data, it, onOpen) }
        }
        if (more < 12 && !failed) {
            item("more") {
                Loading()
                LaunchedEffect(more) {
                    val last = YearMonth.from(from).plusMonths(more.toLong())
                    // Again when a reload came between.
                    while (last !in data.model.months.value && data.model.failure.value == null) data.model.show(last)
                    data.model.show(last)
                    if (data.model.failure.value == null && last in data.model.months.value) more++
                }
            }
        } else if (days.isEmpty() && !failed) item("none") { Nothing() }
    }
}

// Month

@Composable
private fun MonthGrid(data: CalendarData, day: LocalDate, onDay: (LocalDate) -> Unit) {
    val month = YearMonth.from(day)
    val days = remember(month) { month.grid(firstDayOfWeek()) }
    val today = LocalDate.now(data.model.zone)
    Column(Modifier.fillMaxWidth().padding(horizontal = 8.dp)) {
        Row(Modifier.clearAndSetSemantics {}) { days.take(7).forEach { WeekdayName(it, Modifier.weight(1f)) } }
        days.chunked(7).forEach { week -> Row { week.forEach { DayCell(data, it, month, it == day, it == today, Modifier.weight(1f), onDay) } } }
    }
}

@Composable
private fun WeekdayName(d: LocalDate, modifier: Modifier) = Text(
    d.dayOfWeek.getDisplayName(DayStyle.NARROW_STANDALONE, Locale.getDefault()), modifier, textAlign = TextAlign.Center,
    style = MaterialTheme.typography.labelSmall, color = MaterialTheme.colorScheme.onSurfaceVariant,
)

@Composable
private fun DayCell(data: CalendarData, d: LocalDate, month: YearMonth, chosen: Boolean, today: Boolean, modifier: Modifier, onDay: (LocalDate) -> Unit) {
    val scheme = MaterialTheme.colorScheme
    val events = data.on(d)
    val name = dateText(LocalContext.current, d)
    val count = if (events.isEmpty()) "" else pluralStringResource(R.plurals.cal_events, events.size, events.size)
    Column(
        modifier.clip(RoundedCornerShape(12.dp)).clickable { onDay(d) }.heightIn(min = 48.dp).padding(vertical = 3.dp).testTag("day-$d")
            .clearAndSetSemantics { contentDescription = name; stateDescription = count; selected = chosen },
        horizontalAlignment = Alignment.CenterHorizontally, verticalArrangement = Arrangement.spacedBy(3.dp),
    ) {
        Box(Modifier.size(32.dp).background(if (chosen) scheme.primary else Color.Transparent, CircleShape), contentAlignment = Alignment.Center) {
            Text(
                "${d.dayOfMonth}", style = MaterialTheme.typography.bodyMedium, fontWeight = if (chosen || today) FontWeight.SemiBold else null,
                color = when {
                    chosen -> scheme.onPrimary
                    today -> scheme.primary
                    YearMonth.from(d) == month -> scheme.onSurface
                    else -> scheme.onSurfaceVariant.copy(alpha = 0.6f)
                },
            )
        }
        // Up to three calendars with something on the day.
        Row(Modifier.height(5.dp), horizontalArrangement = Arrangement.spacedBy(3.dp)) {
            events.map { data.color(it) }.distinct().take(3).forEach { Box(Modifier.size(5.dp).background(it, CircleShape)) }
        }
    }
}

// Hours

private val hourHeight = 52.dp
private val gutter = 52.dp

/** Days side by side, by the hour. */
@Composable
private fun TimeGrid(data: CalendarData, days: List<LocalDate>, onOpen: (CalendarEvent) -> Unit, onWrite: (LocalDateTime) -> Unit, onDay: (LocalDate) -> Unit) {
    val context = LocalContext.current
    val scheme = MaterialTheme.colorScheme
    val zone = data.model.zone
    val single = days.size == 1
    // Moves the line that marks it.
    val now by produceState(LocalDateTime.now(zone)) {
        while (true) {
            delay(60_000L - System.currentTimeMillis() % 60_000)
            value = LocalDateTime.now(zone)
        }
    }
    val density = LocalDensity.current
    val scroll = rememberScrollState(with(density) { (hourHeight * (if (now.toLocalDate() in days) maxOf(0, now.hour - 1) else 7)).roundToPx() })
    Column(Modifier.fillMaxSize()) {
        if (!single) Row(Modifier.padding(start = gutter, bottom = 4.dp)) {
            days.forEach { d ->
                val today = d == now.toLocalDate()
                val name = dateText(context, d)
                Column(
                    Modifier.weight(1f).clickable { onDay(d) }.testTag("day-$d").clearAndSetSemantics { contentDescription = name },
                    horizontalAlignment = Alignment.CenterHorizontally, verticalArrangement = Arrangement.spacedBy(2.dp),
                ) {
                    WeekdayName(d, Modifier)
                    Box(Modifier.size(28.dp).background(if (today) scheme.primary else Color.Transparent, CircleShape), contentAlignment = Alignment.Center) {
                        Text("${d.dayOfMonth}", style = MaterialTheme.typography.titleSmall, color = if (today) scheme.onPrimary else scheme.onSurface)
                    }
                }
            }
        }
        val long = days.map { d -> data.on(d).filter { it.isLong(zone) } }
        if (long.any { it.isNotEmpty() }) Row(Modifier.padding(start = gutter, bottom = 6.dp)) {
            long.forEach { events ->
                Column(Modifier.weight(1f).padding(horizontal = 1.dp), verticalArrangement = Arrangement.spacedBy(2.dp), horizontalAlignment = Alignment.CenterHorizontally) {
                    events.take(4).forEach { EventBlock(data, it, single, Modifier.fillMaxWidth().height(if (single) 28.dp else 20.dp), onOpen) }
                    if (events.size > 4) Text("+${events.size - 4}", style = MaterialTheme.typography.labelSmall, color = scheme.onSurfaceVariant)
                }
            }
        }
        HorizontalDivider(color = scheme.outlineVariant)
        Row(Modifier.fillMaxSize().verticalScroll(scroll).padding(top = 8.dp, bottom = 96.dp)) {
            Column(Modifier.width(gutter).clearAndSetSemantics {}) {
                repeat(24) { h ->
                    Box(Modifier.height(hourHeight).fillMaxWidth()) {
                        if (h > 0) Text(
                            timeText(context, LocalTime.of(h, 0), DateUtils.FORMAT_ABBREV_TIME), Modifier.fillMaxWidth().offset(y = (-8).dp).padding(end = 6.dp),
                            textAlign = TextAlign.End, style = MaterialTheme.typography.labelSmall, color = scheme.onSurfaceVariant, maxLines = 1,
                        )
                    }
                }
            }
            days.forEach { d -> DayColumn(data, d, single, now, Modifier.weight(1f), onOpen, onWrite) }
        }
    }
}

@Composable
private fun DayColumn(data: CalendarData, d: LocalDate, single: Boolean, now: LocalDateTime, modifier: Modifier, onOpen: (CalendarEvent) -> Unit, onWrite: (LocalDateTime) -> Unit) {
    val zone = data.model.zone
    val placed = remember(data, d) { layoutDay(data.on(d).filter { !it.isLong(zone) }, zone) }
    val write by rememberUpdatedState(onWrite)
    fun at(minutes: Int): Dp = hourHeight * (minutes / 60f)
    BoxWithConstraints(
        modifier.height(hourHeight * 24).pointerInput(d) {
            detectTapGestures { p ->
                val half = (p.y / (hourHeight.toPx() / 2)).toInt().coerceIn(0, 47)
                write(d.atTime(half / 2, half % 2 * 30))
            }
        }.testTag("hours-$d"),
    ) {
        val width = maxWidth
        repeat(24) { h -> HorizontalDivider(Modifier.offset(y = hourHeight * h), color = MaterialTheme.colorScheme.outlineVariant) }
        VerticalDivider(color = MaterialTheme.colorScheme.outlineVariant)
        placed.forEach { p ->
            val w = width / p.columns
            EventBlock(data, p.event, single, Modifier.offset(w * p.column + 1.dp, at(p.top)).width(w - 2.dp).height(at(p.height) - 1.dp), onOpen)
        }
        if (d == now.toLocalDate()) {
            val y = at(now.hour * 60 + now.minute)
            Box(Modifier.offset(y = y).fillMaxWidth().height(1.5.dp).background(MaterialTheme.colorScheme.error))
            Box(Modifier.offset((-3).dp, y - 3.dp).size(7.dp).background(MaterialTheme.colorScheme.error, CircleShape))
        }
    }
}

@Composable
private fun EventBlock(data: CalendarData, e: CalendarEvent, single: Boolean, modifier: Modifier, onOpen: (CalendarEvent) -> Unit) {
    val color = data.color(e)
    val title = eventTitle(e)
    val hours = eventTime(LocalContext.current, e, data.model.zone, false)
    Row(
        modifier.clip(RoundedCornerShape(4.dp)).background(MaterialTheme.colorScheme.background).background(color.copy(alpha = 0.22f)).clickable { onOpen(e) }
            .testTag("event").semantics { contentDescription = "$title, $hours" },
    ) {
        Box(Modifier.width(3.dp).fillMaxHeight().background(color))
        Text(
            title, Modifier.padding(start = 3.dp, end = 2.dp, top = 1.dp).clearAndSetSemantics {}, overflow = TextOverflow.Ellipsis,
            style = if (single) MaterialTheme.typography.labelLarge else MaterialTheme.typography.labelSmall,
            textDecoration = if (data.declined(e)) TextDecoration.LineThrough else null,
        )
    }
}

// Which calendars

@Composable
private fun CalendarsDialog(data: CalendarData, onDismiss: () -> Unit) {
    val hidden by data.model.hidden.collectAsState()
    val scope = rememberCoroutineScope()
    AlertDialog(
        onDismissRequest = onDismiss,
        title = { Text(stringResource(R.string.cal_calendars)) },
        text = {
            Column(Modifier.heightIn(max = 420.dp).verticalScroll(rememberScrollState())) {
                data.calendars.forEach { c ->
                    val shown = c.id !in hidden
                    Row(
                        Modifier.fillMaxWidth().clickable { scope.launch { data.model.setHidden(c.id, shown) } }.testTag("calendar-${c.name}"),
                        verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(10.dp),
                    ) {
                        Checkbox(shown, { on -> scope.launch { data.model.setHidden(c.id, !on) } })
                        CalendarDot(c)
                        Column(Modifier.weight(1f)) {
                            Text(c.name, maxLines = 1, overflow = TextOverflow.Ellipsis)
                            if (c.access != "owner") Text(c.ownerName.ifEmpty { c.ownerEmail }, style = MaterialTheme.typography.bodySmall, color = MaterialTheme.colorScheme.onSurfaceVariant)
                        }
                    }
                }
            }
        },
        confirmButton = { TextButton(onDismiss) { Text(stringResource(R.string.ok)) } },
    )
}

@Composable
internal fun CalendarDot(c: EventCalendar) = Box(Modifier.size(12.dp).background(calendarColor(c.color), CircleShape))
