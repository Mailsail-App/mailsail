package app.mailsail.android.core

import kotlinx.serialization.Serializable

/** A meeting invitation, reply or cancellation in a message. */
@Serializable
data class Invitation(
    /** REQUEST, REPLY, CANCEL and the like. */
    val method: String = "",
    val summary: String = "",
    val location: String = "",
    val start: String? = null,
    val end: String? = null,
    val allDay: Boolean = false,
    val organizer: Person = Person(),
    /** The reader's address among the attendees; empty when not invited. */
    val me: String = "",
    val status: String = "",
    val cancelled: Boolean = false,
    val outdated: Boolean = false,
    val reply: Person? = null,
) {
    @Serializable
    data class Person(val name: String? = null, val email: String? = null, val status: String? = null) {
        val display get() = name?.takeIf { it.isNotEmpty() } ?: email ?: ""
    }

    val canAnswer get() = method == "REQUEST" && !cancelled && me.isNotEmpty()
}

/** A sender whose mail offers a way to unsubscribe. */
@Serializable
data class MailSubscription(val id: String, val sender: String, val senderName: String = "", val unsubscribedAt: String? = null)

/** How an unsubscribe went: done, asked for by mail, or [url] to finish on ("browser"). */
@Serializable
data class UnsubscribeResult(val method: String, val url: String? = null)

/**
 * The signature as it goes into a new message, like on the web: two line
 * breaks, "-- " and the text, with the formatting [html] gives it unless the
 * text was changed in an app since.
 */
fun richSignature(signature: String?, html: String?): RichText {
    val text = signature?.trim().orEmpty()
    if (text.isEmpty()) return RichText.plain("")
    fun words(s: String) = s.split(Regex("\\s+")).filter { it.isNotEmpty() }
    val formatted = html?.let { h -> RichText.html(h).keepingImages { false } }?.takeIf { words(it.plain) == words(text) }
    val lines = (if (text.startsWith("-- ")) emptyList() else listOf(RichText.Line(listOf(RichText.Run("-- "))))) + (formatted ?: RichText.plain(text)).lines
    return RichText(listOf(RichText.Line(), RichText.Line()) + lines.map { it.copy(format = it.format.copy(signature = true)) })
}

/**
 * People whose name or address starts with [text], those written with most
 * first. Someone the user wrote to counts more than one who only writes.
 */
internal fun rankPeople(text: String, senders: List<SenderCount>, writtenTo: List<Address>, limit: Int = 8): List<Address> {
    val q = text.lowercase()
    val weight = linkedMapOf<String, Int>()
    val names = mutableMapOf<String, String>()
    fun add(name: String?, email: String, n: Int) {
        val k = email.lowercase()
        weight[k] = (weight[k] ?: 0) + n
        if (!name.isNullOrBlank()) names.putIfAbsent(k, name)
    }
    writtenTo.forEach { add(it.name, it.email, 5) }
    senders.forEach { add(it.name, it.email, it.n) }
    return weight.entries.filter { (email, _) ->
        email.startsWith(q) || names[email]?.lowercase()?.let { n -> n.startsWith(q) || " $q" in n } == true
    }.sortedByDescending { it.value }.take(limit).map { Address(names[it.key], it.key) }
}

suspend fun MailDao.people(text: String): List<Address> = rankPeople(text, senders(), sentMail().flatMap { it.to })

/** Reads who the user sends as, and the signature, which can change on the web. */
suspend fun Sync.refreshIdentities() {
    val s = currentSession()
    for (account in accounts()) {
        val answer = client.call(s, listOf(Invocation("Identity/get", args("accountId" to account), "i")))
        val identity = runCatching { client.result(answer, "i").objects("list").firstOrNull() }.getOrNull() ?: continue
        dao.setState("identity:$account", identity.str("id"))
        dao.setState("identityEmail:$account", identity.str("email"))
        dao.setState("identityName:$account", identity.str("name"))
        dao.setState("signature:$account", identity.str("textSignature"))
        dao.setState("signatureHTML:$account", identity.str("htmlSignature"))
    }
}

suspend fun Sync.setSignature(text: String, account: String) {
    val identity = dao.state("identity:$account") ?: return
    val r = client.result(client.call(currentSession(), listOf(Invocation("Identity/set",
        args("accountId" to account, "update" to mapOf(identity to mapOf("textSignature" to text))), "s"))), "s")
    checkSet(r, identity)
    dao.setState("signature:$account", text)
}

/** Puts messages away until [until] (milliseconds since 1970), when they come back to where they were; null: back now. */
suspend fun Sync.snooze(emails: List<Email>, until: Long?) {
    if (emails.isEmpty()) return
    setAll(emails, mapOf("snoozedUntil" to until?.let(Sync::utcDate)))
    // The server moved them: read where they are now.
    sync()
}

/**
 * Who mail written in a mailbox goes out as: its identity, else the
 * mailbox's name when that is an address, else [fallback] (the user's own).
 */
fun senderAddress(identity: String?, mailboxName: String?, fallback: String): String {
    if (!identity.isNullOrBlank()) return identity
    val name = mailboxName?.trim()
    if (name != null && "@" in name) return name
    return fallback
}

/** [senderAddress] for the mail account [account], from what the last sync stored. */
suspend fun MailDao.senderAddress(account: String, fallback: String): String =
    senderAddress(state("identityEmail:$account"), state("account:$account")?.substringAfter(' '), fallback)

/** An address that breaks across lines only after "@" or ".", never at a hyphen. */
fun breakableAddress(address: String): String =
    address.replace("@", "@\u200B").replace(".", ".\u200B").replace("-", "\u2011")
