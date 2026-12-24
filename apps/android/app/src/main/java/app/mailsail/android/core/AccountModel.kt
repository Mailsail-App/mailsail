package app.mailsail.android.core

import android.content.Context
import android.net.ConnectivityManager
import android.net.Network
import android.util.Log
import java.io.File
import java.io.IOException
import java.util.Base64
import java.util.UUID
import kotlin.coroutines.AbstractCoroutineContextElement
import kotlin.coroutines.CoroutineContext
import kotlin.coroutines.EmptyCoroutineContext
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.ExperimentalCoroutinesApi
import kotlinx.coroutines.Job
import kotlinx.coroutines.SupervisorJob
import kotlinx.coroutines.cancelAndJoin
import kotlinx.coroutines.currentCoroutineContext
import kotlinx.coroutines.flow.Flow
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.flow.update
import kotlinx.coroutines.flow.SharingStarted
import kotlinx.coroutines.flow.StateFlow
import kotlinx.coroutines.flow.asStateFlow
import kotlinx.coroutines.flow.catch
import kotlinx.coroutines.flow.combine
import kotlinx.coroutines.flow.distinctUntilChanged
import kotlinx.coroutines.flow.flatMapLatest
import kotlinx.coroutines.flow.flowOf
import kotlinx.coroutines.flow.stateIn
import kotlinx.coroutines.launch
import kotlinx.coroutines.withContext
import kotlinx.serialization.Serializable
import kotlinx.serialization.builtins.ListSerializer
import okhttp3.HttpUrl
import okhttp3.HttpUrl.Companion.toHttpUrl
import okhttp3.OkHttpClient

/** One signed-in account and everything the UI needs from it. */
class Account(
    /** This device's own id for the sign-in; "default" for the one made before several were possible. */
    val id: String,
    val server: HttpUrl,
    val user: User,
    val api: MobileApi,
    val db: MailDb,
    val sync: Sync,
    /** Loads the sender pictures of this account's mail. */
    val avatars: AvatarLoader = AvatarLoader { null },
    internal val jmapUrl: String = "",
    /** Its store and keys still use the single-account names. */
    internal val legacyStore: Boolean = false,
) {
    val mail get() = db.mail()
}

/**
 * Unread mail in this account's inboxes: its part of the count on the app
 * icon, and the number beside it in the account switcher. 0 once its store
 * is closed, as it is when the account goes.
 */
fun Account.inboxUnread(): Flow<Int> =
    runCatching { mail.inboxUnread() }.getOrElse { flowOf(0) }.catch { emit(0) }

@Serializable
private data class StoredAccount(val id: String, val server: String, val jmapUrl: String, val user: User, val legacyStore: Boolean)

/** The app's state: signed out, or signed in to one or more accounts, one of them shown. */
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

    companion object {
        /** How long sending can be undone. */
        const val UNDO_SEND_SECONDS = 10
    }

    private val tag = "Mailsail"
    /** Off the main thread: parsing and storing mail must not hold up drawing. */
    val scope = CoroutineScope(SupervisorJob() + Dispatchers.Default)

    private val _accounts = MutableStateFlow<List<Account>>(emptyList())
    /** Every signed-in account, in the order they were added. */
    val accounts: StateFlow<List<Account>> = _accounts.asStateFlow()
    private val _account = MutableStateFlow<Account?>(null)
    /** The account shown. */
    val account: StateFlow<Account?> = _account.asStateFlow()
    private val _signedOutReason = MutableStateFlow<SignedOutReason?>(null)
    val signedOutReason = _signedOutReason.asStateFlow()

    /**
     * Unread mail in the inboxes of every signed-in account, the count on
     * the app icon; null until each account's store has reported.
     */
    @OptIn(ExperimentalCoroutinesApi::class)
    val unreadTotal: StateFlow<Int?> = _accounts
        .flatMapLatest { list ->
            if (list.isEmpty()) flowOf(0) else combine(list.map { it.inboxUnread() }) { it.sum() }
        }
        .distinctUntilChanged()
        .stateIn(scope, SharingStarted.Eagerly, null)

    /** The first sync of the shown account's inbox is under way. */
    val syncing = MutableStateFlow(false)

    /** Mail from the last 30 days is still being fetched for offline use (the shown account). */
    val backfilling = MutableStateFlow(false)
    val online = MutableStateFlow(true)
    val lastError = MutableStateFlow<String?>(null)

    private val backfillJobs = mutableMapOf<String, Job>()

    /** The FCM token, once Firebase hands one out; registered for every account. */
    var pushToken: String? = null
        set(value) {
            field = value
            if (value != null) scope.launch { registerPush() }
        }

    private fun storeFile(id: String, legacy: Boolean) =
        if (legacy) File(directory, "mail.db") else File(directory, "accounts/$id/mail.db")

    init {
        restore()
        context.getSystemService(ConnectivityManager::class.java)?.registerDefaultNetworkCallback(object : ConnectivityManager.NetworkCallback() {
            override fun onAvailable(network: Network) { scope.launch { networkChanged(true) } }
            override fun onLost(network: Network) { scope.launch { networkChanged(false) } }
        })
    }

    /** Publishes the account list and which one is shown. */
    @Synchronized
    private fun publish(list: List<Account>, activeId: String?) {
        val active = list.firstOrNull { it.id == activeId } ?: list.firstOrNull()
        _accounts.value = list
        _account.value = active
        backfilling.value = active != null && backfillJobs[active.id] != null
        if (list.isEmpty()) {
            secrets.remove(Keys.ACCOUNTS)
            secrets.remove(Keys.ACTIVE_ACCOUNT)
            return
        }
        val stored = list.map { StoredAccount(it.id, it.server.toString(), it.jmapUrl, it.user, it.legacyStore) }
        secrets.setString(Keys.ACCOUNTS, plainJson.encodeToString(ListSerializer(StoredAccount.serializer()), stored))
        active?.let { secrets.setString(Keys.ACTIVE_ACCOUNT, it.id) }
    }

    private fun restore() {
        val stored = secrets.string(Keys.ACCOUNTS)?.let {
            runCatching { plainJson.decodeFromString(ListSerializer(StoredAccount.serializer()), it) }.getOrNull()
        }
        if (!stored.isNullOrEmpty()) {
            val opened = stored.mapNotNull { item ->
                val token = secrets.string(Keys.deviceKey(item.id)) ?: return@mapNotNull null
                try {
                    open(item.id, item.server.toHttpUrl(), token, item.jmapUrl, item.user, item.legacyStore)
                } catch (e: Exception) {
                    Log.e(tag, "cannot open a store: ${e.javaClass.simpleName}")
                    null
                }
            }
            publish(opened, secrets.string(Keys.ACTIVE_ACCOUNT))
            return
        }

        // An install from before several accounts: keep it, under the id "default".
        val server = secrets.string(Keys.SERVER) ?: return
        val token = secrets.string(Keys.DEVICE_KEY) ?: return
        val jmap = secrets.string(Keys.JMAP_URL) ?: return
        val user = secrets.string(Keys.USER)?.let { runCatching { plainJson.decodeFromString(User.serializer(), it) }.getOrNull() } ?: return
        try {
            val a = open("default", server.toHttpUrl(), token, jmap, user, legacy = true)
            secrets.setString(Keys.deviceKey(a.id), token)
            publish(listOf(a), a.id)
        } catch (e: Exception) {
            Log.e(tag, "cannot open the store: ${e.javaClass.simpleName}")
            wipeLocal()
        }
    }

    private fun open(id: String, server: HttpUrl, token: String, jmapUrl: String, user: User, legacy: Boolean): Account {
        val file = storeFile(id, legacy)
        file.parentFile?.mkdirs()
        val db = MailDb.open(context, file, secrets.secret(if (legacy) Keys.STORE_KEY else Keys.storeKey(id)))
        val client = JmapClient(jmapUrl, token, http)
        return Account(id, server, user, MobileApi(server, token, http), db, Sync(client, db), AvatarLoader { client.avatar(it) }, jmapUrl, legacy)
    }

    // Switching

    /** Shows another signed-in account and syncs it. */
    fun selectAccount(id: String) {
        val list = accounts.value
        if (list.none { it.id == id }) return
        lastError.value = null
        publish(list, id)
        scope.launch { refresh() }
    }

    /**
     * The signed-in account a notification's mail belongs to: one that
     * already has the mail, else one that syncs its mailbox (the push's
     * accountId, a JMAP account), the shown account first.
     */
    suspend fun owner(emailId: String, mailbox: String?): Account? {
        val shown = account.value
        val ordered = accounts.value.sortedBy { if (it.id == shown?.id) 0 else 1 }
        ordered.firstOrNull { it.mail.emailNow(emailId) != null }?.let { return it }
        if (mailbox.isNullOrEmpty()) return null
        return ordered.firstOrNull { it.mail.mailboxCount(mailbox) > 0 }
    }

    /** Whether a tapped notification's mail can be shown. */
    enum class OpenResult { READY, NOT_FOUND, UNREACHABLE }

    /**
     * Gets ready to open a tapped notification's mail: downloads it alone
     * when it is not on the device yet, as a whole sync can take long, and
     * shows the account it belongs to.
     */
    suspend fun prepareToOpen(emailId: String, mailbox: String?): OpenResult {
        val (owner, result) = locate(emailId, mailbox)
        if (owner != null && owner.id != account.value?.id) selectAccount(owner.id)
        return result
    }

    /** The account a notification's mail belongs to, with the mail stored here; null unless the result is READY. */
    suspend fun locate(emailId: String, mailbox: String?): kotlin.Pair<Account?, OpenResult> {
        val owner = owner(emailId, mailbox)
        if (owner != null && owner.mail.emailNow(emailId) != null) return owner to OpenResult.READY
        var result = OpenResult.NOT_FOUND
        // A connection kept from before the device slept can hang: try again soon.
        for (seconds in listOf(8, 15)) {
            result = OpenResult.NOT_FOUND
            for (a in owner?.let(::listOf) ?: accounts.value) {
                try {
                    val found = kotlinx.coroutines.withTimeoutOrNull(seconds * 1000L) {
                        (if (mailbox.isNullOrEmpty()) a.sync.accounts() else listOf(mailbox)).any { a.sync.fetchEmail(emailId, it) }
                    }
                    if (found == true) return a to OpenResult.READY
                    if (found == null) result = OpenResult.UNREACHABLE
                } catch (_: JmapError) {
                    // Not a mailbox of this account.
                } catch (e: Throwable) {
                    if (e is IOException) result = OpenResult.UNREACHABLE
                    handle(e, a)
                }
            }
            if (result == OpenResult.NOT_FOUND) break
        }
        return null to result
    }

    // Signing in

    suspend fun info(server: HttpUrl): ServerInfo = MobileApi(server, http = http).info()

    /** Signs in and adds the account (or renews it, when it is already here), then shows it. */
    suspend fun signIn(server: HttpUrl, email: String, password: String, totpCode: String?) {
        finishSignIn(server, MobileApi(server, http = http).login(email, password, totpCode, device))
    }

    suspend fun pair(link: PairingLink) {
        finishSignIn(link.server, MobileApi(link.server, http = http).pair(link.code, device))
    }

    private fun finishSignIn(server: HttpUrl, s: SignIn) {
        val list = accounts.value
        // Signing in again to an account already here renews its key in place.
        val existing = list.firstOrNull { it.server.toString().equals(server.toString(), ignoreCase = true) && it.user.id == s.user.id }
        val id = existing?.id ?: UUID.randomUUID().toString()
        if (existing != null) {
            backfillJobs.remove(id)?.cancel()
            existing.db.close()
        }
        secrets.setString(Keys.deviceKey(id), s.token)
        val opened = open(id, server, s.token, s.jmapUrl, s.user, existing?.legacyStore ?: false)
        publish(if (existing != null) list.map { if (it.id == id) opened else it } else list + opened, id)
        _signedOutReason.value = null
        lastError.value = null
        scope.launch {
            refresh(opened)
            registerPush(opened)
        }
    }

    // Signing out

    /** Signs one account (the shown one by default) out on the server and removes it from this device. */
    suspend fun signOut(target: Account? = account.value) {
        val a = target ?: return
        runCatching { a.api.signOut() }
        remove(a.id, SignedOutReason.SIGNED_OUT)
    }

    /** Signs every account out on the server and wipes the device. */
    suspend fun signOutAll() {
        accounts.value.forEach { runCatching { it.api.signOut() } }
        wipe(SignedOutReason.SIGNED_OUT)
    }

    /** Deletes the user's account on the server, then removes it from this device. */
    suspend fun deleteAccount(password: String, target: Account? = account.value) {
        val a = target ?: return
        a.api.deleteAccount(password)
        remove(a.id, SignedOutReason.DELETED)
    }

    /** Forgets every account and message on this device. */
    fun wipe(reason: SignedOutReason) {
        wipeLocal()
        _signedOutReason.value = reason
    }

    /** Forgets one account: its keys and its mail. The others stay. */
    @Synchronized
    private fun remove(id: String, reason: SignedOutReason) {
        val list = accounts.value
        val gone = list.firstOrNull { it.id == id } ?: return
        backfillJobs.remove(id)?.cancel()
        gone.db.close()
        secrets.remove(Keys.deviceKey(id))
        if (gone.legacyStore) {
            listOf(Keys.DEVICE_KEY, Keys.SERVER, Keys.STORE_KEY, Keys.USER, Keys.JMAP_URL).forEach(secrets::remove)
        } else {
            secrets.remove(Keys.storeKey(id))
        }
        val file = storeFile(id, gone.legacyStore)
        MailDb.delete(file)
        if (!gone.legacyStore) file.parentFile?.deleteRecursively()
        val rest = list.filter { it.id != id }
        val shown = account.value?.id?.takeIf { it != id }
        publish(rest, shown)
        lastError.value = null
        if (rest.isEmpty()) {
            secrets.wipe()
            _signedOutReason.value = reason
        }
    }

    private fun wipeLocal() {
        backfillJobs.values.forEach { it.cancel() }
        backfillJobs.clear()
        accounts.value.forEach { it.db.close() }
        _accounts.value = emptyList()
        _account.value = null
        secrets.wipe()
        MailDb.delete(File(directory, "mail.db"))
        File(directory, "accounts").deleteRecursively()
        lastError.value = null
        backfilling.value = false
    }

    /** Back to a fresh install (UI tests). */
    fun reset() {
        wipeLocal()
        _signedOutReason.value = null
    }

    /** Every failure goes through here: a revoked device removes that account. */
    fun handle(e: Throwable, target: Account? = null) {
        // The kind of failure only: messages can carry server text.
        if (e !is kotlinx.coroutines.CancellationException) Log.w(tag, "request failed: ${e.javaClass.simpleName}")
        when {
            e is ApiError && e.isSignedOut -> {
                Log.i(tag, "device signed out by the server; removing the account")
                val a = target ?: account.value
                if (a != null) remove(a.id, SignedOutReason.REVOKED) else wipe(SignedOutReason.REVOKED)
            }
            e is IOException -> online.value = false
            e is kotlinx.coroutines.CancellationException -> throw e
            else -> if (target == null || target.id == account.value?.id) lastError.value = e.message
        }
    }

    // Sync

    /** Syncs an account (the shown one by default), sends its outbox, and fills in its last 30 days. */
    suspend fun refresh(target: Account? = null) {
        val a = target ?: account.value ?: return
        val shown = a.id == account.value?.id
        if (shown) syncing.value = true
        try {
            a.sync.sync()
            online.value = true
            // Labels come from the REST API; mail still works without them.
            runCatching { a.sync.refreshLabels(a.api) }.onFailure { if (it is kotlinx.coroutines.CancellationException) throw it }
            quietly { a.sync.refreshIdentities() }
            if (shown) lastError.value = null
            a.sync.pushDrafts()
            a.sync.flushOutbox()
        } catch (e: Throwable) {
            handle(e, a)
            return
        } finally {
            if (shown) syncing.value = false
        }
        synchronized(backfillJobs) {
            if (backfillJobs[a.id] != null) return
            if (a.id == account.value?.id) backfilling.value = true
            backfillJobs[a.id] = scope.launch {
                try {
                    a.sync.backfill()
                } catch (e: Throwable) {
                    if (e !is kotlinx.coroutines.CancellationException) handle(e, a)
                } finally {
                    synchronized(backfillJobs) { backfillJobs.remove(a.id) }
                    if (a.id == account.value?.id) backfilling.value = false
                }
            }
        }
    }

    /** Syncs every signed-in account. */
    suspend fun refreshAll() {
        accounts.value.forEach { refresh(it) }
    }

    private fun networkChanged(up: Boolean) {
        val wasOffline = !online.value
        online.value = up
        if (up && wasOffline) scope.launch { refreshAll() }
    }

    /** The space mail stored on this device takes, for every account. */
    suspend fun cacheSize(): Long = withContext(Dispatchers.IO) {
        accounts.value.sumOf { MailDb.size(storeFile(it.id, it.legacyStore)) }
    }

    /**
     * Erases the mail stored on this device for every account, then downloads
     * recent mail again. Drafts and messages waiting to be sent are kept.
     */
    suspend fun clearCache() {
        if (!clearing.compareAndSet(false, true)) return
        try {
            eraseMail()
        } catch (e: Throwable) {
            handle(e)
        } finally {
            clearing.value = false
        }
        refreshAll()
    }

    /** [clearCache] is erasing. */
    val clearing = MutableStateFlow(false)

    private suspend fun eraseMail() {
        // A background download would put mail back while it is erased.
        val jobs = synchronized(backfillJobs) { backfillJobs.values.toList() }
        jobs.forEach { it.cancelAndJoin() }
        for (a in accounts.value) {
            a.sync.clearMail()
            a.avatars.clear()
        }
    }

    /** Mailboxes being emptied, by id. */
    val emptying = MutableStateFlow<Set<String>>(emptySet())

    /** Deletes for good all that is in Trash or Junk. */
    fun empty(a: Account, box: Mailbox) = act(a) {
        if (box.id in emptying.value) return@act
        emptying.update { it + box.id }
        try {
            it.sync.empty(box)
        } finally {
            emptying.update { all -> all - box.id }
        }
    }

    /** Runs an action against the server for an account (the shown one by default), sending failures through [handle]. */
    fun act(target: Account? = null, context: CoroutineContext = EmptyCoroutineContext, block: suspend (Account) -> Unit) {
        val a = target ?: account.value ?: return
        scope.launch(context) {
            try {
                block(a)
            } catch (e: Throwable) {
                handle(e, a)
            }
        }
    }

    // Sending

    /**
     * Sends a message written in compose. The server holds it for a few
     * seconds, in which [undoOffer] can take it back.
     */
    suspend fun send(message: OutboxItem, attachments: List<OutboxAttachment>, from: Account) {
        val item = message.copy(hold = if (message.sendAt == null) UNDO_SEND_SECONDS else 0)
        from.sync.queue(item, attachments)
        try {
            from.sync.flushOutbox()
        } catch (e: Throwable) {
            handle(e, from)
        }
        val held = from.sync.takeHeld(item.id) ?: return
        offerUndo(UndoKind.SENT, from, UNDO_SEND_SECONDS - 1) { reopened.value = Reopened(from, held.draft.item.accountId, from.sync.undoSend(held)) }
    }

    // Drafts

    /** Keeps a message being written on the device, then on the server. */
    suspend fun saveDraft(item: OutboxItem, attachments: List<OutboxAttachment>, account: Account) {
        try {
            account.sync.saveDraft(item, attachments)
            account.sync.pushDraft(item.id)
        } catch (e: JmapError) {
            Log.w(tag, "draft not saved on the server: ${e.type}")
        } catch (e: Throwable) {
            handle(e, account)
        }
    }

    // Undo

    enum class UndoKind { ARCHIVED, TRASHED, SENT, SNOOZED, JUNK, NOT_JUNK, MOVED, BLOCKED }

    /** Something just done that can be taken back. */
    class UndoOffer(val kind: UndoKind, internal val account: Account?, internal val action: suspend () -> Unit)

    val undoOffer = MutableStateFlow<UndoOffer?>(null)

    /** A message whose sending was undone, for compose to open: whose it is, its mail account and its row in Drafts. */
    class Reopened(val owner: Account, val mailAccount: String, val row: String)

    val reopened = MutableStateFlow<Reopened?>(null)

    /** Actions run with the same batch, as on a selection from several mailboxes, are undone together. */
    class UndoBatch : AbstractCoroutineContextElement(UndoBatch) {
        companion object Key : CoroutineContext.Key<UndoBatch>
        internal val actions = java.util.concurrent.CopyOnWriteArrayList<suspend () -> Unit>()
    }

    private suspend fun offerUndo(kind: UndoKind, owner: Account, seconds: Int = 6, action: suspend () -> Unit) {
        val batch = currentCoroutineContext()[UndoBatch]
        batch?.actions?.add(action)
        val offer = UndoOffer(kind, owner) { if (batch == null) action() else batch.actions.forEach { it() } }
        undoOffer.value = offer
        scope.launch {
            kotlinx.coroutines.delay(seconds * 1000L)
            undoOffer.compareAndSet(offer, null)
        }
    }

    /** Takes back what [undoOffer] names. */
    fun undo() {
        val offer = undoOffer.value ?: return
        undoOffer.value = null
        scope.launch {
            try {
                offer.action()
            } catch (e: Throwable) {
                handle(e, offer.account)
            }
        }
    }

    private suspend fun moveAway(a: Account, emails: List<Email>, box: String, kind: UndoKind) {
        val moving = emails.filter { box !in it.mailboxIds && !it.isDraft }
        if (moving.isEmpty()) return
        a.sync.move(moving, box)
        offerUndo(kind, a) { moving.forEach { a.sync.putBack(it) } }
    }

    /** Moves messages to another mailbox of their mail account. */
    suspend fun move(a: Account, emails: List<Email>, box: String) = moveAway(a, emails, box, UndoKind.MOVED)

    /** Moves messages of one mailbox to its Archive. */
    suspend fun archive(a: Account, emails: List<Email>) {
        val box = a.mail.roleId(emails.firstOrNull()?.accountId ?: return, "archive") ?: return
        moveAway(a, emails, box, UndoKind.ARCHIVED)
    }

    /** Files messages in Junk, or takes them out to the inbox, from which the server's filter learns. */
    suspend fun markJunk(a: Account, emails: List<Email>, junk: Boolean) {
        val box = a.mail.roleId(emails.firstOrNull()?.accountId ?: return, if (junk) "junk" else "inbox") ?: return
        moveAway(a, emails, box, if (junk) UndoKind.JUNK else UndoKind.NOT_JUNK)
    }

    /** Files a sender's mail in Junk from now on, and these messages with it. Undo takes back both. */
    suspend fun block(a: Account, address: String, mailbox: String, emails: List<Email>) {
        val entry = a.api.block(mailbox, address)
        val junk = a.mail.roleId(mailbox, "junk")
        val moving = if (junk == null) emptyList() else emails.filter { it.accountId == mailbox && junk !in it.mailboxIds && !it.isDraft }
        if (moving.isNotEmpty()) a.sync.move(moving, junk!!)
        offerUndo(UndoKind.BLOCKED, a) {
            a.api.unblock(mailbox, entry.id)
            moving.forEach { a.sync.putBack(it) }
        }
    }

    /** Moves messages to Trash; what was there already is deleted for good, with no undo. */
    suspend fun trash(a: Account, emails: List<Email>) {
        val bin = a.mail.roleId(emails.firstOrNull()?.accountId ?: return, "trash")
        val moved = emails.filter { bin != null && bin !in it.mailboxIds && !it.isDraft }
        a.sync.trash(emails)
        if (moved.isNotEmpty()) offerUndo(UndoKind.TRASHED, a) { moved.forEach { a.sync.putBack(it) } }
    }

    suspend fun snooze(a: Account, emails: List<Email>, until: Long) {
        a.sync.snooze(emails, until)
        offerUndo(UndoKind.SNOOZED, a) { a.sync.snooze(emails, null) }
    }

    // Push

    /** Registers this device for new-mail pushes, for every account (or one), through its server's first relay. */
    suspend fun registerPush(target: Account? = null) {
        val token = pushToken ?: return
        for (a in target?.let(::listOf) ?: accounts.value) {
            try {
                val notices = a.mail.notices()
                if (notices.on) register(a, token, notices)
            } catch (e: Throwable) {
                handle(e, a)
            }
        }
    }

    /** Changes one account's notifications on this device: on the server, then here. */
    suspend fun setNotices(a: Account, notices: Notices) {
        val token = pushToken
        if (!notices.on) a.api.unregisterPush() else if (token != null) register(a, token, notices)
        a.mail.setNotices(notices)
    }

    private suspend fun register(a: Account, token: String, notices: Notices) {
        val relay = a.api.info().pushRelays.firstOrNull()?.toHttpUrl() ?: return
        val reg = RelayClient(relay, http).register("android", token, "production")
        val pub = PushCrypto.publicKey(secrets.pushKey())
        a.api.registerPush(PushRegistration(reg.platform, reg.handle, relay.toString(), Base64.getEncoder().encodeToString(pub), "production", notices.quiet()))
    }
}
