package app.mailsail.android.core

import android.content.Context
import android.net.ConnectivityManager
import android.net.Network
import android.util.Log
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.Job
import kotlinx.coroutines.SupervisorJob
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.flow.StateFlow
import kotlinx.coroutines.flow.asStateFlow
import kotlinx.coroutines.launch
import okhttp3.HttpUrl
import okhttp3.HttpUrl.Companion.toHttpUrl
import okhttp3.OkHttpClient
import java.io.File
import java.io.IOException
import java.util.Base64

/** One signed-in account and everything the UI needs from it. */
class Account(
    val server: HttpUrl,
    val user: User,
    val api: MobileApi,
    val db: MailDb,
    val sync: Sync,
    /** Loads the sender pictures of this account's mail. */
    val avatars: AvatarLoader = AvatarLoader { null },
) {
    val mail get() = db.mail()
}

/** The app's state: signed out, or signed in to one server. */
class AccountModel(
    private val context: Context,
    var device: DeviceInput,
    private val secrets: SecretStore,
    private val directory: File,
    private val http: OkHttpClient = defaultHttp,
) {
    enum class SignedOutReason {
        /** Signed out from another device, or the account was deleted. */
        REVOKED,
        SIGNED_OUT,
        DELETED,
    }

    private val tag = "Mailsail"
    /** Off the main thread: parsing and storing mail must not hold up drawing. */
    val scope = CoroutineScope(SupervisorJob() + Dispatchers.Default)

    private val _account = MutableStateFlow<Account?>(null)
    val account: StateFlow<Account?> = _account.asStateFlow()
    private val _signedOutReason = MutableStateFlow<SignedOutReason?>(null)
    val signedOutReason = _signedOutReason.asStateFlow()

    /** The first sync of the inbox is under way. */
    val syncing = MutableStateFlow(false)

    /** Mail from the last 30 days is still being fetched for offline use. */
    val backfilling = MutableStateFlow(false)
    val online = MutableStateFlow(true)
    val lastError = MutableStateFlow<String?>(null)

    private var backfillJob: Job? = null

    /** The FCM token, once Firebase hands one out; registered after every sign-in. */
    var pushToken: String? = null
        set(value) {
            field = value
            if (value != null) scope.launch { registerPush() }
        }

    private val storeFile get() = File(directory, "mail.db")

    init {
        restore()
        context.getSystemService(ConnectivityManager::class.java)?.registerDefaultNetworkCallback(object : ConnectivityManager.NetworkCallback() {
            override fun onAvailable(network: Network) { scope.launch { networkChanged(true) } }
            override fun onLost(network: Network) { scope.launch { networkChanged(false) } }
        })
    }

    private fun restore() {
        val server = secrets.string(Keys.SERVER) ?: return
        val token = secrets.string(Keys.DEVICE_KEY) ?: return
        val jmap = secrets.string(Keys.JMAP_URL) ?: return
        val user = secrets.string(Keys.USER)?.let { runCatching { plainJson.decodeFromString(User.serializer(), it) }.getOrNull() } ?: return
        try {
            open(server.toHttpUrl(), token, jmap, user)
        } catch (e: Exception) {
            Log.e(tag, "cannot open the store: ${e.javaClass.simpleName}")
            wipeLocal()
        }
    }

    private fun open(server: HttpUrl, token: String, jmapUrl: String, user: User) {
        directory.mkdirs()
        val db = MailDb.open(context, storeFile, secrets.secret(Keys.STORE_KEY))
        val client = JmapClient(jmapUrl, token, http)
        _account.value = Account(server, user, MobileApi(server, token, http), db, Sync(client, db), AvatarLoader { client.avatar(it) })
    }

    // Signing in

    suspend fun info(server: HttpUrl): ServerInfo = MobileApi(server, http = http).info()

    suspend fun signIn(server: HttpUrl, email: String, password: String, totpCode: String?) {
        finishSignIn(server, MobileApi(server, http = http).login(email, password, totpCode, device))
    }

    suspend fun pair(link: PairingLink) {
        finishSignIn(link.server, MobileApi(link.server, http = http).pair(link.code, device))
    }

    private fun finishSignIn(server: HttpUrl, s: SignIn) {
        wipeLocal()
        secrets.setString(Keys.SERVER, server.toString())
        secrets.setString(Keys.DEVICE_KEY, s.token)
        secrets.setString(Keys.JMAP_URL, s.jmapUrl)
        secrets.setString(Keys.USER, plainJson.encodeToString(User.serializer(), s.user))
        open(server, s.token, s.jmapUrl, s.user)
        _signedOutReason.value = null
        scope.launch {
            refresh()
            registerPush()
        }
    }

    // Signing out

    /** Signs this device out on the server and wipes it. */
    suspend fun signOut() {
        account.value?.let { runCatching { it.api.signOut() } }
        wipe(SignedOutReason.SIGNED_OUT)
    }

    /** Deletes the user's account on the server, then wipes the device. */
    suspend fun deleteAccount(password: String) {
        val a = account.value ?: return
        a.api.deleteAccount(password)
        wipe(SignedOutReason.DELETED)
    }

    /** Forgets the account and every message on this device. */
    fun wipe(reason: SignedOutReason) {
        wipeLocal()
        _signedOutReason.value = reason
    }

    private fun wipeLocal() {
        backfillJob?.cancel()
        backfillJob = null
        _account.value?.db?.close()
        _account.value = null
        secrets.wipe()
        MailDb.delete(storeFile)
        lastError.value = null
    }

    /** Back to a fresh install (UI tests). */
    fun reset() {
        wipeLocal()
        _signedOutReason.value = null
    }

    /** Every failure goes through here: a revoked device wipes itself. */
    fun handle(e: Throwable) {
        // The kind of failure only: messages can carry server text.
        if (e !is kotlinx.coroutines.CancellationException) Log.w(tag, "request failed: ${e.javaClass.simpleName}")
        when {
            e is ApiError && e.isSignedOut -> {
                Log.i(tag, "device signed out by the server; wiping")
                wipe(SignedOutReason.REVOKED)
            }
            e is IOException -> online.value = false
            e is kotlinx.coroutines.CancellationException -> throw e
            else -> lastError.value = e.message
        }
    }

    // Sync

    /** Syncs, sends the outbox, and fills in the last 30 days. */
    suspend fun refresh() {
        val a = account.value ?: return
        syncing.value = true
        try {
            a.sync.sync()
            online.value = true
            // Labels come from the REST API; mail still works without them.
            runCatching { a.sync.refreshLabels(a.api) }.onFailure { if (it is kotlinx.coroutines.CancellationException) throw it }
            lastError.value = null
            a.sync.flushOutbox()
        } catch (e: Throwable) {
            handle(e)
            return
        } finally {
            syncing.value = false
        }
        if (backfillJob == null) {
            backfillJob = scope.launch {
                backfilling.value = true
                try {
                    a.sync.backfill()
                } catch (e: Throwable) {
                    if (e !is kotlinx.coroutines.CancellationException) handle(e)
                } finally {
                    backfilling.value = false
                    backfillJob = null
                }
            }
        }
    }

    private fun networkChanged(up: Boolean) {
        val wasOffline = !online.value
        online.value = up
        if (up && wasOffline) scope.launch { refresh() }
    }

    /** Runs an action against the server, sending failures through [handle]. */
    fun act(block: suspend (Account) -> Unit) {
        val a = account.value ?: return
        scope.launch {
            try {
                block(a)
            } catch (e: Throwable) {
                handle(e)
            }
        }
    }

    // Sending

    /** Puts a message in the outbox and sends it if the network allows. */
    suspend fun send(accountId: String, to: List<Address>, cc: List<Address>, subject: String, body: String, inReplyTo: String? = null) {
        val a = account.value ?: return
        a.sync.enqueue(accountId, to, cc, subject, body, inReplyTo)
        try {
            a.sync.flushOutbox()
        } catch (e: Throwable) {
            handle(e)
        }
    }

    // Push

    /** Registers this device for new-mail pushes through the server's first relay. */
    suspend fun registerPush() {
        val a = account.value ?: return
        val token = pushToken ?: return
        try {
            val relay = a.api.info().pushRelays.firstOrNull()?.toHttpUrl() ?: return
            val reg = RelayClient(relay, http).register("android", token, "production")
            val pub = PushCrypto.publicKey(secrets.pushKey())
            a.api.registerPush(PushRegistration(reg.platform, reg.handle, relay.toString(), Base64.getEncoder().encodeToString(pub), "production"))
        } catch (e: Throwable) {
            handle(e)
        }
    }
}
