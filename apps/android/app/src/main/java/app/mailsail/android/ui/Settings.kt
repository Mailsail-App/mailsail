package app.mailsail.android.ui

import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.verticalScroll
import androidx.compose.material3.AlertDialog
import androidx.compose.material3.Button
import androidx.compose.material3.ButtonDefaults
import androidx.compose.material3.ExperimentalMaterial3Api
import androidx.compose.material3.HorizontalDivider
import androidx.compose.material3.ListItem
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.OutlinedTextField
import androidx.compose.material3.Scaffold
import androidx.compose.material3.Switch
import androidx.compose.material3.Text
import androidx.compose.material3.TextButton
import androidx.compose.material3.TopAppBar
import androidx.compose.runtime.Composable
import androidx.compose.runtime.collectAsState
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.rememberCoroutineScope
import androidx.compose.runtime.setValue
import androidx.compose.ui.Modifier
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.res.stringResource
import androidx.compose.ui.text.input.PasswordVisualTransformation
import androidx.compose.ui.unit.dp
import androidx.navigation.NavHostController
import app.mailsail.android.MainActivity
import app.mailsail.android.R
import app.mailsail.android.core.Account
import app.mailsail.android.core.AccountModel
import app.mailsail.android.core.ApiError
import app.mailsail.android.mailsail
import kotlinx.coroutines.launch

@OptIn(ExperimentalMaterial3Api::class)
@Composable
fun SettingsScreen(account: Account, model: AccountModel, activity: MainActivity, nav: NavHostController) {
    val lock = activity.mailsail.lock
    val lockOn by lock.enabled.collectAsState()
    var confirmSignOut by remember { mutableStateOf(false) }
    Scaffold(topBar = { TopAppBar(title = { Text(stringResource(R.string.settings)) }, navigationIcon = { BackButton(nav) }) }) { pad ->
        Column(Modifier.padding(pad).verticalScroll(rememberScrollState())) {
            SectionTitle(R.string.account)
            ListItem(headlineContent = { Text(account.user.email) }, supportingContent = { Text(account.user.displayName ?: "") })
            ListItem(headlineContent = { Text(stringResource(R.string.server)) }, supportingContent = { Text(account.server.host) })
            HorizontalDivider()
            ListItem(
                headlineContent = { Text(stringResource(R.string.lock_title)) },
                supportingContent = { Text(stringResource(R.string.lock_hint)) },
                trailingContent = {
                    Switch(lockOn, { lock.setEnabled(it) }, Modifier.testTag("lockToggle"), enabled = lockOn || activity.canLock)
                },
            )
            Text(
                stringResource(R.string.offline_hint),
                Modifier.padding(16.dp),
                style = MaterialTheme.typography.bodySmall,
                color = MaterialTheme.colorScheme.onSurfaceVariant,
            )
            HorizontalDivider()
            TextButton({ confirmSignOut = true }, Modifier.padding(horizontal = 8.dp).testTag("signOut")) { Text(stringResource(R.string.sign_out_device)) }
            TextButton(
                { nav.navigate("delete") },
                Modifier.padding(horizontal = 8.dp).testTag("deleteAccount"),
                colors = ButtonDefaults.textButtonColors(contentColor = MaterialTheme.colorScheme.error),
            ) { Text(stringResource(R.string.delete_account)) }
        }
    }
    if (confirmSignOut) {
        AlertDialog(
            onDismissRequest = { confirmSignOut = false },
            title = { Text(stringResource(R.string.sign_out_q)) },
            text = { Text(stringResource(R.string.sign_out_hint)) },
            confirmButton = {
                TextButton({ confirmSignOut = false; model.scope.launch { model.signOut() } }, Modifier.testTag("confirmSignOut")) {
                    Text(stringResource(R.string.sign_out))
                }
            },
            dismissButton = { TextButton({ confirmSignOut = false }) { Text(stringResource(R.string.cancel)) } },
        )
    }
}

@Composable
private fun SectionTitle(res: Int) {
    Text(stringResource(res), Modifier.padding(start = 16.dp, top = 16.dp), style = MaterialTheme.typography.labelLarge, color = MaterialTheme.colorScheme.primary)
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
    Scaffold(topBar = { TopAppBar(title = { Text(stringResource(R.string.delete_account)) }, navigationIcon = { BackButton(nav) }) }) { pad ->
        Column(Modifier.padding(pad).padding(16.dp).verticalScroll(rememberScrollState())) {
            Text(stringResource(R.string.delete_explain))
            Text(stringResource(R.string.delete_owner), Modifier.padding(top = 12.dp), style = MaterialTheme.typography.bodySmall, color = MaterialTheme.colorScheme.onSurfaceVariant)
            OutlinedTextField(
                password, { password = it }, Modifier.fillMaxWidth().padding(top = 16.dp).testTag("deletePassword"),
                label = { Text(stringResource(R.string.password)) }, singleLine = true, visualTransformation = PasswordVisualTransformation(),
            )
            Button(
                { confirm = true }, Modifier.fillMaxWidth().padding(top = 16.dp).testTag("deleteButton"),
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
