package app.mailsail.android.core

/** Whether a message really came from its From address's domain, as the server found when it arrived. */
data class SenderCheck(val spf: String, val dkim: String, val dmarc: String, val policy: String) {
    enum class Verdict { VERIFIED, UNPROVEN, FAILED }

    val verdict
        get() = when (dmarc) {
            "pass" -> Verdict.VERIFIED
            "fail" -> Verdict.FAILED
            else -> Verdict.UNPROVEN
        }

    /**
     * Worth a warning: the domain says mail that fails is not its own. One
     * that asks for nothing fails for honest mail too, by way of mailing lists.
     */
    val suspicious get() = verdict == Verdict.FAILED && (policy == "quarantine" || policy == "reject")

    /** The checks by name, for those who know them. */
    val details get() = "SPF: $spf · DKIM: $dkim · DMARC: $dmarc"
}

/** Null for mail written here, without a network, and from servers that do not say. */
suspend fun Sync.senderCheck(e: Email): SenderCheck? {
    if (e.isDraft || listOf("sent", "scheduled", "drafts").any { dao.roleId(e.accountId, it) in e.mailboxIds }) return null
    return try {
        val s = currentSession()
        val found = client.result(client.call(s, listOf(Invocation("Email/get",
            args("accountId" to e.accountId, "ids" to listOf(e.id), "properties" to listOf("id", "authentication")), "a"))), "a")
        val a = found.objects("list").firstOrNull()?.obj("authentication") ?: return null
        SenderCheck(a.str("spf") ?: "none", a.str("dkim") ?: "none", a.str("dmarc") ?: "none", a.str("policy") ?: "")
    } catch (e: kotlinx.coroutines.CancellationException) {
        throw e
    } catch (_: Exception) {
        null
    }
}
