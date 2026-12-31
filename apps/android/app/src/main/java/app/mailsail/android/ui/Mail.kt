package app.mailsail.android.ui

import android.text.format.DateUtils
import androidx.activity.compose.BackHandler
import androidx.compose.foundation.ExperimentalFoundationApi
import androidx.compose.foundation.background
import androidx.compose.foundation.clickable
import androidx.compose.foundation.combinedClickable
import androidx.compose.foundation.gestures.awaitEachGesture
import androidx.compose.foundation.gestures.awaitFirstDown
import androidx.compose.foundation.gestures.waitForUpOrCancellation
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.ExperimentalLayoutApi
import androidx.compose.foundation.layout.FlowRow
import androidx.compose.foundation.layout.PaddingValues
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.navigationBarsPadding
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.layout.statusBarsPadding
import androidx.compose.foundation.layout.width
import androidx.compose.foundation.lazy.LazyColumn
import androidx.compose.foundation.lazy.items
import androidx.compose.foundation.lazy.rememberLazyListState
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.foundation.text.BasicTextField
import androidx.compose.foundation.text.KeyboardActions
import androidx.compose.foundation.text.KeyboardOptions
import androidx.compose.foundation.verticalScroll
import androidx.compose.material.icons.Icons
import androidx.compose.material.icons.automirrored.filled.ArrowBack
import androidx.compose.material.icons.automirrored.filled.Send
import androidx.compose.material.icons.automirrored.outlined.Label
import androidx.compose.material.icons.filled.AllInbox
import androidx.compose.material.icons.filled.Archive
import androidx.compose.material.icons.filled.AttachFile
import androidx.compose.material.icons.filled.Check
import androidx.compose.material.icons.filled.Close
import androidx.compose.material.icons.filled.Delete
import androidx.compose.material.icons.filled.Drafts
import androidx.compose.material.icons.filled.Edit
import androidx.compose.material.icons.filled.Folder
import androidx.compose.material.icons.filled.Inbox
import androidx.compose.material.icons.filled.MarkEmailRead
import androidx.compose.material.icons.filled.MarkEmailUnread
import androidx.compose.material.icons.filled.Menu
import androidx.compose.material.icons.filled.NotificationsOff
import androidx.compose.material.icons.filled.PersonAdd
import androidx.compose.material.icons.filled.Report
import androidx.compose.material.icons.filled.Schedule
import androidx.compose.material.icons.filled.CalendarMonth
import androidx.compose.material.icons.filled.Settings
import androidx.compose.material.icons.filled.Snooze
import androidx.compose.material.icons.filled.Star
import androidx.compose.material.icons.outlined.StarOutline
import androidx.compose.material3.DrawerValue
import androidx.compose.material3.DropdownMenu
import androidx.compose.material3.DropdownMenuItem
import androidx.compose.material3.ExperimentalMaterial3Api
import androidx.compose.material3.ExtendedFloatingActionButton
import androidx.compose.material3.FloatingActionButtonDefaults
import androidx.compose.material3.HorizontalDivider
import androidx.compose.material3.Icon
import androidx.compose.material3.IconButton
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.ModalBottomSheet
import androidx.compose.material3.ModalDrawerSheet
import androidx.compose.material3.ModalNavigationDrawer
import androidx.compose.material3.NavigationDrawerItem
import androidx.compose.material3.NavigationDrawerItemDefaults
import androidx.compose.material3.OutlinedTextField
import androidx.compose.material3.Scaffold
import androidx.compose.material3.Surface
import androidx.compose.material3.SwipeToDismissBox
import androidx.compose.material3.SwipeToDismissBoxValue
import androidx.compose.material3.Text
import androidx.compose.material3.AlertDialog
import androidx.compose.material3.TextButton
import androidx.compose.material3.pulltorefresh.PullToRefreshBox
import androidx.compose.material3.rememberDrawerState
import androidx.compose.material3.rememberSwipeToDismissBoxState
import androidx.compose.runtime.Composable
import androidx.compose.runtime.CompositionLocalProvider
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.collectAsState
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.produceState
import androidx.compose.runtime.remember
import androidx.compose.runtime.rememberCoroutineScope
import androidx.compose.runtime.rememberUpdatedState
import androidx.compose.runtime.saveable.rememberSaveable
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.drawBehind
import androidx.compose.ui.focus.onFocusChanged
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.graphics.SolidColor
import androidx.compose.ui.graphics.drawscope.Stroke
import androidx.compose.ui.graphics.vector.ImageVector
import androidx.compose.ui.hapticfeedback.HapticFeedbackType
import androidx.compose.ui.input.pointer.PointerEventPass
import androidx.compose.ui.input.pointer.pointerInput
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.platform.LocalFocusManager
import androidx.compose.ui.platform.LocalHapticFeedback
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.res.painterResource
import androidx.compose.ui.res.stringResource
import androidx.compose.ui.semantics.onLongClick
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.text.AnnotatedString
import androidx.compose.ui.text.SpanStyle
import androidx.compose.ui.text.buildAnnotatedString
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.input.ImeAction
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.text.withStyle
import androidx.compose.ui.unit.dp
import androidx.compose.ui.unit.sp
import androidx.navigation.NavHostController
import androidx.navigation.compose.NavHost
import androidx.navigation.compose.composable
import androidx.navigation.compose.rememberNavController
import app.mailsail.android.MainActivity
import app.mailsail.android.R
import app.mailsail.android.SwipeAction
import app.mailsail.android.core.Account
import app.mailsail.android.core.AccountModel
import app.mailsail.android.core.Address
import app.mailsail.android.core.Conversation
import app.mailsail.android.core.Email
import app.mailsail.android.core.EmailHtml
import app.mailsail.android.core.Label
import app.mailsail.android.core.MailPage
import app.mailsail.android.core.MailSearch
import app.mailsail.android.core.OlderLoader
import app.mailsail.android.core.MUTED
import app.mailsail.android.core.Mailbox
import app.mailsail.android.core.UnifiedPage
import app.mailsail.android.core.boxes
import app.mailsail.android.core.htmlSource
import app.mailsail.android.core.inboxUnread
import app.mailsail.android.core.mailAccounts
import app.mailsail.android.core.moveTargets
import app.mailsail.android.core.page
import app.mailsail.android.core.quietly
import app.mailsail.android.core.unifiedInbox
import app.mailsail.android.mailsail
import kotlinx.coroutines.flow.combine
import kotlinx.coroutines.flow.first
import kotlinx.coroutines.flow.flowOf
import kotlinx.coroutines.flow.map
import kotlinx.coroutines.launch

@Composable
fun MailScreen(account: Account, model: AccountModel, activity: MainActivity) {
    val nav = rememberNavController()
    // In the accounts' order: the user's own mailbox first, then the shared ones.
    val accountMail by remember(account) {
        combine(account.mail.mailboxes(), account.mail.mailAccounts()) { list, open ->
            val place = open.withIndex().associate { (i, a) -> a.id to i }
            open.associate { it.id to it.address } to list.sortedBy { place[it.accountId] ?: Int.MAX_VALUE }
        }
    }.collectAsState(emptyMap<String, String>() to emptyList())
    val (addresses, mailboxes) = accountMail
    val labels by account.mail.labels().collectAsState(emptyList())
    val openEmail by activity.openEmail.collectAsState()
    var activeMailboxId by rememberSaveable { mutableStateOf<String?>(null) }

    val accounts by model.accounts.collectAsState()
    // More than one inbox: they can be read as one.
    val canUnify = accounts.size > 1 || mailboxes.count { it.role == "inbox" } > 1

    LaunchedEffect(mailboxes, labels, canUnify) {
        if (activeMailboxId == ALL_INBOXES && (canUnify || mailboxes.isEmpty())) return@LaunchedEffect
        if (activeMailboxId == null || (mailboxes.none { it.id == activeMailboxId } && labels.none { it.listId == activeMailboxId })) {
            activeMailboxId = (mailboxes.firstOrNull { it.role == "inbox" } ?: mailboxes.firstOrNull())?.id
        }
    }

    LaunchedEffect(openEmail) {
        val id = openEmail ?: return@LaunchedEffect
        // Only mail of this account; when it is not on the device (yet), the list shows instead.
        if (account.mail.emailNow(id) != null) nav.navigate("message/$id")
        // Last: a new value ends this effect.
        activity.opening.value = null
        activity.openEmail.value = null
    }

    val openEvent by activity.openEvent.collectAsState()
    LaunchedEffect(openEvent) {
        // The calendar shows it, and forgets it.
        if (openEvent?.login == account.id) nav.navigate("calendar") { launchSingleTop = true }
    }

    val shared by activity.shared.collectAsState()
    // The mailboxes a share can be sent from, each with its signed-in account.
    val senders by produceState(emptyList<Triple<String, String, String>>(), shared != null, accounts, mailboxes) {
        if (shared == null) return@produceState
        value = accounts.sortedBy { it.id != account.id }.flatMap { a ->
            val open = mutableListOf<Triple<String, String, String>>()
            // None once its store is closed, as it is when the account goes.
            quietly { a.mail.mailAccounts().first().forEach { if (a.mail.state("identity:${it.id}") != null) open += Triple(a.id, it.id, it.address) } }
            open
        }
    }
    fun writeShared(from: Triple<String, String, String>) {
        activity.composeShared()
        nav.navigate(ComposeStart(shared = true).route(from.second, from.first))
    }
    LaunchedEffect(shared, senders) { if (shared != null && senders.size == 1) writeShared(senders.single()) }
    if (shared != null && senders.size > 1) {
        AlertDialog(
            onDismissRequest = { activity.shared.value = null },
            title = { Text(stringResource(R.string.from)) },
            text = {
                Column(Modifier.verticalScroll(rememberScrollState())) {
                    senders.forEach { s ->
                        Text(s.third, Modifier.fillMaxWidth().clickable { writeShared(s) }.padding(vertical = 14.dp).testTag("shareFrom"), style = MaterialTheme.typography.bodyLarge)
                    }
                }
            },
            confirmButton = { TextButton({ activity.shared.value = null }) { Text(stringResource(R.string.cancel)) } },
        )
    }

    val mine by produceState(emptyList<String>(), account, mailboxes.size) { value = account.mail.myAddresses() }
    val reopened by model.reopened.collectAsState()
    LaunchedEffect(reopened) {
        // Sending was undone: go on writing.
        val r = reopened ?: return@LaunchedEffect
        if (r.owner.mail.emailNow(r.row) != null) nav.navigate(ComposeStart(draft = r.row).route(r.mailAccount, r.owner.id))
        // Last: a new value ends this effect.
        model.reopened.value = null
    }

    CompositionLocalProvider(LocalAvatars provides account.avatars) {
        Box(Modifier.fillMaxSize()) {
        NavHost(nav, startDestination = "home") {
            composable("home") {
                GmailHomeScreen(
                    account = account,
                    model = model,
                    mailboxes = mailboxes,
                    addresses = addresses,
                    labels = labels,
                    activeMailboxId = activeMailboxId,
                    onSelectMailbox = { activeMailboxId = it },
                    canUnify = canUnify,
                    nav = nav,
                    activity = activity,
                    mine = mine,
                )
            }
            composable("message/{id}?owner={owner}") {
                val id = it.arguments?.getString("id") ?: ""
                val ownerId = it.arguments?.getString("owner") ?: account.id
                if (ownerId != account.id) {
                    val owner = accounts.firstOrNull { a -> a.id == ownerId }
                    // Signed out meanwhile: there is nothing to show.
                    if (owner == null) LaunchedEffect(Unit) { nav.popBackStack() } else OtherAccountMessage(owner, model, nav, id)
                    return@composable
                }
                val activeMailbox = mailboxes.firstOrNull { it.id == activeMailboxId }
                MessageScreen(account, model, nav, id, activeMailbox?.let { mb -> mailboxName(mb) }, labels, mailboxes, mine)
            }
            composable("compose/{account}?reply={reply}&all={all}&forward={forward}&draft={draft}&mailto={mailto}&shared={shared}&owner={owner}") {
                val a = it.arguments
                val owner = a?.getString("owner")
                ComposeScreen(
                    accounts.firstOrNull { o -> o.id == owner } ?: account, model, nav, a?.getString("account") ?: "",
                    ComposeStart(a?.getString("reply"), a?.getString("all") != null, a?.getString("forward"), a?.getString("draft"), a?.getString("mailto"), a?.getString("shared") != null), activity::takeShared,
                )
            }
            composable("signature") { SignatureScreen(account, nav) }
            composable("templates") { TemplatesScreen(account, nav) }
            composable("blocked") { BlockedScreen(account, nav) }
            composable("notices") { NoticesScreen(model, account, nav) }
            composable("images") { ImageSendersScreen(account, nav) }
            composable("autoreply") { AutoReplyScreen(account, nav) }
            composable("calendar") { CalendarScreen(account, model, activity, nav) }
            composable("settings") { SettingsScreen(account, model, activity, nav) }
            composable("delete") { DeleteAccountScreen(model, nav) }
        }
        // Above the compose button.
        UndoBar(model, Modifier.align(Alignment.BottomCenter).navigationBarsPadding().padding(bottom = 88.dp))
        }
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
    "scheduled" -> stringResource(R.string.mb_scheduled)
    "snoozed" -> stringResource(R.string.mb_snoozed)
    else -> m.name
}

internal fun mailboxIcon(role: String?): ImageVector = when (role) {
    "inbox" -> Icons.Default.Inbox
    "drafts" -> Icons.Default.Drafts
    "sent" -> Icons.AutoMirrored.Filled.Send
    "archive" -> Icons.Default.Archive
    "junk" -> Icons.Default.Report
    "trash" -> Icons.Default.Delete
    "scheduled" -> Icons.Default.Schedule
    "snoozed" -> Icons.Default.Snooze
    else -> Icons.Default.Folder
}

@OptIn(ExperimentalMaterial3Api::class)
@Composable
fun BackButton(nav: NavHostController) {
    IconButton({ nav.popBackStack() }, Modifier.testTag("back")) {
        Icon(Icons.AutoMirrored.Filled.ArrowBack, stringResource(R.string.back))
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
        Modifier
            .fillMaxWidth()
            .background(MaterialTheme.colorScheme.surfaceContainerLow)
            .navigationBarsPadding()
            .padding(horizontal = 16.dp, vertical = 10.dp)
            .testTag("status"),
        style = MaterialTheme.typography.bodySmall,
        color = MaterialTheme.colorScheme.onSurfaceVariant,
    )
}

@OptIn(ExperimentalMaterial3Api::class)
@Composable
fun GmailHomeScreen(
    account: Account,
    model: AccountModel,
    mailboxes: List<Mailbox>,
    addresses: Map<String, String>,
    labels: List<Label>,
    activeMailboxId: String?,
    onSelectMailbox: (String) -> Unit,
    canUnify: Boolean,
    nav: NavHostController,
    activity: MainActivity,
    mine: List<String> = emptyList(),
) {
    val drawerState = rememberDrawerState(DrawerValue.Closed)
    val allAccounts by model.accounts.collectAsState()
    val others = allAccounts.filter { it.id != account.id }
    val scope = rememberCoroutineScope()
    var searchText by rememberSaveable { mutableStateOf("") }
    var searchFocused by remember { mutableStateOf(false) }
    var showAccountSheet by remember { mutableStateOf(false) }
    val focusManager = LocalFocusManager.current
    // Picking the mailbox shown again scrolls its list back to the top.
    val listState = rememberLazyListState()
    var topRequests by remember { mutableStateOf(0) }
    LaunchedEffect(topRequests) { if (topRequests > 0) listState.animateScrollToItem(0) }

    val activeMailbox = mailboxes.firstOrNull { it.id == activeMailboxId }
        ?: labels.firstOrNull { it.listId == activeMailboxId }?.asMailbox()
    val unified = activeMailboxId == ALL_INBOXES
    // What the other accounts have, for their mail in All inboxes.
    val otherBoxes by remember(unified, allAccounts) {
        if (unified && others.isNotEmpty()) combine(others.map { it.boxes() }) { it.toList() } else flowOf(emptyList())
    }.collectAsState(emptyList())
    val allMailboxes = remember(mailboxes, otherBoxes) { mailboxes + otherBoxes.flatMap { it.mailboxes } }
    val everyone by produceState(mine, mine, unified, allAccounts) {
        value = if (unified) mine + others.flatMap { o -> runCatching { o.mail.myAddresses() }.getOrDefault(emptyList()) } else mine
    }
    // The drawer lists this account's labels only.
    val labelsByAccount = remember(labels, otherBoxes) { (labels + otherBoxes.flatMap { it.labels }).distinctBy { it.id }.groupBy { it.accountId } }
    val archiveByAccount = remember(allMailboxes) { allMailboxes.filter { it.role == "archive" }.associate { it.accountId to it.id } }
    // Grows as the list is scrolled.
    var limit by remember(activeMailboxId) { mutableStateOf(PAGE) }
    val older = remember { OlderLoader(scope) }
    val olderLoading by older.loading.collectAsState()
    val olderFailed by older.failed.collectAsState()
    LaunchedEffect(activeMailboxId) { older.retry() }
    val page by remember(activeMailboxId, limit, if (unified) allAccounts else null, if (unified) olderFailed else null) {
        when {
            unified -> unifiedInbox(listOf(account) + others, limit, olderFailed)
            activeMailboxId != null -> account.mail.page(activeMailboxId, limit).map { UnifiedPage(it, emptyMap(), listOf(account to it), limit) }
            else -> flowOf(null)
        }
    }.collectAsState(null)
    // The page before, while a longer one is read.
    var shownPage by remember(activeMailboxId) { mutableStateOf<UnifiedPage?>(null) }
    LaunchedEffect(page) { page?.let { shownPage = it } }
    val syncing by model.syncing.collectAsState()

    val query = searchText.trim()
    // One for each account whose mail is searched.
    val searches = remember(account, if (unified) allAccounts else null) { (if (unified) listOf(account) + others else listOf(account)).map(::MailSearch) }
    val hits by remember(searches) { combine(searches.map { it.hits }) { it.toList() } }.collectAsState(emptyList())
    val searching by remember(searches) { combine(searches.map { it.searching }) { all -> all.any { it } } }.collectAsState(false)
    val localOnly by remember(searches) { combine(searches.map { it.localOnly }) { all -> all.any { it } } }.collectAsState(false)
    LaunchedEffect(query, activeMailboxId, activeMailbox?.id, searches) {
        if (unified) {
            searches.forEach { s ->
                launch {
                    val inboxes = runCatching { s.account.mail.mailboxes().first() }.getOrDefault(emptyList()).filter { it.role == "inbox" }
                    s.run(query, inboxes.map { it.accountId }, null)
                }
            }
            return@LaunchedEffect
        }
        val search = searches.first()
        val box = activeMailbox ?: return@LaunchedEffect
        // All mail, but Trash and Junk only from inside them.
        search.run(query, listOf(box.accountId), box.id.takeIf { box.role == "trash" || box.role == "junk" })
    }
    LaunchedEffect(shownPage) { searches.forEach { quietly { it.reload() } } }
    val found = remember(hits) {
        val owners = HashMap<String, Account>()
        hits.forEachIndexed { i, list -> searches.getOrNull(i)?.let { s -> list.forEach { owners.putIfAbsent(it.id, s.account) } } }
        val list = hits.flatten().distinctBy { it.id }.sortedByDescending { it.receivedAt }.map { Conversation(it.id, it) }
        UnifiedPage(MailPage(list, list.size), owners)
    }
    val shown = if (query.isEmpty()) shownPage else found
    val rows = shown?.page?.conversations
    fun ownerOf(c: Conversation) = shown?.owners?.get(c.id) ?: account

    // Selecting: a long press starts it.
    var selected by remember(activeMailboxId, query.isEmpty()) { mutableStateOf(emptySet<String>()) }
    var snoozing by remember { mutableStateOf(false) }
    var moving by remember { mutableStateOf(false) }
    val picked = rows.orEmpty().filter { it.id in selected }
    BackHandler(selected.isNotEmpty()) { selected = emptySet() }
    fun onPicked(action: suspend (Account, List<Email>) -> Unit) {
        val groups = picked.groupBy(::ownerOf)
        selected = emptySet()
        val batch = AccountModel.UndoBatch()
        groups.forEach { (owner, list) ->
            model.act(owner, batch) { a ->
                // Each mail account has mailboxes of its own.
                a.mail.light(list.flatMap { it.memberIds }).groupBy { it.accountId }.values.forEach { action(a, it) }
            }
        }
    }
    // They can be moved to one mailbox only when they are of one mail account.
    val movable = picked.isNotEmpty() && picked.none { it.email.isDraft } && picked.map { ownerOf(it).id to it.email.accountId }.distinct().size == 1
    fun open(c: Conversation) {
        // Otherwise the search field keeps focus, and the keyboard comes back over the list (and the Undo bar).
        focusManager.clearFocus()
        val owner = ownerOf(c).id
        if (c.email.isDraft) nav.navigate(ComposeStart(draft = c.email.id).route(c.email.accountId, owner))
        else nav.navigate("message/${c.email.id}?owner=${android.net.Uri.encode(owner)}")
    }

    ModalNavigationDrawer(
        drawerState = drawerState,
        drawerContent = {
            ModalDrawerSheet(
                drawerContainerColor = MaterialTheme.colorScheme.surface,
                modifier = Modifier.width(304.dp),
            ) {
                Row(
                    modifier = Modifier.padding(horizontal = 24.dp, vertical = 18.dp),
                    verticalAlignment = Alignment.CenterVertically,
                    horizontalArrangement = Arrangement.spacedBy(12.dp),
                ) {
                    Icon(
                        painter = painterResource(R.drawable.ic_sail),
                        contentDescription = null,
                        modifier = Modifier.size(28.dp),
                        tint = Color.Unspecified,
                    )
                    Text(
                        text = stringResource(R.string.app_name),
                        style = MaterialTheme.typography.titleLarge,
                        fontWeight = FontWeight.Bold,
                    )
                }
                HorizontalDivider(color = MaterialTheme.colorScheme.outlineVariant)
                Spacer(Modifier.height(8.dp))

                Column(Modifier.verticalScroll(rememberScrollState()).weight(1f, fill = false)) {
                    if (canUnify) {
                        val everywhere by model.unreadTotal.collectAsState()
                        NavigationDrawerItem(
                            label = { Text(stringResource(R.string.all_inboxes), fontWeight = if (unified) FontWeight.SemiBold else FontWeight.Medium) },
                            icon = { Icon(Icons.Default.AllInbox, null) },
                            badge = { everywhere?.takeIf { it > 0 }?.let { Text("$it", style = MaterialTheme.typography.labelMedium) } },
                            selected = unified,
                            onClick = {
                                if (unified) topRequests++
                                onSelectMailbox(ALL_INBOXES)
                                searchText = ""
                                scope.launch { drawerState.close() }
                            },
                            shape = RoundedCornerShape(topEnd = 28.dp, bottomEnd = 28.dp),
                            colors = NavigationDrawerItemDefaults.colors(selectedContainerColor = MaterialTheme.colorScheme.secondaryContainer),
                            modifier = Modifier.padding(end = 14.dp, top = 1.dp, bottom = 1.dp).testTag("allInboxes"),
                        )
                        HorizontalDivider(Modifier.padding(vertical = 8.dp), color = MaterialTheme.colorScheme.outlineVariant)
                    }
                    val grouped = remember(mailboxes) { mailboxes.groupBy { it.accountId } }
                    val multiAccount = grouped.size > 1
                    grouped.forEach { (accountId, list) ->
                        if (multiAccount) {
                            Text(
                                addresses[accountId].orEmpty(),
                                style = MaterialTheme.typography.labelLarge,
                                fontWeight = FontWeight.SemiBold,
                                color = MaterialTheme.colorScheme.onSurfaceVariant,
                                maxLines = 1,
                                overflow = TextOverflow.Ellipsis,
                                modifier = Modifier.padding(start = 28.dp, end = 28.dp, top = 14.dp, bottom = 6.dp).testTag("mailAccount"),
                            )
                        }
                        list.forEach { m ->
                            val selected = m.id == activeMailboxId
                            FolderMenu(m.unreadEmails, { model.act { a -> a.sync.markAllRead(m.accountId, m.id) } }) { menu ->
                            NavigationDrawerItem(
                                label = {
                                    Text(
                                        mailboxName(m),
                                        fontWeight = if (selected) FontWeight.SemiBold else FontWeight.Medium,
                                        maxLines = 1,
                                        overflow = TextOverflow.Ellipsis,
                                    )
                                },
                                icon = { Icon(mailboxIcon(m.role), null) },
                                badge = {
                                    if (m.unreadEmails > 0) {
                                        Text(
                                            "${m.unreadEmails}",
                                            style = MaterialTheme.typography.labelMedium,
                                            fontWeight = if (selected) FontWeight.Bold else FontWeight.Medium,
                                        )
                                    }
                                },
                                selected = selected,
                                onClick = {
                                    if (selected) topRequests++
                                    onSelectMailbox(m.id)
                                    searchText = ""
                                    scope.launch { drawerState.close() }
                                },
                                shape = RoundedCornerShape(topEnd = 28.dp, bottomEnd = 28.dp),
                                colors = NavigationDrawerItemDefaults.colors(
                                    selectedContainerColor = MaterialTheme.colorScheme.secondaryContainer,
                                    selectedIconColor = MaterialTheme.colorScheme.onSecondaryContainer,
                                    selectedTextColor = MaterialTheme.colorScheme.onSecondaryContainer,
                                    selectedBadgeColor = MaterialTheme.colorScheme.onSecondaryContainer,
                                ),
                                modifier = Modifier
                                    .then(menu)
                                    .padding(end = 14.dp, top = 1.dp, bottom = 1.dp)
                                    .testTag(m.role?.let { "mailbox-$it" } ?: "mailbox"),
                            )
                            }
                        }
                        val accountLabels = labelsByAccount[accountId].orEmpty()
                        if (accountLabels.isNotEmpty()) {
                            Text(
                                stringResource(R.string.labels).uppercase(),
                                style = MaterialTheme.typography.labelSmall,
                                fontWeight = FontWeight.SemiBold,
                                letterSpacing = 0.8.sp,
                                color = MaterialTheme.colorScheme.onSurfaceVariant,
                                modifier = Modifier.padding(start = 28.dp, top = 14.dp, bottom = 4.dp),
                            )
                        }
                        accountLabels.forEach { l ->
                            val selected = l.listId == activeMailboxId
                            NavigationDrawerItem(
                                label = {
                                    Text(
                                        l.name,
                                        fontWeight = if (selected) FontWeight.SemiBold else FontWeight.Medium,
                                        maxLines = 1,
                                        overflow = TextOverflow.Ellipsis,
                                    )
                                },
                                icon = { Icon(Icons.AutoMirrored.Outlined.Label, null, tint = labelColor(l.color)) },
                                badge = {
                                    if (l.unread > 0) {
                                        Text(
                                            "${l.unread}",
                                            style = MaterialTheme.typography.labelMedium,
                                            fontWeight = if (selected) FontWeight.Bold else FontWeight.Medium,
                                        )
                                    }
                                },
                                selected = selected,
                                onClick = {
                                    if (selected) topRequests++
                                    onSelectMailbox(l.listId)
                                    searchText = ""
                                    scope.launch { drawerState.close() }
                                },
                                shape = RoundedCornerShape(topEnd = 28.dp, bottomEnd = 28.dp),
                                colors = NavigationDrawerItemDefaults.colors(
                                    selectedContainerColor = MaterialTheme.colorScheme.secondaryContainer,
                                    selectedTextColor = MaterialTheme.colorScheme.onSecondaryContainer,
                                    selectedBadgeColor = MaterialTheme.colorScheme.onSecondaryContainer,
                                ),
                                modifier = Modifier
                                    .padding(end = 14.dp, top = 1.dp, bottom = 1.dp)
                                    .testTag("label"),
                            )
                        }
                    }

                    HorizontalDivider(
                        modifier = Modifier.padding(vertical = 10.dp),
                        color = MaterialTheme.colorScheme.outlineVariant,
                    )
                    NavigationDrawerItem(
                        label = { Text(stringResource(R.string.calendar), fontWeight = FontWeight.Medium) },
                        icon = { Icon(Icons.Default.CalendarMonth, null) },
                        selected = false,
                        onClick = {
                            scope.launch { drawerState.close() }
                            nav.navigate("calendar")
                        },
                        shape = RoundedCornerShape(topEnd = 28.dp, bottomEnd = 28.dp),
                        modifier = Modifier
                            .padding(end = 14.dp)
                            .testTag("calendar"),
                    )
                    NavigationDrawerItem(
                        label = { Text(stringResource(R.string.settings), fontWeight = FontWeight.Medium) },
                        icon = { Icon(Icons.Default.Settings, null) },
                        selected = false,
                        onClick = {
                            scope.launch { drawerState.close() }
                            nav.navigate("settings")
                        },
                        shape = RoundedCornerShape(topEnd = 28.dp, bottomEnd = 28.dp),
                        modifier = Modifier
                            .padding(end = 14.dp)
                            .testTag("settings"),
                    )
                    Spacer(Modifier.height(16.dp))
                }
            }
        },
    ) {
        Scaffold(
            containerColor = MaterialTheme.colorScheme.background,
            topBar = {
                if (picked.isNotEmpty()) {
                    val unread = picked.any { it.isUnread }
                    val inJunk = activeMailbox?.role == "junk"
                    SelectionBar(
                        count = picked.size, unread = unread, inJunk = inJunk,
                        canArchive = picked.any { c -> archiveByAccount[c.email.accountId].let { it != null && it !in c.email.mailboxIds } && !c.email.isDraft },
                        onCancel = { selected = emptySet() },
                        onArchive = { onPicked { a, m -> model.archive(a, m) } },
                        onTrash = { onPicked { a, m -> model.trash(a, m) } },
                        onToggleRead = { onPicked { a, m -> a.sync.setUnread(m, !unread) } },
                        onSnooze = { snoozing = true },
                        onJunk = { onPicked { a, m -> model.markJunk(a, m, !inJunk) } },
                        onMove = if (movable) ({ moving = true }) else null,
                    )
                } else Column(Modifier.background(MaterialTheme.colorScheme.background)) {
                    val focus = LocalFocusManager.current
                    BackHandler(searchFocused || searchText.isNotEmpty()) {
                        searchText = ""
                        focus.clearFocus()
                    }
                    GmailSearchBar(
                        query = searchText,
                        onQueryChange = { searchText = it },
                        onFocus = { searchFocused = it },
                        userName = account.user.displayName ?: account.user.email,
                        userEmail = account.user.email,
                        onOpenDrawer = { scope.launch { drawerState.open() } },
                        onOpenAccount = { showAccountSheet = true },
                    )
                    // The From question keeps the row on screen: the field loses focus to it.
                    var naming by remember { mutableStateOf(false) }
                    if (searchFocused || query.isNotEmpty() || naming) SearchFilters(searchText, naming, { naming = it }) { searchText = it }
                    if (searchFocused && query.isEmpty()) {
                        RecentSearches(account) {
                            searchText = it
                            focus.clearFocus()
                        }
                    }
                }
            },
            floatingActionButton = {
                // From All inboxes, the user's own address.
                val writeFrom = activeMailbox?.accountId ?: mailboxes.firstOrNull { it.role == "inbox" }?.accountId
                if (writeFrom != null) {
                    ExtendedFloatingActionButton(
                        onClick = { nav.navigate(ComposeStart().route(writeFrom)) },
                        icon = { Icon(Icons.Default.Edit, null) },
                        text = { Text(stringResource(R.string.compose), fontWeight = FontWeight.SemiBold) },
                        containerColor = MaterialTheme.colorScheme.primaryContainer,
                        contentColor = MaterialTheme.colorScheme.onPrimaryContainer,
                        shape = RoundedCornerShape(18.dp),
                        elevation = FloatingActionButtonDefaults.elevation(defaultElevation = 4.dp),
                        modifier = Modifier.testTag("compose"),
                    )
                }
            },
            bottomBar = { StatusBar(model) },
        ) { pad ->
            PullToRefreshBox(
                isRefreshing = syncing,
                onRefresh = { older.retry(); scope.launch { if (unified) model.refreshAll() else model.refresh() } },
                modifier = Modifier.padding(pad).fillMaxSize(),
            ) {
                val list = rows
                val parts = shownPage?.parts.orEmpty().map { (a, p) -> a to p.older }
                val hasOlder = query.isEmpty() && parts.any { it.second.isNotEmpty() }
                // Stored mail first, then the server.
                val end: @Composable () -> Unit = {
                    val more = shownPage?.more == true
                    LaunchedEffect(shownPage, limit, olderLoading, olderFailed) {
                        when {
                            // The longer page is still being read.
                            shownPage?.limit != limit -> {}
                            more -> limit += PAGE
                            else -> older.load(parts)
                        }
                    }
                    OlderMailRow(more || parts.any { (a, o) -> o.isNotEmpty() && a.id !in olderFailed }, older::retry)
                }
                if (list != null && list.isEmpty() && hasOlder) {
                    Box(Modifier.fillMaxSize().verticalScroll(rememberScrollState()), contentAlignment = Alignment.Center) { end() }
                } else if (list.isNullOrEmpty()) {
                    Box(Modifier.fillMaxSize(), contentAlignment = Alignment.Center) {
                        Text(
                            stringResource(
                                when {
                                    query.isNotEmpty() -> if (searching) R.string.searching else if (localOnly) R.string.search_local_only else R.string.no_matches
                                    list == null || syncing -> R.string.getting_mail
                                    else -> R.string.no_mail
                                },
                            ),
                            color = MaterialTheme.colorScheme.onSurfaceVariant,
                            modifier = Modifier.padding(horizontal = 32.dp),
                        )
                    }
                } else {
                    LazyColumn(
                        modifier = Modifier.fillMaxSize().testTag("mailList"),
                        state = listState,
                        contentPadding = PaddingValues(bottom = 88.dp),
                    ) {
                        if (activeMailbox != null || unified) {
                            item(key = "section-header") {
                                Row(
                                    modifier = Modifier.fillMaxWidth().padding(horizontal = 16.dp, vertical = 8.dp),
                                    verticalAlignment = Alignment.CenterVertically,
                                    horizontalArrangement = Arrangement.spacedBy(8.dp),
                                ) {
                                    Text(
                                        text = (if (activeMailbox != null) mailboxName(activeMailbox) else stringResource(R.string.all_inboxes)).uppercase(),
                                        style = MaterialTheme.typography.labelSmall,
                                        fontWeight = FontWeight.SemiBold,
                                        letterSpacing = 0.8.sp,
                                        color = MaterialTheme.colorScheme.onSurfaceVariant,
                                    )
                                    if (activeMailbox != null && activeMailbox.unreadEmails > 0) {
                                        Surface(
                                            shape = CircleShape,
                                            color = MaterialTheme.colorScheme.secondaryContainer,
                                        ) {
                                            Text(
                                                text = "${activeMailbox.unreadEmails}",
                                                modifier = Modifier.padding(horizontal = 7.dp, vertical = 1.dp),
                                                style = MaterialTheme.typography.labelSmall,
                                                fontWeight = FontWeight.SemiBold,
                                                color = MaterialTheme.colorScheme.onSecondaryContainer,
                                            )
                                        }
                                    }
                                    if (query.isEmpty() && (activeMailbox?.role == "trash" || activeMailbox?.role == "junk")) {
                                        Spacer(Modifier.weight(1f))
                                        EmptyMailboxButton(account, model, activeMailbox)
                                    }
                                }
                            }
                        }
                        items(list, key = { it.id }) { c ->
                            val owner = ownerOf(c)
                            CompositionLocalProvider(LocalAvatars provides owner.avatars) {
                                SwipeRow(
                                    owner, c, model, labelsByAccount[c.email.accountId].orEmpty(), archiveByAccount[c.email.accountId], everyone,
                                    isSelected = c.id in selected,
                                    onLongPress = { selected = selected + c.id },
                                ) {
                                    if (selected.isEmpty()) open(c) else selected = if (c.id in selected) selected - c.id else selected + c.id
                                }
                            }
                        }
                        item(key = "end") {
                            // On screen only at the end of the list.
                            if (query.isNotEmpty()) {
                                LaunchedEffect(list.size, query) { searches.forEach { launch { it.loadMore() } } }
                            } else if (hasOlder || shownPage?.more == true) {
                                end()
                            }
                            if (query.isNotEmpty() && (searching || localOnly)) {
                                Text(
                                    stringResource(if (searching) R.string.searching else R.string.search_local_only),
                                    Modifier.fillMaxWidth().padding(16.dp),
                                    style = MaterialTheme.typography.bodySmall,
                                    color = MaterialTheme.colorScheme.onSurfaceVariant,
                                )
                            }
                        }
                    }
                }
            }
        }
    }

    if (moving && movable) {
        val here = picked.map { it.email.mailboxIds.toSet() }.reduce { a, b -> a intersect b }
        MoveSheet(moveTargets(allMailboxes, picked.first().email.accountId, here).distinctBy { it.id }, { moving = false }) { box ->
            onPicked { a, m -> model.move(a, m, box.id) }
        }
    }
    if (snoozing) {
        TimeDialog(stringResource(R.string.snooze), { snoozing = false }) { time -> onPicked { a, m -> model.snooze(a, m, time) } }
    }

    if (showAccountSheet) {
        ModalBottomSheet(
            onDismissRequest = { showAccountSheet = false },
            containerColor = MaterialTheme.colorScheme.surfaceContainerLow,
        ) {
            Column(
                modifier = Modifier
                    .fillMaxWidth()
                    .padding(horizontal = 16.dp)
                    .padding(bottom = 28.dp),
                verticalArrangement = Arrangement.spacedBy(12.dp),
            ) {
                Surface(
                    shape = RoundedCornerShape(22.dp),
                    color = MaterialTheme.colorScheme.surface,
                    modifier = Modifier.fillMaxWidth(),
                ) {
                    Row(
                        modifier = Modifier.padding(16.dp),
                        verticalAlignment = Alignment.CenterVertically,
                        horizontalArrangement = Arrangement.spacedBy(14.dp),
                    ) {
                        GmailAvatar(
                            name = account.user.displayName ?: account.user.email,
                            email = account.user.email,
                            size = 48.dp,
                        )
                        Column(Modifier.weight(1f)) {
                            Text(
                                text = account.user.displayName?.takeIf { it.isNotBlank() } ?: account.user.email,
                                style = MaterialTheme.typography.titleMedium,
                                fontWeight = FontWeight.SemiBold,
                                maxLines = 1,
                                overflow = TextOverflow.Ellipsis,
                            )
                            Text(
                                text = account.user.email,
                                style = MaterialTheme.typography.bodySmall,
                                color = MaterialTheme.colorScheme.onSurfaceVariant,
                                maxLines = 1,
                                overflow = TextOverflow.Ellipsis,
                            )
                            Text(
                                text = account.server.host,
                                style = MaterialTheme.typography.labelSmall,
                                color = MaterialTheme.colorScheme.onSurfaceVariant,
                                maxLines = 1,
                            )
                        }
                        Icon(Icons.Default.Check, null, tint = MaterialTheme.colorScheme.primary)
                    }
                }

                // The other signed-in accounts, then a way to add one.
                Surface(
                    shape = RoundedCornerShape(20.dp),
                    color = MaterialTheme.colorScheme.surface,
                    modifier = Modifier.fillMaxWidth(),
                ) {
                    Column {
                        others.forEach { other ->
                            Row(
                                modifier = Modifier
                                    .fillMaxWidth()
                                    .clickable {
                                        showAccountSheet = false
                                        model.selectAccount(other.id)
                                    }
                                    .padding(horizontal = 16.dp, vertical = 12.dp)
                                    .testTag("switchAccount"),
                                verticalAlignment = Alignment.CenterVertically,
                                horizontalArrangement = Arrangement.spacedBy(14.dp),
                            ) {
                                // Its inbox's unread count, so there is no need to switch to see.
                                val unread by remember(other.id) { other.inboxUnread() }.collectAsState(initial = 0)
                                val ring = MaterialTheme.colorScheme.primary
                                GmailAvatar(
                                    name = other.user.displayName ?: other.user.email,
                                    email = other.user.email,
                                    size = 36.dp,
                                    // Outside the avatar, so that those with and without one line up.
                                    modifier = Modifier.drawBehind {
                                        if (unread > 0) drawCircle(ring, radius = size.minDimension / 2 + 3.dp.toPx(), style = Stroke(2.dp.toPx()))
                                    },
                                )
                                Column(Modifier.weight(1f)) {
                                    Text(
                                        text = other.user.displayName?.takeIf { it.isNotBlank() } ?: other.user.email,
                                        style = MaterialTheme.typography.bodyLarge,
                                        fontWeight = FontWeight.Medium,
                                        maxLines = 1,
                                        overflow = TextOverflow.Ellipsis,
                                    )
                                    Text(
                                        text = other.user.email,
                                        style = MaterialTheme.typography.bodySmall,
                                        color = MaterialTheme.colorScheme.onSurfaceVariant,
                                        maxLines = 1,
                                        overflow = TextOverflow.Ellipsis,
                                    )
                                }
                                if (unread > 0) {
                                    Text(
                                        text = "$unread",
                                        style = MaterialTheme.typography.bodyMedium,
                                        color = MaterialTheme.colorScheme.onSurfaceVariant,
                                    )
                                }
                            }
                            HorizontalDivider(color = MaterialTheme.colorScheme.outlineVariant)
                        }
                        Row(
                            modifier = Modifier
                                .fillMaxWidth()
                                .clickable {
                                    showAccountSheet = false
                                    activity.addingAccount.value = true
                                }
                                .padding(horizontal = 16.dp, vertical = 14.dp)
                                .testTag("addAccount"),
                            verticalAlignment = Alignment.CenterVertically,
                            horizontalArrangement = Arrangement.spacedBy(14.dp),
                        ) {
                            Icon(Icons.Default.PersonAdd, null, tint = MaterialTheme.colorScheme.onSurfaceVariant)
                            Text(
                                text = stringResource(R.string.add_account),
                                style = MaterialTheme.typography.bodyLarge,
                                fontWeight = FontWeight.Medium,
                            )
                        }
                    }
                }

                Surface(
                    shape = RoundedCornerShape(20.dp),
                    color = MaterialTheme.colorScheme.surface,
                    modifier = Modifier.fillMaxWidth(),
                ) {
                    Row(
                        modifier = Modifier
                            .fillMaxWidth()
                            .clickable {
                                showAccountSheet = false
                                nav.navigate("settings")
                            }
                            .padding(horizontal = 16.dp, vertical = 14.dp),
                        verticalAlignment = Alignment.CenterVertically,
                        horizontalArrangement = Arrangement.spacedBy(14.dp),
                    ) {
                        Icon(Icons.Default.Settings, null, tint = MaterialTheme.colorScheme.onSurfaceVariant)
                        Text(
                            text = stringResource(R.string.settings),
                            style = MaterialTheme.typography.bodyLarge,
                            fontWeight = FontWeight.Medium,
                        )
                    }
                }
            }
        }
    }
}

@Composable
private fun GmailSearchBar(
    query: String,
    onQueryChange: (String) -> Unit,
    onFocus: (Boolean) -> Unit,
    userName: String,
    userEmail: String,
    onOpenDrawer: () -> Unit,
    onOpenAccount: () -> Unit,
) {
    Box(
        modifier = Modifier
            .fillMaxWidth()
            .background(MaterialTheme.colorScheme.background)
            .statusBarsPadding()
            .padding(horizontal = 14.dp, vertical = 8.dp),
    ) {
        Surface(
            shape = CircleShape,
            color = MaterialTheme.colorScheme.surfaceContainer,
            modifier = Modifier.fillMaxWidth().height(50.dp),
        ) {
            Row(
                modifier = Modifier.fillMaxSize().padding(horizontal = 6.dp),
                verticalAlignment = Alignment.CenterVertically,
            ) {
                IconButton(
                    onClick = onOpenDrawer,
                    modifier = Modifier.testTag("back"),
                ) {
                    Icon(Icons.Default.Menu, stringResource(R.string.open_drawer))
                }
                Box(
                    modifier = Modifier.weight(1f).padding(horizontal = 4.dp),
                    contentAlignment = Alignment.CenterStart,
                ) {
                    if (query.isEmpty()) {
                        Text(
                            text = stringResource(R.string.search_in_mail),
                            style = MaterialTheme.typography.bodyLarge,
                            color = MaterialTheme.colorScheme.onSurfaceVariant,
                            maxLines = 1,
                            overflow = TextOverflow.Ellipsis,
                        )
                    }
                    BasicTextField(
                        value = query,
                        onValueChange = onQueryChange,
                        singleLine = true,
                        textStyle = MaterialTheme.typography.bodyLarge.copy(color = MaterialTheme.colorScheme.onSurface),
                        cursorBrush = SolidColor(MaterialTheme.colorScheme.primary),
                        modifier = Modifier.fillMaxWidth().onFocusChanged { onFocus(it.isFocused) }.testTag("searchField"),
                    )
                }
                if (query.isNotEmpty()) {
                    val focus = LocalFocusManager.current
                    IconButton(onClick = { onQueryChange(""); focus.clearFocus() }, Modifier.testTag("clearSearch")) {
                        Icon(Icons.Default.Close, stringResource(R.string.cancel))
                    }
                }
                Box(
                    modifier = Modifier
                        .padding(end = 6.dp)
                        .clickable(onClick = onOpenAccount),
                ) {
                    GmailAvatar(name = userName, email = userEmail, size = 32.dp)
                }
            }
        }
    }
}

/** Listed in place of a mailbox: the inboxes of every signed-in account in one. */
private const val ALL_INBOXES = "all-inboxes"

/** How many messages a list reads at a time. */
private const val PAGE = 300

/**
 * A conversation row with the swipe actions chosen in Settings: by default left
 * archives and right marks read or unread. Archive needs the account's
 * Archive mailbox ([archiveId]) and is off where there is none or the
 * message is already there.
 */
@OptIn(ExperimentalMaterial3Api::class, ExperimentalFoundationApi::class)
@Composable
fun SwipeRow(
    account: Account, c: Conversation, model: AccountModel, labels: List<Label> = emptyList(), archiveId: String? = null, mine: List<String> = emptyList(),
    isSelected: Boolean = false, onLongPress: () -> Unit = {}, open: () -> Unit,
) {
    val e = c.email
    val scope = rememberCoroutineScope()
    val swipe = LocalContext.current.mailsail.swipe
    val leftChoice by swipe.left.collectAsState()
    val rightChoice by swipe.right.collectAsState()
    val canArchive = archiveId != null && archiveId !in e.mailboxIds && !e.isDraft
    fun usable(a: SwipeAction) = a != SwipeAction.NONE && (a != SwipeAction.ARCHIVE || canArchive)
    // Set below; an action that fails brings the row back.
    var restore: () -> Unit = {}
    fun away(action: suspend (Account, List<Email>) -> Unit): Boolean {
        model.act(account) { a ->
            try {
                action(a, a.mail.light(c.memberIds))
            } catch (t: Throwable) {
                restore()
                throw t
            }
        }
        return true
    }
    // Returns whether the row leaves the list, so it stays swiped away.
    fun perform(a: SwipeAction): Boolean = when (a) {
        SwipeAction.ARCHIVE -> away { acct, m -> model.archive(acct, m) }
        SwipeAction.TRASH -> away { acct, m -> model.trash(acct, m) }
        SwipeAction.READ_UNREAD -> { model.act(account) { acct -> acct.sync.setUnread(acct.mail.light(c.memberIds), !c.isUnread) }; false }
        SwipeAction.STAR -> { model.act(account) { acct -> star(acct, c) }; false }
        SwipeAction.NONE -> false
    }
    // The state keeps its first callback, so it reads the current message and choices through this.
    val onSwipe by rememberUpdatedState { value: SwipeToDismissBoxValue ->
        when (value) {
            SwipeToDismissBoxValue.StartToEnd -> perform(rightChoice)
            SwipeToDismissBoxValue.EndToStart -> perform(leftChoice)
            SwipeToDismissBoxValue.Settled -> false
        }
    }
    val state = rememberSwipeToDismissBoxState(confirmValueChange = { onSwipe(it) })
    restore = { scope.launch { state.reset() } }
    // A row that comes back, as after Undo, is remembered as swiped away.
    LaunchedEffect(Unit) { if (state.currentValue != SwipeToDismissBoxValue.Settled) state.snapTo(SwipeToDismissBoxValue.Settled) }
    SwipeToDismissBox(
        state,
        enableDismissFromStartToEnd = usable(rightChoice),
        enableDismissFromEndToStart = usable(leftChoice),
        backgroundContent = {
            val left = state.dismissDirection == SwipeToDismissBoxValue.EndToStart
            val action = if (left) leftChoice else rightChoice
            val (color, icon) = when (action) {
                SwipeAction.ARCHIVE -> Color(0xFF188038) to Icons.Default.Archive
                SwipeAction.TRASH -> MaterialTheme.colorScheme.error to Icons.Default.Delete
                SwipeAction.READ_UNREAD -> MaterialTheme.colorScheme.primary to
                    (if (c.isUnread) Icons.Default.MarkEmailRead else Icons.Default.MarkEmailUnread)
                SwipeAction.STAR -> Color(0xFFE37400) to Icons.Default.Star
                SwipeAction.NONE -> Color.Transparent to null
            }
            Box(
                Modifier
                    .fillMaxSize()
                    .background(color)
                    .padding(horizontal = 24.dp),
                contentAlignment = if (left) Alignment.CenterEnd else Alignment.CenterStart,
            ) {
                if (icon != null) Icon(icon, null, tint = Color.White)
            }
        },
    ) {
        MessageRow(
            c = c,
            mine = mine,
            labels = labels,
            isSelected = isSelected,
            onToggleStar = { model.act(account) { a -> star(a, c) } },
            modifier = Modifier
                .background(if (isSelected) MaterialTheme.colorScheme.secondaryContainer else MaterialTheme.colorScheme.background)
                .combinedClickable(onClick = open, onLongClick = onLongPress)
                .testTag("message"),
        )
    }
}

/** Stars the newest message, or takes the star off every one. */
private suspend fun star(a: Account, c: Conversation) =
    if (c.isFlagged) a.sync.setFlagged(a.mail.threads(listOf(c.email.threadId)).filter { it.accountId == c.email.accountId }, false)
    else a.sync.setFlagged(listOf(c.email), true)

/** Who wrote in a conversation, "Draft" in red when a reply is being written, and how many messages it has. */
@Composable
private fun names(c: Conversation, mine: List<String>): AnnotatedString {
    val me = stringResource(R.string.me)
    val draft = stringResource(R.string.draft)
    val nobody = stringResource(R.string.no_sender)
    val red = MaterialTheme.colorScheme.error
    val grey = MaterialTheme.colorScheme.onSurfaceVariant
    return buildAnnotatedString {
        val people = when {
            c.email.isDraft && c.count == 1 -> c.email.to.map { it.display }
            c.count == 1 -> listOf(c.email.from?.display ?: nobody)
            else -> c.senders.map { a ->
                if (mine.any { it.equals(a.email, ignoreCase = true) }) me
                else if (c.senders.size > 1) a.display.substringBefore(' ').trimEnd(',') else a.display
            }
        }
        append(people.joinToString(", "))
        if (c.hasDraft) {
            if (people.isNotEmpty()) append(", ")
            withStyle(SpanStyle(color = red, fontWeight = FontWeight.Normal)) { append(draft) }
        }
        if (c.count > 1) withStyle(SpanStyle(color = grey, fontWeight = FontWeight.Normal)) { append("  ${c.count}") }
    }
}

@Composable
fun MessageRow(
    c: Conversation, mine: List<String> = emptyList(), onToggleStar: () -> Unit = {}, modifier: Modifier = Modifier,
    labels: List<Label> = emptyList(), isSelected: Boolean = false,
) {
    val e = c.email
    val senderWeight = if (c.isUnread) FontWeight.Bold else FontWeight.Normal
    val subjectWeight = if (c.isUnread) FontWeight.SemiBold else FontWeight.Normal
    val senderColor = MaterialTheme.colorScheme.onSurface
    val subjectColor = if (c.isUnread) MaterialTheme.colorScheme.onSurface else MaterialTheme.colorScheme.onSurfaceVariant

    Row(
        modifier = modifier.fillMaxWidth().padding(horizontal = 16.dp, vertical = 12.dp),
        verticalAlignment = Alignment.Top,
    ) {
        if (isSelected) {
            Box(Modifier.padding(top = 2.dp).size(40.dp).background(MaterialTheme.colorScheme.primary, CircleShape), contentAlignment = Alignment.Center) {
                Icon(Icons.Default.Check, null, tint = MaterialTheme.colorScheme.onPrimary)
            }
        } else GmailAvatar(
            name = e.fromName ?: "",
            email = e.fromEmail ?: e.from?.display ?: "",
            size = 40.dp,
            modifier = Modifier.padding(top = 2.dp),
            picture = e.avatar,
        )
        Spacer(Modifier.width(14.dp))
        Column(Modifier.weight(1f)) {
            Row(verticalAlignment = Alignment.CenterVertically) {
                Text(
                    text = names(c, mine),
                    modifier = Modifier.weight(1f),
                    style = MaterialTheme.typography.bodyLarge,
                    fontWeight = senderWeight,
                    color = senderColor,
                    maxLines = 1,
                    overflow = TextOverflow.Ellipsis,
                )
                if (MUTED in c.labels) {
                    Icon(
                        Icons.Default.NotificationsOff,
                        stringResource(R.string.muted),
                        Modifier.padding(end = 4.dp).size(15.dp),
                        tint = MaterialTheme.colorScheme.onSurfaceVariant,
                    )
                }
                if (e.hasAttachment && c.files.isEmpty()) {
                    Icon(
                        Icons.Default.AttachFile,
                        null,
                        Modifier.padding(end = 4.dp).size(15.dp),
                        tint = MaterialTheme.colorScheme.onSurfaceVariant,
                    )
                }
                Text(
                    text = DateUtils.formatSameDayTime(
                        e.receivedAt,
                        System.currentTimeMillis(),
                        java.text.DateFormat.SHORT,
                        java.text.DateFormat.SHORT,
                    ).toString(),
                    style = MaterialTheme.typography.labelMedium,
                    fontWeight = if (c.isUnread) FontWeight.Bold else FontWeight.Normal,
                    color = if (c.isUnread) MaterialTheme.colorScheme.onSurface else MaterialTheme.colorScheme.onSurfaceVariant,
                )
            }
            Spacer(Modifier.height(2.dp))
            Row(verticalAlignment = Alignment.Bottom) {
                Column(Modifier.weight(1f)) {
                    Row(verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(6.dp)) {
                        Text(
                            text = e.subject.ifEmpty { stringResource(R.string.no_subject) },
                            style = MaterialTheme.typography.bodyMedium,
                            fontWeight = subjectWeight,
                            color = subjectColor,
                            maxLines = 1,
                            overflow = TextOverflow.Ellipsis,
                            modifier = Modifier.weight(1f, fill = false),
                        )
                        LabelChips(c.labels, labels, max = 2)
                    }
                    Text(
                        text = e.preview,
                        style = MaterialTheme.typography.bodyMedium,
                        color = MaterialTheme.colorScheme.onSurfaceVariant,
                        maxLines = 1,
                        overflow = TextOverflow.Ellipsis,
                    )
                    FileChips(c.files)
                }
                Spacer(Modifier.width(4.dp))
                IconButton(
                    onClick = onToggleStar,
                    modifier = Modifier.size(32.dp),
                ) {
                    Icon(
                        imageVector = if (c.isFlagged) Icons.Filled.Star else Icons.Outlined.StarOutline,
                        contentDescription = stringResource(if (c.isFlagged) R.string.unflag else R.string.flag),
                        tint = if (c.isFlagged) StarGold else MaterialTheme.colorScheme.onSurfaceVariant.copy(alpha = 0.65f),
                        modifier = Modifier.size(20.dp),
                    )
                }
            }
        }
    }
}

/** The text of an HTML message, for quoting it in plain text. */
fun stripHtml(html: String): String {
    var s = html.replace(Regex("(?is)<(script|style)[^>]*>.*?</\\1>"), "")
    s = s.replace(Regex("(?i)<br\\s*/?>|</p>|</div>|</li>|</tr>"), "\n").replace(Regex("<[^>]+>"), "")
    for ((k, v) in listOf("&nbsp;" to " ", "&lt;" to "<", "&gt;" to ">", "&quot;" to "\"", "&#39;" to "'", "&amp;" to "&")) s = s.replace(k, v)
    return s.replace(Regex("\n{3,}"), "\n\n").trim()
}

/** The colours a label may have, as the web app shows them. */
fun labelColor(name: String): Color = when (name) {
    "red" -> Color(0xFFEF4444)
    "orange" -> Color(0xFFF97316)
    "yellow" -> Color(0xFFEAB308)
    "green" -> Color(0xFF10B981)
    "teal" -> Color(0xFF14B8A6)
    "blue" -> Color(0xFF3B82F6)
    "purple" -> Color(0xFF8B5CF6)
    "pink" -> Color(0xFFEC4899)
    else -> Color(0xFFA1A1AA)
}

/** The labels a message carries, as small coloured chips. */
@OptIn(ExperimentalLayoutApi::class)
@Composable
fun LabelChips(keywords: List<String>, labels: List<Label>, max: Int = 3) {
    val on = labels.filter { it.keyword in keywords }
    if (on.isEmpty()) return
    FlowRow(horizontalArrangement = Arrangement.spacedBy(4.dp), verticalArrangement = Arrangement.spacedBy(4.dp)) {
        on.take(max).forEach { l ->
            val c = labelColor(l.color)
            Surface(shape = RoundedCornerShape(4.dp), color = c.copy(alpha = 0.16f)) {
                Text(
                    l.name,
                    style = MaterialTheme.typography.labelSmall,
                    fontWeight = FontWeight.Medium,
                    color = c,
                    maxLines = 1,
                    overflow = TextOverflow.Ellipsis,
                    modifier = Modifier.padding(horizontal = 6.dp, vertical = 1.dp),
                )
            }
        }
        if (on.size > max) {
            Text("+${on.size - max}", style = MaterialTheme.typography.labelSmall, color = MaterialTheme.colorScheme.onSurfaceVariant)
        }
    }
}

/** Ticks a conversation's labels, and makes new ones. */
@OptIn(ExperimentalMaterial3Api::class)
@Composable
internal fun LabelSheet(account: Account, email: Email, labels: List<Label>, onDismiss: () -> Unit) {
    val scope = rememberCoroutineScope()
    var thread by remember { mutableStateOf(listOf(email)) }
    var newName by remember { mutableStateOf("") }
    var busy by remember { mutableStateOf(false) }
    var error by remember { mutableStateOf<String?>(null) }
    suspend fun reload() {
        thread = account.mail.thread(email.accountId, email.threadId).ifEmpty { listOf(email) }
    }
    LaunchedEffect(email.id) { reload() }
    suspend fun toggle(l: Label, on: Boolean) {
        busy = true
        try {
            account.sync.setLabel(thread, l.keyword, on)
            error = null
        } catch (e: kotlinx.coroutines.CancellationException) {
            throw e
        } catch (e: Throwable) {
            error = e.message
        }
        reload()
        busy = false
    }
    fun create() {
        val name = newName.trim()
        if (name.isEmpty() || busy) return
        scope.launch {
            busy = true
            try {
                val made = account.api.createLabel(email.accountId, name)
                newName = ""
                runCatching { account.sync.refreshLabels(account.api) }
                busy = false
                toggle(Label(made.id, email.accountId, made.name, made.keyword, made.color, 0), true)
            } catch (e: kotlinx.coroutines.CancellationException) {
                throw e
            } catch (e: Throwable) {
                busy = false
                error = e.message
            }
        }
    }
    ModalBottomSheet(onDismissRequest = onDismiss) {
        Column(Modifier.fillMaxWidth().padding(bottom = 24.dp)) {
            Text(
                stringResource(R.string.labels),
                style = MaterialTheme.typography.titleMedium,
                fontWeight = FontWeight.SemiBold,
                modifier = Modifier.padding(horizontal = 24.dp, vertical = 8.dp),
            )
            Row(Modifier.padding(horizontal = 16.dp), verticalAlignment = Alignment.CenterVertically) {
                OutlinedTextField(
                    value = newName,
                    onValueChange = { newName = it },
                    placeholder = { Text(stringResource(R.string.new_label)) },
                    singleLine = true,
                    keyboardOptions = KeyboardOptions(imeAction = ImeAction.Done),
                    keyboardActions = KeyboardActions(onDone = { create() }),
                    modifier = Modifier.weight(1f).testTag("newLabel"),
                )
                if (newName.isNotBlank()) {
                    TextButton(::create, enabled = !busy) { Text(stringResource(R.string.create)) }
                }
            }
            Spacer(Modifier.height(8.dp))
            labels.forEach { l ->
                val has = thread.any { l.keyword in it.labels }
                Row(
                    Modifier
                        .fillMaxWidth()
                        .clickable(enabled = !busy) { scope.launch { toggle(l, !has) } }
                        .padding(horizontal = 24.dp, vertical = 14.dp),
                    verticalAlignment = Alignment.CenterVertically,
                    horizontalArrangement = Arrangement.spacedBy(14.dp),
                ) {
                    Box(Modifier.size(10.dp).background(labelColor(l.color), CircleShape))
                    Text(l.name, Modifier.weight(1f), style = MaterialTheme.typography.bodyLarge)
                    if (has) Icon(Icons.Default.Check, null, tint = MaterialTheme.colorScheme.primary)
                }
            }
            error?.let {
                Text(it, color = MaterialTheme.colorScheme.error, style = MaterialTheme.typography.bodySmall, modifier = Modifier.padding(horizontal = 24.dp, vertical = 8.dp))
            }
        }
    }
}

fun parseAddresses(text: String): List<Address> =
    text.split(',', ';', ' ', '\n').map { it.trim() }.filter { it.contains('@') }.map { Address(email = it) }

fun forwardSubject(subject: String): String {
    val l = subject.lowercase()
    return if (l.startsWith("fwd:") || l.startsWith("fw:")) subject else "Fwd: $subject"
}

/** The lines above a forwarded message, as mail apps write them. */
fun forwardHeader(e: Email): List<String> {
    val head = mutableListOf("---------- Forwarded message ---------")
    e.fromEmail?.let { head += "From: " + (e.fromName?.takeIf { n -> n.isNotBlank() }?.let { n -> "$n <$it>" } ?: it) }
    head += "Date: " + java.text.DateFormat.getDateTimeInstance(java.text.DateFormat.MEDIUM, java.text.DateFormat.SHORT).format(java.util.Date(e.receivedAt))
    head += "Subject: " + e.subject
    if (e.to.isNotEmpty()) head += "To: " + e.to.joinToString { it.email }
    if (e.cc.isNotEmpty()) head += "Cc: " + e.cc.joinToString { it.email }
    return head
}

/** A message as plain text. */
fun plain(e: Email) = e.bodyText?.takeIf { it.isNotBlank() && !EmailHtml.looksLikeHtml(it) } ?: e.htmlSource()?.let(::stripHtml) ?: e.preview

/** The forwarded message below a blank line to write in. */
fun forwardBody(e: Email) = "\n\n" + forwardHeader(e).joinToString("\n") + "\n\n" + plain(e)

/**
 * A folder in the drawer with a menu on long press: Mark all as read, which
 * also reaches mail not stored on the phone. A tap still opens the folder.
 */
@Composable
private fun FolderMenu(unread: Int, onMarkAllRead: () -> Unit, content: @Composable (Modifier) -> Unit) {
    var open by remember { mutableStateOf(false) }
    val haptics = LocalHapticFeedback.current
    val label = stringResource(R.string.mark_all_read)
    Box {
        content(
            Modifier
                .pointerInput(Unit) {
                    // Watches before the item does, and swallows the rest of a long
                    // press so that letting go does not also open the folder.
                    awaitEachGesture {
                        awaitFirstDown(requireUnconsumed = false, pass = PointerEventPass.Initial)
                        val up = withTimeoutOrNull(viewConfiguration.longPressTimeoutMillis) {
                            waitForUpOrCancellation(PointerEventPass.Initial)
                        }
                        if (up == null) {
                            haptics.performHapticFeedback(HapticFeedbackType.LongPress)
                            open = true
                            do {
                                val event = awaitPointerEvent(PointerEventPass.Initial)
                                event.changes.forEach { it.consume() }
                            } while (event.changes.any { it.pressed })
                        }
                    }
                }
                .semantics { onLongClick(label) { open = true; true } },
        )
        DropdownMenu(expanded = open, onDismissRequest = { open = false }) {
            DropdownMenuItem(
                text = { Text(label) },
                leadingIcon = { Icon(Icons.Default.MarkEmailRead, null) },
                enabled = unread > 0,
                onClick = {
                    open = false
                    onMarkAllRead()
                },
                modifier = Modifier.testTag("markAllRead"),
            )
        }
    }
}
