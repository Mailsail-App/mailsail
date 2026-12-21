package app.mailsail.android.ui

import android.text.format.DateUtils
import androidx.compose.foundation.background
import androidx.compose.foundation.clickable
import androidx.compose.foundation.gestures.awaitEachGesture
import androidx.compose.foundation.gestures.awaitFirstDown
import androidx.compose.foundation.gestures.waitForUpOrCancellation
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.FlowRow
import androidx.compose.foundation.layout.ExperimentalLayoutApi
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.PaddingValues
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.imePadding
import androidx.compose.foundation.layout.navigationBarsPadding
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.layout.statusBarsPadding
import androidx.compose.foundation.layout.width
import androidx.compose.foundation.lazy.LazyColumn
import androidx.compose.foundation.lazy.items
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.foundation.text.BasicTextField
import androidx.compose.foundation.text.KeyboardActions
import androidx.compose.foundation.text.KeyboardOptions
import androidx.compose.foundation.text.selection.SelectionContainer
import androidx.compose.foundation.verticalScroll
import androidx.compose.material.icons.Icons
import androidx.compose.material.icons.automirrored.filled.ArrowBack
import androidx.compose.material.icons.automirrored.filled.Forward
import androidx.compose.material.icons.automirrored.filled.Reply
import androidx.compose.material.icons.automirrored.filled.Send
import androidx.compose.material.icons.filled.Archive
import androidx.compose.material.icons.filled.AttachFile
import androidx.compose.material.icons.filled.Check
import androidx.compose.material.icons.filled.Close
import androidx.compose.material.icons.filled.Delete
import androidx.compose.material.icons.filled.PersonAdd
import androidx.compose.material.icons.filled.Drafts
import androidx.compose.material.icons.filled.Edit
import androidx.compose.material.icons.filled.Folder
import androidx.compose.material.icons.filled.Inbox
import androidx.compose.material.icons.automirrored.outlined.Label
import androidx.compose.material.icons.filled.KeyboardArrowDown
import androidx.compose.material.icons.filled.KeyboardArrowUp
import androidx.compose.material.icons.filled.MarkEmailRead
import androidx.compose.material.icons.filled.MarkEmailUnread
import androidx.compose.material.icons.filled.Menu
import androidx.compose.material.icons.filled.Report
import androidx.compose.material.icons.filled.Schedule
import androidx.compose.material.icons.filled.Snooze
import androidx.compose.material.icons.filled.Settings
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
import androidx.compose.material3.OutlinedTextField
import androidx.compose.material3.TextButton
import androidx.compose.material3.ModalDrawerSheet
import androidx.compose.material3.ModalNavigationDrawer
import androidx.compose.material3.NavigationDrawerItem
import androidx.compose.material3.NavigationDrawerItemDefaults
import androidx.compose.material3.OutlinedButton
import androidx.compose.material3.Scaffold
import androidx.compose.material3.Surface
import androidx.compose.material3.SwipeToDismissBox
import androidx.compose.material3.SwipeToDismissBoxValue
import androidx.compose.material3.Text
import androidx.compose.material3.TopAppBar
import androidx.compose.material3.TopAppBarDefaults
import androidx.compose.material3.pulltorefresh.PullToRefreshBox
import androidx.compose.material3.rememberDrawerState
import androidx.compose.material3.rememberSwipeToDismissBoxState
import androidx.compose.runtime.Composable
import androidx.compose.runtime.CompositionLocalProvider
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.collectAsState
import androidx.compose.runtime.mutableStateListOf
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.rememberCoroutineScope
import androidx.compose.runtime.saveable.rememberSaveable
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.graphics.SolidColor
import androidx.compose.ui.graphics.vector.ImageVector
import androidx.compose.ui.hapticfeedback.HapticFeedbackType
import androidx.compose.ui.input.pointer.PointerEventPass
import androidx.compose.ui.input.pointer.pointerInput
import androidx.compose.ui.platform.LocalHapticFeedback
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.res.painterResource
import androidx.compose.ui.res.stringResource
import androidx.compose.ui.semantics.onLongClick
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.input.ImeAction
import androidx.compose.ui.text.input.KeyboardType
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp
import androidx.compose.ui.unit.sp
import androidx.navigation.NavHostController
import androidx.navigation.compose.NavHost
import androidx.navigation.compose.composable
import androidx.navigation.compose.rememberNavController
import app.mailsail.android.MainActivity
import app.mailsail.android.mailsail
import app.mailsail.android.SwipeAction
import androidx.compose.runtime.rememberUpdatedState
import androidx.compose.ui.platform.LocalContext
import app.mailsail.android.R
import app.mailsail.android.core.Account
import app.mailsail.android.core.OutboxAttachment
import app.mailsail.android.core.AccountModel
import app.mailsail.android.core.Address
import app.mailsail.android.core.Email
import app.mailsail.android.core.inboxUnread
import app.mailsail.android.core.Label
import app.mailsail.android.core.Mailbox
import app.mailsail.android.core.mailAccounts
import kotlinx.coroutines.flow.combine
import kotlinx.coroutines.flow.first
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

    LaunchedEffect(mailboxes, labels) {
        if (activeMailboxId == null || (mailboxes.none { it.id == activeMailboxId } && labels.none { it.listId == activeMailboxId })) {
            activeMailboxId = (mailboxes.firstOrNull { it.role == "inbox" } ?: mailboxes.firstOrNull())?.id
        }
    }

    LaunchedEffect(openEmail) {
        val id = openEmail ?: return@LaunchedEffect
        activity.openEmail.value = null
        // Only mail of this account; when it is not on the device (yet), the list shows instead.
        if (account.mail.emailNow(id) != null) nav.navigate("message/$id")
    }

    CompositionLocalProvider(LocalAvatars provides account.avatars) {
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
                    nav = nav,
                    activity = activity,
                )
            }
            composable("message/{id}") {
                val activeMailbox = mailboxes.firstOrNull { it.id == activeMailboxId }
                MessageScreen(account, model, nav, it.arguments?.getString("id") ?: "", activeMailbox?.let { mb -> mailboxName(mb) }, labels)
            }
            composable("compose/{account}?reply={reply}&forward={forward}") {
                ComposeScreen(
                    account, model, nav, it.arguments?.getString("account") ?: "", it.arguments?.getString("reply"),
                    it.arguments?.getString("forward"),
                )
            }
            composable("settings") { SettingsScreen(account, model, activity, nav) }
            composable("delete") { DeleteAccountScreen(model, nav) }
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

private fun mailboxIcon(role: String?): ImageVector = when (role) {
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
    nav: NavHostController,
    activity: MainActivity,
) {
    val drawerState = rememberDrawerState(DrawerValue.Closed)
    val allAccounts by model.accounts.collectAsState()
    val others = allAccounts.filter { it.id != account.id }
    val scope = rememberCoroutineScope()
    var searchText by rememberSaveable { mutableStateOf("") }
    var showAccountSheet by remember { mutableStateOf(false) }

    val activeMailbox = mailboxes.firstOrNull { it.id == activeMailboxId }
        ?: labels.firstOrNull { it.listId == activeMailboxId }?.asMailbox()
    val labelsByAccount = remember(labels) { labels.groupBy { it.accountId } }
    val archiveByAccount = remember(mailboxes) { mailboxes.filter { it.role == "archive" }.associate { it.accountId to it.id } }
    val emails by remember(activeMailboxId) {
        if (activeMailboxId != null) account.mail.emails(activeMailboxId, 500)
        else kotlinx.coroutines.flow.flowOf(null)
    }.collectAsState(null)
    val syncing by model.syncing.collectAsState()

    val filtered = remember(emails, searchText) {
        val list = emails ?: return@remember null
        val q = searchText.trim().lowercase()
        if (q.isEmpty()) list
        else list.filter { e ->
            (e.fromName?.lowercase()?.contains(q) == true) ||
                (e.fromEmail?.lowercase()?.contains(q) == true) ||
                e.subject.lowercase().contains(q) ||
                e.preview.lowercase().contains(q)
        }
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
                GmailSearchBar(
                    query = searchText,
                    onQueryChange = { searchText = it },
                    userName = account.user.displayName ?: account.user.email,
                    userEmail = account.user.email,
                    onOpenDrawer = { scope.launch { drawerState.open() } },
                    onOpenAccount = { showAccountSheet = true },
                )
            },
            floatingActionButton = {
                if (activeMailbox != null) {
                    ExtendedFloatingActionButton(
                        onClick = { nav.navigate("compose/${activeMailbox.accountId}") },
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
                onRefresh = { scope.launch { model.refresh() } },
                modifier = Modifier.padding(pad).fillMaxSize(),
            ) {
                val list = filtered
                if (list.isNullOrEmpty()) {
                    Box(Modifier.fillMaxSize(), contentAlignment = Alignment.Center) {
                        Text(
                            stringResource(
                                when {
                                    list == null || (syncing && emails.isNullOrEmpty()) -> R.string.getting_mail
                                    searchText.isNotBlank() -> R.string.no_matches
                                    else -> R.string.no_mail
                                },
                            ),
                            color = MaterialTheme.colorScheme.onSurfaceVariant,
                        )
                    }
                } else {
                    LazyColumn(
                        modifier = Modifier.fillMaxSize(),
                        contentPadding = PaddingValues(bottom = 88.dp),
                    ) {
                        if (activeMailbox != null) {
                            item(key = "section-header") {
                                Row(
                                    modifier = Modifier.fillMaxWidth().padding(horizontal = 16.dp, vertical = 8.dp),
                                    verticalAlignment = Alignment.CenterVertically,
                                    horizontalArrangement = Arrangement.spacedBy(8.dp),
                                ) {
                                    Text(
                                        text = mailboxName(activeMailbox).uppercase(),
                                        style = MaterialTheme.typography.labelSmall,
                                        fontWeight = FontWeight.SemiBold,
                                        letterSpacing = 0.8.sp,
                                        color = MaterialTheme.colorScheme.onSurfaceVariant,
                                    )
                                    if (activeMailbox.unreadEmails > 0) {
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
                                }
                            }
                        }
                        items(list, key = { it.id }) { e ->
                            SwipeRow(e, model, labelsByAccount[e.accountId].orEmpty(), archiveByAccount[e.accountId]) { nav.navigate("message/${e.id}") }
                        }
                    }
                }
            }
        }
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
                                GmailAvatar(name = other.user.displayName ?: other.user.email, email = other.user.email, size = 36.dp)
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
                                // Its inbox's unread count, so there is no need to switch to see.
                                val unread by remember(other.id) { other.inboxUnread() }.collectAsState(initial = 0)
                                if (unread > 0) {
                                    Surface(shape = RoundedCornerShape(50), color = MaterialTheme.colorScheme.secondaryContainer) {
                                        Text(
                                            text = "$unread",
                                            style = MaterialTheme.typography.labelMedium,
                                            fontWeight = FontWeight.SemiBold,
                                            color = MaterialTheme.colorScheme.onSecondaryContainer,
                                            modifier = Modifier.padding(horizontal = 8.dp, vertical = 2.dp),
                                        )
                                    }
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
                        modifier = Modifier.fillMaxWidth(),
                    )
                }
                if (query.isNotEmpty()) {
                    IconButton(onClick = { onQueryChange("") }) {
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

/**
 * A message row with the swipe actions chosen in Settings: by default left
 * archives and right marks read or unread. Archive needs the account's
 * Archive mailbox ([archiveId]) and is off where there is none or the
 * message is already there.
 */
@OptIn(ExperimentalMaterial3Api::class)
@Composable
fun SwipeRow(e: Email, model: AccountModel, labels: List<Label> = emptyList(), archiveId: String? = null, open: () -> Unit) {
    val swipe = LocalContext.current.mailsail.swipe
    val leftChoice by swipe.left.collectAsState()
    val rightChoice by swipe.right.collectAsState()
    val canArchive = archiveId != null && archiveId !in e.mailboxIds
    fun usable(a: SwipeAction) = a != SwipeAction.NONE && (a != SwipeAction.ARCHIVE || canArchive)
    // Returns whether the row leaves the list, so it stays swiped away.
    fun perform(a: SwipeAction): Boolean = when (a) {
        SwipeAction.ARCHIVE -> { model.act { acct -> acct.sync.archive(e) }; true }
        SwipeAction.TRASH -> { model.act { acct -> acct.sync.trash(e) }; true }
        SwipeAction.READ_UNREAD -> { model.act { acct -> acct.sync.setUnread(e, !e.isUnread) }; false }
        SwipeAction.STAR -> { model.act { acct -> acct.sync.setFlagged(e, !e.isFlagged) }; false }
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
                    (if (e.isUnread) Icons.Default.MarkEmailRead else Icons.Default.MarkEmailUnread)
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
            e = e,
            labels = labels,
            onToggleStar = { model.act { a -> a.sync.setFlagged(e, !e.isFlagged) } },
            modifier = Modifier
                .background(MaterialTheme.colorScheme.background)
                .clickable(onClick = open)
                .testTag("message"),
        )
    }
}

@Composable
fun MessageRow(e: Email, onToggleStar: () -> Unit = {}, modifier: Modifier = Modifier, labels: List<Label> = emptyList()) {
    val senderWeight = if (e.isUnread) FontWeight.Bold else FontWeight.Normal
    val subjectWeight = if (e.isUnread) FontWeight.SemiBold else FontWeight.Normal
    val senderColor = MaterialTheme.colorScheme.onSurface
    val subjectColor = if (e.isUnread) MaterialTheme.colorScheme.onSurface else MaterialTheme.colorScheme.onSurfaceVariant

    Row(
        modifier = modifier.fillMaxWidth().padding(horizontal = 16.dp, vertical = 12.dp),
        verticalAlignment = Alignment.Top,
    ) {
        GmailAvatar(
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
                    text = e.from?.display ?: stringResource(R.string.no_sender),
                    modifier = Modifier.weight(1f),
                    style = MaterialTheme.typography.bodyLarge,
                    fontWeight = senderWeight,
                    color = senderColor,
                    maxLines = 1,
                    overflow = TextOverflow.Ellipsis,
                )
                if (e.hasAttachment) {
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
                    fontWeight = if (e.isUnread) FontWeight.Bold else FontWeight.Normal,
                    color = if (e.isUnread) MaterialTheme.colorScheme.onSurface else MaterialTheme.colorScheme.onSurfaceVariant,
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
                        LabelChips(e.labels, labels, max = 2)
                    }
                    Text(
                        text = e.preview,
                        style = MaterialTheme.typography.bodyMedium,
                        color = MaterialTheme.colorScheme.onSurfaceVariant,
                        maxLines = 1,
                        overflow = TextOverflow.Ellipsis,
                    )
                }
                Spacer(Modifier.width(4.dp))
                IconButton(
                    onClick = onToggleStar,
                    modifier = Modifier.size(32.dp),
                ) {
                    Icon(
                        imageVector = if (e.isFlagged) Icons.Filled.Star else Icons.Outlined.StarOutline,
                        contentDescription = stringResource(if (e.isFlagged) R.string.unflag else R.string.flag),
                        tint = if (e.isFlagged) StarGold else MaterialTheme.colorScheme.onSurfaceVariant.copy(alpha = 0.65f),
                        modifier = Modifier.size(20.dp),
                    )
                }
            }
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
fun MessageScreen(
    account: Account,
    model: AccountModel,
    nav: NavHostController,
    id: String,
    folderLabel: String? = null,
    allLabels: List<Label> = emptyList(),
) {
    val email by remember(id) { account.mail.email(id) }.collectAsState(null)
    var fetching by remember { mutableStateOf(false) }
    var labeling by remember { mutableStateOf(false) }
    var showDetails by remember { mutableStateOf(false) }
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
        containerColor = MaterialTheme.colorScheme.background,
        topBar = {
            TopAppBar(
                title = {},
                colors = TopAppBarDefaults.topAppBarColors(containerColor = MaterialTheme.colorScheme.background),
                navigationIcon = { BackButton(nav) },
                actions = {
                    if (e != null) {
                        IconButton({ labeling = true }, Modifier.testTag("labels")) {
                            Icon(Icons.AutoMirrored.Outlined.Label, stringResource(R.string.labels))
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
        bottomBar = {
            if (e != null) {
                Surface(
                    color = MaterialTheme.colorScheme.background,
                    tonalElevation = 1.dp,
                ) {
                    Row(
                        modifier = Modifier
                            .fillMaxWidth()
                            .navigationBarsPadding()
                            .padding(horizontal = 16.dp, vertical = 10.dp),
                        horizontalArrangement = Arrangement.spacedBy(12.dp),
                    ) {
                        OutlinedButton(
                            onClick = { nav.navigate("compose/${e.accountId}?reply=${e.id}") },
                            shape = CircleShape,
                            modifier = Modifier.weight(1f).height(46.dp).testTag("reply"),
                        ) {
                            Icon(Icons.AutoMirrored.Filled.Reply, null, Modifier.size(18.dp))
                            Spacer(Modifier.width(8.dp))
                            Text(stringResource(R.string.reply), fontWeight = FontWeight.SemiBold)
                        }
                        OutlinedButton(
                            onClick = { nav.navigate("compose/${e.accountId}?forward=${e.id}") },
                            shape = CircleShape,
                            modifier = Modifier.weight(1f).height(46.dp).testTag("forward"),
                        ) {
                            Icon(Icons.AutoMirrored.Filled.Forward, null, Modifier.size(18.dp))
                            Spacer(Modifier.width(8.dp))
                            Text(stringResource(R.string.forward), fontWeight = FontWeight.SemiBold)
                        }
                    }
                }
            }
        },
    ) { pad ->
        if (e == null) return@Scaffold
        Column(
            modifier = Modifier
                .padding(pad)
                .verticalScroll(rememberScrollState())
                .padding(horizontal = 18.dp, vertical = 8.dp),
            verticalArrangement = Arrangement.spacedBy(16.dp),
        ) {
            // Subject + folder pill + star
            Row(verticalAlignment = Alignment.Top) {
                Column(Modifier.weight(1f), verticalArrangement = Arrangement.spacedBy(8.dp)) {
                    Text(
                        text = e.subject.ifEmpty { stringResource(R.string.no_subject) },
                        style = MaterialTheme.typography.headlineSmall,
                        fontWeight = FontWeight.SemiBold,
                    )
                    if (!folderLabel.isNullOrBlank()) {
                        Surface(
                            shape = RoundedCornerShape(6.dp),
                            color = MaterialTheme.colorScheme.surfaceContainerLow,
                        ) {
                            Text(
                                text = folderLabel,
                                style = MaterialTheme.typography.labelSmall,
                                color = MaterialTheme.colorScheme.onSurfaceVariant,
                                modifier = Modifier.padding(horizontal = 8.dp, vertical = 3.dp),
                            )
                        }
                    }
                    LabelChips(e.labels, allLabels.filter { it.accountId == e.accountId }, max = 20)
                }
                IconButton({ model.act { it.sync.setFlagged(e, !e.isFlagged) } }) {
                    Icon(
                        if (e.isFlagged) Icons.Filled.Star else Icons.Outlined.StarOutline,
                        stringResource(if (e.isFlagged) R.string.unflag else R.string.flag),
                        tint = if (e.isFlagged) StarGold else MaterialTheme.colorScheme.onSurfaceVariant,
                    )
                }
            }

            // Sender header row
            Row(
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
                        Text(
                            text = DateUtils.formatSameDayTime(
                                e.receivedAt,
                                System.currentTimeMillis(),
                                java.text.DateFormat.SHORT,
                                java.text.DateFormat.SHORT,
                            ).toString(),
                            style = MaterialTheme.typography.labelMedium,
                            color = MaterialTheme.colorScheme.onSurfaceVariant,
                        )
                    }
                    Row(
                        modifier = Modifier.clickable { showDetails = !showDetails },
                        verticalAlignment = Alignment.CenterVertically,
                    ) {
                        Text(
                            text = if (e.to.isEmpty()) stringResource(R.string.to_me)
                            else stringResource(R.string.to_list, e.to.joinToString { it.display }),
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
                }
                IconButton({ nav.navigate("compose/${e.accountId}?reply=${e.id}") }) {
                    Icon(Icons.AutoMirrored.Filled.Reply, stringResource(R.string.reply), tint = MaterialTheme.colorScheme.onSurfaceVariant)
                }
            }

            if (showDetails) {
                Surface(
                    shape = RoundedCornerShape(14.dp),
                    color = MaterialTheme.colorScheme.surfaceContainerLow,
                    modifier = Modifier.fillMaxWidth(),
                ) {
                    Column(Modifier.padding(14.dp), verticalArrangement = Arrangement.spacedBy(6.dp)) {
                        e.fromEmail?.let { DetailLine(stringResource(R.string.from), it) }
                        if (e.to.isNotEmpty()) DetailLine(stringResource(R.string.to), e.to.joinToString { it.email })
                        if (e.cc.isNotEmpty()) DetailLine(stringResource(R.string.cc), e.cc.joinToString { it.email })
                        DetailLine(
                            stringResource(R.string.date),
                            DateUtils.formatDateTime(null, e.receivedAt, DateUtils.FORMAT_SHOW_DATE or DateUtils.FORMAT_SHOW_TIME or DateUtils.FORMAT_SHOW_YEAR),
                        )
                    }
                }
            }

            HorizontalDivider(color = MaterialTheme.colorScheme.outlineVariant)

            val body = e.bodyText?.takeIf { it.isNotBlank() } ?: e.bodyHtml?.let(::stripHtml)
            when {
                body != null -> SelectionContainer {
                    Text(
                        text = body,
                        style = MaterialTheme.typography.bodyLarge,
                        lineHeight = 24.sp,
                        modifier = Modifier.testTag("body"),
                    )
                }
                fetching -> Text(stringResource(R.string.getting_mail), color = MaterialTheme.colorScheme.onSurfaceVariant)
                else -> Text(stringResource(R.string.not_stored), color = MaterialTheme.colorScheme.onSurfaceVariant)
            }
            Spacer(Modifier.height(24.dp))
        }
    }
    if (labeling && e != null) {
        LabelSheet(account, model, e, allLabels.filter { it.accountId == e.accountId }) { labeling = false }
    }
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
private fun LabelSheet(account: Account, model: AccountModel, email: Email, labels: List<Label>, onDismiss: () -> Unit) {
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

@Composable
private fun DetailLine(label: String, value: String) {
    Row(horizontalArrangement = Arrangement.spacedBy(8.dp)) {
        Text(
            label,
            style = MaterialTheme.typography.labelMedium,
            color = MaterialTheme.colorScheme.onSurfaceVariant,
            modifier = Modifier.width(52.dp),
        )
        Text(
            value,
            style = MaterialTheme.typography.bodySmall,
            color = MaterialTheme.colorScheme.onSurface,
        )
    }
}

fun parseAddresses(text: String): List<Address> =
    text.split(',', ';', ' ', '\n').map { it.trim() }.filter { it.contains('@') }.map { Address(email = it) }

@OptIn(ExperimentalMaterial3Api::class)
@Composable
fun ComposeScreen(account: Account, model: AccountModel, nav: NavHostController, accountId: String, replyId: String?, forwardId: String? = null) {
    var to by rememberSaveable { mutableStateOf("") }
    var cc by rememberSaveable { mutableStateOf("") }
    var showCc by rememberSaveable { mutableStateOf(false) }
    var subject by rememberSaveable { mutableStateOf("") }
    var body by rememberSaveable { mutableStateOf("") }
    var filled by rememberSaveable { mutableStateOf(false) }
    val attachments = remember { mutableStateListOf<OutboxAttachment>() }
    var attachError by remember { mutableStateOf<String?>(null) }
    var attachMenu by remember { mutableStateOf(false) }
    val forwardFailed = stringResource(R.string.attach_forward_failed)
    val (pickMedia, pickFiles) = rememberAttachmentPickers(
        current = { attachments.toList() },
        onAdd = { attachments += it; attachError = null },
        onError = { attachError = it },
    )
    LaunchedEffect(replyId) {
        if (filled || replyId == null) return@LaunchedEffect
        val r = account.mail.emailNow(replyId) ?: return@LaunchedEffect
        filled = true
        to = r.fromEmail ?: ""
        subject = if (r.subject.lowercase().startsWith("re:")) r.subject else "Re: ${r.subject}"
    }
    LaunchedEffect(forwardId) {
        if (filled || forwardId == null) return@LaunchedEffect
        val f = account.mail.emailNow(forwardId) ?: return@LaunchedEffect
        filled = true
        subject = forwardSubject(f.subject)
        body = forwardBody(f)
        // The message's files go along; they stay on the server.
        try {
            attachments.addAll(0, account.sync.attachments(f).filter { it.disposition != "inline" || it.cid == null }.map(OutboxAttachment::forwarding))
        } catch (e: kotlinx.coroutines.CancellationException) {
            throw e
        } catch (e: Exception) {
            attachError = forwardFailed
        }
    }
    Scaffold(
        containerColor = MaterialTheme.colorScheme.background,
        topBar = {
            TopAppBar(
                title = {
                    Text(stringResource(if (replyId != null) R.string.reply else if (forwardId != null) R.string.forward else R.string.compose))
                },
                colors = TopAppBarDefaults.topAppBarColors(containerColor = MaterialTheme.colorScheme.background),
                navigationIcon = { BackButton(nav) },
                actions = {
                    Box {
                        IconButton({ attachMenu = true }, Modifier.testTag("attach")) {
                            Icon(Icons.Default.AttachFile, stringResource(R.string.attach))
                        }
                        DropdownMenu(attachMenu, { attachMenu = false }) {
                            DropdownMenuItem(
                                text = { Text(stringResource(R.string.attach_photos)) },
                                onClick = { attachMenu = false; pickMedia() },
                                modifier = Modifier.testTag("attachPhoto"),
                            )
                            DropdownMenuItem(
                                text = { Text(stringResource(R.string.attach_file)) },
                                onClick = { attachMenu = false; pickFiles() },
                                modifier = Modifier.testTag("attachFile"),
                            )
                        }
                    }
                    IconButton(
                        onClick = {
                            val recipients = parseAddresses(to)
                            val files = attachments.toList()
                            model.scope.launch { model.send(accountId, recipients, parseAddresses(cc), subject, body, attachments = files) }
                            nav.popBackStack()
                        },
                        enabled = parseAddresses(to).isNotEmpty(),
                        modifier = Modifier.testTag("send"),
                    ) {
                        Icon(
                            Icons.AutoMirrored.Filled.Send,
                            stringResource(R.string.send),
                            tint = if (parseAddresses(to).isNotEmpty()) MaterialTheme.colorScheme.primary
                            else MaterialTheme.colorScheme.onSurfaceVariant.copy(alpha = 0.4f),
                        )
                    }
                },
            )
        },
    ) { pad ->
        Column(Modifier.padding(pad).imePadding().verticalScroll(rememberScrollState())) {
            val emailKeyboard = KeyboardOptions(keyboardType = KeyboardType.Email, autoCorrectEnabled = false)

            Row(
                Modifier.fillMaxWidth().padding(horizontal = 16.dp, vertical = 14.dp),
                verticalAlignment = Alignment.CenterVertically,
            ) {
                Text(stringResource(R.string.from), Modifier.width(64.dp), style = MaterialTheme.typography.bodyMedium, color = MaterialTheme.colorScheme.onSurfaceVariant)
                Text(account.user.email, style = MaterialTheme.typography.bodyLarge, maxLines = 1, overflow = TextOverflow.Ellipsis)
            }
            HorizontalDivider(color = MaterialTheme.colorScheme.outlineVariant)

            Row(
                Modifier.fillMaxWidth().padding(start = 16.dp, end = 6.dp, top = 6.dp, bottom = 6.dp),
                verticalAlignment = Alignment.CenterVertically,
            ) {
                Text(stringResource(R.string.to), Modifier.width(64.dp), style = MaterialTheme.typography.bodyMedium, color = MaterialTheme.colorScheme.onSurfaceVariant)
                BasicTextField(
                    value = to,
                    onValueChange = { to = it },
                    textStyle = MaterialTheme.typography.bodyLarge.copy(color = MaterialTheme.colorScheme.onSurface),
                    cursorBrush = SolidColor(MaterialTheme.colorScheme.primary),
                    keyboardOptions = emailKeyboard,
                    singleLine = true,
                    modifier = Modifier.weight(1f).padding(vertical = 8.dp).testTag("to"),
                )
                IconButton({ showCc = !showCc }) {
                    Icon(
                        if (showCc) Icons.Default.KeyboardArrowUp else Icons.Default.KeyboardArrowDown,
                        stringResource(R.string.cc),
                        tint = MaterialTheme.colorScheme.onSurfaceVariant,
                    )
                }
            }
            HorizontalDivider(color = MaterialTheme.colorScheme.outlineVariant)

            if (showCc) {
                Row(
                    Modifier.fillMaxWidth().padding(horizontal = 16.dp, vertical = 14.dp),
                    verticalAlignment = Alignment.CenterVertically,
                ) {
                    Text(stringResource(R.string.cc), Modifier.width(64.dp), style = MaterialTheme.typography.bodyMedium, color = MaterialTheme.colorScheme.onSurfaceVariant)
                    BasicTextField(
                        value = cc,
                        onValueChange = { cc = it },
                        textStyle = MaterialTheme.typography.bodyLarge.copy(color = MaterialTheme.colorScheme.onSurface),
                        cursorBrush = SolidColor(MaterialTheme.colorScheme.primary),
                        keyboardOptions = emailKeyboard,
                        singleLine = true,
                        modifier = Modifier.weight(1f).testTag("cc"),
                    )
                }
                HorizontalDivider(color = MaterialTheme.colorScheme.outlineVariant)
            }

            Box(
                Modifier.fillMaxWidth().padding(horizontal = 16.dp, vertical = 14.dp),
                contentAlignment = Alignment.CenterStart,
            ) {
                if (subject.isEmpty()) {
                    Text(stringResource(R.string.subject), style = MaterialTheme.typography.bodyLarge, color = MaterialTheme.colorScheme.onSurfaceVariant)
                }
                BasicTextField(
                    value = subject,
                    onValueChange = { subject = it },
                    textStyle = MaterialTheme.typography.bodyLarge.copy(color = MaterialTheme.colorScheme.onSurface),
                    cursorBrush = SolidColor(MaterialTheme.colorScheme.primary),
                    singleLine = true,
                    modifier = Modifier.fillMaxWidth().testTag("subjectField"),
                )
            }
            HorizontalDivider(color = MaterialTheme.colorScheme.outlineVariant)

            if (attachments.isNotEmpty()) {
                AttachmentChips(attachments) { attachments.remove(it) }
                HorizontalDivider(color = MaterialTheme.colorScheme.outlineVariant)
            }
            attachError?.let {
                Text(
                    it,
                    Modifier.padding(horizontal = 16.dp, vertical = 8.dp),
                    style = MaterialTheme.typography.bodySmall,
                    color = MaterialTheme.colorScheme.error,
                )
            }

            Box(
                Modifier.fillMaxWidth().padding(16.dp),
                contentAlignment = Alignment.TopStart,
            ) {
                if (body.isEmpty()) {
                    Text(stringResource(R.string.compose_hint), style = MaterialTheme.typography.bodyLarge, color = MaterialTheme.colorScheme.onSurfaceVariant.copy(alpha = 0.7f))
                }
                BasicTextField(
                    value = body,
                    onValueChange = { body = it },
                    textStyle = MaterialTheme.typography.bodyLarge.copy(color = MaterialTheme.colorScheme.onSurface, lineHeight = 24.sp),
                    cursorBrush = SolidColor(MaterialTheme.colorScheme.primary),
                    modifier = Modifier.fillMaxWidth().height(280.dp).testTag("bodyField"),
                )
            }
        }
    }
}

fun forwardSubject(subject: String): String {
    val l = subject.lowercase()
    return if (l.startsWith("fwd:") || l.startsWith("fw:")) subject else "Fwd: $subject"
}

/** The forwarded message below a blank line to write in, with the header lines mail apps use. */
fun forwardBody(e: Email): String {
    val head = mutableListOf("---------- Forwarded message ---------")
    e.fromEmail?.let { head += "From: " + (e.fromName?.takeIf { n -> n.isNotBlank() }?.let { n -> "$n <$it>" } ?: it) }
    head += "Date: " + java.text.DateFormat.getDateTimeInstance(java.text.DateFormat.MEDIUM, java.text.DateFormat.SHORT).format(java.util.Date(e.receivedAt))
    head += "Subject: " + e.subject
    if (e.to.isNotEmpty()) head += "To: " + e.to.joinToString { it.email }
    if (e.cc.isNotEmpty()) head += "Cc: " + e.cc.joinToString { it.email }
    val text = e.bodyText?.takeIf { it.isNotBlank() } ?: e.bodyHtml?.let(::stripHtml) ?: e.preview
    return "\n\n" + head.joinToString("\n") + "\n\n" + text
}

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
