package app.mailsail.android.ui

import android.text.format.DateUtils
import androidx.compose.foundation.background
import androidx.compose.foundation.clickable
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.imePadding
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.layout.width
import androidx.compose.foundation.lazy.LazyColumn
import androidx.compose.foundation.lazy.items
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.foundation.text.KeyboardOptions
import androidx.compose.foundation.text.selection.SelectionContainer
import androidx.compose.foundation.verticalScroll
import androidx.compose.material.icons.Icons
import androidx.compose.material.icons.automirrored.filled.ArrowBack
import androidx.compose.material.icons.automirrored.filled.Reply
import androidx.compose.material.icons.automirrored.filled.Send
import androidx.compose.material.icons.filled.Archive
import androidx.compose.material.icons.filled.AttachFile
import androidx.compose.material.icons.filled.Delete
import androidx.compose.material.icons.filled.Drafts
import androidx.compose.material.icons.filled.Edit
import androidx.compose.material.icons.filled.Flag
import androidx.compose.material.icons.filled.Folder
import androidx.compose.material.icons.filled.Inbox
import androidx.compose.material.icons.filled.MarkEmailRead
import androidx.compose.material.icons.filled.MarkEmailUnread
import androidx.compose.material.icons.filled.Report
import androidx.compose.material.icons.filled.Settings
import androidx.compose.material.icons.outlined.Flag
import androidx.compose.material3.ExperimentalMaterial3Api
import androidx.compose.material3.ExtendedFloatingActionButton
import androidx.compose.material3.HorizontalDivider
import androidx.compose.material3.Icon
import androidx.compose.material3.IconButton
import androidx.compose.material3.ListItem
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.OutlinedTextField
import androidx.compose.material3.Scaffold
import androidx.compose.material3.SwipeToDismissBox
import androidx.compose.material3.SwipeToDismissBoxValue
import androidx.compose.material3.Text
import androidx.compose.material3.TextField
import androidx.compose.material3.TopAppBar
import androidx.compose.material3.pulltorefresh.PullToRefreshBox
import androidx.compose.material3.rememberSwipeToDismissBoxState
import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.collectAsState
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.rememberCoroutineScope
import androidx.compose.runtime.saveable.rememberSaveable
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.graphics.vector.ImageVector
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.res.stringResource
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.input.KeyboardType
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp
import androidx.navigation.NavHostController
import androidx.navigation.compose.NavHost
import androidx.navigation.compose.composable
import androidx.navigation.compose.rememberNavController
import app.mailsail.android.MainActivity
import app.mailsail.android.R
import app.mailsail.android.core.Account
import app.mailsail.android.core.AccountModel
import app.mailsail.android.core.Address
import app.mailsail.android.core.Email
import app.mailsail.android.core.Mailbox
import kotlinx.coroutines.flow.first
import kotlinx.coroutines.launch

@Composable
fun MailScreen(account: Account, model: AccountModel, activity: MainActivity) {
    val nav = rememberNavController()
    var openedInbox by rememberSaveable { mutableStateOf(false) }
    val mailboxes by account.mail.mailboxes().collectAsState(emptyList())
    val openEmail by activity.openEmail.collectAsState()

    // Open the inbox at once, as a mail app does; the mailbox list is one step back.
    LaunchedEffect(mailboxes) {
        val inbox = mailboxes.firstOrNull { it.role == "inbox" } ?: return@LaunchedEffect
        if (!openedInbox) {
            openedInbox = true
            nav.navigate("list/${inbox.id}")
        }
    }
    // A tapped notification opens its message.
    LaunchedEffect(openEmail) {
        val id = openEmail ?: return@LaunchedEffect
        activity.openEmail.value = null
        nav.navigate("message/$id")
    }

    NavHost(nav, startDestination = "mailboxes") {
        composable("mailboxes") { MailboxList(mailboxes, model, nav) }
        composable("list/{id}") { MessageList(account, model, nav, it.arguments?.getString("id") ?: "") }
        composable("message/{id}") { MessageScreen(account, model, nav, it.arguments?.getString("id") ?: "") }
        composable("compose/{account}?reply={reply}") {
            ComposeScreen(account, model, nav, it.arguments?.getString("account") ?: "", it.arguments?.getString("reply"))
        }
        composable("settings") { SettingsScreen(account, model, activity, nav) }
        composable("delete") { DeleteAccountScreen(model, nav) }
    }
}

@Composable
fun mailboxName(m: Mailbox): String = when (m.role) {
    "inbox" -> stringResource(R.string.mb_inbox)
    "drafts" -> stringResource(R.string.mb_drafts)
    "sent" -> stringResource(R.string.mb_sent)
    "archive" -> stringResource(R.string.mb_archive)
    "junk" -> stringResource(R.string.mb_junk)
    "trash" -> stringResource(R.string.mb_trash)
    else -> m.name
}

private fun mailboxIcon(role: String?): ImageVector = when (role) {
    "inbox" -> Icons.Default.Inbox
    "drafts" -> Icons.Default.Drafts
    "sent" -> Icons.AutoMirrored.Filled.Send
    "archive" -> Icons.Default.Archive
    "junk" -> Icons.Default.Report
    "trash" -> Icons.Default.Delete
    else -> Icons.Default.Folder
}

@OptIn(ExperimentalMaterial3Api::class)
@Composable
fun BackButton(nav: NavHostController) {
    IconButton({ nav.popBackStack() }, Modifier.testTag("back")) {
        Icon(Icons.AutoMirrored.Filled.ArrowBack, stringResource(R.string.back))
    }
}

@OptIn(ExperimentalMaterial3Api::class)
@Composable
fun MailboxList(mailboxes: List<Mailbox>, model: AccountModel, nav: NavHostController) {
    Scaffold(
        topBar = {
            TopAppBar(
                title = { Text(stringResource(R.string.mailboxes)) },
                actions = {
                    IconButton({ nav.navigate("settings") }, Modifier.testTag("settings")) {
                        Icon(Icons.Default.Settings, stringResource(R.string.settings))
                    }
                },
            )
        },
        bottomBar = { StatusBar(model) },
    ) { pad ->
        val syncing by model.syncing.collectAsState()
        if (mailboxes.isEmpty()) {
            Box(Modifier.fillMaxSize().padding(pad), contentAlignment = Alignment.Center) {
                Text(stringResource(if (syncing) R.string.getting_mail else R.string.no_mail))
            }
            return@Scaffold
        }
        LazyColumn(Modifier.padding(pad)) {
            items(mailboxes, key = { it.id }) { m ->
                ListItem(
                    modifier = Modifier.clickable { nav.navigate("list/${m.id}") }.testTag(m.role?.let { "mailbox-$it" } ?: "mailbox"),
                    leadingContent = { Icon(mailboxIcon(m.role), null) },
                    headlineContent = { Text(mailboxName(m)) },
                    trailingContent = { if (m.unreadEmails > 0) Text("${m.unreadEmails}", color = MaterialTheme.colorScheme.primary) },
                )
            }
        }
    }
}

@Composable
fun StatusBar(model: AccountModel) {
    val online by model.online.collectAsState()
    val backfilling by model.backfilling.collectAsState()
    val error by model.lastError.collectAsState()
    val account by model.account.collectAsState()
    val outbox by (account?.mail?.outboxCount() ?: kotlinx.coroutines.flow.flowOf(0)).collectAsState(0)
    val text = when {
        !online && outbox > 0 -> stringResource(R.string.status_offline_waiting, outbox)
        !online -> stringResource(R.string.status_offline)
        outbox > 0 -> stringResource(R.string.status_sending, outbox)
        backfilling -> stringResource(R.string.status_backfilling)
        error != null -> error!!
        else -> return
    }
    Text(
        text,
        Modifier.fillMaxWidth().background(MaterialTheme.colorScheme.surfaceContainer).padding(12.dp).testTag("status"),
        style = MaterialTheme.typography.bodySmall,
        color = MaterialTheme.colorScheme.onSurfaceVariant,
    )
}

@OptIn(ExperimentalMaterial3Api::class)
@Composable
fun MessageList(account: Account, model: AccountModel, nav: NavHostController, mailboxId: String) {
    val mailbox by remember(mailboxId) { account.mail.mailboxes() }.collectAsState(emptyList())
    val m = mailbox.firstOrNull { it.id == mailboxId }
    val emails by remember(mailboxId) { account.mail.emails(mailboxId, 500) }.collectAsState(null)
    val syncing by model.syncing.collectAsState()
    val scope = rememberCoroutineScope()
    Scaffold(
        topBar = {
            TopAppBar(
                title = { Text(m?.let { mailboxName(it) } ?: "") },
                navigationIcon = { BackButton(nav) },
            )
        },
        floatingActionButton = {
            if (m != null) {
                ExtendedFloatingActionButton(
                    onClick = { nav.navigate("compose/${m.accountId}") },
                    icon = { Icon(Icons.Default.Edit, null) },
                    text = { Text(stringResource(R.string.new_message)) },
                    modifier = Modifier.testTag("compose"),
                )
            }
        },
        bottomBar = { StatusBar(model) },
    ) { pad ->
        PullToRefreshBox(syncing, { scope.launch { model.refresh() } }, Modifier.padding(pad).fillMaxSize()) {
            val list = emails
            if (list.isNullOrEmpty()) {
                Box(Modifier.fillMaxSize(), contentAlignment = Alignment.Center) {
                    Text(stringResource(if (list == null || syncing) R.string.getting_mail else R.string.no_mail))
                }
            } else {
                LazyColumn(Modifier.fillMaxSize()) {
                    items(list, key = { it.id }) { e ->
                        SwipeRow(e, model) { nav.navigate("message/${e.id}") }
                        HorizontalDivider()
                    }
                }
            }
        }
    }
}

/** Swipe right to mark read or unread, left to move to Trash. */
@OptIn(ExperimentalMaterial3Api::class)
@Composable
fun SwipeRow(e: Email, model: AccountModel, open: () -> Unit) {
    val state = rememberSwipeToDismissBoxState(confirmValueChange = {
        when (it) {
            SwipeToDismissBoxValue.StartToEnd -> { model.act { a -> a.sync.setUnread(e, !e.isUnread) }; false }
            SwipeToDismissBoxValue.EndToStart -> { model.act { a -> a.sync.trash(e) }; true }
            SwipeToDismissBoxValue.Settled -> false
        }
    })
    SwipeToDismissBox(state, backgroundContent = {
        val left = state.dismissDirection == SwipeToDismissBoxValue.EndToStart
        Box(
            Modifier.fillMaxSize().background(if (left) MaterialTheme.colorScheme.error else MaterialTheme.colorScheme.primary).padding(horizontal = 24.dp),
            contentAlignment = if (left) Alignment.CenterEnd else Alignment.CenterStart,
        ) {
            Icon(
                if (left) Icons.Default.Delete else if (e.isUnread) Icons.Default.MarkEmailRead else Icons.Default.MarkEmailUnread,
                null, tint = Color.White,
            )
        }
    }) {
        MessageRow(e, Modifier.background(MaterialTheme.colorScheme.background).clickable(onClick = open).testTag("message"))
    }
}

@Composable
fun MessageRow(e: Email, modifier: Modifier = Modifier) {
    val weight = if (e.isUnread) FontWeight.SemiBold else FontWeight.Normal
    Row(modifier.fillMaxWidth().padding(horizontal = 16.dp, vertical = 12.dp)) {
        Box(Modifier.padding(top = 6.dp).size(8.dp).background(if (e.isUnread) MaterialTheme.colorScheme.primary else Color.Transparent, CircleShape))
        Spacer(Modifier.width(10.dp))
        Column(Modifier.weight(1f)) {
            Row(verticalAlignment = Alignment.CenterVertically) {
                Text(e.from?.display ?: stringResource(R.string.no_sender), Modifier.weight(1f), fontWeight = weight, maxLines = 1, overflow = TextOverflow.Ellipsis)
                if (e.hasAttachment) Icon(Icons.Default.AttachFile, null, Modifier.size(14.dp))
                if (e.isFlagged) Icon(Icons.Default.Flag, null, Modifier.size(14.dp), tint = Color(0xFFF59E0B))
                Spacer(Modifier.width(6.dp))
                Text(
                    DateUtils.formatSameDayTime(e.receivedAt, System.currentTimeMillis(), java.text.DateFormat.SHORT, java.text.DateFormat.SHORT).toString(),
                    style = MaterialTheme.typography.bodySmall, color = MaterialTheme.colorScheme.onSurfaceVariant,
                )
            }
            Text(e.subject.ifEmpty { stringResource(R.string.no_subject) }, fontWeight = weight, maxLines = 1, overflow = TextOverflow.Ellipsis)
            Text(e.preview, style = MaterialTheme.typography.bodySmall, color = MaterialTheme.colorScheme.onSurfaceVariant, maxLines = 2, overflow = TextOverflow.Ellipsis)
        }
    }
}

/** Mail is shown as text: no remote content, no scripts. */
fun stripHtml(html: String): String {
    var s = html.replace(Regex("(?is)<(script|style)[^>]*>.*?</\\1>"), "")
    s = s.replace(Regex("(?i)<br\\s*/?>|</p>|</div>|</li>|</tr>"), "\n").replace(Regex("<[^>]+>"), "")
    for ((k, v) in listOf("&nbsp;" to " ", "&lt;" to "<", "&gt;" to ">", "&quot;" to "\"", "&#39;" to "'", "&amp;" to "&")) s = s.replace(k, v)
    return s.replace(Regex("\n{3,}"), "\n\n").trim()
}

@OptIn(ExperimentalMaterial3Api::class)
@Composable
fun MessageScreen(account: Account, model: AccountModel, nav: NavHostController, id: String) {
    val email by remember(id) { account.mail.email(id) }.collectAsState(null)
    var fetching by remember { mutableStateOf(false) }
    LaunchedEffect(id) {
        val e = account.mail.email(id).first() ?: return@LaunchedEffect
        if (e.isUnread) model.act { it.sync.setUnread(e, false) }
        if (e.bodyText == null && e.bodyHtml == null) {
            fetching = true
            runCatching { account.sync.fetchBody(e) }.onFailure { if (it !is java.io.IOException) model.handle(it) }
            fetching = false
        }
    }
    val e = email
    Scaffold(
        topBar = {
            TopAppBar(
                title = {},
                navigationIcon = { BackButton(nav) },
                actions = {
                    if (e != null) {
                        IconButton({ model.act { it.sync.setFlagged(e, !e.isFlagged) } }) {
                            Icon(if (e.isFlagged) Icons.Default.Flag else Icons.Outlined.Flag, stringResource(if (e.isFlagged) R.string.unflag else R.string.flag))
                        }
                        IconButton({ model.act { it.sync.setUnread(e, true) }; nav.popBackStack() }) {
                            Icon(Icons.Default.MarkEmailUnread, stringResource(R.string.unread))
                        }
                        IconButton({ model.act { it.sync.trash(e) }; nav.popBackStack() }, Modifier.testTag("trash")) {
                            Icon(Icons.Default.Delete, stringResource(R.string.trash))
                        }
                    }
                },
            )
        },
        floatingActionButton = {
            if (e != null) {
                ExtendedFloatingActionButton(
                    onClick = { nav.navigate("compose/${e.accountId}?reply=${e.id}") },
                    icon = { Icon(Icons.AutoMirrored.Filled.Reply, null) },
                    text = { Text(stringResource(R.string.reply)) },
                    modifier = Modifier.testTag("reply"),
                )
            }
        },
    ) { pad ->
        if (e == null) return@Scaffold
        Column(Modifier.padding(pad).verticalScroll(rememberScrollState()).padding(16.dp), verticalArrangement = Arrangement.spacedBy(8.dp)) {
            Text(e.subject.ifEmpty { stringResource(R.string.no_subject) }, style = MaterialTheme.typography.headlineSmall)
            Text(e.from?.let { "${it.display} <${it.email}>" } ?: stringResource(R.string.no_sender), fontWeight = FontWeight.SemiBold)
            if (e.to.isNotEmpty()) {
                Text(stringResource(R.string.to_list, e.to.joinToString { it.display }), style = MaterialTheme.typography.bodySmall, color = MaterialTheme.colorScheme.onSurfaceVariant)
            }
            Text(
                DateUtils.formatDateTime(null, e.receivedAt, DateUtils.FORMAT_SHOW_DATE or DateUtils.FORMAT_SHOW_TIME or DateUtils.FORMAT_SHOW_YEAR),
                style = MaterialTheme.typography.bodySmall, color = MaterialTheme.colorScheme.onSurfaceVariant,
            )
            HorizontalDivider(Modifier.padding(vertical = 8.dp))
            val body = e.bodyText?.takeIf { it.isNotBlank() } ?: e.bodyHtml?.let(::stripHtml)
            when {
                body != null -> SelectionContainer { Text(body, Modifier.testTag("body")) }
                fetching -> Text(stringResource(R.string.getting_mail))
                else -> Text(stringResource(R.string.not_stored), color = MaterialTheme.colorScheme.onSurfaceVariant)
            }
            Spacer(Modifier.size(80.dp))
        }
    }
}

fun parseAddresses(text: String): List<Address> =
    text.split(',', ';', ' ', '\n').map { it.trim() }.filter { it.contains('@') }.map { Address(email = it) }

@OptIn(ExperimentalMaterial3Api::class)
@Composable
fun ComposeScreen(account: Account, model: AccountModel, nav: NavHostController, accountId: String, replyId: String?) {
    var to by rememberSaveable { mutableStateOf("") }
    var cc by rememberSaveable { mutableStateOf("") }
    var subject by rememberSaveable { mutableStateOf("") }
    var body by rememberSaveable { mutableStateOf("") }
    var filled by rememberSaveable { mutableStateOf(false) }
    LaunchedEffect(replyId) {
        if (filled || replyId == null) return@LaunchedEffect
        val r = account.mail.emailNow(replyId) ?: return@LaunchedEffect
        filled = true
        to = r.fromEmail ?: ""
        subject = if (r.subject.lowercase().startsWith("re:")) r.subject else "Re: ${r.subject}"
    }
    Scaffold(
        topBar = {
            TopAppBar(
                title = { Text(stringResource(if (replyId == null) R.string.new_message else R.string.reply)) },
                navigationIcon = { BackButton(nav) },
                actions = {
                    IconButton(
                        onClick = {
                            val recipients = parseAddresses(to)
                            // The model's scope: this screen closes at once, and the send must outlive it.
                            model.scope.launch { model.send(accountId, recipients, parseAddresses(cc), subject, body) }
                            nav.popBackStack()
                        },
                        enabled = parseAddresses(to).isNotEmpty(),
                        modifier = Modifier.testTag("send"),
                    ) { Icon(Icons.AutoMirrored.Filled.Send, stringResource(R.string.send)) }
                },
            )
        },
    ) { pad ->
        Column(Modifier.padding(pad).imePadding().verticalScroll(rememberScrollState()).padding(horizontal = 16.dp)) {
            val email = KeyboardOptions(keyboardType = KeyboardType.Email, autoCorrectEnabled = false)
            OutlinedTextField(to, { to = it }, Modifier.fillMaxWidth().testTag("to"), label = { Text(stringResource(R.string.to)) }, keyboardOptions = email)
            OutlinedTextField(cc, { cc = it }, Modifier.fillMaxWidth().testTag("cc"), label = { Text(stringResource(R.string.cc)) }, keyboardOptions = email)
            OutlinedTextField(subject, { subject = it }, Modifier.fillMaxWidth().testTag("subjectField"), label = { Text(stringResource(R.string.subject)) }, singleLine = true)
            TextField(
                body, { body = it }, Modifier.fillMaxWidth().padding(top = 12.dp).testTag("bodyField"),
                minLines = 10,
                colors = androidx.compose.material3.TextFieldDefaults.colors(
                    focusedContainerColor = Color.Transparent, unfocusedContainerColor = Color.Transparent,
                ),
            )
        }
    }
}
