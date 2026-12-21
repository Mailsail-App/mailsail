package app.mailsail.android

import androidx.test.ext.junit.runners.AndroidJUnit4
import androidx.test.platform.app.InstrumentationRegistry
import app.mailsail.android.core.Address
import app.mailsail.android.core.ApiError
import app.mailsail.android.core.DeviceInput
import app.mailsail.android.core.Email
import app.mailsail.android.core.JmapClient
import app.mailsail.android.core.JmapError
import app.mailsail.android.core.MailDb
import app.mailsail.android.core.Mailbox
import app.mailsail.android.core.MobileApi
import app.mailsail.android.core.OutboxAttachment
import app.mailsail.android.core.Sync
import app.mailsail.android.core.mailAccounts
import app.mailsail.android.core.str
import kotlinx.coroutines.flow.first
import kotlinx.coroutines.runBlocking
import kotlinx.serialization.json.JsonObject
import kotlinx.serialization.json.jsonArray
import okhttp3.HttpUrl.Companion.toHttpUrl
import org.junit.After
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertTrue
import org.junit.Assert.fail
import org.junit.Test
import org.junit.runner.RunWith
import java.io.File
import java.util.UUID

/** The sync core against the seeded server, without the UI. */
@RunWith(AndroidJUnit4::class)
class SyncTest {
    private val context = InstrumentationRegistry.getInstrumentation().targetContext
    private val file = File(context.cacheDir, "test-${UUID.randomUUID()}.db")
    private var db: MailDb? = null

    @After fun tearDown() {
        db?.close()
        MailDb.delete(file)
    }

    private suspend fun signIn(email: String): Pair<Sync, String> {
        val name = "Sync test ${UUID.randomUUID().toString().take(6)}"
        val s = MobileApi(TestServer.url.toHttpUrl()).login(email, TestServer.PASSWORD, null, DeviceInput(name, "android", "test", "1"))
        val d = MailDb.open(context, file, ByteArray(32) { 7 })
        db = d
        return Sync(JmapClient(s.jmapUrl, s.token), d) to name
    }

    /** M6: the newest 50 of a 100,000-message mailbox are stored within 3 s. */
    @Test fun firstSyncOfAHugeMailbox() = runBlocking {
        val (sync, _) = signIn("lee@northquay.co")
        val start = System.nanoTime()
        sync.sync()
        val took = (System.nanoTime() - start) / 1e9
        println("first sync of the huge mailbox took $took s")
        assertTrue("took $took s", took < 3)
        val inbox = db!!.mail().roleId(sync.accounts().first(), "inbox")!!
        assertEquals(50, db!!.mail().emails(inbox, 100).first().size)
    }

    @Test fun readActionsRefreshUnreadCountsWithoutFullSync() = runBlocking {
        val (sync, _) = signIn("lee@northquay.co")
        sync.sync()
        val dao = db!!.mail()
        val account = sync.accounts().first()
        val inbox = dao.roleId(account, "inbox")!!
        val email = dao.emails(inbox, 50).first().first { it.isUnread }
        val before = dao.mailbox(inbox)!!
        val emailState = dao.state("email:$account")
        assertTrue(before.unreadEmails > dao.emailCount())
        dao.upsertMailboxes(listOf(Mailbox("other-inbox", "other-account", "Other inbox", "inbox", null, 0, 9, 7)))
        val totalBefore = dao.mailboxes().first().filter { it.role == "inbox" }.sumOf { it.unreadEmails }

        for (unread in listOf(false, false, true, true)) {
            // Reuse the stale row to catch double-decrementing on repeat reads.
            sync.setUnread(email, unread)
            val after = dao.mailbox(inbox)!!
            val delta = if (unread) 0 else 1
            assertEquals(unread, dao.emailNow(email.id)!!.isUnread)
            assertEquals(before.unreadEmails - delta, after.unreadEmails)
            assertEquals(before.totalEmails, after.totalEmails)
            assertEquals(totalBefore - delta, dao.mailboxes().first().filter { it.role == "inbox" }.sumOf { it.unreadEmails })
            assertEquals(7, dao.mailbox("other-inbox")!!.unreadEmails)
            assertEquals(emailState, dao.state("email:$account"))
            assertEquals(50, dao.emailCount())
        }

        try {
            sync.setUnread(email.copy(id = UUID.randomUUID().toString()), false)
            fail("marking a missing message read succeeded")
        } catch (_: JmapError) {
            assertEquals(before.unreadEmails, dao.mailbox(inbox)!!.unreadEmails)
        }
    }

    /** Access to a shared mailbox given and taken away while signed in. */
    @Test fun sharedMailboxComesAndGoes() = runBlocking {
        val (sync, _) = signIn("ana@northquay.co")
        sync.sync()
        val dao = db!!.mail()
        val own = sync.accounts().first()
        val admin = Web("owner@northquay.co")
        val address = "a-team-${UUID.randomUUID().toString().take(6)}@northquay.co"
        val shared = admin.sharedMailbox(address)
        val ana = admin.userId("ana@northquay.co")

        admin.setAccess(shared, ana, "read")
        sync.sync()
        // Named, and the user's own first although the other sorts before it.
        assertEquals(listOf(own to "ana@northquay.co", shared to address), dao.mailAccounts().first().map { it.id to it.address })
        assertTrue(dao.roleId(shared, "inbox") != null)

        admin.json("DELETE", "/api/v1/admin/mailboxes/$shared/members/$ana")
        sync.sync()
        assertEquals(listOf(own), dao.mailAccounts().first().map { it.id })
        assertEquals(0, dao.mailboxCount(shared))
        assertEquals(null, dao.state("email:$shared"))
        assertTrue(dao.mailboxCount(own) > 0)
        admin.json("DELETE", "/api/v1/admin/mailboxes/$shared")
        Unit
    }

    @Test fun cacheIsEncrypted() = runBlocking {
        val (sync, _) = signIn("ana@northquay.co")
        sync.sync()
        db!!.close()
        db = null
        val header = file.readBytes().take(16).toByteArray().decodeToString()
        assertFalse("plain SQLite on disk", header.startsWith("SQLite format 3"))
        // The wrong key opens nothing.
        val wrong = MailDb.open(context, file, ByteArray(32) { 8 })
        try {
            wrong.mail().emailCount()
            fail("opened with the wrong key")
        } catch (_: Exception) {
        } finally {
            wrong.close()
        }
    }

    /** Mark all as read reaches mail not stored here, and the counts follow without a full sync. */
    @Test fun markAllRead() = runBlocking {
        val senderFile = File(context.cacheDir, "test-${UUID.randomUUID()}.db")
        val senderDb = MailDb.open(context, senderFile, ByteArray(32) { 9 })
        try {
            val s = MobileApi(TestServer.url.toHttpUrl()).login("owner@northquay.co", TestServer.PASSWORD, null,
                DeviceInput("Sync test sender", "android", "test", "1"))
            val sender = Sync(JmapClient(s.jmapUrl, s.token), senderDb)
            sender.sync()
            val from = sender.accounts().first()
            val (sync, _) = signIn("ana@northquay.co")
            sync.sync()
            val subject = "Unread ${UUID.randomUUID().toString().take(8)}"
            repeat(3) { sender.enqueue(from, listOf(Address(email = "ana@northquay.co")), emptyList(), "$subject $it", "Later.", null) }
            assertEquals(3, sender.flushOutbox())

            val dao = db!!.mail()
            val account = sync.accounts().first()
            val inbox = dao.roleId(account, "inbox")!!
            var mine = emptyList<app.mailsail.android.core.Email>()
            for (i in 0 until 80) {
                sync.sync()
                mine = dao.emails(inbox, 500).first().filter { it.subject.startsWith(subject) && it.isUnread }
                if (mine.size == 3) break
                Thread.sleep(250)
            }
            assertEquals(3, mine.size)
            // One of them is not stored here.
            dao.unlink(listOf(mine.first().id))
            dao.deleteEmailRows(listOf(mine.first().id))

            assertTrue(sync.markAllRead(account, inbox) >= 3)
            assertEquals(0, dao.mailbox(inbox)!!.unreadEmails)
            assertTrue(dao.emails(inbox, 500).first().none { it.isUnread })
            assertEquals(0, sync.markAllRead(account, inbox))
        } finally {
            senderDb.close()
            MailDb.delete(senderFile)
        }
    }

    /** A picked file is uploaded and arrives as an attachment; a forward passes it on by its blobId. */
    @Test fun attachmentsAreSentAndForwarded() = runBlocking {
        val (sync, _) = signIn("ana@northquay.co")
        sync.sync()
        val account = sync.accounts().first()
        val subject = "Files ${UUID.randomUUID().toString().take(8)}"
        val pdf = "%PDF-1.4 plan".toByteArray()
        val me = listOf(Address(email = "ana@northquay.co"))
        val item = sync.enqueue(account, me, emptyList(), subject, "The plan.", null,
            listOf(OutboxAttachment(name = "plan.pdf", type = "application/pdf", size = pdf.size.toLong(), data = pdf)))
        assertEquals(1, db!!.mail().attachments(item.id).size)
        assertEquals(1, sync.flushOutbox())
        // Sent: the file leaves the device with its message.
        assertTrue(db!!.mail().attachments(item.id).isEmpty())

        suspend fun arrived(subject: String): Email {
            val inbox = db!!.mail().roleId(account, "inbox")!!
            repeat(30) {
                sync.sync()
                db!!.mail().emails(inbox, 50).first().firstOrNull { it.subject == subject }?.let { return it }
                kotlinx.coroutines.delay(500)
            }
            fail("$subject did not arrive")
            error("unreachable")
        }
        val got = arrived(subject)
        assertTrue(got.hasAttachment)
        val parts = sync.attachments(got)
        assertEquals(listOf("plan.pdf"), parts.map { it.name })

        val fwd = "Fwd: $subject"
        sync.enqueue(account, me, emptyList(), fwd, "See below.", null, parts.map(OutboxAttachment::forwarding))
        assertEquals(1, sync.flushOutbox())
        assertEquals(listOf("plan.pdf"), sync.attachments(arrived(fwd)).map { it.name })
    }

    /** Offline mail waits in the outbox; a second flush never sends twice; a revoked device gets 401. */
    @Test fun outboxAndRevocation() = runBlocking {
        val (sync, name) = signIn("ana@northquay.co")
        sync.sync()
        val account = sync.accounts().first()
        val subject = "Outbox ${UUID.randomUUID().toString().take(8)}"
        sync.enqueue(account, listOf(Address(email = "harriet@northquay.co")), emptyList(), subject, "Hello", null)
        assertEquals(1, sync.flushOutbox())
        assertEquals(0, sync.flushOutbox())
        assertEquals(0, db!!.mail().outbox().size)
        val sent = db!!.mail().roleId(account, "sent")!!
        assertTrue(db!!.mail().emails(sent, 50).first().any { it.subject == subject })

        val web = Web("ana@northquay.co")
        val devices = web.json("GET", "/api/v1/account/devices")!!.jsonArray.map { it as JsonObject }
        val id = devices.first { it.str("name") == name }.str("id")!!
        web.json("DELETE", "/api/v1/account/devices/$id")
        try {
            sync.sync()
            fail("a revoked device synced")
        } catch (e: ApiError) {
            assertTrue(e.isSignedOut)
        }
    }
}
