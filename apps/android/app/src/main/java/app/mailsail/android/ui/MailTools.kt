package app.mailsail.android.ui

import android.app.DatePickerDialog
import android.app.TimePickerDialog
import android.content.ActivityNotFoundException
import android.content.Context
import android.content.Intent
import android.text.format.DateUtils
import android.text.format.Formatter
import androidx.activity.compose.rememberLauncherForActivityResult
import androidx.activity.result.contract.ActivityResultContracts
import androidx.compose.foundation.BorderStroke
import androidx.compose.foundation.background
import androidx.compose.foundation.clickable
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.layout.statusBarsPadding
import androidx.compose.foundation.layout.widthIn
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.foundation.verticalScroll
import androidx.compose.material.icons.Icons
import androidx.compose.material.icons.automirrored.filled.DriveFileMove
import androidx.compose.material.icons.filled.Archive
import androidx.compose.material.icons.filled.AttachFile
import androidx.compose.material.icons.filled.Close
import androidx.compose.material.icons.filled.Delete
import androidx.compose.material.icons.filled.Download
import androidx.compose.material.icons.filled.Image
import androidx.compose.material.icons.filled.Inbox
import androidx.compose.material.icons.filled.MarkEmailRead
import androidx.compose.material.icons.filled.MarkEmailUnread
import androidx.compose.material.icons.filled.MoreVert
import androidx.compose.material.icons.filled.Report
import androidx.compose.material.icons.filled.Snooze
import androidx.compose.material3.AlertDialog
import androidx.compose.material3.CircularProgressIndicator
import androidx.compose.material3.DropdownMenu
import androidx.compose.material3.ExperimentalMaterial3Api
import androidx.compose.material3.Icon
import androidx.compose.material3.IconButton
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.ModalBottomSheet
import androidx.compose.material3.OutlinedTextField
import androidx.compose.material3.Scaffold
import androidx.compose.material3.Surface
import androidx.compose.material3.Text
import androidx.compose.material3.TextButton
import androidx.compose.material3.TopAppBar
import androidx.compose.material3.TopAppBarDefaults
import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.collectAsState
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateMapOf
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.rememberCoroutineScope
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.graphics.vector.ImageVector
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.res.stringResource
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.style.TextDecoration
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp
import androidx.core.content.FileProvider
import androidx.navigation.NavHostController
import app.mailsail.android.R
import app.mailsail.android.mailsail
import app.mailsail.android.core.Account
import app.mailsail.android.core.AccountModel
import app.mailsail.android.core.Address
import app.mailsail.android.core.Email
import app.mailsail.android.core.Invitation
import app.mailsail.android.core.Mailbox
import app.mailsail.android.core.Part
import app.mailsail.android.core.Sync
import app.mailsail.android.core.people
import app.mailsail.android.core.setSignature
import java.io.File
import java.util.Calendar
import java.util.UUID
import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.delay
import kotlinx.coroutines.flow.first
import kotlinx.coroutines.launch
import kotlinx.coroutines.withContext

/** What was just done, with a button to take it back, for a few seconds. */
@Composable
fun UndoBar(model: AccountModel, modifier: Modifier = Modifier) {
    val offer by model.undoOffer.collectAsState()
    val kind = offer?.kind ?: return
    Surface(
        shape = RoundedCornerShape(12.dp),
        color = MaterialTheme.colorScheme.inverseSurface,
        shadowElevation = 6.dp,
        modifier = modifier.fillMaxWidth().padding(horizontal = 16.dp),
    ) {
        Row(Modifier.padding(start = 18.dp, end = 6.dp), verticalAlignment = Alignment.CenterVertically) {
            Text(
                stringResource(
                    when (kind) {
                        AccountModel.UndoKind.ARCHIVED -> R.string.done_archived
                        AccountModel.UndoKind.TRASHED -> R.string.done_trashed
                        AccountModel.UndoKind.SENT -> R.string.done_sent
                        AccountModel.UndoKind.SNOOZED -> R.string.done_snoozed
                        AccountModel.UndoKind.JUNK -> R.string.done_junk
                        AccountModel.UndoKind.NOT_JUNK -> R.string.done_not_junk
                        AccountModel.UndoKind.MOVED -> R.string.done_moved
                        AccountModel.UndoKind.BLOCKED -> R.string.done_blocked
                    },
                ),
                Modifier.weight(1f),
                color = MaterialTheme.colorScheme.inverseOnSurface,
                style = MaterialTheme.typography.bodyMedium,
            )
            TextButton({ model.undo() }, Modifier.testTag("undo")) {
                Text(stringResource(R.string.undo), color = MaterialTheme.colorScheme.inversePrimary, fontWeight = FontWeight.SemiBold)
            }
        }
    }
}

/** The bar in place of search while messages are selected. */
@Composable
fun SelectionBar(
    count: Int, unread: Boolean, inJunk: Boolean, canArchive: Boolean,
    onCancel: () -> Unit, onArchive: () -> Unit, onTrash: () -> Unit, onToggleRead: () -> Unit, onSnooze: () -> Unit, onJunk: () -> Unit,
    /** Null when the messages have no mailboxes in common to go to. */
    onMove: (() -> Unit)?,
) {
    var more by remember { mutableStateOf(false) }
    Row(
        Modifier.fillMaxWidth().background(MaterialTheme.colorScheme.secondaryContainer).statusBarsPadding().height(66.dp).padding(horizontal = 6.dp),
        verticalAlignment = Alignment.CenterVertically,
    ) {
        BarIcon(Icons.Default.Close, R.string.cancel, "selectionCancel", onCancel)
        Text("$count", Modifier.weight(1f).padding(start = 4.dp), style = MaterialTheme.typography.titleMedium)
        if (canArchive) BarIcon(Icons.Default.Archive, R.string.swipe_archive, "selectionArchive", onArchive)
        BarIcon(Icons.Default.Delete, R.string.trash, "selectionTrash", onTrash)
        BarIcon(if (unread) Icons.Default.MarkEmailRead else Icons.Default.MarkEmailUnread, if (unread) R.string.mark_read else R.string.mark_unread, "selectionRead", onToggleRead)
        Box {
            BarIcon(Icons.Default.MoreVert, R.string.more, "selectionMore") { more = true }
            DropdownMenu(more, { more = false }) {
                if (onMove != null) MenuItem(Icons.AutoMirrored.Filled.DriveFileMove, R.string.move_to, "selectionMove") { more = false; onMove() }
                MenuItem(Icons.Default.Snooze, R.string.snooze, "selectionSnooze") { more = false; onSnooze() }
                MenuItem(if (inJunk) Icons.Default.Inbox else Icons.Default.Report, if (inJunk) R.string.not_spam else R.string.report_spam, "selectionJunk") {
                    more = false
                    onJunk()
                }
            }
        }
    }
}

@Composable
private fun BarIcon(icon: ImageVector, label: Int, tag: String, onClick: () -> Unit) {
    IconButton(onClick, Modifier.testTag(tag)) { Icon(icon, stringResource(label)) }
}

/** Picks the mailbox to move messages to. */
@OptIn(ExperimentalMaterial3Api::class)
@Composable
fun MoveSheet(targets: List<Mailbox>, onDismiss: () -> Unit, onPick: (Mailbox) -> Unit) {
    ModalBottomSheet(onDismissRequest = onDismiss) {
        Column(Modifier.fillMaxWidth().verticalScroll(rememberScrollState()).padding(bottom = 24.dp)) {
            Text(
                stringResource(R.string.move_to),
                Modifier.padding(horizontal = 24.dp, vertical = 8.dp),
                style = MaterialTheme.typography.titleMedium,
                fontWeight = FontWeight.SemiBold,
            )
            targets.forEach { m ->
                Row(
                    Modifier.fillMaxWidth().clickable { onDismiss(); onPick(m) }.padding(horizontal = 24.dp, vertical = 14.dp).testTag("moveTarget"),
                    verticalAlignment = Alignment.CenterVertically,
                    horizontalArrangement = Arrangement.spacedBy(16.dp),
                ) {
                    Icon(mailboxIcon(m.role), null, tint = MaterialTheme.colorScheme.onSurfaceVariant)
                    Text(mailboxName(m), style = MaterialTheme.typography.bodyLarge, maxLines = 1, overflow = TextOverflow.Ellipsis)
                }
            }
        }
    }
}

/** When to send or bring back: a few usual times, or any other. */
@Composable
fun TimeDialog(title: String, onDismiss: () -> Unit, onPick: (Long) -> Unit) {
    val context = LocalContext.current
    fun at(days: Int, hour: Int) = Calendar.getInstance().apply {
        add(Calendar.DAY_OF_YEAR, days)
        set(Calendar.HOUR_OF_DAY, hour)
        set(Calendar.MINUTE, 0)
        set(Calendar.SECOND, 0)
        set(Calendar.MILLISECOND, 0)
    }.timeInMillis
    val toMonday = remember { ((Calendar.MONDAY - Calendar.getInstance().get(Calendar.DAY_OF_WEEK) + 7) % 7).let { if (it == 0) 7 else it } }
    val choices = buildList {
        add(R.string.tomorrow_morning to at(1, 8))
        add(R.string.tomorrow_afternoon to at(1, 13))
        if (toMonday > 1) add(R.string.monday_morning to at(toMonday, 8))
    }
    AlertDialog(
        onDismissRequest = onDismiss,
        title = { Text(title) },
        text = {
            Column {
                choices.forEach { (label, time) ->
                    Row(Modifier.fillMaxWidth().clickable { onDismiss(); onPick(time) }.padding(vertical = 14.dp), horizontalArrangement = Arrangement.spacedBy(12.dp)) {
                        Text(stringResource(label), Modifier.weight(1f), color = MaterialTheme.colorScheme.onSurface)
                        Text(DateUtils.formatDateTime(context, time, DateUtils.FORMAT_SHOW_TIME or DateUtils.FORMAT_SHOW_WEEKDAY or DateUtils.FORMAT_ABBREV_WEEKDAY))
                    }
                }
                Text(
                    stringResource(R.string.pick_time),
                    Modifier.fillMaxWidth().clickable { pickTime(context) { onDismiss(); onPick(it) } }.padding(vertical = 14.dp).testTag("pickTime"),
                    color = MaterialTheme.colorScheme.primary,
                )
            }
        },
        confirmButton = {},
        dismissButton = { TextButton(onDismiss) { Text(stringResource(R.string.cancel)) } },
    )
}

private fun pickTime(context: Context, onPick: (Long) -> Unit) {
    val now = Calendar.getInstance()
    DatePickerDialog(context, { _, year, month, day ->
        TimePickerDialog(context, { _, hour, minute ->
            val time = Calendar.getInstance().apply { set(year, month, day, hour, minute, 0) }.timeInMillis
            // A time that has passed is no time to wait for.
            if (time > System.currentTimeMillis()) onPick(time)
        }, (now.get(Calendar.HOUR_OF_DAY) + 1) % 24, 0, android.text.format.DateFormat.is24HourFormat(context)).show()
    }, now.get(Calendar.YEAR), now.get(Calendar.MONTH), now.get(Calendar.DAY_OF_MONTH)).apply { datePicker.minDate = now.timeInMillis - 1000 }.show()
}

/** People to pick from while an address is typed. */
@Composable
fun RecipientSuggestions(account: Account, field: String, onChange: (String) -> Unit) {
    val typed = field.takeLastWhile { it != ',' && it != ';' && it != ' ' }
    var found by remember { mutableStateOf(emptyList<Address>()) }
    LaunchedEffect(typed) {
        if (typed.length < 2 || isAddress(typed)) {
            found = emptyList()
            return@LaunchedEffect
        }
        val already = parseAddresses(field).map { it.email.lowercase() }.toSet()
        val near = withContext(Dispatchers.Default) { account.mail.people(typed) }.filter { it.email.lowercase() !in already }
        found = near.take(5)
        delay(200)
        try {
            found = (account.api.suggest(typed) + near).filter { it.email.lowercase() !in already }.distinctBy { it.email.lowercase() }.take(5)
        } catch (e: CancellationException) {
            throw e
        } catch (_: Exception) {
        }
    }
    found.forEach { a ->
        Row(
            Modifier.fillMaxWidth().clickable { onChange(field.dropLast(typed.length) + a.email + ", "); found = emptyList() }
                .padding(horizontal = 16.dp, vertical = 8.dp).testTag("suggestion"),
            verticalAlignment = Alignment.CenterVertically,
            horizontalArrangement = Arrangement.spacedBy(12.dp),
        ) {
            GmailAvatar(name = a.name.orEmpty(), email = a.email, size = 32.dp)
            Column {
                Text(a.display, style = MaterialTheme.typography.bodyMedium, maxLines = 1, overflow = TextOverflow.Ellipsis)
                if (a.display != a.email) {
                    Text(a.email, style = MaterialTheme.typography.bodySmall, color = MaterialTheme.colorScheme.onSurfaceVariant, maxLines = 1, overflow = TextOverflow.Ellipsis)
                }
            }
        }
    }
}

private val address = Regex("[^@\\s]+@[^@\\s]+\\.[^@\\s.]{2,}")
fun isAddress(text: String) = address.matches(text)

/** The meeting invitation of a message, with buttons to answer it. */
@Composable
fun InvitationCard(account: Account, email: Email) {
    if (!email.mayInvite) return
    val context = LocalContext.current
    val scope = rememberCoroutineScope()
    var invitation by remember(email.id) { mutableStateOf<Invitation?>(null) }
    var answering by remember { mutableStateOf<String?>(null) }
    var failure by remember { mutableStateOf<String?>(null) }
    LaunchedEffect(email.id) {
        try {
            invitation = account.api.invitation(email.id)
        } catch (e: CancellationException) {
            throw e
        } catch (_: Exception) {
        }
    }
    val v = invitation ?: return
    val who = v.reply?.display ?: ""
    val heading = when {
        v.method == "REPLY" && v.reply?.status == "ACCEPTED" -> stringResource(R.string.invite_accepted_by, who)
        v.method == "REPLY" && v.reply?.status == "DECLINED" -> stringResource(R.string.invite_declined_by, who)
        v.method == "REPLY" && v.reply?.status == "TENTATIVE" -> stringResource(R.string.invite_maybe_by, who)
        v.method == "REPLY" -> who
        v.cancelled -> stringResource(R.string.invite_cancelled)
        else -> stringResource(R.string.invite_from, v.organizer.display)
    }
    Surface(shape = RoundedCornerShape(16.dp), color = MaterialTheme.colorScheme.surfaceContainerLow, modifier = Modifier.fillMaxWidth().testTag("invitation")) {
        Column(Modifier.padding(16.dp), verticalArrangement = Arrangement.spacedBy(8.dp)) {
            Text(heading, style = MaterialTheme.typography.bodySmall, color = MaterialTheme.colorScheme.onSurfaceVariant)
            Text(
                v.summary.ifEmpty { stringResource(R.string.no_title) },
                style = MaterialTheme.typography.titleMedium,
                textDecoration = if (v.cancelled) TextDecoration.LineThrough else null,
            )
            inviteTime(context, v)?.let { Text(it, style = MaterialTheme.typography.bodyMedium) }
            if (v.location.isNotEmpty()) Text(v.location, style = MaterialTheme.typography.bodyMedium)
            if (v.outdated) Text(stringResource(R.string.invite_outdated), style = MaterialTheme.typography.bodySmall, color = MaterialTheme.colorScheme.onSurfaceVariant)
            if (v.canAnswer) {
                Row(horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                    for ((status, label) in listOf("ACCEPTED" to R.string.invite_accept, "TENTATIVE" to R.string.invite_maybe, "DECLINED" to R.string.invite_decline)) {
                        val chosen = v.status == status
                        Surface(
                            onClick = {
                                answering = status
                                scope.launch {
                                    try {
                                        invitation = account.api.answer(email.id, status)
                                        context.mailsail.let { app -> app.model.scope.launch { app.reminders.refresh(now = true) } }
                                        failure = null
                                    } catch (e: CancellationException) {
                                        throw e
                                    } catch (e: Exception) {
                                        failure = e.message
                                    } finally {
                                        answering = null
                                    }
                                }
                            },
                            enabled = answering == null,
                            shape = CircleShape,
                            color = if (chosen) MaterialTheme.colorScheme.primary else MaterialTheme.colorScheme.surface,
                            contentColor = if (chosen) MaterialTheme.colorScheme.onPrimary else MaterialTheme.colorScheme.primary,
                            modifier = Modifier.weight(1f).height(44.dp),
                        ) {
                            Box(contentAlignment = Alignment.Center) {
                                if (answering == status) CircularProgressIndicator(Modifier.size(18.dp), strokeWidth = 2.dp)
                                else Text(stringResource(label), maxLines = 1, overflow = TextOverflow.Ellipsis, fontWeight = FontWeight.SemiBold, style = MaterialTheme.typography.labelLarge)
                            }
                        }
                    }
                }
            }
            failure?.let { Text(it, color = MaterialTheme.colorScheme.error, style = MaterialTheme.typography.bodySmall) }
        }
    }
}

private fun inviteTime(context: Context, v: Invitation): String? {
    val start = v.start?.let(Sync::parseDate) ?: return null
    val day = DateUtils.FORMAT_SHOW_DATE or DateUtils.FORMAT_SHOW_WEEKDAY or DateUtils.FORMAT_SHOW_YEAR
    // Whole days have no time zone: they are the same date everywhere.
    if (v.allDay) return DateUtils.formatDateRange(context, java.util.Formatter(), start, start, day or DateUtils.FORMAT_UTC, "UTC").toString()
    val end = v.end?.let(Sync::parseDate)?.takeIf { it > start } ?: start
    return DateUtils.formatDateRange(context, start, end, day or DateUtils.FORMAT_SHOW_TIME)
}

/** Attachments opened from mail: decrypted copies in the cache, cleared when the app starts. */
object OpenedFiles {
    private fun dir(context: Context) = File(context.cacheDir, "opened")

    fun clear(context: Context) {
        dir(context).deleteRecursively()
    }

    fun size(context: Context) = dir(context).walkBottomUp().filter { it.isFile }.sumOf { it.length() }

    /** A name safe to use as a file's, whatever the sender chose. */
    fun safe(name: String): String {
        val s = name.replace(Regex("[\\\\/:*?\"<>|\\p{Cntrl}]"), "_").trim().trimStart('.')
        return (if (s.length > 120) s.take(80) + s.takeLast(40) else s).ifEmpty { "attachment" }
    }

    fun write(context: Context, part: Part, data: ByteArray): File {
        val folder = File(dir(context), UUID.randomUUID().toString()).apply { mkdirs() }
        return File(folder, safe(part.name)).apply { writeBytes(data) }
    }

    /** Hands the file to an app that can show it; false when there is none. */
    fun open(context: Context, file: File, type: String): Boolean {
        val uri = FileProvider.getUriForFile(context, context.packageName + ".files", file)
        val intent = Intent(Intent.ACTION_VIEW).setDataAndType(uri, type).addFlags(Intent.FLAG_GRANT_READ_URI_PERMISSION)
        return try {
            context.startActivity(intent)
            true
        } catch (_: ActivityNotFoundException) {
            false
        }
    }
}

/** The files that came with a message: a tap opens one, the arrow saves it. */
@Composable
fun ReceivedAttachments(account: Account, email: Email) {
    val files = email.attachedFiles
    if (files.isEmpty()) return
    val context = LocalContext.current
    val scope = rememberCoroutineScope()
    var busy by remember { mutableStateOf<String?>(null) }
    var error by remember { mutableStateOf<String?>(null) }
    var saving by remember { mutableStateOf<Part?>(null) }
    val noApp = stringResource(R.string.no_app)
    fun fetch(part: Part, then: suspend (ByteArray) -> Unit) {
        if (busy != null) return
        busy = part.blobId
        error = null
        scope.launch {
            try {
                then(account.sync.download(email.accountId, part))
            } catch (e: CancellationException) {
                throw e
            } catch (e: Exception) {
                error = e.message
            } finally {
                busy = null
            }
        }
    }
    val save = rememberLauncherForActivityResult(ActivityResultContracts.CreateDocument("application/octet-stream")) { uri ->
        val part = saving
        saving = null
        if (uri != null && part != null) {
            fetch(part) { data -> withContext(Dispatchers.IO) { context.contentResolver.openOutputStream(uri)?.use { it.write(data) } } }
        }
    }
    Column(verticalArrangement = Arrangement.spacedBy(8.dp)) {
        files.forEach { part ->
            Surface(
                onClick = {
                    fetch(part) { data ->
                        val file = withContext(Dispatchers.IO) { OpenedFiles.write(context, part, data) }
                        if (!OpenedFiles.open(context, file, part.type)) error = noApp
                    }
                },
                shape = RoundedCornerShape(14.dp),
                color = MaterialTheme.colorScheme.surface,
                border = BorderStroke(1.dp, MaterialTheme.colorScheme.outlineVariant),
                modifier = Modifier.fillMaxWidth().testTag("receivedAttachment"),
            ) {
                Row(Modifier.padding(start = 14.dp, end = 4.dp, top = 4.dp, bottom = 4.dp), verticalAlignment = Alignment.CenterVertically) {
                    if (busy == part.blobId) CircularProgressIndicator(Modifier.size(22.dp), strokeWidth = 2.dp)
                    else Icon(fileIcon(part.type), null, Modifier.size(22.dp), tint = MaterialTheme.colorScheme.primary)
                    Column(Modifier.weight(1f).padding(horizontal = 12.dp)) {
                        Text(OpenedFiles.safe(part.name), style = MaterialTheme.typography.bodyMedium, maxLines = 1, overflow = TextOverflow.Ellipsis)
                        Text(Formatter.formatShortFileSize(context, part.size), style = MaterialTheme.typography.labelSmall, color = MaterialTheme.colorScheme.onSurfaceVariant)
                    }
                    IconButton({ saving = part; save.launch(OpenedFiles.safe(part.name)) }, Modifier.testTag("saveAttachment")) {
                        Icon(Icons.Default.Download, stringResource(R.string.save))
                    }
                }
            }
        }
        error?.let { Text(it, color = MaterialTheme.colorScheme.error, style = MaterialTheme.typography.bodySmall) }
    }
}

fun fileIcon(type: String): ImageVector = if (type.startsWith("image/")) Icons.Default.Image else Icons.Default.AttachFile

/** The first files of a conversation, in its row. */
@Composable
fun FileChips(files: List<Part>, max: Int = 2) {
    if (files.isEmpty()) return
    Row(Modifier.padding(top = 6.dp), horizontalArrangement = Arrangement.spacedBy(6.dp), verticalAlignment = Alignment.CenterVertically) {
        files.take(max).forEach { f ->
            Surface(shape = CircleShape, color = MaterialTheme.colorScheme.background, border = BorderStroke(1.dp, MaterialTheme.colorScheme.outlineVariant)) {
                Row(Modifier.padding(horizontal = 9.dp, vertical = 4.dp), verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(4.dp)) {
                    Icon(fileIcon(f.type), null, Modifier.size(14.dp), tint = MaterialTheme.colorScheme.primary)
                    Text(OpenedFiles.safe(f.name), Modifier.widthIn(max = 104.dp), style = MaterialTheme.typography.labelSmall, maxLines = 1, overflow = TextOverflow.Ellipsis)
                }
            }
        }
        if (files.size > max) Text("+${files.size - max}", style = MaterialTheme.typography.labelSmall, color = MaterialTheme.colorScheme.onSurfaceVariant)
    }
}

/** Settings › Signature: one for each address, shared with the web client. */
@OptIn(ExperimentalMaterial3Api::class)
@Composable
fun SignatureScreen(account: Account, nav: NavHostController) {
    val scope = rememberCoroutineScope()
    var boxes by remember { mutableStateOf(emptyList<kotlin.Pair<String, String>>()) }
    val texts = remember { mutableStateMapOf<String, String>() }
    var saving by remember { mutableStateOf(false) }
    var error by remember { mutableStateOf<String?>(null) }
    LaunchedEffect(account.id) {
        // Only addresses the user sends from have a signature.
        val found = account.mail.mailboxes().first().map(Mailbox::accountId).distinct()
            .mapNotNull { id -> if (account.mail.state("identity:$id") == null) null else id to (account.mail.state("identityEmail:$id") ?: "") }
        found.forEach { (id, _) -> texts[id] = account.mail.state("signature:$id").orEmpty() }
        boxes = found
    }
    Scaffold(
        containerColor = MaterialTheme.colorScheme.background,
        topBar = {
            TopAppBar(
                title = { Text(stringResource(R.string.signature), fontWeight = FontWeight.SemiBold) },
                colors = TopAppBarDefaults.topAppBarColors(containerColor = MaterialTheme.colorScheme.background),
                navigationIcon = { BackButton(nav) },
                actions = {
                    TextButton(
                        {
                            saving = true
                            scope.launch {
                                try {
                                    for ((id, _) in boxes) {
                                        val text = texts[id].orEmpty()
                                        if (text != account.mail.state("signature:$id").orEmpty()) account.sync.setSignature(text, id)
                                    }
                                    nav.popBackStack()
                                } catch (e: CancellationException) {
                                    throw e
                                } catch (e: Exception) {
                                    error = e.message
                                } finally {
                                    saving = false
                                }
                            }
                        },
                        Modifier.testTag("saveSignature"), enabled = !saving,
                    ) { Text(stringResource(R.string.save)) }
                },
            )
        },
    ) { pad ->
        Column(Modifier.padding(pad).verticalScroll(rememberScrollState()).padding(16.dp), verticalArrangement = Arrangement.spacedBy(14.dp)) {
            boxes.forEach { (id, address) ->
                OutlinedTextField(
                    texts[id].orEmpty(), { texts[id] = it }, Modifier.fillMaxWidth().testTag("signature"),
                    label = { Text(address) }, minLines = 4, shape = RoundedCornerShape(14.dp),
                )
            }
            error?.let { Text(it, color = MaterialTheme.colorScheme.error) }
        }
    }
}
