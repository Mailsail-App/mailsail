package app.mailsail.android.core

import androidx.room.withTransaction
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.sync.Mutex
import kotlinx.coroutines.withContext
import kotlinx.coroutines.sync.withLock
import kotlinx.serialization.builtins.ListSerializer
import kotlinx.serialization.json.JsonObject
import kotlinx.serialization.json.JsonPrimitive
import java.time.Instant
import java.time.OffsetDateTime
import java.time.temporal.ChronoUnit

/**
 * Keeps the store in step with the server over JMAP.
 *
 * The first sync shows the newest 50 inbox messages after two requests,
 * then fills in the last 30 days (with bodies, for offline reading) page by
 * page. Later syncs ask only for changes (Mailbox/changes, Email/changes).
 */
class Sync(internal val client: JmapClient, internal val db: MailDb) {
    companion object {
        /** Messages marked read per request (the server takes up to 500). */
        const val READ_BATCH = 500
        const val OFFLINE_WINDOW_MS = 30L * 24 * 3600 * 1000
        const val FIRST_PAGE = 50
        const val PAGE_SIZE = 250
        const val OLDER_PAGE = 100
        const val BODY_BATCH = 40
        val SUMMARY_PROPS = listOf("id", "threadId", "mailboxIds", "keywords", "receivedAt", "from", "to", "cc",
            "replyTo", "subject", "preview", "hasAttachment", "avatar")
        val PART_PROPS = listOf("partId", "blobId", "type", "name", "cid", "disposition", "size")
        val SUMMARY_PROPS_WITHOUT_AVATAR = SUMMARY_PROPS - "avatar"

        fun parseDate(s: String): Long? =
            runCatching { Instant.parse(s).toEpochMilli() }.getOrNull()
                ?: runCatching { OffsetDateTime.parse(s).toInstant().toEpochMilli() }.getOrNull()

        fun utcDate(ms: Long): String = Instant.ofEpochMilli(ms).truncatedTo(ChronoUnit.SECONDS).toString()
    }

    internal val dao = db.mail()
    private var session: JmapSession? = null
    private val running = Mutex()

    /** Held while a draft is saved, sent or deleted: each changes its copy on the server. */
    internal val drafting = Mutex()
    private val flushing = Mutex()
    private val held = java.util.concurrent.ConcurrentHashMap<String, Held>()

    /** The held message just sent, once. */
    fun takeHeld(id: String): Held? = held.remove(id)

    /** Servers before sender pictures reject "avatar" as an unknown property. */
    @Volatile private var serverHasAvatars = true
    private val summaryProps get() = if (serverHasAvatars) SUMMARY_PROPS else SUMMARY_PROPS_WITHOUT_AVATAR

    /**
     * Runs [body], and once more without asking for "avatar" when the server
     * does not know that property; messages then show initials.
     */
    private suspend fun <T> withAvatarFallback(body: suspend () -> T): T =
        try {
            body()
        } catch (e: JmapError) {
            if (!serverHasAvatars || e.type != "invalidArguments" || e.description?.contains("avatar") != true) throw e
            serverHasAvatars = false
            body()
        }

    suspend fun currentSession(): JmapSession = session ?: client.session().also { session = it }

    /** The accounts to sync: every mail account the user can open, the primary one first. */
    suspend fun accounts(): List<String> {
        val s = currentSession()
        return s.accounts.entries.sortedWith(compareBy({ it.key != s.primaryMailAccount }, { it.value.name })).map { it.key }
    }

    /**
     * Brings every account up to date. Returns once the newest inbox mail is
     * stored. A call made while another runs waits for it and then syncs
     * again: what it was called for (a message just sent) may be newer.
     */
    suspend fun sync() = withContext(Dispatchers.Default) {
        running.withLock {
            // Read anew each time: access to a shared mailbox comes and goes.
            val s = client.session().also { session = it }
            val open = accounts()
            db.withTransaction {
                (dao.storedAccounts() - open.toSet()).forEach { dao.forgetAccount(it) }
                dao.saveMailAccounts(open.map { MailAccount(it, s.accounts.getValue(it).name) })
            }
            for (id in open) {
                if (dao.state("email:$id") == null) firstSync(id) else changes(id)
            }
        }
    }

    // First sync

    private suspend fun firstSync(account: String) {
        val s = currentSession()
        val answers = client.call(s, listOf(
            Invocation("Mailbox/get", args("accountId" to account), "m"),
            Invocation("Identity/get", args("accountId" to account), "i"),
        ))
        val mailboxes = client.result(answers, "m")
        // Who the user sends as; a read-only account has none.
        val identity = runCatching { client.result(answers, "i").objects("list").firstOrNull() }.getOrNull()
        db.withTransaction {
            dao.deleteMailboxes(account)
            dao.upsertMailboxes(mailboxes.objects("list").map { mailbox(it, account) })
            dao.setState("mailbox:$account", mailboxes.str("state"))
            dao.setState("identity:$account", identity?.str("id"))
            dao.setState("identityEmail:$account", identity?.str("email"))
            dao.setState("identityName:$account", identity?.str("name"))
            dao.setState("signature:$account", identity?.str("textSignature"))
            dao.setState("signatureHTML:$account", identity?.str("htmlSignature"))
            // Drafts are kept over a fresh start.
            dao.drafts(account).forEach { dao.listDraft(it) }
        }
        val inbox = dao.roleId(account, "inbox")
        // The newest 50 in the inbox first: these show at once.
        val filter = if (inbox != null) mapOf("inMailbox" to inbox) else emptyMap()
        val first = page(account, filter, 0, FIRST_PAGE)
        db.withTransaction {
            dao.save(first.emails)
            dao.setState("email:$account", first.state)
        }
    }

    /**
     * Fills in the last 30 days of every mailbox, then their bodies. Mail
     * older than that comes as a list is scrolled ([fetchOlder]).
     */
    suspend fun backfill() = withContext(Dispatchers.Default) {
        for (account in accounts()) {
            val since = utcDate(System.currentTimeMillis() - OFFLINE_WINDOW_MS)
            val done = dao.state("backfilled:$account")
            if (done != null) {
                // Versions before did not note how far back they went.
                if (done == "1") dao.setState("backfilled:$account", since)
                continue
            }
            val filter = mapOf("after" to since)
            var position = 0
            while (true) {
                val p = page(account, filter, position, PAGE_SIZE)
                db.withTransaction { dao.save(p.emails) }
                position += p.emails.size
                if (p.emails.isEmpty() || position >= p.total) break
            }
            fetchBodies(account)
            dao.setState("backfilled:$account", since)
        }
    }

    /**
     * Downloads the next page of mail older than what is here. Does nothing
     * when [older] is no longer where the stored mail ends.
     */
    suspend fun fetchOlder(older: OlderMail) = withContext(Dispatchers.Default) {
        suspend fun current() = olderMail(dao.edgesNow(older.mailbox, older.account), older.mailbox, older.account) == older
        if (!current()) return@withContext
        val label = labelOfList(older.mailbox)
        val filter = mapOf(
            "before" to utcDate(older.before),
            if (label != null) "hasKeyword" to label.second else "inMailbox" to older.mailbox,
        )
        var position = 0
        while (true) {
            val p = page(older.account, filter, position, OLDER_PAGE)
            position += p.emails.size
            // The filter knows whole seconds: the oldest one may have more mail.
            val before = p.emails.minOfOrNull { it.receivedAt }?.let { Math.floorDiv(it, 1000L) * 1000 + 1000 }
            val all = before == null || position >= p.total
            val onwards = before != null && before < older.before
            // The cache may have been cleared meanwhile.
            if (!current()) return@withContext
            db.withTransaction {
                dao.save(p.emails)
                if (all) dao.setState("older:${older.mailbox}", ALL_HERE)
                else if (onwards) dao.setState("older:${older.mailbox}", utcDate(before!!))
            }
            // A page all of one second: go on until an older one.
            if (all || onwards) return@withContext
        }
    }

    /**
     * Erases the mail stored here, but not drafts and messages waiting to be
     * sent, and gives the space back. The next [sync] downloads recent mail again.
     */
    suspend fun clearMail() = withContext(Dispatchers.IO) {
        running.withLock {
            db.withTransaction {
                dao.unlinkCached()
                dao.deleteCached()
                dao.forgetSynced()
            }
            val store = db.openHelper.writableDatabase
            store.execSQL("VACUUM")
            store.query("PRAGMA wal_checkpoint(TRUNCATE)").use { it.moveToFirst() }
        }
        Unit
    }

    private class Page(val emails: List<Email>, val total: Int, val state: String?)

    /** One page of a query's mail, stored; and how many ids the server answered with. */
    internal suspend fun query(account: String, filter: Map<String, Any?>, position: Int, limit: Int): kotlin.Pair<List<Email>, Int> {
        val p = page(account, filter, position, limit)
        db.withTransaction { dao.save(p.emails) }
        return p.emails to p.emails.size
    }

    private suspend fun page(account: String, filter: Map<String, Any?>, position: Int, limit: Int): Page =
        withAvatarFallback { pageOnce(account, filter, position, limit) }

    private suspend fun pageOnce(account: String, filter: Map<String, Any?>, position: Int, limit: Int): Page {
        val s = currentSession()
        val answers = client.call(s, listOf(
            Invocation("Email/query", args("accountId" to account, "filter" to filter,
                "sort" to listOf(mapOf("property" to "receivedAt", "isAscending" to false)),
                "position" to position, "limit" to limit, "calculateTotal" to true), "q"),
            Invocation("Email/get", args("accountId" to account, "properties" to summaryProps,
                "#ids" to ref("q", "Email/query", "/ids")), "g"),
        ))
        val q = client.result(answers, "q")
        val g = client.result(answers, "g")
        return Page(g.objects("list").map { email(it, account) }, q.int("total") ?: 0, g.str("state"))
    }

    /**
     * Downloads one message, without syncing the rest: for a tapped
     * notification. False when the server does not have it.
     */
    suspend fun fetchEmail(id: String, account: String): Boolean = withContext(Dispatchers.Default) {
        val s = currentSession()
        val g = withAvatarFallback {
            client.result(client.call(s, listOf(Invocation("Email/get",
                args("accountId" to account, "ids" to listOf(id), "properties" to summaryProps), "g"))), "g")
        }
        val e = g.objects("list").firstOrNull() ?: return@withContext false
        db.withTransaction { dao.save(listOf(email(e, account))) }
        true
    }

    /**
     * Downloads the whole conversation of [email] from the server, whatever
     * its age: earlier mail and replies in Sent that are not stored here.
     * Lists still show only the mail they have read; the bodies come when a
     * message is opened.
     */
    suspend fun loadConversation(email: Email) = withContext(Dispatchers.Default) {
        if (email.threadId.isEmpty()) return@withContext
        val s = currentSession()
        val account = email.accountId
        val found = withAvatarFallback {
            val answers = client.call(s, listOf(
                Invocation("Thread/get", args("accountId" to account, "ids" to listOf(email.threadId)), "t"),
                Invocation("Email/get", args("accountId" to account, "properties" to summaryProps,
                    "#ids" to ref("t", "Thread/get", "/list/*/emailIds")), "g"),
            ))
            client.result(answers, "g").objects("list").map { email(it, account) }
        }
        if (found.isNotEmpty()) db.withTransaction { dao.save(found) }
    }

    /** Downloads bodies of recent mail that has none yet. */
    suspend fun fetchBodies(account: String) {
        val since = System.currentTimeMillis() - OFFLINE_WINDOW_MS
        val s = currentSession()
        while (true) {
            val ids = dao.missingBodies(account, since, BODY_BATCH)
            if (ids.isEmpty()) return
            val g = client.result(client.call(s, listOf(Invocation("Email/get", args(
                "accountId" to account, "ids" to ids, "properties" to listOf("id", "textBody", "htmlBody", "bodyValues", "attachments"),
                "bodyProperties" to PART_PROPS,
                "fetchTextBodyValues" to true, "fetchHTMLBodyValues" to true, "maxBodyValueBytes" to 262_144,
            ), "b"))), "b")
            val found = g.objects("list")
            db.withTransaction {
                for (e in found) {
                    val id = e.str("id") ?: continue
                    val text = body(e, "textBody") ?: ""
                    val html = body(e, "htmlBody")
                    dao.setBody(id, text, if (html == text) null else html, e.objects("attachments").mapNotNull(::part))
                }
                // Gone on the server: drop them so the loop ends.
                dao.deleteEmails(ids - found.mapNotNull { it.str("id") }.toSet())
            }
        }
    }

    /** Downloads one message's body (opened, but older than the offline window). */
    suspend fun fetchBody(email: Email) {
        val s = currentSession()
        val g = client.result(client.call(s, listOf(Invocation("Email/get", args(
            "accountId" to email.accountId, "ids" to listOf(email.id), "properties" to listOf("id", "textBody", "htmlBody", "bodyValues", "attachments"),
                "bodyProperties" to PART_PROPS,
            "fetchTextBodyValues" to true, "fetchHTMLBodyValues" to true, "maxBodyValueBytes" to 262_144,
        ), "b"))), "b")
        val e = g.objects("list").firstOrNull() ?: return
        val text = body(e, "textBody") ?: ""
        val html = body(e, "htmlBody")
        dao.setBody(email.id, text, if (html == text) null else html, e.objects("attachments").mapNotNull(::part))
    }

    // Changes

    internal suspend fun refreshMailboxes(account: String) {
        val s = currentSession()
        val mailboxes = client.result(client.call(s, listOf(Invocation("Mailbox/get", args("accountId" to account), "m"))), "m")
        db.withTransaction {
            dao.deleteMailboxes(account)
            dao.upsertMailboxes(mailboxes.objects("list").map { mailbox(it, account) })
            dao.setState("mailbox:$account", mailboxes.str("state"))
        }
    }

    private suspend fun changes(account: String) {
        val s = currentSession()
        // Mailboxes: few, so fetch them all when anything changed.
        val mstate = dao.state("mailbox:$account")
        val mc = client.result(client.call(s, listOf(Invocation("Mailbox/changes",
            args("accountId" to account, "sinceState" to mstate), "c"))), "c")
        if (mc.str("newState") != mstate) {
            refreshMailboxes(account)
        }
        var since = dao.state("email:$account")
        while (since != null) {
            val state = since
            val (c, created, updated) = try {
                withAvatarFallback {
                    val answers = client.call(s, listOf(
                        Invocation("Email/changes", args("accountId" to account, "sinceState" to state, "maxChanges" to 500), "c"),
                        Invocation("Email/get", args("accountId" to account, "properties" to summaryProps,
                            "#ids" to ref("c", "Email/changes", "/created")), "n"),
                        Invocation("Email/get", args("accountId" to account, "properties" to summaryProps,
                            "#ids" to ref("c", "Email/changes", "/updated")), "u"),
                    ))
                    val c = client.result(answers, "c")
                    Triple(
                        c,
                        client.result(answers, "n").objects("list").map { email(it, account) },
                        client.result(answers, "u").objects("list").map { email(it, account) },
                    )
                }
            } catch (e: JmapError) {
                if (e.type != "cannotCalculateChanges") throw e
                resync(account)
                return
            }
            val destroyed = c.list("destroyed").mapNotNull { (it as? JsonPrimitive)?.content }
            db.withTransaction {
                dao.save(created + updated)
                dao.deleteEmails(destroyed)
                dao.setState("email:$account", c.str("newState"))
            }
            since = if (c.bool("hasMoreChanges") == true) c.str("newState") else null
        }
        fetchBodies(account)
    }

    /** Starts an account over: the server cannot tell what changed. */
    private suspend fun resync(account: String) {
        db.withTransaction {
            dao.unlinkAccount(account)
            dao.deleteAccountEmails(account)
            dao.setState("email:$account", null)
            dao.setState("backfilled:$account", null)
            dao.forgetOlder(account)
        }
        firstSync(account)
    }

    // Actions

    /** Marks read or unread, on the server and then here. */
    suspend fun setUnread(email: Email, unread: Boolean) {
        update(email, mapOf("keywords/\$seen" to if (unread) null else true))
        dao.setUnread(email.id, unread)
        // Badges observe mailbox totals, not the partially cached email list.
        refreshMailboxes(email.accountId)
    }

    /**
     * Marks every unread message in a mailbox read: on the server, which also has
     * mail not stored here, and then here. Returns how many.
     */
    suspend fun markAllRead(account: String, mailbox: String): Int = withContext(Dispatchers.Default) {
        val s = currentSession()
        var done = 0
        // Each round reads the unread mail left; the cap only guards against a
        // server that keeps answering with the same messages.
        for (round in 0 until 1000) {
            val q = client.result(client.call(s, listOf(Invocation("Email/query", args("accountId" to account,
                "filter" to mapOf("inMailbox" to mailbox, "notKeyword" to "\$seen"), "limit" to READ_BATCH), "q"))), "q")
            val ids = q.list("ids").mapNotNull { (it as? JsonPrimitive)?.takeIf { p -> p.isString }?.content }
            if (ids.isEmpty()) break
            val r = client.result(client.call(s, listOf(Invocation("Email/set", args("accountId" to account,
                "update" to ids.associateWith { mapOf("keywords/\$seen" to true) }), "s"))), "s")
            ids.forEach { checkSet(r, it) }
            done += ids.size
            if (ids.size < READ_BATCH) break
        }
        dao.markMailboxRead(account, mailbox)
        refreshMailboxes(account)
        done
    }

    suspend fun setFlagged(email: Email, flagged: Boolean) {
        update(email, mapOf("keywords/\$flagged" to if (flagged) true else null))
        dao.setFlagged(email.id, flagged)
    }

    /** Puts a label on a conversation's emails, or takes it off, on the server and then here. */
    suspend fun setLabel(emails: List<Email>, keyword: String, on: Boolean) {
        val account = emails.firstOrNull()?.accountId ?: return
        val path = "keywords/" + keyword.replace("~", "~0").replace("/", "~1")
        val s = currentSession()
        val r = client.result(client.call(s, listOf(Invocation("Email/set",
            args("accountId" to account, "update" to emails.associate { it.id to mapOf(path to if (on) true else null) }), "s"))), "s")
        emails.forEach { checkSet(r, it.id) }
        db.withTransaction {
            val cur = dao.emailsNow(emails.map { it.id })
            dao.save(cur.map { e -> e.copy(labels = if (on) (e.labels + keyword).distinct().sorted() else e.labels - keyword) })
        }
    }

    /** New replies in a muted conversation send no notifications. */
    suspend fun setMuted(emails: List<Email>, on: Boolean) = setLabel(emails.filter { !it.isDraft && it.isMuted != on }, MUTED, on)

    /**
     * Stores the labels of every account from the server; a server too old
     * to have labels leaves the list empty. The first time, it also reads
     * the keywords of the mail stored before labels came.
     */
    suspend fun refreshLabels(api: MobileApi) = withContext(Dispatchers.Default) {
        for (id in accounts()) {
            val list = try {
                api.labels(id).map { Label(it.id, id, it.name, it.keyword, it.color, it.unread) }
            } catch (e: ApiError) {
                if (e.status == 404) emptyList() else throw e
            }
            db.withTransaction {
                dao.deleteLabels(id)
                dao.insertLabels(list)
            }
            if (list.isNotEmpty() && dao.state("labels:$id") == null) {
                readKeywords(id)
                dao.setState("labels:$id", "1")
            }
        }
    }

    /** Reads the keywords of the account's stored mail again, in pages. */
    private suspend fun readKeywords(account: String) {
        val s = currentSession()
        for (page in dao.emailIds(account).chunked(PAGE_SIZE)) {
            val r = client.result(client.call(s, listOf(Invocation("Email/get",
                args("accountId" to account, "ids" to page, "properties" to listOf("id", "keywords")), "g"))), "g")
            val found = r.objects("list").mapNotNull { e ->
                e.str("id")?.let { it to (e.obj("keywords")?.keys?.filter { k -> !k.startsWith("\$") || k == MUTED }?.sorted() ?: emptyList()) }
            }.toMap()
            db.withTransaction {
                dao.save(dao.emailsNow(found.keys.toList()).filter { it.labels != found[it.id] }.map { it.copy(labels = found[it.id]!!) })
            }
        }
    }

    /** Moves into the account's Archive mailbox. */
    suspend fun archive(email: Email) {
        val archive = dao.roleId(email.accountId, "archive") ?: return
        if (archive in email.mailboxIds) return
        update(email, mapOf("mailboxIds" to mapOf(archive to true)))
        db.withTransaction { dao.save(listOf(email.copy(mailboxIds = listOf(archive)))) }
    }

    /** Moves to Trash (or deletes for good when already there). */
    suspend fun trash(email: Email) {
        val s = currentSession()
        val trash = dao.roleId(email.accountId, "trash")
        val move = trash != null && trash !in email.mailboxIds
        val a = if (move) {
            args("accountId" to email.accountId, "update" to mapOf(email.id to mapOf("mailboxIds" to mapOf(trash to true))))
        } else {
            args("accountId" to email.accountId, "destroy" to listOf(email.id))
        }
        checkSet(client.result(client.call(s, listOf(Invocation("Email/set", a, "s"))), "s"), email.id)
        db.withTransaction {
            if (move) dao.save(listOf(email.copy(mailboxIds = listOf(trash!!)))) else dao.deleteEmails(listOf(email.id))
        }
    }

    /** Applies one change to several messages. */
    internal suspend fun setAll(emails: List<Email>, patch: Map<String, Any?>) {
        val s = currentSession()
        for ((account, some) in emails.groupBy { it.accountId }) {
            val r = client.result(client.call(s, listOf(Invocation("Email/set",
                args("accountId" to account, "update" to some.associate { it.id to patch }), "s"))), "s")
            some.forEach { checkSet(r, it.id) }
        }
    }

    /** Moves messages to a mailbox of their account. */
    suspend fun move(emails: List<Email>, mailboxId: String) {
        if (emails.isEmpty()) return
        setAll(emails, mapOf("mailboxIds" to mapOf(mailboxId to true)))
        db.withTransaction { dao.save(emails.map { it.copy(mailboxIds = listOf(mailboxId)) }) }
        emails.map { it.accountId }.distinct().forEach { refreshMailboxes(it) }
    }

    /** Moves messages to Trash; those in Trash already are deleted, and drafts with what is kept of them here. */
    suspend fun trash(emails: List<Email>) {
        for ((account, some) in emails.groupBy { it.accountId }) {
            val bin = dao.roleId(account, "trash")
            val (movable, rest) = some.partition { bin != null && bin !in it.mailboxIds && !it.isDraft }
            if (bin != null) move(movable, bin)
            for (e in rest) {
                val item = if (e.isDraft) (if (e.id.startsWith(LOCAL_DRAFT)) dao.outboxItem(e.id.removePrefix(LOCAL_DRAFT)) else dao.draftOf(e.id)) else null
                if (item != null) discardDraft(item) else destroy(e)
            }
        }
    }

    /** Deletes for good all that is in a mailbox now, on the server and here. */
    suspend fun empty(box: Mailbox) {
        val s = currentSession()
        // Not what arrives while it is emptied.
        val filter = mapOf("operator" to "AND", "conditions" to listOf(mapOf("inMailbox" to box.id), mapOf("before" to utcDate(System.currentTimeMillis()))))
        while (true) {
            val ids = client.result(client.call(s, listOf(Invocation("Email/query", args("accountId" to box.accountId, "filter" to filter, "limit" to 500), "q"))), "q").list("ids").mapNotNull { (it as? JsonPrimitive)?.content }
            if (ids.isEmpty()) break
            val r = client.result(client.call(s, listOf(Invocation("Email/set", args("accountId" to box.accountId, "destroy" to ids), "s"))), "s")
            // One that cannot be deleted would come back for ever.
            ids.forEach { checkSet(r, it) }
            db.withTransaction { dao.deleteEmails(ids) }
        }
        refreshMailboxes(box.accountId)
    }

    private suspend fun destroy(e: Email) {
        checkSet(client.result(client.call(currentSession(), listOf(Invocation("Email/set",
            args("accountId" to e.accountId, "destroy" to listOf(e.id)), "s"))), "s"), e.id)
        db.withTransaction { dao.deleteEmails(listOf(e.id)) }
    }

    suspend fun setUnread(emails: List<Email>, unread: Boolean) {
        val changed = emails.filter { it.isUnread != unread && !it.id.startsWith(LOCAL_DRAFT) }
        if (changed.isEmpty()) return
        setAll(changed, mapOf("keywords/\$seen" to if (unread) null else true))
        dao.setUnread(changed.map { it.id }, unread)
        changed.map { it.accountId }.distinct().forEach { refreshMailboxes(it) }
    }

    suspend fun setFlagged(emails: List<Email>, flagged: Boolean) {
        val changed = emails.filter { it.isFlagged != flagged && !it.id.startsWith(LOCAL_DRAFT) }
        if (changed.isEmpty()) return
        setAll(changed, mapOf("keywords/\$flagged" to if (flagged) true else null))
        dao.setFlagged(changed.map { it.id }, flagged)
    }

    /** Puts an email back in the mailboxes it was in before it was moved. */
    suspend fun putBack(email: Email) {
        update(email, mapOf("mailboxIds" to email.mailboxIds.associateWith { true }))
        db.withTransaction { dao.save(listOf(email)) }
        refreshMailboxes(email.accountId)
    }

    private suspend fun update(email: Email, patch: Map<String, Any?>) {
        val s = currentSession()
        val r = client.result(client.call(s, listOf(Invocation("Email/set",
            args("accountId" to email.accountId, "update" to mapOf(email.id to patch)), "s"))), "s")
        checkSet(r, email.id)
    }

    // Outbox

    /**
     * Sends what is waiting in the outbox. Safe to call at any time and again
     * after a failure: a message whose send went through although the answer
     * was lost is found by its Message-ID and not sent twice. Returns how many were sent.
     */
    suspend fun flushOutbox(): Int = withContext(Dispatchers.Default) {
        var sent = 0
        // One at a time: a message on its way must not be sent by two.
        flushing.withLock { for (item in dao.outbox()) {
            try {
                drafting.withLock { send(dao.outboxItem(item.id) ?: item) }
                db.withTransaction {
                    dao.dropAttachments(item.id)
                    dao.sent(item.id)
                }
                sent++
            } catch (e: JmapError) {
                // The server refused this message: keep it, with the reason, and go on with the others.
                dao.failed(item.id, e.message)
            }
            // Network and auth errors end the flush; the caller retries when the network returns.
        } }
        if (sent > 0) runCatching { sync() }
        sent
    }

    suspend fun enqueue(
        account: String, to: List<Address>, cc: List<Address>, subject: String, body: String, inReplyTo: String?,
        attachments: List<OutboxAttachment> = emptyList(),
    ): OutboxItem {
        val item = OutboxItem(java.util.UUID.randomUUID().toString(), account, to, cc, subject, body, inReplyTo, System.currentTimeMillis())
        db.withTransaction {
            dao.enqueue(item)
            dao.addAttachments(attachments.mapIndexed { i, a -> a.copy(outboxId = item.id, position = i) })
        }
        return item
    }

    /** A message's attachments on the server: forwarded along without downloading them. */
    suspend fun attachments(email: Email): List<Part> = attachments(email.accountId, email.id)

    internal suspend fun attachments(account: String, emailId: String): List<Part> {
        val g = client.result(client.call(currentSession(), listOf(Invocation("Email/get", args(
            "accountId" to account, "ids" to listOf(emailId), "properties" to listOf("attachments"), "bodyProperties" to PART_PROPS - "partId",
        ), "g"))), "g")
        return g.objects("list").firstOrNull()?.objects("attachments").orEmpty().mapNotNull(::part)
    }

    private fun part(p: JsonObject): Part? {
        val blob = p.str("blobId") ?: return null
        return Part(blob, (p.str("type") ?: "application/octet-stream").lowercase(), p.str("name") ?: "",
            p.str("cid")?.trim('<', '>', ' ')?.takeIf { it.isNotEmpty() }, p.str("disposition"), (p.int("size") ?: 0).toLong())
    }

    /** A file of a message, from the server. */
    suspend fun download(account: String, part: Part): ByteArray = client.download(currentSession(), account, part)

    /** The message's files, each uploaded unless the server has it already; a blobId is kept as soon as it is known. */
    internal suspend fun uploadAttachments(item: OutboxItem, s: JmapSession): List<OutboxAttachment> =
        dao.attachments(item.id).map { a ->
            val data = a.data
            if (a.blobId != null || data == null) a
            else client.upload(s, item.accountId, data, a.type).also { dao.uploaded(a.id, it) }.let { a.copy(blobId = it) }
        }.filter { it.blobId != null }

    private suspend fun send(item: OutboxItem) {
        val s = currentSession()
        val account = item.accountId
        val identity = dao.state("identity:$account") ?: throw JmapError("forbidden", "This mailbox cannot send.")
        val drafts = dao.roleId(account, "drafts") ?: throw JmapError("notFound", "The mailbox has no Drafts folder.")

        // Did an earlier try get through?
        val found = client.result(client.call(s, listOf(
            Invocation("Email/query", args("accountId" to account,
                "filter" to mapOf("header" to listOf("Message-ID", item.messageId))), "q"),
            Invocation("Email/get", args("accountId" to account, "properties" to listOf("id", "mailboxIds", "keywords"),
                "#ids" to ref("q", "Email/query", "/ids")), "g"),
        )), "g").objects("list")
        if (found.any { it.obj("keywords")?.bool("\$draft") != true }) return // already sent

        // A time that passed while the device was offline means now.
        val later = item.sendAt?.takeIf { it > System.currentTimeMillis() }
        val target = dao.roleId(account, if (later != null) "scheduled" else "sent")
        if (later != null && target == null) throw JmapError("notFound", "This mailbox cannot send at a set time.")
        val onSuccess = buildMap<String, Any?> {
            put("keywords/\$draft", null)
            put("mailboxIds/$drafts", null)
            if (target != null) put("mailboxIds/$target", true)
        }
        val calls = mutableListOf<Invocation>()
        val draft = found.firstOrNull()?.str("id") // created before, never submitted
        if (draft == null) {
            val files = uploadAttachments(item, s)
            val email = message(item, files, drafts, s, final = true).toMutableMap()
            if (later != null) {
                // Dated when it goes out.
                email["sentAt"] = utcDate(later)
                email["receivedAt"] = utcDate(later)
            }
            calls += Invocation("Email/set", json(buildMap<String, Any?> {
                put("accountId", account)
                put("create", mapOf("e" to email))
                item.draftEmailId?.let { put("destroy", listOf(it)) }
            }) as JsonObject, "c")
        }
        val submission = buildMap<String, Any?> {
            put("identityId", identity)
            put("emailId", draft ?: "#e")
            if (later != null || item.hold > 0) {
                val hold = if (later != null) mapOf("HOLDUNTIL" to utcDate(later)) else mapOf("HOLDFOR" to item.hold.toString())
                put("envelope", mapOf(
                    "mailFrom" to mapOf("email" to (dao.state("identityEmail:$account") ?: ""), "parameters" to hold),
                    "rcptTo" to (item.to + item.cc + item.bcc).distinctBy { it.email.lowercase() }.map { mapOf("email" to it.email) },
                ))
            }
        }
        calls += Invocation("EmailSubmission/set", args(
            "accountId" to account,
            "create" to mapOf("s" to submission),
            "onSuccessUpdateEmail" to mapOf("#s" to onSuccess),
        ), "s")
        val answers = client.call(s, calls)
        var made = draft
        if (draft == null) {
            val c = client.result(answers, "c")
            if (c.obj("notCreated")?.obj("e")?.str("type") == "blobNotFound") dao.forgetUploads(item.id)
            checkSet(c, "e")
            made = c.obj("created")?.obj("e")?.str("id")
        }
        val sent = client.result(answers, "s")
        checkSet(sent, "s")
        val submissionId = sent.obj("created")?.obj("s")?.str("id")
        if (later == null && item.hold > 0 && submissionId != null && made != null) {
            held[item.id] = Held(OutboxDraft(item, dao.attachments(item.id)), submissionId, made)
        }
    }

    /** The JMAP Email for a message: a draft, or [final], the one sent. */
    internal suspend fun message(item: OutboxItem, files: List<OutboxAttachment>, drafts: String, s: JmapSession, final: Boolean): Map<String, Any?> {
        val account = item.accountId
        val addresses = ListSerializer(Address.serializer())
        val answered = item.replyEmailId?.let { replyThread(it, account, s) } ?: item.inReplyTo?.let { listOf(it) to listOf(it) }
        return buildMap {
            put("mailboxIds", mapOf(drafts to true))
            put("keywords", mapOf("\$draft" to true, "\$seen" to true))
            put("from", listOf(mapOf("email" to (dao.state("identityEmail:$account") ?: ""), "name" to (dao.state("identityName:$account") ?: ""))))
            if (item.to.isNotEmpty()) put("to", plainJson.encodeToJsonElement(addresses, item.to))
            if (item.cc.isNotEmpty()) put("cc", plainJson.encodeToJsonElement(addresses, item.cc))
            if (item.bcc.isNotEmpty()) put("bcc", plainJson.encodeToJsonElement(addresses, item.bcc))
            put("subject", item.subject)
            // Names the send, so only the message that is sent has it.
            if (final) put("messageId", listOf(item.messageId))
            if (files.isEmpty() && item.bodyHtml == null) {
                put("bodyStructure", mapOf("type" to "text/plain", "partId" to "1"))
            } else {
                put("textBody", listOf(mapOf("type" to "text/plain", "partId" to "1")))
                if (item.bodyHtml != null) put("htmlBody", listOf(mapOf("type" to "text/html", "partId" to "2")))
                put("attachments", files.map { f ->
                    buildMap<String, Any?> {
                        put("blobId", f.blobId)
                        put("type", f.type)
                        put("name", f.name)
                        put("disposition", if (f.cid != null) "inline" else "attachment")
                        if (f.cid != null) put("cid", f.cid)
                    }
                })
            }
            put("bodyValues", buildMap<String, Any?> {
                put("1", mapOf("value" to item.body))
                if (item.bodyHtml != null) put("2", mapOf("value" to item.bodyHtml))
            })
            if (answered != null) {
                put("inReplyTo", answered.first)
                put("references", answered.second)
            }
        }
    }

    /**
     * The In-Reply-To and References of a reply to the message [id] (RFC
     * 5322 §3.6.4), from the server. Null when it is gone or has no
     * Message-ID: the reply is sent all the same, as a message of its own.
     */
    private suspend fun replyThread(id: String, account: String, s: JmapSession): kotlin.Pair<List<String>, List<String>>? {
        val e = try {
            client.result(client.call(s, listOf(Invocation("Email/get",
                args("accountId" to account, "ids" to listOf(id), "properties" to listOf("id", "messageId", "references")), "r"))), "r")
                .objects("list").firstOrNull()
        } catch (_: JmapError) {
            null
        } ?: return null
        fun strings(key: String) = e.list(key).mapNotNull { (it as? JsonPrimitive)?.takeIf { p -> p.isString }?.content }
        val ids = strings("messageId")
        return if (ids.isEmpty()) null else ids to (strings("references") + ids).distinct()
    }

    // Decoding

    internal fun checkSet(r: JsonObject, id: String) {
        for (key in listOf("notUpdated", "notDestroyed", "notCreated")) {
            val e = r.obj(key)?.obj(id) ?: continue
            throw JmapError(e.str("type") ?: "serverFail", e.str("description"))
        }
    }

    private fun mailbox(m: JsonObject, account: String) = Mailbox(
        id = m.str("id") ?: "", accountId = account, name = m.str("name") ?: "", role = m.str("role"),
        parentId = m.str("parentId"), sortOrder = m.int("sortOrder") ?: 0,
        totalEmails = m.int("totalEmails") ?: 0, unreadEmails = m.int("unreadEmails") ?: 0,
    )

    internal fun addresses(e: JsonObject, key: String) =
        e.objects(key).mapNotNull { a -> a.str("email")?.let { Address(a.str("name"), it) } }

    private fun email(e: JsonObject, account: String): Email {
        val id = e.str("id")
        val received = e.str("receivedAt")?.let(::parseDate)
        if (id == null || received == null) throw JmapError("invalidResponse", "An email without id or date")
        val keywords = e.obj("keywords")
        val from = addresses(e, "from").firstOrNull()
        return Email(
            id = id, accountId = account, threadId = e.str("threadId") ?: id, receivedAt = received,
            fromName = from?.name, fromEmail = from?.email, to = addresses(e, "to"), cc = addresses(e, "cc"),
            subject = e.str("subject") ?: "", preview = e.str("preview") ?: "", hasAttachment = e.bool("hasAttachment") ?: false,
            isUnread = keywords?.bool("\$seen") != true, isFlagged = keywords?.bool("\$flagged") == true,
            mailboxIds = e.obj("mailboxIds")?.keys?.sorted() ?: emptyList(),
            labels = keywords?.keys?.filter { !it.startsWith("\$") || it == MUTED }?.sorted() ?: emptyList(),
            avatar = e.str("avatar"), replyTo = addresses(e, "replyTo"), isDraft = keywords?.bool("\$draft") == true,
        )
    }

    internal fun body(e: JsonObject, key: String): String? {
        val parts = e.objects(key)
        if (parts.isEmpty()) return null
        val values = parts.mapNotNull { p -> p.str("partId")?.let { e.obj("bodyValues")?.obj(it)?.str("value") } }
        return values.takeIf { it.isNotEmpty() }?.joinToString("\n")
    }
}
