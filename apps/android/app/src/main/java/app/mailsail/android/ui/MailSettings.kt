package app.mailsail.android.ui

import android.app.DatePickerDialog
import android.content.Context
import android.text.format.DateFormat
import android.app.TimePickerDialog
import androidx.compose.foundation.clickable
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.ColumnScope
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.RowScope
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.heightIn
import androidx.compose.foundation.layout.imePadding
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.foundation.text.KeyboardOptions
import androidx.compose.foundation.verticalScroll
import androidx.compose.material.icons.Icons
import androidx.compose.material.icons.filled.Add
import androidx.compose.material.icons.filled.ArrowDropDown
import androidx.compose.material.icons.filled.Close
import androidx.compose.material.icons.filled.Delete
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
import androidx.compose.material3.Surface
import androidx.compose.material3.Switch
import androidx.compose.material3.Text
import androidx.compose.material3.TextButton
import androidx.compose.material3.TopAppBar
import androidx.compose.material3.TopAppBarDefaults
import androidx.compose.runtime.Composable
import androidx.compose.runtime.collectAsState
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableIntStateOf
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.produceState
import androidx.compose.runtime.remember
import androidx.compose.runtime.rememberCoroutineScope
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.res.stringResource
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.input.KeyboardType
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp
import androidx.navigation.NavHostController
import app.mailsail.android.R
import app.mailsail.android.core.Account
import app.mailsail.android.core.AccountModel
import app.mailsail.android.core.ApiError
import app.mailsail.android.core.AutoReply
import app.mailsail.android.core.BlockedSender
import app.mailsail.android.core.setShowsImages
import app.mailsail.android.core.MailTemplate
import app.mailsail.android.core.Mailbox
import app.mailsail.android.core.Notices
import app.mailsail.android.core.autoReply
import app.mailsail.android.core.notices
import app.mailsail.android.core.setAutoReply
import java.time.LocalDate
import java.time.LocalTime
import java.time.format.DateTimeFormatter
import java.time.format.FormatStyle
import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.flow.first
import kotlinx.coroutines.launch

/** What went wrong, in words. A server without the page asked for is an older one. */
internal fun problem(context: Context, e: Exception) = if (e is ApiError && e.status == 404) context.getString(R.string.needs_server) else e.message

/** Runs one request at a time, and keeps what went wrong with the last. */
private class Work(private val context: Context, private val scope: CoroutineScope) {
    var busy by mutableStateOf(false)
        private set
    var error by mutableStateOf<String?>(null)
        private set

    suspend fun now(action: suspend () -> Unit) {
        busy = true
        try {
            action()
            error = null
        } catch (e: CancellationException) {
            throw e
        } catch (e: Exception) {
            error = problem(context, e)
        } finally {
            busy = false
        }
    }

    fun run(action: suspend () -> Unit) {
        if (!busy) scope.launch { now(action) }
    }
}

@Composable
private fun rememberWork(): Work {
    val context = LocalContext.current
    val scope = rememberCoroutineScope()
    return remember { Work(context, scope) }
}

/** New-mail notifications of one account on this device. */
@Composable
fun NoticesScreen(model: AccountModel, account: Account, nav: NavHostController) {
    var was by remember { mutableStateOf<Notices?>(null) }
    LaunchedEffect(account) { was = account.mail.notices() }
    val work = rememberWork()
    val context = LocalContext.current
    var n by remember(was) { mutableStateOf(was ?: Notices()) }
    val needsServer = stringResource(R.string.needs_server)
    var old by remember { mutableStateOf(false) }
    Page(R.string.notices_title, nav, actions = {
        TextButton({
            work.run {
                old = false
                try {
                    model.setNotices(account, n)
                    nav.popBackStack()
                } catch (e: ApiError) {
                    // A server from before quiet hours does not know the field.
                    if (e.code == "invalid_json") old = true else throw e
                }
            }
        }, Modifier.testTag("saveNotices"), enabled = was != null && !work.busy && !(n.on && n.hours && n.from == n.to)) { Text(stringResource(R.string.save)) }
    }) {
        Hint(R.string.notices_hint)
        Text(account.user.email, style = MaterialTheme.typography.titleSmall)
        Problem(if (old) needsServer else work.error)
        if (was == null) return@Page Loading()
        Card {
            SwitchRow(R.string.notices_on, n.on, "noticesOn") { n = n.copy(on = it) }
        }
        if (n.on) {
            Card {
                SwitchRow(R.string.quiet_hours, n.hours, "quietHours") { n = n.copy(hours = it) }
                if (n.hours) {
                    TimeRow(context, R.string.cal_starts, n.from) { n = n.copy(from = it) }
                    TimeRow(context, R.string.cal_ends, n.to) { n = n.copy(to = it) }
                }
                HorizontalDivider(color = MaterialTheme.colorScheme.outlineVariant)
                SwitchRow(R.string.quiet_weekends, n.weekends, "quietWeekends") { n = n.copy(weekends = it) }
            }
            Hint(R.string.quiet_hint)
        }
    }
}

@Composable
private fun SwitchRow(title: Int, on: Boolean, tag: String, onChange: (Boolean) -> Unit) = ListItem(
    colors = ListItemDefaults.colors(containerColor = Color.Transparent),
    headlineContent = { Text(stringResource(title), fontWeight = FontWeight.Medium) },
    trailingContent = { Switch(on, onChange, Modifier.testTag(tag)) },
)

/** A time of day, in minutes after midnight. */
@Composable
private fun TimeRow(context: Context, title: Int, minutes: Int, onPick: (Int) -> Unit) = ListItem(
    colors = ListItemDefaults.colors(containerColor = Color.Transparent),
    headlineContent = { Text(stringResource(title)) },
    trailingContent = {
        Text(
            LocalTime.of(minutes / 60, minutes % 60).format(DateTimeFormatter.ofPattern(if (DateFormat.is24HourFormat(context)) "HH:mm" else "h:mm a")),
            style = MaterialTheme.typography.bodyLarge,
        )
    },
    modifier = Modifier.clickable {
        TimePickerDialog(context, { _, h, m -> onPick(h * 60 + m) }, minutes / 60, minutes % 60, DateFormat.is24HourFormat(context)).show()
    },
)

@OptIn(ExperimentalMaterial3Api::class)
@Composable
private fun Page(title: Int, nav: NavHostController, actions: @Composable RowScope.() -> Unit = {}, content: @Composable ColumnScope.() -> Unit) {
    Scaffold(
        containerColor = MaterialTheme.colorScheme.background,
        topBar = {
            TopAppBar(
                title = { Text(stringResource(title), fontWeight = FontWeight.SemiBold) },
                colors = TopAppBarDefaults.topAppBarColors(containerColor = MaterialTheme.colorScheme.background),
                navigationIcon = { BackButton(nav) },
                actions = actions,
            )
        },
    ) { pad ->
        Column(
            Modifier.padding(pad).imePadding().verticalScroll(rememberScrollState()).padding(16.dp),
            verticalArrangement = Arrangement.spacedBy(14.dp), content = content,
        )
    }
}

@Composable
internal fun Hint(text: Int) = Text(stringResource(text), style = MaterialTheme.typography.bodySmall, color = MaterialTheme.colorScheme.onSurfaceVariant)

@Composable
internal fun Problem(text: String?) {
    if (text != null) Text(text, Modifier.testTag("settingsError"), color = MaterialTheme.colorScheme.error, style = MaterialTheme.typography.bodyMedium)
}

@Composable
internal fun Card(content: @Composable ColumnScope.() -> Unit) =
    Surface(Modifier.fillMaxWidth(), shape = RoundedCornerShape(22.dp), color = MaterialTheme.colorScheme.surfaceContainerLow) { Column(content = content) }

@Composable
internal fun Loading() = Box(Modifier.fillMaxWidth().padding(24.dp), contentAlignment = Alignment.Center) { CircularProgressIndicator(Modifier.size(24.dp), strokeWidth = 2.dp) }

/** The mail accounts the user sends from, by address; null while they are read. */
@Composable
private fun rememberAddresses(account: Account) = produceState<List<Pair<String, String>>?>(null, account.id) {
    value = account.mail.mailboxes().first().map(Mailbox::accountId).distinct()
        .mapNotNull { id -> if (account.mail.state("identity:$id") == null) null else id to (account.mail.state("identityEmail:$id") ?: "") }
}

/** Which address a page is about, when there are several. */
@Composable
private fun AddressPicker(addresses: List<Pair<String, String>>, chosen: String, onPick: (String) -> Unit) {
    if (addresses.size < 2) return
    var open by remember { mutableStateOf(false) }
    Box {
        TextButton({ open = true }, Modifier.testTag("pickAddress")) {
            Text(addresses.firstOrNull { it.first == chosen }?.second ?: "", maxLines = 1, overflow = TextOverflow.Ellipsis)
            Icon(Icons.Default.ArrowDropDown, null)
        }
        DropdownMenu(open, { open = false }) {
            addresses.forEach { (id, address) -> DropdownMenuItem({ Text(address) }, { open = false; onPick(id) }) }
        }
    }
}

// Templates

/** Settings › Templates: the user's own, and the workspace's, which admins change. */
@Composable
fun TemplatesScreen(account: Account, nav: NavHostController) {
    val admin = account.user.role == "owner" || account.user.role == "admin"
    var list by remember { mutableStateOf<List<MailTemplate>?>(null) }
    var editing by remember { mutableStateOf<MailTemplate?>(null) }
    val work = rememberWork()
    LaunchedEffect(account.id) { work.now { list = account.api.templates() } }
    Page(R.string.templates_title, nav, actions = {
        IconButton({ editing = MailTemplate() }, Modifier.testTag("newTemplate"), enabled = list != null) { Icon(Icons.Default.Add, stringResource(R.string.template_new)) }
    }) {
        Hint(R.string.templates_hint)
        Problem(work.error)
        val all = list
        if (all == null) {
            if (work.busy) Loading()
        } else {
            val (shared, mine) = all.partition { it.shared }
            Text(stringResource(R.string.templates_mine), style = MaterialTheme.typography.titleSmall)
            if (mine.isEmpty()) Hint(R.string.templates_empty) else TemplateList(mine) { editing = it }
            if (shared.isNotEmpty()) {
                Text(stringResource(R.string.templates_shared), style = MaterialTheme.typography.titleSmall)
                TemplateList(shared, if (admin) ({ editing = it }) else null)
            }
        }
    }
    editing?.let { t ->
        TemplateDialog(account, t, admin, { editing = null }) {
            editing = null
            work.run { list = account.api.templates() }
        }
    }
}

@Composable
private fun TemplateList(list: List<MailTemplate>, onOpen: ((MailTemplate) -> Unit)?) = Card {
    list.forEachIndexed { i, t ->
        if (i > 0) HorizontalDivider(color = MaterialTheme.colorScheme.outlineVariant)
        TemplateRow(t, if (onOpen == null) Modifier else Modifier.clickable { onOpen(t) })
    }
}

@Composable
private fun TemplateRow(t: MailTemplate, modifier: Modifier) {
    val about = t.subject.ifBlank { t.body.trim().replace('\n', ' ') }
    ListItem(
        colors = ListItemDefaults.colors(containerColor = Color.Transparent),
        headlineContent = { Text(t.name, maxLines = 1, overflow = TextOverflow.Ellipsis, fontWeight = FontWeight.Medium) },
        supportingContent = if (about.isEmpty()) null else ({ Text(about, maxLines = 1, overflow = TextOverflow.Ellipsis) }),
        modifier = modifier.testTag("template"),
    )
}

@Composable
private fun TemplateDialog(account: Account, template: MailTemplate, admin: Boolean, onDismiss: () -> Unit, onSaved: () -> Unit) {
    var t by remember { mutableStateOf(template) }
    var deleting by remember { mutableStateOf(false) }
    val work = rememberWork()
    val field = RoundedCornerShape(14.dp)
    if (deleting) {
        AlertDialog(
            onDismissRequest = { deleting = false },
            text = { Text(stringResource(R.string.template_delete_q, template.name)) },
            confirmButton = {
                TextButton({
                    deleting = false
                    work.run {
                        account.api.deleteTemplate(template.id)
                        onSaved()
                    }
                }, Modifier.testTag("confirmDeleteTemplate")) { Text(stringResource(R.string.delete), color = MaterialTheme.colorScheme.error) }
            },
            dismissButton = { TextButton({ deleting = false }) { Text(stringResource(R.string.cancel)) } },
        )
        return
    }
    AlertDialog(
        // Not by a tap beside it, which would lose what was written.
        onDismissRequest = { if (t == template) onDismiss() },
        title = {
            Row(verticalAlignment = Alignment.CenterVertically) {
                Text(stringResource(if (template.id.isEmpty()) R.string.template_new else R.string.template_edit), Modifier.weight(1f))
                if (template.id.isNotEmpty()) {
                    IconButton({ deleting = true }, Modifier.testTag("deleteTemplate"), enabled = !work.busy) {
                        Icon(Icons.Default.Delete, stringResource(R.string.delete), tint = MaterialTheme.colorScheme.error)
                    }
                }
            }
        },
        text = {
            Column(Modifier.verticalScroll(rememberScrollState()), verticalArrangement = Arrangement.spacedBy(10.dp)) {
                OutlinedTextField(t.name, { t = t.copy(name = it.take(100)) }, Modifier.fillMaxWidth().testTag("templateName"),
                    label = { Text(stringResource(R.string.template_name)) }, singleLine = true, shape = field)
                OutlinedTextField(t.subject, { t = t.copy(subject = it) }, Modifier.fillMaxWidth().testTag("templateSubject"),
                    label = { Text(stringResource(R.string.subject)) }, supportingText = { Text(stringResource(R.string.template_subject_hint)) }, singleLine = true, shape = field)
                OutlinedTextField(t.body, { t = t.copy(body = it) }, Modifier.fillMaxWidth().testTag("templateBody"),
                    label = { Text(stringResource(R.string.template_body)) }, minLines = 5, maxLines = 10, shape = field)
                if (admin && template.id.isEmpty()) {
                    Row(verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(12.dp)) {
                        Text(stringResource(R.string.template_share), Modifier.weight(1f), style = MaterialTheme.typography.bodyMedium)
                        Switch(t.shared, { t = t.copy(shared = it) }, Modifier.testTag("templateShared"))
                    }
                }
                Problem(work.error)
            }
        },
        confirmButton = {
            TextButton({
                work.run {
                    account.api.saveTemplate(t)
                    onSaved()
                }
            }, Modifier.testTag("saveTemplate"), enabled = !work.busy && t.name.isNotBlank()) { Text(stringResource(R.string.save)) }
        },
        dismissButton = { TextButton(onDismiss) { Text(stringResource(R.string.cancel)) } },
    )
}

/** The templates to put into the message being written. */
@Composable
fun TemplatePicker(account: Account, onDismiss: () -> Unit, onPick: (MailTemplate) -> Unit) {
    var list by remember { mutableStateOf<List<MailTemplate>?>(null) }
    val work = rememberWork()
    LaunchedEffect(account.id) { work.now { list = account.api.templates() } }
    AlertDialog(
        onDismissRequest = onDismiss,
        title = { Text(stringResource(R.string.template_insert)) },
        text = {
            Column(Modifier.heightIn(max = 420.dp).verticalScroll(rememberScrollState())) {
                Problem(work.error)
                if (list == null && work.busy) Loading()
                if (list?.isEmpty() == true) Text(stringResource(R.string.templates_none))
                list.orEmpty().forEach { t -> TemplateRow(t, Modifier.clickable { onDismiss(); onPick(t) }) }
            }
        },
        confirmButton = {},
        dismissButton = { TextButton(onDismiss) { Text(stringResource(R.string.cancel)) } },
    )
}

// Blocked senders

/** Settings › Blocked senders, for each address. */
@Composable
fun BlockedScreen(account: Account, nav: NavHostController) {
    val addresses by rememberAddresses(account)
    var picked by remember { mutableStateOf<String?>(null) }
    val mailbox = picked ?: addresses?.firstOrNull()?.first
    var list by remember(mailbox) { mutableStateOf<List<BlockedSender>?>(null) }
    var text by remember { mutableStateOf("") }
    val work = rememberWork()
    LaunchedEffect(mailbox) { if (mailbox != null) work.now { list = account.api.blocked(mailbox) } }
    Page(R.string.blocked_title, nav) {
        Hint(R.string.blocked_hint)
        if (mailbox == null) return@Page
        AddressPicker(addresses.orEmpty(), mailbox) { picked = it }
        Row(verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(8.dp)) {
            OutlinedTextField(
                text, { text = it }, Modifier.weight(1f).testTag("blockAddress"), label = { Text(stringResource(R.string.blocked_address)) },
                singleLine = true, shape = RoundedCornerShape(14.dp), keyboardOptions = KeyboardOptions(keyboardType = KeyboardType.Email, autoCorrectEnabled = false),
            )
            TextButton({
                work.run {
                    account.api.block(mailbox, text.trim())
                    text = ""
                    list = account.api.blocked(mailbox)
                }
            }, Modifier.testTag("block"), enabled = text.isNotBlank() && !work.busy) { Text(stringResource(R.string.block)) }
        }
        Problem(work.error)
        val all = list
        when {
            all == null -> if (work.busy) Loading()
            all.isEmpty() -> Hint(R.string.blocked_empty)
            else -> Card {
                all.forEachIndexed { i, b ->
                    if (i > 0) HorizontalDivider(color = MaterialTheme.colorScheme.outlineVariant)
                    ListItem(
                        colors = ListItemDefaults.colors(containerColor = Color.Transparent),
                        headlineContent = {
                            Text(if (b.address.startsWith("@")) stringResource(R.string.blocked_domain, b.address.drop(1)) else b.address, maxLines = 1, overflow = TextOverflow.Ellipsis)
                        },
                        trailingContent = {
                            TextButton({
                                work.run {
                                    account.api.unblock(mailbox, b.id)
                                    list = account.api.blocked(mailbox)
                                }
                            }, Modifier.testTag("unblock"), enabled = !work.busy) { Text(stringResource(R.string.unblock)) }
                        },
                    )
                }
            }
        }
    }
}

// Remote images

/** Settings › Remote images: whose images are shown without asking. */
@Composable
fun ImageSendersScreen(account: Account, nav: NavHostController) {
    val senders by remember(account) { account.mail.imageSenders() }.collectAsState(null)
    val work = rememberWork()
    Page(R.string.images_title, nav) {
        Hint(R.string.images_hint)
        Problem(work.error)
        val all = senders ?: return@Page
        if (all.isEmpty()) return@Page Hint(R.string.images_empty)
        Card {
            all.forEachIndexed { i, address ->
                if (i > 0) HorizontalDivider(color = MaterialTheme.colorScheme.outlineVariant)
                ListItem(
                    colors = ListItemDefaults.colors(containerColor = Color.Transparent),
                    headlineContent = { Text(address, maxLines = 1, overflow = TextOverflow.Ellipsis) },
                    trailingContent = {
                        TextButton({ work.run { account.mail.setShowsImages(address, false) } }, Modifier.testTag("removeImageSender"), enabled = !work.busy) {
                            Text(stringResource(R.string.image_sender_remove))
                        }
                    },
                )
            }
        }
    }
}

// Auto-reply

/** Settings › Auto-reply, for each address. */
@Composable
fun AutoReplyScreen(account: Account, nav: NavHostController) {
    val addresses by rememberAddresses(account)
    var picked by remember { mutableStateOf<String?>(null) }
    val mailbox = picked ?: addresses?.firstOrNull()?.first
    var before by remember(mailbox) { mutableStateOf<AutoReply?>(null) }
    var reply by remember(mailbox) { mutableStateOf(AutoReply()) }
    var tries by remember { mutableIntStateOf(0) }
    val work = rememberWork()
    LaunchedEffect(mailbox, tries) {
        if (mailbox != null) work.now {
            account.sync.autoReply(mailbox).let {
                reply = it
                before = it
            }
        }
    }
    val was = before
    val wrong = reply.endsBeforeItStarts
    Page(R.string.autoreply_title, nav, actions = {
        TextButton({
            if (mailbox != null && was != null) work.run {
                account.sync.setAutoReply(reply, was, mailbox)
                nav.popBackStack()
            }
        }, Modifier.testTag("saveAutoReply"), enabled = was != null && !work.busy && !wrong && (!reply.enabled || reply.text.isNotBlank())) { Text(stringResource(R.string.save)) }
    }) {
        Hint(R.string.autoreply_hint)
        if (mailbox == null) return@Page
        AddressPicker(addresses.orEmpty(), mailbox) { picked = it }
        Problem(work.error)
        if (was == null) {
            if (work.busy) Loading() else TextButton({ tries++ }) { Text(stringResource(R.string.try_again)) }
            return@Page
        }
        Card {
            ListItem(
                colors = ListItemDefaults.colors(containerColor = Color.Transparent),
                headlineContent = { Text(stringResource(R.string.autoreply_enabled), fontWeight = FontWeight.Medium) },
                trailingContent = { Switch(reply.enabled, { reply = reply.copy(enabled = it) }, Modifier.testTag("autoReplyEnabled")) },
            )
            HorizontalDivider(color = MaterialTheme.colorScheme.outlineVariant)
            DayRow(R.string.autoreply_first, reply.first, "autoReplyFirst") { reply = reply.copy(first = it) }
            HorizontalDivider(color = MaterialTheme.colorScheme.outlineVariant)
            DayRow(R.string.autoreply_last, reply.last, "autoReplyLast") { reply = reply.copy(last = it) }
        }
        if (wrong) Problem(stringResource(R.string.autoreply_order))
        val field = RoundedCornerShape(14.dp)
        OutlinedTextField(
            reply.subject, { reply = reply.copy(subject = it.take(200)) }, Modifier.fillMaxWidth().testTag("autoReplySubject"),
            label = { Text(stringResource(R.string.subject)) }, placeholder = { Text(stringResource(R.string.autoreply_subject)) }, singleLine = true, shape = field,
        )
        OutlinedTextField(
            reply.text, { reply = reply.copy(text = it) }, Modifier.fillMaxWidth().testTag("autoReplyText"),
            label = { Text(stringResource(R.string.autoreply_message)) }, minLines = 5, shape = field,
        )
        Hint(R.string.autoreply_note)
    }
}

@Composable
private fun DayRow(title: Int, day: LocalDate?, tag: String, onPick: (LocalDate?) -> Unit) {
    val context = LocalContext.current
    ListItem(
        colors = ListItemDefaults.colors(containerColor = Color.Transparent),
        headlineContent = { Text(stringResource(title)) },
        supportingContent = { Text(day?.format(DateTimeFormatter.ofLocalizedDate(FormatStyle.FULL)) ?: stringResource(R.string.date_none)) },
        trailingContent = if (day == null) null else ({ IconButton({ onPick(null) }) { Icon(Icons.Default.Close, stringResource(R.string.date_clear)) } }),
        modifier = Modifier.clickable {
            val d = day ?: LocalDate.now()
            DatePickerDialog(context, { _, y, m, n -> onPick(LocalDate.of(y, m + 1, n)) }, d.year, d.monthValue - 1, d.dayOfMonth).show()
        }.testTag(tag),
    )
}
