package app.mailsail.android.core

import androidx.sqlite.db.SimpleSQLiteQuery
import java.time.Instant
import java.time.LocalDate
import java.time.ZoneOffset
import kotlinx.serialization.builtins.ListSerializer
import kotlinx.serialization.builtins.serializer

/**
 * What is typed in the search field, in the web app's syntax:
 * from: to: cc: bcc: subject: body: has:attachment is:unread is:read
 * is:starred after:2026-01-31 before:2026-03-01 in:archive, and words.
 * Unknown operators are searched as words.
 */
class SearchQuery(typed: String) {
    private sealed interface Term {
        data class Field(val name: String, val value: String) : Term
        data object Attachment : Term
        data class Seen(val yes: Boolean) : Term
        data object Starred : Term
        /** Received at this time or later; and before this time. */
        data class Since(val at: Instant) : Term
        data class Until(val at: Instant) : Term
        data class Words(val text: String) : Term
    }

    private val terms = mutableListOf<Term>()
    /** The role of the mailbox named with in:. */
    var role: String? = null
        private set

    init {
        val words = tokens(typed).map { it.text }.filterNot(::read)
        if (words.isNotEmpty()) terms += Term.Words(words.joinToString(" "))
    }

    val isEmpty get() = terms.isEmpty() && role == null

    private fun read(token: String): Boolean {
        val i = token.indexOf(':')
        if (i <= 0) return false
        val name = token.substring(0, i).lowercase()
        val value = token.substring(i + 1)
        val v = value.lowercase()
        terms += when {
            name in FIELDS -> if (value.isEmpty()) return true else Term.Field(name, value)
            name == "has" && v == "attachment" -> Term.Attachment
            name == "is" && v == "unread" -> Term.Seen(false)
            name == "is" && v == "read" -> Term.Seen(true)
            name == "is" && (v == "starred" || v == "flagged") -> Term.Starred
            // "before:" a day means before its start; "after:" a day, after its end.
            name == "before" -> Term.Until(day(value) ?: return false)
            name == "after" -> Term.Since(day(value)?.plusSeconds(86400) ?: return false)
            name == "in" && v in ROLES -> {
                role = v
                return true
            }
            else -> return false
        }
        return true
    }

    /** The JMAP filter, in a folder or in all mail. */
    fun filter(folder: String?): Map<String, Any?> {
        val all = terms.map<Term, Map<String, Any?>> { t ->
            when (t) {
                is Term.Field -> mapOf(t.name to t.value)
                Term.Attachment -> mapOf("hasAttachment" to true)
                is Term.Seen -> mapOf((if (t.yes) "hasKeyword" else "notKeyword") to "\$seen")
                Term.Starred -> mapOf("hasKeyword" to "\$flagged")
                is Term.Since -> mapOf("after" to t.at.toString())
                is Term.Until -> mapOf("before" to t.at.toString())
                is Term.Words -> mapOf("text" to t.text)
            }
        } + listOfNotNull(folder?.let { mapOf("inMailbox" to it) })
        return all.singleOrNull() ?: mapOf("operator" to "AND", "conditions" to all)
    }

    /** The mail stored here that matches, newest first: in [folder], or anywhere but Trash and Junk. */
    internal fun stored(account: String, folder: String?): SimpleSQLiteQuery {
        val conditions = mutableListOf("accountId = ?")
        val args = mutableListOf<Any>(account)
        if (folder == null) {
            conditions += "NOT EXISTS (SELECT 1 FROM emailMailbox em JOIN mailbox m ON m.id = em.mailboxId WHERE em.emailId = email.id AND m.role IN ('trash', 'junk'))"
        } else {
            conditions += "EXISTS (SELECT 1 FROM emailMailbox em WHERE em.emailId = email.id AND em.mailboxId = ?)"
            args += folder
        }
        fun like(text: String, vararg columns: String) {
            conditions += columns.joinToString(" OR ", "(", ")") { "$it LIKE ? ESCAPE '\\'" }
            columns.forEach { _ -> args += likePattern(text) }
        }
        for (t in terms) when (t) {
            is Term.Field -> when (t.name) {
                "from" -> like(t.value, "fromName", "fromEmail")
                "to" -> like(t.value, "`to`")
                "cc" -> like(t.value, "cc")
                "subject" -> like(t.value, "subject")
                "body" -> like(t.value, "bodyText", "preview")
                // Not stored here.
                else -> conditions += "0"
            }
            Term.Attachment -> conditions += "hasAttachment"
            is Term.Seen -> conditions += if (t.yes) "NOT isUnread" else "isUnread"
            Term.Starred -> conditions += "isFlagged"
            is Term.Since -> {
                conditions += "receivedAt >= ?"
                args += t.at.toEpochMilli()
            }
            is Term.Until -> {
                conditions += "receivedAt < ?"
                args += t.at.toEpochMilli()
            }
            is Term.Words -> like(t.text, "subject", "fromName", "fromEmail", "`to`", "cc", "preview", "bodyText")
        }
        return SimpleSQLiteQuery("SELECT $LIGHT FROM email WHERE ${conditions.joinToString(" AND ")} ORDER BY receivedAt DESC LIMIT 100", args.toTypedArray())
    }

    data class Token(val typed: String, val text: String)

    companion object {
        private val FIELDS = setOf("from", "to", "cc", "bcc", "subject", "body")
        private val ROLES = setOf("inbox", "archive", "sent", "drafts", "trash", "junk")
        private val TOKEN = Regex("(\\S+?:)?\"([^\"]*)\"?|\\S+")
        private val DAY = Regex("(\\d{4})[-/](\\d{1,2})[-/](\\d{1,2})")

        /** The words of a search, with "quoted phrases" (also after an operator) kept together: as typed, and without the quotes. */
        internal fun tokens(q: String) = TOKEN.findAll(q).map { m ->
            Token(m.value, m.groups[2]?.let { (m.groups[1]?.value ?: "") + it.value } ?: m.value)
        }.filter { it.text.isNotEmpty() }.toList()

        private fun day(s: String): Instant? = DAY.matchEntire(s)?.destructured?.let { (y, m, d) ->
            runCatching { LocalDate.of(y.toInt(), m.toInt(), d.toInt()) }.getOrNull()?.atStartOfDay()?.toInstant(ZoneOffset.UTC)
        }

        /** The value for after: that finds the mail of the last [days] days. */
        fun after(days: Long, now: Instant = Instant.now()): String = now.atOffset(ZoneOffset.UTC).toLocalDate().minusDays(days).toString()

        /** Whether the search has this condition, such as is:unread. */
        fun has(condition: String, q: String) = tokens(q).any { it.text.lowercase() == condition }

        fun toggling(condition: String, q: String) =
            join(tokens(q).filter { it.text.lowercase() != condition }.map { it.typed } + if (has(condition, q)) emptyList() else listOf(condition))

        /** What an operator such as from is set to. */
        fun value(name: String, q: String): String? = tokens(q).firstOrNull { it.text.lowercase().startsWith("$name:") }?.text?.drop(name.length + 1)

        /** The search with an operator set to a value, or without it. */
        fun setting(name: String, value: String?, q: String): String {
            val clean = value.orEmpty().replace("\"", "").trim()
            val new = if (clean.isEmpty()) emptyList() else listOf(if (clean.any { it.isWhitespace() }) "$name:\"$clean\"" else "$name:$clean")
            return join(tokens(q).filterNot { it.text.lowercase().startsWith("$name:") }.map { it.typed } + new)
        }

        /** With a space at the end, so that typing goes on with a new word. */
        private fun join(tokens: List<String>) = if (tokens.isEmpty()) "" else tokens.joinToString(" ") + " "
    }
}

private val strings = ListSerializer(String.serializer())

/** The last searches, kept in the encrypted store of the account. */
fun recentSearches(stored: String?): List<String> = stored?.let { runCatching { plainJson.decodeFromString(strings, it) }.getOrNull() }.orEmpty()

const val SEARCHES = "searches"

internal suspend fun MailDao.rememberSearch(typed: String) {
    val q = typed.trim()
    if (q.length < 2) return
    // One that was typed further, or shortened again, counts once.
    val others = recentSearches(state(SEARCHES)).filter { !q.startsWith(it, true) && !it.startsWith(q, true) }
    setState(SEARCHES, plainJson.encodeToString(strings, (listOf(q) + others).take(8)))
}
