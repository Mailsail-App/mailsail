package app.mailsail.android.ui

import android.text.format.DateUtils
import androidx.compose.foundation.clickable
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.ExperimentalLayoutApi
import androidx.compose.foundation.layout.FlowRow
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.RowScope
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.navigationBarsPadding
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.layout.width
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.foundation.text.selection.SelectionContainer
import androidx.compose.foundation.verticalScroll
import androidx.compose.material.icons.Icons
import androidx.compose.material.icons.automirrored.filled.DriveFileMove
import androidx.compose.material.icons.automirrored.filled.Forward
import androidx.compose.material.icons.automirrored.filled.Reply
import androidx.compose.material.icons.automirrored.filled.ReplyAll
import androidx.compose.material.icons.automirrored.outlined.Label
import androidx.compose.material.icons.filled.Archive
import androidx.compose.material.icons.filled.Block
import androidx.compose.material.icons.filled.Delete
import androidx.compose.material.icons.filled.Inbox
import androidx.compose.material.icons.filled.KeyboardArrowDown
import androidx.compose.material.icons.filled.KeyboardArrowUp
import androidx.compose.material.icons.filled.MarkEmailUnread
import androidx.compose.material.icons.filled.MoreVert
import androidx.compose.material.icons.filled.Notifications
import androidx.compose.material.icons.filled.NotificationsOff
import androidx.compose.material.icons.filled.Print
import androidx.compose.material.icons.filled.Report
import androidx.compose.material.icons.filled.Snooze
import androidx.compose.material.icons.filled.Unsubscribe
import androidx.compose.material.icons.filled.Star
import androidx.compose.material.icons.outlined.StarOutline
import androidx.compose.material3.AlertDialog
import androidx.compose.material3.DropdownMenu
import androidx.compose.material3.DropdownMenuItem
import androidx.compose.material3.ExperimentalMaterial3Api
import androidx.compose.material3.HorizontalDivider
import androidx.compose.material3.Icon
import androidx.compose.material3.IconButton
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.OutlinedButton
import androidx.compose.material3.Scaffold
import androidx.compose.material3.Surface
import androidx.compose.material3.Text
import androidx.compose.material3.TextButton
import androidx.compose.material3.TopAppBar
import androidx.compose.material3.TopAppBarDefaults
import androidx.compose.material.icons.filled.VerifiedUser
import androidx.compose.material.icons.filled.GppBad
import androidx.compose.material.icons.automirrored.filled.HelpOutline
import androidx.compose.ui.graphics.Color
import app.mailsail.android.core.SenderCheck
import app.mailsail.android.core.senderCheck
import androidx.compose.runtime.Composable
import androidx.compose.runtime.CompositionLocalProvider
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.collectAsState
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateMapOf
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.produceState
import androidx.compose.runtime.remember
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.graphics.vector.ImageVector
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.res.stringResource
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp
import androidx.compose.ui.unit.sp
import androidx.navigation.NavHostController
import app.mailsail.android.R
import app.mailsail.android.core.Account
import app.mailsail.android.core.AccountBoxes
import app.mailsail.android.core.AccountModel
import app.mailsail.android.core.ApiError
import app.mailsail.android.core.breakableAddress
import app.mailsail.android.core.Email
import app.mailsail.android.core.Label
import app.mailsail.android.core.MailSubscription
import app.mailsail.android.core.Mailbox
import app.mailsail.android.core.boxes
import app.mailsail.android.core.conversation
import app.mailsail.android.core.hasOthers
import app.mailsail.android.core.htmlSource
import app.mailsail.android.core.moveTargets
import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.flow.first

/** A message of another signed-in account, as opened from All inboxes. */
@Composable
fun OtherAccountMessage(owner: Account, model: AccountModel, nav: NavHostController, id: String) {
    val mail by remember(owner) { owner.boxes() }.collectAsState(AccountBoxes(owner))
    val mine by produceState(emptyList<String>(), owner) { value = runCatching { owner.mail.myAddresses() }.getOrDefault(emptyList()) }
    CompositionLocalProvider(LocalAvatars provides owner.avatars) {
        MessageScreen(owner, model, nav, id, owner.user.email, mail.labels, mail.mailboxes, mine)
    }
}

/** A conversation, oldest message first; read ones are folded to a line. */
@OptIn(ExperimentalMaterial3Api::class)
@Composable
fun MessageScreen(
    account: Account,
    model: AccountModel,
    nav: NavHostController,
    id: String,
    folderLabel: String? = null,
    allLabels: List<Label> = emptyList(),
    mailboxes: List<Mailbox> = emptyList(),
    mine: List<String> = emptyList(),
) {
    val context = LocalContext.current
    // As it was when opened: which mailbox the buttons act on.
    var opened by remember(id) { mutableStateOf<Email?>(null) }
    var thread by remember(id) { mutableStateOf(emptyList<Email>()) }
    val expanded = remember(id) { mutableStateMapOf<String, Boolean>() }
    var fetching by remember { mutableStateOf(setOf<String>()) }
    var labeling by remember { mutableStateOf(false) }
    var more by remember { mutableStateOf(false) }
    var snoozing by remember { mutableStateOf(false) }
    var moving by remember { mutableStateOf(false) }
    var subscription by remember(id) { mutableStateOf<MailSubscription?>(null) }
    var unsubscribing by remember { mutableStateOf(false) }
    var blocking by remember { mutableStateOf(false) }
    var unsubscribed by remember { mutableStateOf(false) }

    LaunchedEffect(id) {
        val o = account.mail.email(id).first() ?: return@LaunchedEffect
        opened = o
        account.mail.conversation(o).collect { list ->
            // At first, and as more of it comes from the server: unread mail opens and is read now.
            val fresh = list.filter { it.id !in expanded }
            if (fresh.isNotEmpty()) {
                val first = expanded.isEmpty()
                val last = list.lastOrNull { !it.isDraft }?.id
                fresh.forEach { expanded[it.id] = it.id == id || (first && it.id == last) || it.isUnread }
                val unread = fresh.filter { it.isUnread }
                if (unread.isNotEmpty()) model.act(account) { it.sync.setUnread(unread, false) }
            }
            thread = list
        }
    }
    // All of it, whatever its age: earlier mail and replies in Sent.
    LaunchedEffect(id) {
        val o = account.mail.email(id).first() ?: return@LaunchedEffect
        try {
            account.sync.loadConversation(o)
        } catch (e: CancellationException) {
            throw e
        } catch (_: Exception) {
            // Offline, or gone: what is stored here shows.
        }
    }
    // Downloads the text of what is open.
    val missing = thread.filter { expanded[it.id] == true && !it.isDraft && ((it.bodyText == null && it.bodyHtml == null) || it.files == null) }.map { it.id }
    LaunchedEffect(missing) {
        for (m in thread.filter { it.id in missing }) {
            fetching = fetching + m.id
            try {
                account.sync.fetchBody(m)
            } catch (e: CancellationException) {
                throw e
            } catch (e: Exception) {
                if (e !is java.io.IOException) model.handle(e, account)
            } finally {
                fetching = fetching - m.id
            }
        }
    }

    val latest = thread.lastOrNull { !it.isDraft } ?: thread.lastOrNull()
    val o = opened
    val role = { r: String -> mailboxes.firstOrNull { it.accountId == o?.accountId && it.role == r }?.id }
    val here = if (o == null) emptyList() else thread.filter { m -> !m.isDraft && m.mailboxIds.any { it in o.mailboxIds } }
    val inJunk = o != null && role("junk") in o.mailboxIds
    val archive = role("archive")

    LaunchedEffect(latest?.fromEmail, latest?.accountId) {
        val sender = latest?.fromEmail?.lowercase() ?: return@LaunchedEffect
        if (sender in mine.map { it.lowercase() }) return@LaunchedEffect
        try {
            subscription = account.api.subscriptions(latest.accountId).firstOrNull { it.sender.lowercase() == sender && it.unsubscribedAt == null }
        } catch (e: CancellationException) {
            throw e
        } catch (_: Exception) {
        }
    }
    // Whose mail can be blocked: the last to write, but not the user.
    val sender = here.lastOrNull()?.fromEmail?.takeIf { a -> a.isNotEmpty() && mine.none { it.equals(a, ignoreCase = true) } }
    fun leave(action: suspend (Account) -> Unit) {
        model.act(account, block = action)
        nav.popBackStack()
    }

    Scaffold(
        containerColor = MaterialTheme.colorScheme.background,
        topBar = {
            TopAppBar(
                title = {},
                colors = TopAppBarDefaults.topAppBarColors(containerColor = MaterialTheme.colorScheme.background),
                navigationIcon = { BackButton(nav) },
                actions = {
                    if (latest != null && o != null) {
                        if (archive != null && archive !in o.mailboxIds) {
                            IconButton({ leave { model.archive(it, here) } }, Modifier.testTag("archive")) {
                                Icon(Icons.Default.Archive, stringResource(R.string.swipe_archive))
                            }
                        }
                        IconButton({ leave { model.trash(it, here) } }, Modifier.testTag("trash")) {
                            Icon(Icons.Default.Delete, stringResource(R.string.trash))
                        }
                        IconButton({ leave { a -> a.sync.setUnread(listOf(latest), true) } }) {
                            Icon(Icons.Default.MarkEmailUnread, stringResource(R.string.mark_unread))
                        }
                        IconButton({ labeling = true }, Modifier.testTag("labels")) {
                            Icon(Icons.AutoMirrored.Outlined.Label, stringResource(R.string.labels))
                        }
                        Box {
                            IconButton({ more = true }, Modifier.testTag("messageMore")) { Icon(Icons.Default.MoreVert, stringResource(R.string.more)) }
                            DropdownMenu(more, { more = false }) {
                                MenuItem(Icons.AutoMirrored.Filled.DriveFileMove, R.string.move_to, "move") { more = false; moving = true }
                                MenuItem(Icons.Default.Snooze, R.string.snooze, "snooze") { more = false; snoozing = true }
                                MenuItem(if (inJunk) Icons.Default.Inbox else Icons.Default.Report, if (inJunk) R.string.not_spam else R.string.report_spam, "junk") {
                                    more = false
                                    leave { model.markJunk(it, here, !inJunk) }
                                }
                                if (sender != null) {
                                    MenuItem(Icons.Default.Block, R.string.block_sender, "blockSender") { more = false; blocking = true }
                                }
                                if (subscription != null) {
                                    MenuItem(Icons.Default.Unsubscribe, R.string.unsubscribe, "unsubscribe") { more = false; unsubscribing = true }
                                }
                                val muted = thread.any { it.isMuted }
                                MenuItem(if (muted) Icons.Default.Notifications else Icons.Default.NotificationsOff, if (muted) R.string.unmute else R.string.mute, "mute") {
                                    more = false
                                    model.act(account) { it.sync.setMuted(thread, !muted) }
                                }
                                MenuItem(Icons.Default.Print, R.string.print, "print") {
                                    more = false
                                    // The print screen belongs to this one.
                                    model.act(account, Dispatchers.Main) { MailPrinter.print(context, it, thread) }
                                }
                            }
                        }
                    }
                },
            )
        },
        bottomBar = {
            if (latest != null && !latest.isDraft) {
                Surface(color = MaterialTheme.colorScheme.background, tonalElevation = 1.dp) {
                    Row(
                        modifier = Modifier.fillMaxWidth().navigationBarsPadding().padding(horizontal = 16.dp, vertical = 10.dp),
                        horizontalArrangement = Arrangement.spacedBy(8.dp),
                    ) {
                        AnswerButton(Icons.AutoMirrored.Filled.Reply, R.string.reply, "reply") {
                            nav.navigate(ComposeStart(reply = latest.id).route(latest.accountId, account.id))
                        }
                        if (latest.hasOthers(mine)) {
                            AnswerButton(Icons.AutoMirrored.Filled.ReplyAll, R.string.reply_all, "replyAll") {
                                nav.navigate(ComposeStart(reply = latest.id, replyAll = true).route(latest.accountId, account.id))
                            }
                        }
                        AnswerButton(Icons.AutoMirrored.Filled.Forward, R.string.forward, "forward") {
                            nav.navigate(ComposeStart(forward = latest.id).route(latest.accountId, account.id))
                        }
                    }
                }
            }
        },
    ) { pad ->
        if (latest == null) return@Scaffold
        Column(
            modifier = Modifier.padding(pad).verticalScroll(rememberScrollState()).padding(horizontal = 18.dp, vertical = 8.dp),
            verticalArrangement = Arrangement.spacedBy(16.dp),
        ) {
            Row(verticalAlignment = Alignment.Top) {
                Column(Modifier.weight(1f), verticalArrangement = Arrangement.spacedBy(8.dp)) {
                    Text(
                        text = thread.first().subject.ifEmpty { stringResource(R.string.no_subject) },
                        style = MaterialTheme.typography.headlineSmall,
                        fontWeight = FontWeight.SemiBold,
                    )
                    ReaderChips(folderLabel, thread.flatMap { it.labels }.distinct(), allLabels.filter { it.accountId == latest.accountId }, thread.any { it.isMuted })
                }
                val starred = thread.any { it.isFlagged }
                IconButton({ model.act(account) { a -> a.sync.setFlagged(if (starred) thread else listOf(latest), !starred) } }) {
                    Icon(
                        if (starred) Icons.Filled.Star else Icons.Outlined.StarOutline,
                        stringResource(if (starred) R.string.unflag else R.string.flag),
                        tint = if (starred) StarGold else MaterialTheme.colorScheme.onSurfaceVariant,
                    )
                }
            }
            thread.forEach { m ->
                androidx.compose.runtime.key(m.id) {
                    HorizontalDivider(color = MaterialTheme.colorScheme.outlineVariant)
                    if (m.isDraft) {
                        DraftLine(m) { nav.navigate(ComposeStart(draft = m.id).route(m.accountId, account.id)) }
                    } else {
                        MessageCard(account, m, expanded[m.id] == true, m.id in fetching, nav) { expanded[m.id] = expanded[m.id] != true }
                    }
                }
            }
            Spacer(Modifier.height(24.dp))
        }
    }

    if (labeling && latest != null) {
        LabelSheet(account, latest, allLabels.filter { it.accountId == latest.accountId }) { labeling = false }
    }
    if (moving && o != null) {
        MoveSheet(moveTargets(mailboxes, o.accountId, o.mailboxIds), { moving = false }) { box -> leave { model.move(it, here, box.id) } }
    }
    if (snoozing) TimeDialog(stringResource(R.string.snooze), { snoozing = false }) { time -> leave { model.snooze(it, here, time) } }
    if (unsubscribing) {
        AlertDialog(
            onDismissRequest = { unsubscribing = false },
            title = { Text(stringResource(R.string.unsubscribe_q, latest?.from?.display ?: "")) },
            confirmButton = {
                TextButton({
                    unsubscribing = false
                    val s = subscription
                    val box = latest?.accountId
                    if (s != null && box != null) {
                        model.act(account) {
                            val r = it.api.unsubscribe(box, s.id)
                            if (r.method == "browser" && r.url != null) openLink(context, android.net.Uri.parse(r.url))
                            else {
                                subscription = null
                                unsubscribed = true
                            }
                        }
                    }
                }) { Text(stringResource(R.string.unsubscribe)) }
            },
            dismissButton = { TextButton({ unsubscribing = false }) { Text(stringResource(R.string.cancel)) } },
        )
    }
    if (blocking && sender != null && o != null) {
        val tooOld = stringResource(R.string.needs_server)
        AlertDialog(
            onDismissRequest = { blocking = false },
            title = { Text(stringResource(R.string.block_sender)) },
            text = { Text(stringResource(R.string.block_sender_q, breakableAddress(sender))) },
            confirmButton = {
                TextButton({
                    blocking = false
                    leave {
                        try {
                            model.block(it, sender, o.accountId, here)
                        } catch (e: ApiError) {
                            throw if (e.status == 404) ApiError(e.status, e.code, tooOld) else e
                        }
                    }
                }, Modifier.testTag("confirmBlock")) { Text(stringResource(R.string.block), color = MaterialTheme.colorScheme.error) }
            },
            dismissButton = { TextButton({ blocking = false }) { Text(stringResource(R.string.cancel)) } },
        )
    }
    if (unsubscribed) {
        AlertDialog(
            onDismissRequest = { unsubscribed = false },
            title = { Text(stringResource(R.string.unsubscribed)) },
            text = { Text(stringResource(R.string.unsubscribed_hint)) },
            confirmButton = { TextButton({ unsubscribed = false }) { Text(stringResource(R.string.ok)) } },
        )
    }
}

@Composable
internal fun MenuItem(icon: ImageVector, label: Int, tag: String, onClick: () -> Unit) {
    DropdownMenuItem(text = { Text(stringResource(label)) }, leadingIcon = { Icon(icon, null) }, onClick = onClick, modifier = Modifier.testTag(tag))
}

@Composable
private fun RowScope.AnswerButton(icon: ImageVector, label: Int, tag: String, onClick: () -> Unit) {
    OutlinedButton(
        onClick = onClick,
        shape = CircleShape,
        contentPadding = androidx.compose.foundation.layout.PaddingValues(horizontal = 8.dp),
        modifier = Modifier.weight(1f).height(46.dp).testTag(tag),
    ) {
        Icon(icon, null, Modifier.size(18.dp))
        Spacer(Modifier.width(6.dp))
        Text(stringResource(label), fontWeight = FontWeight.SemiBold, maxLines = 1, overflow = TextOverflow.Ellipsis)
    }
}

/** A reply being written, in its conversation: a tap goes on with it. */
@Composable
private fun DraftLine(m: Email, onClick: () -> Unit) {
    Column(Modifier.fillMaxWidth().clickable(onClick = onClick).padding(vertical = 4.dp).testTag("draft")) {
        Text(stringResource(R.string.draft), color = MaterialTheme.colorScheme.error, fontWeight = FontWeight.SemiBold)
        Text(m.preview, style = MaterialTheme.typography.bodyMedium, color = MaterialTheme.colorScheme.onSurfaceVariant, maxLines = 1, overflow = TextOverflow.Ellipsis)
    }
}

private fun shortDate(time: Long) =
    DateUtils.formatSameDayTime(time, System.currentTimeMillis(), java.text.DateFormat.SHORT, java.text.DateFormat.SHORT).toString()

/** One message of a conversation: a line when folded, else the whole message. */
@Composable
private fun MessageCard(account: Account, e: Email, open: Boolean, fetching: Boolean, nav: NavHostController, onToggle: () -> Unit) {
    var showDetails by remember { mutableStateOf(false) }
    var check by remember(e.id) { mutableStateOf<SenderCheck?>(null) }
    if (open) LaunchedEffect(e.id) { if (check == null) check = account.sync.senderCheck(e) }
    Column(verticalArrangement = Arrangement.spacedBy(14.dp)) {
        Row(
            Modifier.fillMaxWidth().clickable(onClick = onToggle),
            verticalAlignment = Alignment.CenterVertically,
            horizontalArrangement = Arrangement.spacedBy(12.dp),
        ) {
            GmailAvatar(name = e.fromName ?: "", email = e.fromEmail ?: "", size = 42.dp, picture = e.avatar)
            Column(Modifier.weight(1f)) {
                Row(verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(6.dp)) {
                    Text(
                        text = e.from?.display ?: stringResource(R.string.no_sender),
                        style = MaterialTheme.typography.bodyLarge,
                        fontWeight = FontWeight.SemiBold,
                        maxLines = 1,
                        overflow = TextOverflow.Ellipsis,
                        modifier = Modifier.weight(1f, fill = false),
                    )
                    Text(shortDate(e.receivedAt), style = MaterialTheme.typography.labelMedium, color = MaterialTheme.colorScheme.onSurfaceVariant)
                }
                if (open) {
                    Row(Modifier.clickable { showDetails = !showDetails }, verticalAlignment = Alignment.CenterVertically) {
                        Text(
                            text = if (e.to.isEmpty()) stringResource(R.string.to_me) else stringResource(R.string.to_list, e.to.joinToString { it.display }),
                            style = MaterialTheme.typography.bodySmall,
                            color = MaterialTheme.colorScheme.onSurfaceVariant,
                            maxLines = 1,
                            overflow = TextOverflow.Ellipsis,
                            modifier = Modifier.weight(1f, fill = false),
                        )
                        Icon(
                            if (showDetails) Icons.Default.KeyboardArrowUp else Icons.Default.KeyboardArrowDown,
                            null,
                            Modifier.size(16.dp),
                            tint = MaterialTheme.colorScheme.onSurfaceVariant,
                        )
                    }
                } else {
                    Text(e.preview, style = MaterialTheme.typography.bodySmall, color = MaterialTheme.colorScheme.onSurfaceVariant, maxLines = 1, overflow = TextOverflow.Ellipsis)
                }
            }
        }
        if (!open) return@Column
        if (showDetails) {
            Surface(shape = RoundedCornerShape(14.dp), color = MaterialTheme.colorScheme.surfaceContainerLow, modifier = Modifier.fillMaxWidth()) {
                Column(Modifier.padding(14.dp), verticalArrangement = Arrangement.spacedBy(6.dp)) {
                    e.fromEmail?.let { DetailLine(stringResource(R.string.from), it) }
                    if (e.to.isNotEmpty()) DetailLine(stringResource(R.string.to), e.to.joinToString { it.email })
                    if (e.cc.isNotEmpty()) DetailLine(stringResource(R.string.cc), e.cc.joinToString { it.email })
                    DetailLine(
                        stringResource(R.string.date),
                        DateUtils.formatDateTime(LocalContext.current, e.receivedAt, DateUtils.FORMAT_SHOW_DATE or DateUtils.FORMAT_SHOW_TIME or DateUtils.FORMAT_SHOW_YEAR),
                    )
                    check?.let { SenderCheckLine(it, e) }
                }
            }
        }
        if (check?.suspicious == true) SenderWarning(e)
        InvitationCard(account, e)
        val html = remember(e.bodyHtml, e.bodyText) { e.htmlSource() }
        val text = e.bodyText
        when {
            html != null -> HtmlBody(account, e, html) { nav.navigate(ComposeStart(mailto = it).route(e.accountId, account.id)) }
            text != null -> SelectionContainer {
                Text(text, style = MaterialTheme.typography.bodyLarge, lineHeight = 24.sp, modifier = Modifier.testTag("body"))
            }
            fetching -> Text(stringResource(R.string.getting_mail), color = MaterialTheme.colorScheme.onSurfaceVariant)
            else -> Text(stringResource(R.string.not_stored), color = MaterialTheme.colorScheme.onSurfaceVariant)
        }
        ReceivedAttachments(account, e)
    }
}

private val Email.senderDomain get() = fromEmail.orEmpty().substringAfterLast('@')

/** What the server found about the sender. */
@Composable
private fun SenderCheckLine(c: SenderCheck, e: Email) {
    val (icon, tint, text) = when (c.verdict) {
        SenderCheck.Verdict.VERIFIED -> Triple(Icons.Default.VerifiedUser, Color(0xFF2E9E5B), R.string.sender_verified)
        SenderCheck.Verdict.UNPROVEN -> Triple(Icons.AutoMirrored.Filled.HelpOutline, MaterialTheme.colorScheme.onSurfaceVariant, R.string.sender_unproven)
        SenderCheck.Verdict.FAILED -> Triple(Icons.Default.GppBad, MaterialTheme.colorScheme.error, R.string.sender_failed)
    }
    Row(Modifier.padding(top = 4.dp).testTag("senderCheck"), horizontalArrangement = Arrangement.spacedBy(8.dp)) {
        Icon(icon, null, Modifier.size(18.dp), tint = tint)
        Column {
            Text(stringResource(text, e.senderDomain), style = MaterialTheme.typography.bodySmall)
            Text(c.details, style = MaterialTheme.typography.labelSmall, color = MaterialTheme.colorScheme.onSurfaceVariant)
        }
    }
}

/** Over a message that says it is from a domain that disowns it. */
@Composable
private fun SenderWarning(e: Email) {
    Surface(shape = RoundedCornerShape(14.dp), color = MaterialTheme.colorScheme.errorContainer, modifier = Modifier.fillMaxWidth().testTag("senderWarning")) {
        Row(Modifier.padding(14.dp), horizontalArrangement = Arrangement.spacedBy(10.dp)) {
            Icon(Icons.Default.GppBad, null, Modifier.size(20.dp), tint = MaterialTheme.colorScheme.onErrorContainer)
            Column(verticalArrangement = Arrangement.spacedBy(3.dp)) {
                Text(stringResource(R.string.sender_warning, e.senderDomain), style = MaterialTheme.typography.bodyMedium, fontWeight = FontWeight.SemiBold, color = MaterialTheme.colorScheme.onErrorContainer)
                Text(stringResource(R.string.sender_warning_hint), style = MaterialTheme.typography.bodySmall, color = MaterialTheme.colorScheme.onErrorContainer)
            }
        }
    }
}

@Composable
private fun DetailLine(label: String, value: String) {
    Row(horizontalArrangement = Arrangement.spacedBy(8.dp)) {
        Text(label, style = MaterialTheme.typography.labelMedium, color = MaterialTheme.colorScheme.onSurfaceVariant, modifier = Modifier.width(52.dp))
        Text(value, style = MaterialTheme.typography.bodySmall, color = MaterialTheme.colorScheme.onSurface)
    }
}

/**
 * The folder, the labels and whether the conversation is muted: one row of
 * chips of one size, wrapping when they do not fit.
 */
@OptIn(ExperimentalLayoutApi::class)
@Composable
private fun ReaderChips(folder: String?, keywords: List<String>, labels: List<Label>, muted: Boolean) {
    val on = labels.filter { it.keyword in keywords }
    // A label's name shows with the other labels.
    val place = folder?.takeIf { f -> f.isNotBlank() && on.none { it.name == f } }
    if (place == null && on.isEmpty() && !muted) return
    FlowRow(
        Modifier.testTag("readerChips"),
        horizontalArrangement = Arrangement.spacedBy(6.dp),
        verticalArrangement = Arrangement.spacedBy(6.dp),
    ) {
        if (place != null) ReaderChip(place, MaterialTheme.colorScheme.onSurfaceVariant, MaterialTheme.colorScheme.surfaceContainerHigh)
        on.forEach { l -> labelColor(l.color).let { c -> ReaderChip(l.name, c, c.copy(alpha = 0.16f)) } }
        if (muted) {
            ReaderChip(stringResource(R.string.muted), MaterialTheme.colorScheme.onSurfaceVariant, MaterialTheme.colorScheme.surfaceContainerHigh,
                Icons.Default.NotificationsOff, Modifier.testTag("readerMuted"))
        }
    }
}

@Composable
private fun ReaderChip(text: String, ink: Color, fill: Color, icon: ImageVector? = null, modifier: Modifier = Modifier) {
    Surface(modifier, shape = RoundedCornerShape(6.dp), color = fill) {
        Row(Modifier.height(24.dp).padding(horizontal = 8.dp), verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(4.dp)) {
            if (icon != null) Icon(icon, null, Modifier.size(14.dp), tint = ink)
            Text(text, style = MaterialTheme.typography.labelMedium, fontWeight = FontWeight.Medium, color = ink, maxLines = 1, overflow = TextOverflow.Ellipsis)
        }
    }
}
