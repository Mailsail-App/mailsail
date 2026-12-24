package app.mailsail.android.core

import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.delay
import kotlinx.coroutines.flow.Flow
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.flow.catch
import kotlinx.coroutines.flow.combine
import kotlinx.coroutines.flow.distinctUntilChanged
import kotlinx.coroutines.flow.flatMapLatest
import kotlinx.coroutines.flow.flowOf
import kotlinx.coroutines.flow.map
import kotlinx.coroutines.launch

/**
 * A row of a message list: a conversation, named by its newest message in the
 * listed mailbox, or one message on its own (drafts, search results).
 */
data class Conversation(
    val id: String,
    /** The newest message of it in the listed mailbox. */
    val email: Email,
    /** Its messages in the same mailbox, [email] among them: what archiving or deleting the row takes away. */
    val memberIds: List<String> = listOf(email.id),
    /** How many messages it has, replies in Sent and drafts included. */
    val count: Int = 1,
    val isUnread: Boolean = email.isUnread,
    val isFlagged: Boolean = email.isFlagged,
    /** A reply to it is being written. */
    val hasDraft: Boolean = email.isDraft,
    /** Who wrote in it, oldest first, each once. */
    val senders: List<Address> = listOfNotNull(email.from),
    val files: List<Part> = email.attachedFiles,
    /** Label keywords any of its messages carries. */
    val labels: List<String> = email.labels,
)

/**
 * What a list shows of a mailbox. [messages] is how many were read for it:
 * fewer than asked for means no more are stored here. [older]: the mailboxes
 * with older mail on the server.
 */
class MailPage(val conversations: List<Conversation>, val messages: Int, val older: List<OlderMail> = emptyList())

/**
 * The newest messages of a mailbox, as conversations. Older mail stored here
 * by chance (found by a search, say) is left out until the mail between has
 * been downloaded.
 */
@OptIn(kotlinx.coroutines.ExperimentalCoroutinesApi::class)
fun MailDao.page(mailbox: String, limit: Int): Flow<MailPage> =
    edges().map { states -> accountOf(mailbox)?.let { olderMail(states, mailbox, it) } }.distinctUntilChanged().flatMapLatest { older ->
        listed(mailbox, older?.before ?: Long.MIN_VALUE, limit).map { emails ->
            // Each draft and each message waiting for its time is a row of its own.
            val role = mailbox(mailbox)?.role
            val single = role == "drafts" || role == "scheduled"
            MailPage(if (single) emails.map { Conversation(it.id, it) } else joined(emails), emails.size, listOfNotNull(older))
        }
    }

/** The newest messages of every inbox in this store, as conversations. */
@OptIn(kotlinx.coroutines.ExperimentalCoroutinesApi::class)
fun MailDao.inboxPage(limit: Int): Flow<MailPage> =
    combine(edges(), mailboxes()) { states, boxes -> boxes.filter { it.role == "inbox" }.mapNotNull { olderMail(states, it.id, it.accountId) } }
        .distinctUntilChanged().flatMapLatest { older ->
            listedInboxes(older.maxOfOrNull { it.before } ?: Long.MIN_VALUE, limit).map { MailPage(joined(it), it.size, older) }
        }

/** The mailboxes and labels of a signed-in account. */
class AccountBoxes(val account: Account, val mailboxes: List<Mailbox> = emptyList(), val labels: List<Label> = emptyList())

fun Account.boxes(): Flow<AccountBoxes> =
    runCatching { combine(mail.mailboxes(), mail.labels()) { m, l -> AccountBoxes(this, m, l) } }.getOrElse { flowOf(AccountBoxes(this)) }.catch { emit(AccountBoxes(this@boxes)) }

/** Where mail that is in [current] can be moved. The server fills Drafts, Sent and the mailboxes of mail waiting for its time. */
fun moveTargets(mailboxes: List<Mailbox>, account: String, current: Collection<String>): List<Mailbox> =
    mailboxes.filter { it.accountId == account && it.role !in setOf("drafts", "sent", "scheduled", "snoozed") && it.id !in current }

/**
 * The inboxes of several accounts in one list, whose each conversation is,
 * what each account's part was, and how many messages were asked for.
 */
class UnifiedPage(
    val page: MailPage,
    val owners: Map<String, Account>,
    val parts: List<kotlin.Pair<Account, MailPage>> = emptyList(),
    val limit: Int = Int.MAX_VALUE,
) {
    /** More is stored here than was asked for. */
    val more get() = page.messages >= limit
}

/**
 * Joins a page of each account's inboxes, newest first. Mail older than what
 * was read of an account with more to read is left out: the rest of that
 * account's mail belongs between it. So is mail older than what was downloaded
 * of an account, except of those in [skipped], whose server does not answer.
 * A mailbox two accounts share shows once.
 */
internal fun joinPages(pages: List<MailPage>, limit: Int, skipped: Set<Int> = emptySet()): MailPage {
    val cut = pages.filterIndexed { i, p -> i !in skipped || p.messages >= limit }.mapNotNull { p ->
        if (p.messages >= limit) p.conversations.lastOrNull()?.email?.receivedAt else p.older.maxOfOrNull { it.before }
    }.maxOrNull() ?: Long.MIN_VALUE
    val all = pages.flatMap { it.conversations }.filter { it.email.receivedAt >= cut }.distinctBy { it.id }.sortedByDescending { it.email.receivedAt }
    return MailPage(all, pages.maxOfOrNull { it.messages } ?: 0, pages.flatMap { it.older })
}

fun unifiedInbox(accounts: List<Account>, limit: Int, skipped: Set<String> = emptySet()): Flow<UnifiedPage> =
    combine(accounts.map { a -> runCatching { a.mail.inboxPage(limit) }.getOrElse { flowOf(NO_MAIL) }.catch { emit(NO_MAIL) } }) { pages ->
        val owners = HashMap<String, Account>()
        pages.forEachIndexed { i, p -> p.conversations.forEach { owners.putIfAbsent(it.id, accounts[i]) } }
        val out = accounts.indices.filterTo(HashSet()) { accounts[it].id in skipped }
        UnifiedPage(joinPages(pages.toList(), limit, out), owners, accounts.zip(pages.toList()), limit)
    }

private val NO_MAIL = MailPage(emptyList(), 0)

private suspend fun MailDao.joined(emails: List<Email>): List<Conversation> {
    val newest = emails.distinctBy { it.accountId to it.threadId }
    val members = newest.map { it.threadId }.distinct().chunked(500).flatMap { threads(it) }.groupBy { it.accountId to it.threadId }
    return joinConversations(newest, members, awayIds().toSet())
}

/** Joins the [newest] message of each conversation with its other [members], leaving out those only in Trash or Junk ([away]). */
internal fun joinConversations(newest: List<Email>, members: Map<kotlin.Pair<String, String>, List<Email>>, away: Set<String>): List<Conversation> =
    newest.map { e ->
        val id = "${e.accountId}/${e.threadId}"
        val here = e.mailboxIds.toSet()
        val all = members[e.accountId to e.threadId].orEmpty().filter { m ->
            m.id == e.id || m.mailboxIds.any { it in here } || m.mailboxIds.any { it !in away }
        }
        if (all.size < 2) return@map Conversation(id, e)
        val listed = all.filter { m -> m.mailboxIds.any { it in here } }
        val sent = all.filter { !it.isDraft }
        Conversation(
            id, e, listed.map { it.id }, all.size, listed.any { it.isUnread }, all.any { it.isFlagged }, all.any { it.isDraft },
            sent.mapNotNull { it.from }.distinctBy { it.email.lowercase() }, sent.flatMap { it.attachedFiles }, all.flatMap { it.labels }.distinct(),
        )
    }

/** A conversation to read, oldest first, with the replies being written; mail in Trash or Junk only when [open] is. */
fun MailDao.conversation(open: Email): Flow<List<Email>> = threadFlow(open.accountId, open.threadId).map { all ->
    val away = awayIds().toSet()
    all.filter { m -> m.id == open.id || m.mailboxIds.any { it in open.mailboxIds } || m.mailboxIds.any { it !in away } }
}

fun likePattern(text: String) = "%" + text.replace("\\", "\\\\").replace("%", "\\%").replace("_", "\\_") + "%"

/**
 * A page of the server's full-text search, which reads all mail and its
 * text. What it finds is stored, so it opens like any message. Returns the
 * mail and whether there is more.
 */
suspend fun Sync.search(account: String, text: String, folder: String?, position: Int, limit: Int = 50): kotlin.Pair<List<Email>, Boolean> {
    val asked = SearchQuery(text)
    if (asked.isEmpty) return emptyList<Email>() to false
    val folder = asked.role?.let { dao.roleId(account, it) ?: return emptyList<Email>() to false } ?: folder
    val (emails, count) = query(account, asked.filter(folder), position, limit)
    val away = if (folder == null) dao.awayIds().toSet() else emptySet()
    val shown = emails.filter { e -> e.mailboxIds.isEmpty() || e.mailboxIds.any { it !in away } }
    return dao.light(shown.map { it.id }) to (count >= limit)
}

/** The mail stored here that matches [text]. */
suspend fun MailDao.stored(account: String, text: String, folder: String?): List<Email> {
    val asked = SearchQuery(text)
    if (asked.isEmpty) return emptyList()
    return search(asked.stored(account, asked.role?.let { roleId(account, it) ?: return emptyList() } ?: folder))
}

/** A search: what is stored here at once, then what the server finds. */
class MailSearch(val account: Account) {
    val hits = MutableStateFlow<List<Email>>(emptyList())
    /** Waiting for the server. */
    val searching = MutableStateFlow(false)
    /** The server could not be asked: only mail stored here was searched. */
    val localOnly = MutableStateFlow(false)

    private val keeper = CoroutineScope(Dispatchers.Default)
    @Volatile
    private var text = ""
    private var folder: String? = null
    private var accounts = emptyList<String>()
    private val next = mutableMapOf<String, Int>()
    private var loading = false
    /** Typing has paused: the server may be asked. */
    private var settled = false

    /** Searches again for what was typed; cancel it when that changes. */
    suspend fun run(typed: String, accounts: List<String>, folder: String?) {
        text = typed.trim()
        this.accounts = accounts
        this.folder = folder
        next.clear()
        loading = false
        settled = false
        localOnly.value = false
        if (text.isEmpty()) {
            hits.value = emptyList()
            searching.value = false
            return
        }
        searching.value = true
        accounts.forEach { next[it] = 0 }
        hits.value = accounts.flatMap { account.mail.stored(it, text, folder) }.sortedByDescending { it.receivedAt }
        // Not for every letter typed.
        delay(350)
        settled = true
        loadMore()
        // Kept once the typing has stopped, also when a message is opened meanwhile.
        val asked = text
        keeper.launch {
            delay(2000)
            if (asked == text) quietly { account.mail.rememberSearch(asked) }
        }
    }

    /** Asks the server for the next page. */
    suspend fun loadMore() {
        if (loading || !settled || next.isEmpty() || text.isEmpty()) return
        loading = true
        searching.value = true
        val asked = text
        try {
            for (id in accounts) {
                val position = next[id] ?: continue
                try {
                    val (found, more) = account.sync.search(id, asked, folder, position)
                    if (asked != text) return
                    if (more) next[id] = position + 50 else next.remove(id)
                    hits.value = (found + hits.value).distinctBy { it.id }.sortedByDescending { it.receivedAt }
                } catch (e: kotlinx.coroutines.CancellationException) {
                    throw e
                } catch (e: Exception) {
                    next.remove(id)
                    localOnly.value = true
                }
            }
        } finally {
            // Also when cancelled, as by scrolling away; a newer search has its own state.
            if (asked == text) {
                loading = false
                searching.value = false
            }
        }
    }

    /** Reads the messages found again, after one was changed or deleted. */
    suspend fun reload() {
        val before = hits.value
        if (before.isEmpty()) return
        val fresh = before.map { it.id }.chunked(500).flatMap { account.mail.light(it) }.associateBy { it.id }
        hits.value = hits.value.mapNotNull { fresh[it.id] }
    }
}
