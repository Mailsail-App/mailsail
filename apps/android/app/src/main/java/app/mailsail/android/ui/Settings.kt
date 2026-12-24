package app.mailsail.android.ui

import androidx.lifecycle.compose.LifecycleResumeEffect
import android.net.Uri
import android.content.Intent
import android.text.format.Formatter
import androidx.compose.foundation.clickable
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.foundation.verticalScroll
import androidx.compose.material3.AlertDialog
import androidx.compose.material3.Button
import androidx.compose.material3.ButtonDefaults
import androidx.compose.material3.CircularProgressIndicator
import androidx.compose.material3.ExperimentalMaterial3Api
import androidx.compose.material3.HorizontalDivider
import androidx.compose.material3.ListItem
import androidx.compose.material3.ListItemDefaults
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.OutlinedTextField
import androidx.compose.material3.RadioButton
import androidx.compose.material3.Scaffold
import androidx.compose.material3.Surface
import androidx.compose.material3.Switch
import androidx.compose.material3.Text
import androidx.compose.material3.TextButton
import androidx.compose.material3.TopAppBar
import androidx.compose.material3.TopAppBarDefaults
import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.collectAsState
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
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
import androidx.compose.ui.text.input.PasswordVisualTransformation
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp
import androidx.navigation.NavHostController
import app.mailsail.android.MainActivity
import app.mailsail.android.R
import app.mailsail.android.SwipeAction
import app.mailsail.android.core.Account
import app.mailsail.android.core.AccountModel
import app.mailsail.android.core.ApiError
import app.mailsail.android.mailsail
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.launch
import kotlinx.coroutines.withContext

@OptIn(ExperimentalMaterial3Api::class)
@Composable
fun SettingsScreen(account: Account, model: AccountModel, activity: MainActivity, nav: NavHostController) {
    val lock = activity.mailsail.lock
    val lockOn by lock.enabled.collectAsState()
    var confirmSignOut by remember { mutableStateOf(false) }
    var confirmSignOutAll by remember { mutableStateOf(false) }
    val accounts by model.accounts.collectAsState()
    val swipe = activity.mailsail.swipe
    val reminders = activity.mailsail.reminders
    val remindersOn by reminders.enabled.collectAsState()
    var exact by remember { mutableStateOf(reminders.exact) }
    // It is allowed in the system's settings.
    LifecycleResumeEffect(Unit) {
        exact = reminders.exact
        onPauseOrDispose {}
    }
    val swipeLeft by swipe.left.collectAsState()
    val swipeRight by swipe.right.collectAsState()
    // Which direction's picker is open: "left", "right" or none.
    var picking by remember { mutableStateOf<String?>(null) }
    Scaffold(
        containerColor = MaterialTheme.colorScheme.background,
        topBar = {
            TopAppBar(
                title = { Text(stringResource(R.string.settings), fontWeight = FontWeight.SemiBold) },
                colors = TopAppBarDefaults.topAppBarColors(containerColor = MaterialTheme.colorScheme.background),
                navigationIcon = { BackButton(nav) },
            )
        },
    ) { pad ->
        Column(
            modifier = Modifier
                .padding(pad)
                .verticalScroll(rememberScrollState())
                .padding(16.dp),
            verticalArrangement = Arrangement.spacedBy(14.dp),
        ) {
            Surface(
                shape = RoundedCornerShape(22.dp),
                color = MaterialTheme.colorScheme.surfaceContainerLow,
                modifier = Modifier.fillMaxWidth(),
            ) {
                Row(
                    modifier = Modifier.padding(18.dp),
                    verticalAlignment = Alignment.CenterVertically,
                    horizontalArrangement = Arrangement.spacedBy(14.dp),
                ) {
                    GmailAvatar(
                        name = account.user.displayName ?: account.user.email,
                        email = account.user.email,
                        size = 50.dp,
                    )
                    Column(Modifier.weight(1f)) {
                        Text(
                            account.user.displayName?.takeIf { it.isNotBlank() } ?: account.user.email,
                            style = MaterialTheme.typography.titleMedium,
                            fontWeight = FontWeight.SemiBold,
                            maxLines = 1,
                            overflow = TextOverflow.Ellipsis,
                        )
                        Text(
                            account.user.email,
                            style = MaterialTheme.typography.bodySmall,
                            color = MaterialTheme.colorScheme.onSurfaceVariant,
                            maxLines = 1,
                            overflow = TextOverflow.Ellipsis,
                        )
                        Text(
                            account.server.host,
                            style = MaterialTheme.typography.labelSmall,
                            color = MaterialTheme.colorScheme.onSurfaceVariant,
                        )
                    }
                }
            }

            Surface(
                shape = RoundedCornerShape(22.dp),
                color = MaterialTheme.colorScheme.surfaceContainerLow,
                modifier = Modifier.fillMaxWidth(),
            ) {
                Column {
                    ListItem(
                        colors = ListItemDefaults.colors(containerColor = Color.Transparent),
                        headlineContent = { Text(stringResource(R.string.lock_title), fontWeight = FontWeight.Medium) },
                        supportingContent = { Text(stringResource(R.string.lock_hint)) },
                        trailingContent = {
                            Switch(lockOn, { lock.setEnabled(it) }, Modifier.testTag("lockToggle"), enabled = lockOn || activity.canLock)
                        },
                    )
                    HorizontalDivider(color = MaterialTheme.colorScheme.outlineVariant)
                    ListItem(
                        colors = ListItemDefaults.colors(containerColor = Color.Transparent),
                        headlineContent = { Text(stringResource(R.string.reminders_title), fontWeight = FontWeight.Medium) },
                        supportingContent = { Text(stringResource(R.string.reminders_hint)) },
                        trailingContent = { Switch(remindersOn, { reminders.setEnabled(it) }, Modifier.testTag("remindersToggle")) },
                    )
                    if (remindersOn && !exact && android.os.Build.VERSION.SDK_INT >= 31) {
                        TextButton({
                            activity.startActivity(Intent(android.provider.Settings.ACTION_REQUEST_SCHEDULE_EXACT_ALARM, Uri.parse("package:${activity.packageName}")))
                        }, Modifier.padding(horizontal = 4.dp).testTag("exactAlarms")) { Text(stringResource(R.string.reminders_late)) }
                    }
                    HorizontalDivider(color = MaterialTheme.colorScheme.outlineVariant)
                    Text(
                        stringResource(R.string.offline_hint),
                        Modifier.padding(16.dp),
                        style = MaterialTheme.typography.bodySmall,
                        color = MaterialTheme.colorScheme.onSurfaceVariant,
                    )
                }
            }

            Surface(
                shape = RoundedCornerShape(22.dp),
                color = MaterialTheme.colorScheme.surfaceContainerLow,
                modifier = Modifier.fillMaxWidth(),
            ) {
                Column {
                    val pages = listOf(
                        Triple("notices", R.string.notices_title, "openNotices"),
                        Triple("signature", R.string.signature, "openSignature"), Triple("templates", R.string.templates_title, "openTemplates"),
                        Triple("autoreply", R.string.autoreply_title, "openAutoReply"), Triple("blocked", R.string.blocked_title, "openBlocked"),
                        Triple("images", R.string.images_title, "openImages"),
                    )
                    pages.forEachIndexed { i, (route, title, tag) ->
                        if (i > 0) HorizontalDivider(color = MaterialTheme.colorScheme.outlineVariant)
                        ListItem(
                            colors = ListItemDefaults.colors(containerColor = Color.Transparent),
                            headlineContent = { Text(stringResource(title), fontWeight = FontWeight.Medium) },
                            modifier = Modifier.clickable { nav.navigate(route) }.testTag(tag),
                        )
                    }
                }
            }

            Surface(
                shape = RoundedCornerShape(22.dp),
                color = MaterialTheme.colorScheme.surfaceContainerLow,
                modifier = Modifier.fillMaxWidth(),
            ) {
                Column {
                    Text(
                        stringResource(R.string.swipe_title),
                        Modifier.padding(start = 16.dp, end = 16.dp, top = 16.dp),
                        style = MaterialTheme.typography.titleSmall,
                        fontWeight = FontWeight.SemiBold,
                    )
                    ListItem(
                        colors = ListItemDefaults.colors(containerColor = Color.Transparent),
                        headlineContent = { Text(stringResource(R.string.swipe_left), fontWeight = FontWeight.Medium) },
                        supportingContent = { Text(stringResource(swipeLabel(swipeLeft))) },
                        modifier = Modifier.clickable { picking = "left" }.testTag("swipeLeft"),
                    )
                    HorizontalDivider(color = MaterialTheme.colorScheme.outlineVariant)
                    ListItem(
                        colors = ListItemDefaults.colors(containerColor = Color.Transparent),
                        headlineContent = { Text(stringResource(R.string.swipe_right), fontWeight = FontWeight.Medium) },
                        supportingContent = { Text(stringResource(swipeLabel(swipeRight))) },
                        modifier = Modifier.clickable { picking = "right" }.testTag("swipeRight"),
                    )
                }
            }

            StorageCard(model)

            Surface(
                shape = RoundedCornerShape(22.dp),
                color = MaterialTheme.colorScheme.surfaceContainerLow,
                modifier = Modifier.fillMaxWidth(),
            ) {
                Column(Modifier.padding(vertical = 4.dp)) {
                    TextButton(
                        { confirmSignOut = true },
                        Modifier.fillMaxWidth().padding(horizontal = 8.dp).testTag("signOut"),
                    ) {
                        Text(stringResource(R.string.sign_out_device), Modifier.fillMaxWidth())
                    }
                    if (accounts.size > 1) {
                        HorizontalDivider(color = MaterialTheme.colorScheme.outlineVariant)
                        TextButton(
                            { confirmSignOutAll = true },
                            Modifier.fillMaxWidth().padding(horizontal = 8.dp).testTag("signOutAll"),
                        ) {
                            Text(stringResource(R.string.sign_out_all), Modifier.fillMaxWidth())
                        }
                    }
                    HorizontalDivider(color = MaterialTheme.colorScheme.outlineVariant)
                    TextButton(
                        { nav.navigate("delete") },
                        Modifier.fillMaxWidth().padding(horizontal = 8.dp).testTag("deleteAccount"),
                        colors = ButtonDefaults.textButtonColors(contentColor = MaterialTheme.colorScheme.error),
                    ) {
                        Text(stringResource(R.string.delete_account), Modifier.fillMaxWidth())
                    }
                }
            }
        }
    }
    picking?.let { side ->
        val current = if (side == "left") swipeLeft else swipeRight
        AlertDialog(
            onDismissRequest = { picking = null },
            title = { Text(stringResource(if (side == "left") R.string.swipe_left else R.string.swipe_right)) },
            text = {
                Column {
                    SwipeAction.entries.forEach { action ->
                        Row(
                            Modifier
                                .fillMaxWidth()
                                .clickable {
                                    if (side == "left") swipe.setLeft(action) else swipe.setRight(action)
                                    picking = null
                                }
                                .padding(vertical = 4.dp)
                                .testTag("swipe_${action.name}"),
                            verticalAlignment = Alignment.CenterVertically,
                        ) {
                            RadioButton(selected = action == current, onClick = null)
                            Text(stringResource(swipeLabel(action)), Modifier.padding(start = 12.dp))
                        }
                    }
                }
            },
            confirmButton = {},
            dismissButton = { TextButton({ picking = null }) { Text(stringResource(R.string.cancel)) } },
        )
    }
    if (confirmSignOutAll) {
        AlertDialog(
            onDismissRequest = { confirmSignOutAll = false },
            title = { Text(stringResource(R.string.sign_out_all_q)) },
            text = { Text(stringResource(R.string.sign_out_all_hint)) },
            confirmButton = {
                TextButton({ confirmSignOutAll = false; model.scope.launch { model.signOutAll() } }, Modifier.testTag("confirmSignOutAll")) {
                    Text(stringResource(R.string.sign_out_all))
                }
            },
            dismissButton = { TextButton({ confirmSignOutAll = false }) { Text(stringResource(R.string.cancel)) } },
        )
    }
    if (confirmSignOut) {
        AlertDialog(
            onDismissRequest = { confirmSignOut = false },
            title = { Text(stringResource(R.string.sign_out_q)) },
            text = { Text(if (accounts.size > 1) stringResource(R.string.sign_out_one_hint, account.user.email) else stringResource(R.string.sign_out_hint)) },
            confirmButton = {
                TextButton({ confirmSignOut = false; model.scope.launch { model.signOut() } }, Modifier.testTag("confirmSignOut")) {
                    Text(stringResource(R.string.sign_out))
                }
            },
            dismissButton = { TextButton({ confirmSignOut = false }) { Text(stringResource(R.string.cancel)) } },
        )
    }
}

/** How much mail is stored on this device, and a way to erase it. */
@Composable
private fun StorageCard(model: AccountModel) {
    val context = LocalContext.current
    var size by remember { mutableStateOf<Long?>(null) }
    var confirm by remember { mutableStateOf(false) }
    // Goes on when Settings is left; the button stays off meanwhile.
    val clearing by model.clearing.collectAsState()
    LaunchedEffect(clearing) { size = model.cacheSize() + withContext(Dispatchers.IO) { OpenedFiles.size(context) } }
    Surface(
        shape = RoundedCornerShape(22.dp),
        color = MaterialTheme.colorScheme.surfaceContainerLow,
        modifier = Modifier.fillMaxWidth(),
    ) {
        Column {
            ListItem(
                colors = ListItemDefaults.colors(containerColor = Color.Transparent),
                headlineContent = { Text(stringResource(R.string.cache_title), fontWeight = FontWeight.Medium) },
                trailingContent = {
                    if (clearing) CircularProgressIndicator(Modifier.size(20.dp), strokeWidth = 2.dp)
                    else Text(size?.let { Formatter.formatShortFileSize(context, it) } ?: "", Modifier.testTag("cacheSize"), style = MaterialTheme.typography.bodyMedium)
                },
            )
            HorizontalDivider(color = MaterialTheme.colorScheme.outlineVariant)
            TextButton(
                { confirm = true }, Modifier.fillMaxWidth().padding(horizontal = 8.dp, vertical = 4.dp).testTag("clearCache"), enabled = !clearing,
                colors = ButtonDefaults.textButtonColors(contentColor = MaterialTheme.colorScheme.error),
            ) {
                Text(stringResource(R.string.cache_clear), Modifier.fillMaxWidth())
            }
        }
    }
    if (confirm) {
        AlertDialog(
            onDismissRequest = { confirm = false },
            title = { Text(stringResource(R.string.cache_clear_q)) },
            text = { Text(stringResource(R.string.cache_clear_hint)) },
            confirmButton = {
                TextButton({
                    confirm = false
                    model.scope.launch {
                        OpenedFiles.clear(context)
                        model.clearCache()
                    }
                }, Modifier.testTag("confirmClearCache")) { Text(stringResource(R.string.cache_clear), color = MaterialTheme.colorScheme.error) }
            },
            dismissButton = { TextButton({ confirm = false }) { Text(stringResource(R.string.cancel)) } },
        )
    }
}

/** The store-required in-app account deletion: asks for the password, then confirms. */
@OptIn(ExperimentalMaterial3Api::class)
@Composable
fun DeleteAccountScreen(model: AccountModel, nav: NavHostController) {
    var password by remember { mutableStateOf("") }
    var confirm by remember { mutableStateOf(false) }
    var busy by remember { mutableStateOf(false) }
    var error by remember { mutableStateOf<String?>(null) }
    val scope = rememberCoroutineScope()
    Scaffold(
        containerColor = MaterialTheme.colorScheme.background,
        topBar = {
            TopAppBar(
                title = { Text(stringResource(R.string.delete_account), fontWeight = FontWeight.SemiBold) },
                colors = TopAppBarDefaults.topAppBarColors(containerColor = MaterialTheme.colorScheme.background),
                navigationIcon = { BackButton(nav) },
            )
        },
    ) { pad ->
        Column(Modifier.padding(pad).padding(16.dp).verticalScroll(rememberScrollState())) {
            Text(stringResource(R.string.delete_explain))
            Text(stringResource(R.string.delete_owner), Modifier.padding(top = 12.dp), style = MaterialTheme.typography.bodySmall, color = MaterialTheme.colorScheme.onSurfaceVariant)
            OutlinedTextField(
                password, { password = it }, Modifier.fillMaxWidth().padding(top = 16.dp).testTag("deletePassword"),
                shape = RoundedCornerShape(14.dp),
                label = { Text(stringResource(R.string.password)) }, singleLine = true, visualTransformation = PasswordVisualTransformation(),
            )
            Button(
                { confirm = true }, Modifier.fillMaxWidth().padding(top = 16.dp).height(48.dp).testTag("deleteButton"),
                shape = CircleShape,
                enabled = password.isNotEmpty() && !busy,
                colors = ButtonDefaults.buttonColors(containerColor = MaterialTheme.colorScheme.error),
            ) { Text(stringResource(R.string.delete_account)) }
            error?.let { Text(it, Modifier.padding(top = 12.dp).testTag("deleteError"), color = MaterialTheme.colorScheme.error) }
        }
    }
    if (confirm) {
        AlertDialog(
            onDismissRequest = { confirm = false },
            title = { Text(stringResource(R.string.delete_q)) },
            text = { Text(stringResource(R.string.delete_explain)) },
            confirmButton = {
                TextButton({
                    confirm = false
                    busy = true
                    error = null
                    scope.launch {
                        try {
                            model.deleteAccount(password)
                        } catch (e: ApiError) {
                            error = e.message
                        } catch (e: Exception) {
                            model.handle(e)
                            error = e.message
                        } finally {
                            busy = false
                        }
                    }
                }, Modifier.testTag("confirmDelete")) { Text(stringResource(R.string.delete_confirm), color = MaterialTheme.colorScheme.error) }
            },
            dismissButton = { TextButton({ confirm = false }) { Text(stringResource(R.string.cancel)) } },
        )
    }
}

private fun swipeLabel(action: SwipeAction) = when (action) {
    SwipeAction.ARCHIVE -> R.string.swipe_archive
    SwipeAction.TRASH -> R.string.swipe_trash
    SwipeAction.READ_UNREAD -> R.string.swipe_read_unread
    SwipeAction.STAR -> R.string.swipe_star
    SwipeAction.NONE -> R.string.swipe_none
}
