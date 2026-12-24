package app.mailsail.android.core

import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.flow.update
import kotlinx.coroutines.launch

/**
 * Where the mail stored here of a mailbox ends: everything from [before] on
 * is here, and the server may have mail older than that.
 */
data class OlderMail(val mailbox: String, val account: String, val before: Long)

/** The state kept once a mailbox is here to its first message. */
const val ALL_HERE = "done"

/** Null when all of the mailbox is here, or recent mail is still being downloaded. */
internal fun olderMail(states: List<SyncState>, mailbox: String, account: String): OlderMail? {
    val text = (states.find { it.key == "older:$mailbox" } ?: states.find { it.key == "backfilled:$account" })?.value ?: return null
    return Sync.parseDate(text)?.let { OlderMail(mailbox, account, it) }
}

/** The account and keyword of the list of a label. */
internal fun labelOfList(id: String): kotlin.Pair<String, String>? {
    val parts = id.split(":", limit = 3)
    return if (parts.size == 3 && parts[0] == "label") parts[1] to parts[2] else null
}

internal suspend fun MailDao.accountOf(mailbox: String): String? = labelOfList(mailbox)?.first ?: mailbox(mailbox)?.accountId

/** Fetches older mail as the end of a list is reached. */
class OlderLoader(private val scope: CoroutineScope) {
    val loading = MutableStateFlow(false)
    /** Accounts whose server could not be asked, by id. */
    val failed = MutableStateFlow<Set<String>>(emptySet())

    fun retry() { failed.value = emptySet() }

    /** Asks for the next page of the mailbox whose stored mail ends first. */
    fun load(parts: List<kotlin.Pair<Account, List<OlderMail>>>) {
        if (loading.value) return
        val open = parts.filter { it.first.id !in failed.value }
        val next = open.flatMap { it.second }.maxOfOrNull { it.before } ?: return
        loading.value = true
        scope.launch {
            try {
                for ((account, older) in open) {
                    try {
                        older.filter { it.before == next }.forEach { account.sync.fetchOlder(it) }
                    } catch (e: CancellationException) {
                        throw e
                    } catch (_: Exception) {
                        failed.update { it + account.id }
                    }
                }
            } finally {
                loading.value = false
            }
        }
    }
}
