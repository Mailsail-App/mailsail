package app.mailsail.android

import androidx.test.ext.junit.runners.AndroidJUnit4
import androidx.test.platform.app.InstrumentationRegistry
import app.mailsail.android.core.AccountModel
import app.mailsail.android.core.Address
import app.mailsail.android.core.DeviceInput
import app.mailsail.android.core.Email
import app.mailsail.android.core.JmapClient
import app.mailsail.android.core.Keys
import app.mailsail.android.core.MailDb
import app.mailsail.android.core.MemorySecrets
import app.mailsail.android.core.MobileApi
import app.mailsail.android.core.Sync
import app.mailsail.android.core.User
import app.mailsail.android.core.plainJson
import kotlinx.coroutines.delay
import kotlinx.coroutines.flow.first
import kotlinx.coroutines.runBlocking
import okhttp3.HttpUrl.Companion.toHttpUrl
import org.junit.After
import org.junit.Assert.assertEquals
import org.junit.Assert.assertNotEquals
import org.junit.Assert.assertNotNull
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Test
import org.junit.runner.RunWith
import java.io.File
import java.util.UUID

/** Several accounts side by side, against the seeded server. */
@RunWith(AndroidJUnit4::class)
class AccountsTest {
    private val context = InstrumentationRegistry.getInstrumentation().targetContext
    private val dir = File(context.cacheDir, "accounts-${UUID.randomUUID()}")
    private val device = DeviceInput("Accounts test", "android", "test", "1")
    private val server = TestServer.url.toHttpUrl()
    private val models = mutableListOf<AccountModel>()
    private val dbs = mutableListOf<MailDb>()

    private fun model(secrets: MemorySecrets) = AccountModel(context, device, secrets, dir).also(models::add)

    @After fun tearDown() {
        dbs.forEach { it.close() }
        models.forEach { m -> m.accounts.value.forEach { it.db.close() } }
        dir.deleteRecursively()
    }

    /** An install from before several accounts keeps its account and mail. */
    @Test fun keepsTheSingleAccountOfAnOlderInstall() = runBlocking {
        val s = MobileApi(server).login("lee@northquay.co", TestServer.PASSWORD, null, device)
        val secrets = MemorySecrets()
        secrets.setString(Keys.SERVER, server.toString())
        secrets.setString(Keys.DEVICE_KEY, s.token)
        secrets.setString(Keys.JMAP_URL, s.jmapUrl)
        secrets.setString(Keys.USER, plainJson.encodeToString(User.serializer(), s.user))
        // Its store, filled as the older app left it.
        dir.mkdirs()
        val old = MailDb.open(context, File(dir, "mail.db"), secrets.secret(Keys.STORE_KEY))
        Sync(JmapClient(s.jmapUrl, s.token), old).sync()
        val count = old.mail().emailCount()
        old.close()
        assertTrue(count > 0)

        val m = model(secrets)
        val a = m.account.value!!
        assertEquals("default", a.id)
        assertEquals("lee@northquay.co", a.user.email)
        assertEquals(count, a.mail.emailCount())

        // Adding a second account leaves the first, and both come back after a restart.
        m.signIn(server, "ana@northquay.co", TestServer.PASSWORD, null)
        assertEquals(listOf("lee@northquay.co", "ana@northquay.co"), m.accounts.value.map { it.user.email })
        assertEquals("ana@northquay.co", m.account.value?.user?.email)
        m.accounts.value.forEach { it.db.close() }
        models.remove(m)
        val again = model(secrets)
        assertEquals(listOf("default", m.accounts.value[1].id), again.accounts.value.map { it.id })
        assertEquals("ana@northquay.co", again.account.value?.user?.email)
        assertEquals(count, again.accounts.value[0].mail.emailCount())
    }

    /** Tapping a notification for mail of another account, not synced yet, syncs and shows that account. */
    @Test fun notificationOpensItsAccount() = runBlocking {
        val m = model(MemorySecrets())
        m.signIn(server, "ana@northquay.co", TestServer.PASSWORD, null)
        val ana = m.account.value!!
        m.refresh(ana)
        m.signIn(server, "lee@northquay.co", TestServer.PASSWORD, null)
        val lee = m.account.value!!
        assertNotEquals(ana.id, lee.id)
        m.refresh(lee)
        m.selectAccount(ana.id)
        assertEquals(ana.id, m.account.value?.id)

        // Mail for Lee arrives; the model has not synced it.
        val owner = signedIn("owner@northquay.co")
        val leeDb = MailDb.open(context, File(dir, "lee-${UUID.randomUUID()}.db"), ByteArray(32) { 5 }).also(dbs::add)
        val leeSync = signedIn("lee@northquay.co", leeDb)
        val from = owner.accounts().first()
        owner.sync()
        val subject = "Tap ${UUID.randomUUID().toString().take(8)}"
        owner.enqueue(from, listOf(Address(email = "lee@northquay.co")), emptyList(), subject, "Open me.", null)
        assertEquals(1, owner.flushOutbox())
        var got: Email? = null
        repeat(80) {
            if (got != null) return@repeat
            leeSync.sync()
            val inboxes = leeDb.mail().mailboxes().first().filter { it.role == "inbox" }
            got = inboxes.flatMap { leeDb.mail().emails(it.id, 50).first() }.firstOrNull { it.subject == subject }
            if (got == null) delay(250)
        }
        val emailId = got!!.id
        val leeMailbox = got!!.accountId
        assertNull(lee.mail.emailNow(emailId))

        assertEquals(lee.id, m.owner(emailId, leeMailbox)?.id)
        assertNull(m.owner(emailId, null))
        assertEquals(AccountModel.OpenResult.READY, m.prepareToOpen(emailId, leeMailbox))
        assertEquals(lee.id, m.account.value?.id)
        assertNotNull(lee.mail.emailNow(emailId))

        // Signing out of one account leaves the other.
        m.signOut(lee)
        assertEquals(listOf(ana.id), m.accounts.value.map { it.id })
        assertEquals(ana.id, m.account.value?.id)
        assertNull(m.signedOutReason.value)
        assertTrue(!File(dir, "accounts/${lee.id}").exists())
    }

    private suspend fun signedIn(
        email: String,
        db: MailDb = MailDb.open(context, File(dir, "sync-${UUID.randomUUID()}.db"), ByteArray(32) { 5 }).also(dbs::add),
    ): Sync {
        val s = MobileApi(server).login(email, TestServer.PASSWORD, null, device)
        return Sync(JmapClient(s.jmapUrl, s.token), db)
    }
}
