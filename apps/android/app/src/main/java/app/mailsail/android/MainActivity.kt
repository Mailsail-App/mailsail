package app.mailsail.android

import android.Manifest
import android.content.Intent
import android.content.pm.PackageManager
import android.os.Bundle
import androidx.activity.compose.setContent
import androidx.activity.enableEdgeToEdge
import androidx.activity.result.contract.ActivityResultContracts
import androidx.biometric.BiometricManager
import androidx.biometric.BiometricManager.Authenticators.BIOMETRIC_WEAK
import androidx.biometric.BiometricManager.Authenticators.DEVICE_CREDENTIAL
import androidx.biometric.BiometricPrompt
import androidx.core.content.ContextCompat
import androidx.fragment.app.FragmentActivity
import androidx.lifecycle.lifecycleScope
import app.mailsail.android.core.AccountModel
import app.mailsail.android.core.PairingLink
import app.mailsail.android.ui.MailsailTheme
import app.mailsail.android.ui.Root
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.flow.filterNotNull
import kotlinx.coroutines.launch

class MainActivity : FragmentActivity() {
    /** A mailsail://pair link waiting for the user to confirm. */
    val pendingPairing = MutableStateFlow<PairingLink?>(null)

    /** Signing in to one more account, over the mail screen. */
    val addingAccount = MutableStateFlow(false)

    /** A message to open, from a notification, once its account is shown and synced. */
    val openEmail = MutableStateFlow<String?>(null)

    /** The mail of a tapped notification while it is downloaded. */
    data class Opening(val emailId: String, val mailbox: String?, val failure: AccountModel.OpenResult? = null)
    val opening = MutableStateFlow<Opening?>(null)

    /** An event to open in the calendar, from its reminder. */
    data class EventLink(val login: String, val event: String)
    val openEvent = MutableStateFlow<EventLink?>(null)

    /** What another app shared, waiting for compose to open. */
    val shared = MutableStateFlow<Shared?>(null)

    /** The share compose is opening with. */
    private var composing: Shared? = null
    fun composeShared() { composing = shared.value; shared.value = null }
    fun takeShared() = composing.also { composing = null }

    private val askNotifications = registerForActivityResult(ActivityResultContracts.RequestPermission()) {}

    override fun onCreate(savedInstanceState: Bundle?) {
        super.onCreate(savedInstanceState)
        enableEdgeToEdge()
        // A share is taken once: not again when the screen is made anew, or opened from the recent apps.
        if (savedInstanceState == null && intent.flags and Intent.FLAG_ACTIVITY_LAUNCHED_FROM_HISTORY == 0) shared.value = Shared.from(this, intent)
        handle(intent)
        setContent { MailsailTheme { Root(this) } }
        // Ask for notifications once someone has signed in.
        lifecycleScope.launch {
            mailsail.model.account.filterNotNull().collect {
                if (ContextCompat.checkSelfPermission(this@MainActivity, Manifest.permission.POST_NOTIFICATIONS) != PackageManager.PERMISSION_GRANTED) {
                    askNotifications.launch(Manifest.permission.POST_NOTIFICATIONS)
                }
            }
        }
    }

    override fun onNewIntent(intent: Intent) {
        super.onNewIntent(intent)
        Shared.from(this, intent)?.let { shared.value = it }
        handle(intent)
    }

    private fun handle(intent: Intent?) {
        intent?.data?.toString()?.let(PairingLink::parse)?.let { pendingPairing.value = it }
        intent?.getStringExtra(EXTRA_EVENT)?.let { event ->
            val login = intent.getStringExtra(EXTRA_LOGIN) ?: return
            intent.removeExtra(EXTRA_EVENT)
            // Signed out meanwhile: there is nothing to show.
            if (mailsail.model.accounts.value.none { it.id == login }) return
            if (mailsail.model.account.value?.id != login) mailsail.model.selectAccount(login)
            opening.value = null
            openEvent.value = EventLink(login, event)
            return
        }
        val email = intent?.getStringExtra(EXTRA_EMAIL) ?: return
        val mailbox = intent.getStringExtra(EXTRA_ACCOUNT)
        intent.removeExtra(EXTRA_EMAIL)
        open(Opening(email, mailbox))
    }

    /** Shows the mail of a tapped notification: a loading screen at once, then the mail when it is here. */
    fun open(mail: Opening) {
        val model = mailsail.model
        lifecycleScope.launch {
            // Mail already on the device opens without a loading screen.
            val waits = model.owner(mail.emailId, null) == null
            opening.value = if (waits) mail else null
            val result = model.prepareToOpen(mail.emailId, mail.mailbox)
            // Closed, or another notification was tapped meanwhile.
            if (waits && opening.value !== mail) return@launch
            if (result == AccountModel.OpenResult.READY) openEmail.value = mail.emailId else opening.value = mail.copy(failure = result)
            model.scope.launch { model.refreshAll() }
        }
    }

    val canLock get() = BiometricManager.from(this).canAuthenticate(BIOMETRIC_WEAK or DEVICE_CREDENTIAL) == BiometricManager.BIOMETRIC_SUCCESS

    fun unlock() {
        val lock = mailsail.lock
        if (!lock.enabled.value || !canLock) {
            lock.unlocked()
            return
        }
        val prompt = BiometricPrompt(this, ContextCompat.getMainExecutor(this), object : BiometricPrompt.AuthenticationCallback() {
            override fun onAuthenticationSucceeded(result: BiometricPrompt.AuthenticationResult) = lock.unlocked()
        })
        prompt.authenticate(
            BiometricPrompt.PromptInfo.Builder()
                .setTitle(getString(R.string.unlock_title))
                .setAllowedAuthenticators(BIOMETRIC_WEAK or DEVICE_CREDENTIAL)
                .build(),
        )
    }

    companion object {
        const val EXTRA_EMAIL = "app.mailsail.android.EMAIL"
        /** An event's id, and the signed-in account it belongs to. */
        const val EXTRA_EVENT = "app.mailsail.android.EVENT"
        const val EXTRA_LOGIN = "app.mailsail.android.LOGIN"
        /** The JMAP account (mailbox) the mail is in. */
        const val EXTRA_ACCOUNT = "app.mailsail.android.ACCOUNT"
    }
}
