package app.mailsail.android.ui

import androidx.activity.compose.BackHandler
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.safeDrawingPadding
import androidx.compose.foundation.layout.size
import androidx.compose.material.icons.Icons
import androidx.compose.material.icons.automirrored.filled.ArrowBack
import androidx.compose.material.icons.filled.Lock
import androidx.compose.material3.AlertDialog
import androidx.compose.material3.Button
import androidx.compose.material3.CircularProgressIndicator
import androidx.compose.material3.Icon
import androidx.compose.material3.IconButton
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.Surface
import androidx.compose.material3.Text
import androidx.compose.material3.TextButton
import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.collectAsState
import androidx.compose.runtime.getValue
import androidx.compose.runtime.key
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.rememberCoroutineScope
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.res.stringResource
import androidx.compose.ui.text.style.TextAlign
import androidx.compose.ui.unit.dp
import app.mailsail.android.MainActivity
import app.mailsail.android.R
import app.mailsail.android.core.AccountModel
import app.mailsail.android.mailsail
import kotlinx.coroutines.launch

@Composable
fun Root(activity: MainActivity) {
    val app = activity.mailsail
    val account by app.model.account.collectAsState()
    val locked by app.lock.locked.collectAsState()
    val pairing by activity.pendingPairing.collectAsState()
    val adding by activity.addingAccount.collectAsState()
    val opening by activity.opening.collectAsState()
    var pairError by remember { mutableStateOf<String?>(null) }
    val scope = rememberCoroutineScope()

    Surface(Modifier.fillMaxSize(), color = MaterialTheme.colorScheme.background) {
        val a = account
        when {
            a != null && locked -> LockScreen { activity.unlock() }
            a == null -> OnboardingScreen(app.model, activity)
            adding -> OnboardingScreen(app.model, activity, onCancel = { activity.addingAccount.value = false })
            // A fresh screen per account, so its mailbox, list and navigation start over.
            else -> {
                key(a.id) { MailScreen(a, app.model, activity) }
                opening?.let { o -> OpeningScreen(o, retry = { activity.open(o.copy(failure = null)) }, close = { activity.opening.value = null }) }
            }
        }
    }

    // Signed in (a new account, or the same one again): the add-account screen is done.
    LaunchedEffect(account) { activity.addingAccount.value = false }

    // A pairing link (QR code or mailsail://pair): confirm first, then sign in with the code, beside any accounts already here.
    pairing?.let { link ->
        AlertDialog(
            onDismissRequest = { activity.pendingPairing.value = null },
            title = { Text(stringResource(R.string.pair_title)) },
            text = {
                Text(
                    if (account != null) stringResource(R.string.pair_adds, link.server.host)
                    else link.server.host,
                )
            },
            confirmButton = {
                TextButton(modifier = Modifier.testTag("confirmPair"), onClick = {
                    activity.pendingPairing.value = null
                    scope.launch {
                        try {
                            app.model.pair(link)
                        } catch (e: Exception) {
                            pairError = e.message
                        }
                    }
                }) { Text(stringResource(R.string.sign_in)) }
            },
            dismissButton = { TextButton(onClick = { activity.pendingPairing.value = null }) { Text(stringResource(R.string.cancel)) } },
        )
    }
    pairError?.let {
        AlertDialog(
            onDismissRequest = { pairError = null },
            title = { Text(stringResource(R.string.could_not_sign_in)) },
            text = { Text(it) },
            confirmButton = { TextButton(onClick = { pairError = null }) { Text(stringResource(R.string.ok)) } },
        )
    }
}

/** The message screen before there is a message: a tapped notification shows this at once. */
@Composable
private fun OpeningScreen(opening: MainActivity.Opening, retry: () -> Unit, close: () -> Unit) {
    BackHandler(onBack = close)
    Surface(Modifier.fillMaxSize().testTag("opening"), color = MaterialTheme.colorScheme.background) {
        Box(Modifier.fillMaxSize().safeDrawingPadding()) {
            IconButton(close, Modifier.padding(4.dp)) { Icon(Icons.AutoMirrored.Filled.ArrowBack, stringResource(R.string.back)) }
            val failure = opening.failure
            if (failure == null) {
                CircularProgressIndicator(Modifier.align(Alignment.Center))
            } else {
                Column(Modifier.align(Alignment.Center).padding(32.dp), horizontalAlignment = Alignment.CenterHorizontally) {
                    val gone = failure == AccountModel.OpenResult.NOT_FOUND
                    Text(stringResource(if (gone) R.string.open_gone else R.string.open_failed), textAlign = TextAlign.Center, color = MaterialTheme.colorScheme.onSurfaceVariant)
                    if (!gone) {
                        Spacer(Modifier.height(16.dp))
                        Button(retry, Modifier.testTag("retryOpening")) { Text(stringResource(R.string.try_again)) }
                    }
                }
            }
        }
    }
}

@Composable
fun LockScreen(unlock: () -> Unit) {
    LaunchedEffect(Unit) { unlock() }
    Column(
        Modifier.fillMaxSize().padding(32.dp),
        verticalArrangement = Arrangement.Center,
        horizontalAlignment = Alignment.CenterHorizontally,
    ) {
        Icon(Icons.Default.Lock, null, Modifier.size(48.dp), tint = MaterialTheme.colorScheme.primary)
        Spacer(Modifier.height(16.dp))
        Text(stringResource(R.string.locked), style = MaterialTheme.typography.titleLarge)
        Spacer(Modifier.height(24.dp))
        Button(onClick = unlock, modifier = Modifier.testTag("unlock")) { Text(stringResource(R.string.unlock)) }
    }
}
