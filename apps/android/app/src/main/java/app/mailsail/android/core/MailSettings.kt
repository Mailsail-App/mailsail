package app.mailsail.android.core

import java.time.Instant
import java.time.LocalDate
import java.time.ZoneId
import kotlinx.serialization.Serializable
import kotlinx.serialization.json.JsonObject

/** A saved subject and body to start a message from. */
@Serializable
data class MailTemplate(
    /** Empty until it is saved. */
    val id: String = "",
    val name: String = "",
    val subject: String = "",
    val body: String = "",
    /** One of the workspace's, which only admins change. */
    val shared: Boolean = false,
)

/** An address, or a domain as "@example.com", whose mail goes to Junk. */
@Serializable
data class BlockedSender(val id: String, val address: String)

/** The answer sent to incoming mail while the user is away. */
data class AutoReply(
    val enabled: Boolean = false,
    val first: LocalDate? = null,
    /** The last day it is sent, whole. */
    val last: LocalDate? = null,
    val subject: String = "",
    val text: String = "",
) {
    /** It would never be sent. */
    val endsBeforeItStarts get() = first != null && last != null && last < first

    companion object {
        /** Reads a VacationResponse. The server keeps the start of the first day and the end of the last. */
        fun of(v: JsonObject, zone: ZoneId): AutoReply {
            fun day(key: String, less: Long) = v.str(key)?.let(Sync::parseDate)?.let { Instant.ofEpochMilli(it - less).atZone(zone).toLocalDate() }
            return AutoReply(v.bool("isEnabled") ?: false, day("fromDate", 0), day("toDate", 1), v.str("subject").orEmpty(), v.str("textBody").orEmpty())
        }
    }
}

/** What to change on the server, where it is [before]. */
internal fun AutoReply.patch(before: AutoReply, zone: ZoneId): Map<String, Any?> = buildMap {
    fun start(day: LocalDate?) = day?.atStartOfDay(zone)?.toInstant()?.toEpochMilli()?.let(Sync::utcDate)
    put("isEnabled", enabled)
    if (first != before.first) put("fromDate", start(first))
    if (last != before.last) put("toDate", start(last?.plusDays(1)))
    if (subject != before.subject) put("subject", subject.trim().ifEmpty { null })
    if (text != before.text) {
        put("textBody", text)
        // Formatting from elsewhere would still say the old text.
        put("htmlBody", null)
    }
}

/** Reads a mail account's auto-reply. */
suspend fun Sync.autoReply(account: String): AutoReply {
    val r = client.result(client.call(currentSession(), listOf(Invocation("VacationResponse/get", args("accountId" to account), "v"))), "v")
    return r.objects("list").firstOrNull()?.let { AutoReply.of(it, ZoneId.systemDefault()) } ?: AutoReply()
}

/** Saves what changed from [before]. */
suspend fun Sync.setAutoReply(reply: AutoReply, before: AutoReply, account: String) {
    val r = client.result(client.call(currentSession(), listOf(Invocation("VacationResponse/set",
        args("accountId" to account, "update" to mapOf("singleton" to reply.patch(before, ZoneId.systemDefault()))), "v"))), "v")
    checkSet(r, "singleton")
}
