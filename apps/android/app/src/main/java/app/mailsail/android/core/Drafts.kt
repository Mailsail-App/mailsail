package app.mailsail.android.core

import androidx.room.withTransaction
import kotlinx.coroutines.sync.withLock

/** A draft with its files, to go on writing. */
class OutboxDraft(val item: OutboxItem, val attachments: List<OutboxAttachment>)

/** A message sent with a hold: until it is over, sending can be undone. */
class Held(val draft: OutboxDraft, val submissionId: String, val emailId: String)

/**
 * Writes the item and its files. A file already stored is not written again
 * (it may be large) and keeps the blobId of its upload.
 */
internal suspend fun MailDao.put(item: OutboxItem, files: List<OutboxAttachment>) {
    enqueue(item)
    val have = attachmentIds(item.id).toSet()
    removeAttachments((have - files.map { it.id }.toSet()).toList())
    files.forEachIndexed { i, f -> if (f.id in have) placeAttachment(f.id, i, f.cid) else addAttachments(listOf(f.copy(outboxId = item.id, position = i))) }
}

/** Shows a draft in the Drafts mailbox as it is on this device. */
internal suspend fun MailDao.listDraft(item: OutboxItem, threadId: String? = null) {
    val drafts = roleId(item.accountId, "drafts") ?: return
    val id = item.rowId
    val thread = threadId ?: emailNow(id)?.threadId ?: item.replyEmailId?.let { emailNow(it)?.threadId } ?: id
    val attached = attachments(item.id).any { it.cid == null }
    save(listOf(Email(
        id = id, accountId = item.accountId, threadId = thread, receivedAt = System.currentTimeMillis(),
        fromName = state("identityName:${item.accountId}"), fromEmail = state("identityEmail:${item.accountId}"), to = item.to, cc = item.cc,
        subject = item.subject, preview = item.body.split(Regex("\\s+")).filter { it.isNotEmpty() }.take(40).joinToString(" "),
        hasAttachment = attached, isUnread = false, isFlagged = false, mailboxIds = listOf(drafts),
        bodyText = item.body, bodyHtml = item.bodyHtml, isDraft = true, files = emptyList(),
    )))
}

internal suspend fun MailDao.unlistDraft(item: OutboxItem) = deleteEmails(listOfNotNull(LOCAL_DRAFT + item.id, item.draftEmailId))

/** Keeps a message being written, and lists it in Drafts at once. [pushDraft] brings it to the server. */
suspend fun Sync.saveDraft(draft: OutboxItem, attachments: List<OutboxAttachment>) = db.withTransaction {
    var item = draft.copy(isDraft = true, hold = 0, sendAt = null)
    dao.outboxItem(item.id)?.let { old ->
        if (!old.isDraft) return@withTransaction // on its way out already
        item = item.copy(revision = old.revision, pushedRevision = old.pushedRevision, draftEmailId = old.draftEmailId ?: item.draftEmailId)
    }
    item = item.copy(revision = item.revision + 1)
    dao.put(item, attachments)
    dao.listDraft(item)
}

/** Queues a message for sending; one that was a draft stops being one. */
suspend fun Sync.queue(message: OutboxItem, attachments: List<OutboxAttachment>) = db.withTransaction {
    val item = message.copy(isDraft = false, draftEmailId = dao.outboxItem(message.id)?.draftEmailId ?: message.draftEmailId)
    dao.put(item, attachments)
    dao.unlistDraft(item)
}

/** Brings every changed draft to the server. A draft the server refuses stays on the device. */
suspend fun Sync.pushDrafts() {
    for (id in dao.unsavedDrafts()) {
        try {
            pushDraft(id)
        } catch (_: JmapError) {
        }
    }
}

/** Saves a draft on the server in place of its last copy there. */
suspend fun Sync.pushDraft(id: String) {
    drafting.withLock { pushDraftNow(id) }
}

private suspend fun Sync.pushDraftNow(id: String) {
    val item = dao.outboxItem(id) ?: return
    if (!item.isDraft || item.revision == item.pushedRevision) return
    val account = item.accountId
    val s = currentSession()
    val drafts = dao.roleId(account, "drafts") ?: return
    val files = uploadAttachments(item, s)
    val r = client.result(client.call(s, listOf(Invocation("Email/set", json(buildMap<String, Any?> {
        put("accountId", account)
        put("create", mapOf("d" to message(item, files, drafts, s, final = false)))
        item.draftEmailId?.let { put("destroy", listOf(it)) }
    }) as kotlinx.serialization.json.JsonObject, "d"))), "d")
    if (r.obj("notCreated")?.obj("d")?.str("type") == "blobNotFound") dao.forgetUploads(id)
    checkSet(r, "d")
    val made = r.obj("created")?.obj("d")
    val newId = made?.str("id") ?: return
    val kept = db.withTransaction {
        val now = dao.outboxItem(id) ?: return@withTransaction false
        dao.unlistDraft(now)
        val saved = now.copy(draftEmailId = newId, pushedRevision = item.revision)
        dao.enqueue(saved)
        if (saved.isDraft) dao.listDraft(saved, made.str("threadId"))
        true
    }
    if (!kept) {
        // Discarded meanwhile: take the copy just made away again.
        client.call(s, listOf(Invocation("Email/set", args("accountId" to account, "destroy" to listOf(newId)), "x")))
    } else if (files.any { it.data == null }) {
        pointFiles(id, newId, account)
    }
}

/**
 * Files taken from another message are named by their place in it. In a
 * draft opened from the server that is its own last copy, which is gone once
 * it is saved again: name them by their place in the new one.
 */
internal suspend fun Sync.pointFiles(id: String, emailId: String, account: String) {
    val parts = attachments(account, emailId).toMutableList()
    for (f in dao.attachments(id).filter { it.data == null }) {
        val i = parts.indexOfFirst { if (f.cid != null) it.cid == f.cid else it.cid == null && it.name == f.name && it.size == f.size }
        if (i >= 0) dao.uploaded(f.id, parts.removeAt(i).blobId)
    }
}

/** A draft to go on writing: as left on this device, else as the server has it (written on the web or another device). */
suspend fun Sync.draft(email: Email): OutboxDraft {
    val local = if (email.id.startsWith(LOCAL_DRAFT)) dao.outboxItem(email.id.removePrefix(LOCAL_DRAFT)) else dao.draftOf(email.id)
    if (local != null && local.isDraft) return OutboxDraft(shownFrom(local, email.id), dao.attachments(local.id))
    val g = client.result(client.call(currentSession(), listOf(Invocation("Email/get", args(
        "accountId" to email.accountId, "ids" to listOf(email.id),
        "properties" to listOf("id", "to", "cc", "bcc", "subject", "inReplyTo", "textBody", "htmlBody", "bodyValues"),
        "fetchTextBodyValues" to true, "fetchHTMLBodyValues" to true,
    ), "g"))), "g")
    val e = g.objects("list").firstOrNull() ?: throw JmapError("notFound", null)
    val parts = attachments(email)
    val text = (body(e, "textBody") ?: "").replace("\r\n", "\n")
    val html = (if (e.objects("htmlBody").any { it.str("type") == "text/html" }) body(e, "htmlBody") else null) ?: text.takeIf(EmailHtml::looksLikeHtml)

    var rich = RichText.plain(text)
    var original: ComposeOriginal? = null
    val files = mutableListOf<OutboxAttachment>()
    val placed = mutableListOf<ComposeState.Placed>()
    val shown = mutableSetOf<String>()
    if (html != null) {
        val (typed, quote) = RichText.split(html)
        rich = RichText.html(typed)
        // The images among the text are fetched, to show and to keep: the
        // server's copy of the draft goes when it is saved again.
        for (image in rich.images) {
            if (!shown.add(image.cid.lowercase())) continue
            val part = parts.firstOrNull { it.cid.equals(image.cid, ignoreCase = true) } ?: continue
            val data = download(email.accountId, part)
            val file = OutboxAttachment(name = part.name, type = part.type, size = data.size.toLong(), data = data, cid = image.cid)
            files += file
            placed += ComposeState.Placed(file.id, image.width ?: 640)
        }
        val have = files.mapNotNull { it.cid?.lowercase() }.toSet()
        rich = rich.keepingImages { it.cid.lowercase() in have }
        if (quote != null) {
            val cids = EmailHtml.sanitize(quote).cids
            val own = parts.mapNotNull { p ->
                val cid = cids.firstOrNull { it.equals(p.cid, ignoreCase = true) }
                if (cid == null || !shown.add(cid.lowercase())) null
                else QuoteFile(java.util.UUID.randomUUID().toString(), p.blobId, p.type, p.name, p.size, cid)
            }
            original = ComposeOriginal(email.id, quote, ComposeBody.wholeQuote(quote, own))
            files += own.map(OutboxAttachment::of)
        }
    }
    files += parts.filter { it.cid?.lowercase() !in shown }.map(OutboxAttachment::forwarding)

    val to = addresses(e, "to")
    val cc = addresses(e, "cc")
    val bcc = addresses(e, "bcc")
    fun field(list: List<Address>) = list.joinToString("") { it.email + ", " }
    val state = ComposeState(field(to), field(cc), field(bcc), rich.text, original, placed, rich)
    val item = OutboxItem(
        id = java.util.UUID.randomUUID().toString(), accountId = email.accountId, to = to, cc = cc,
        subject = e.str("subject") ?: "", body = text, inReplyTo = (e.list("inReplyTo").firstOrNull() as? kotlinx.serialization.json.JsonPrimitive)?.content,
        createdAt = System.currentTimeMillis(), bcc = bcc, isDraft = true, draftEmailId = email.id,
        compose = plainJson.encodeToString(ComposeState.serializer(), state),
    )
    return OutboxDraft(item, files)
}

/** A quote read back from a draft shows its images from the draft, whose copy on the server changes with every save. */
private fun shownFrom(item: OutboxItem, emailId: String): OutboxItem {
    val state = item.composeState
    val original = state?.original?.takeIf { it.quote.whole } ?: return item
    return item.copy(compose = plainJson.encodeToString(ComposeState.serializer(), state.copy(original = original.copy(emailId = emailId))))
}

/** Deletes a draft here and on the server. */
suspend fun Sync.discardDraft(draft: OutboxItem) {
    drafting.withLock { discardDraftNow(draft) }
}

private suspend fun Sync.discardDraftNow(draft: OutboxItem) {
    val copy = db.withTransaction {
        val stored = dao.outboxItem(draft.id)
        if (stored != null && !stored.isDraft) return@withTransaction null // on its way out already
        dao.dropAttachments(draft.id)
        dao.forget(draft.id)
        dao.unlistDraft(stored ?: draft)
        stored?.draftEmailId ?: draft.draftEmailId
    } ?: return
    client.call(currentSession(), listOf(Invocation("Email/set", args("accountId" to draft.accountId, "destroy" to listOf(copy)), "x")))
}

/** Stops a held message and makes it a draft again; returns its row in Drafts. Fails when it has left already. */
suspend fun Sync.undoSend(h: Held): String {
    val account = h.draft.item.accountId
    val r = client.result(client.call(currentSession(), listOf(Invocation("EmailSubmission/set",
        args("accountId" to account, "update" to mapOf(h.submissionId to mapOf("undoStatus" to "canceled"))), "u"))), "u")
    checkSet(r, h.submissionId)
    // A new id: the old one names the message that was stopped. Its copy is
    // replaced like any draft's when this one is saved.
    val item = h.draft.item.copy(id = java.util.UUID.randomUUID().toString(), isDraft = true, hold = 0, draftEmailId = h.emailId, revision = 0, pushedRevision = 0)
    saveDraft(item, h.draft.attachments)
    // Stopped and kept here: what follows can wait for the network.
    quietly { pointFiles(item.id, h.emailId, account) }
    quietly { pushDraft(item.id) }
    quietly { sync() }
    return (dao.outboxItem(item.id) ?: item).rowId
}

/** Runs something that may fail without harm. */
internal suspend fun quietly(block: suspend () -> Unit) {
    try {
        block()
    } catch (e: kotlinx.coroutines.CancellationException) {
        throw e
    } catch (_: Exception) {
    }
}
