package app.mailsail.android

import android.Manifest
import androidx.core.app.NotificationCompat
import androidx.core.app.NotificationManagerCompat
import androidx.test.ext.junit.runners.AndroidJUnit4
import androidx.test.platform.app.InstrumentationRegistry
import app.mailsail.android.core.AccountModel
import app.mailsail.android.core.DeviceInput
import app.mailsail.android.core.MemorySecrets
import kotlinx.coroutines.delay
import kotlinx.coroutines.flow.first
import kotlinx.coroutines.runBlocking
import kotlinx.coroutines.withTimeout
import okhttp3.HttpUrl.Companion.toHttpUrl
import org.junit.After
import org.junit.Assert.assertEquals
import org.junit.Assert.assertTrue
import org.junit.Test
import org.junit.runner.RunWith
import java.io.File
import java.util.UUID

/** The unread count on the app icon. */
@RunWith(AndroidJUnit4::class)
class BadgeTest {
    private val instrumentation = InstrumentationRegistry.getInstrumentation()
    private val context = instrumentation.targetContext
    private val dir = File(context.cacheDir, "badge-${UUID.randomUUID()}")
    private val device = DeviceInput("Badge test", "android", "test", "1")
    private var model: AccountModel? = null

    @After fun tearDown() {
        model?.accounts?.value?.forEach { it.db.close() }
        dir.deleteRecursively()
        NotificationManagerCompat.from(context).cancel(TAG, 1)
    }

    /** The total counts the inboxes of every account, and follows mail being read. */
    @Test fun countsTheInboxesOfEveryAccount() = runBlocking {
        val m = AccountModel(context, device, MemorySecrets(), dir).also { model = it }
        assertEquals(0, withTimeout(5_000) { m.unreadTotal.first { it != null } })
        val server = TestServer.url.toHttpUrl()
        m.signIn(server, "lee@northquay.co", TestServer.PASSWORD, null)
        m.signIn(server, "ana@northquay.co", TestServer.PASSWORD, null)
        m.accounts.value.forEach { m.refresh(it) }
        suspend fun inboxes() = m.accounts.value.sumOf { a ->
            a.mail.mailboxes().first().filter { it.role == "inbox" }.sumOf { it.unreadEmails }
        }
        val total = inboxes()
        assertTrue("the seeded inbox has unread mail", total > 0)
        assertEquals(total, withTimeout(5_000) { m.unreadTotal.first { it == total } })

        // Reading one lowers it; marking it unread again puts it back.
        val lee = m.accounts.value.first { it.user.email == "lee@northquay.co" }
        val inbox = lee.mail.mailboxes().first().first { it.role == "inbox" }
        val email = lee.mail.emails(inbox.id, 200).first().first { it.isUnread }
        lee.sync.setUnread(email, false)
        assertEquals(total - 1, withTimeout(5_000) { m.unreadTotal.first { it == total - 1 } })
        lee.sync.setUnread(email.copy(isUnread = false), true)
        assertEquals(total, withTimeout(5_000) { m.unreadTotal.first { it == total } })
    }

    /** Notifications still up carry the total; once everything is read they go. */
    @Test fun notificationsCarryTheTotal() = runBlocking {
        instrumentation.uiAutomation.grantRuntimePermission(context.packageName, Manifest.permission.POST_NOTIFICATIONS)
        val nm = NotificationManagerCompat.from(context)
        val badge = UnreadBadge(context)
        badge.show(4)
        assertEquals(5, badge.next())
        nm.notify(TAG, 1, NotificationCompat.Builder(context, MailsailApp.CHANNEL)
            .setSmallIcon(R.drawable.ic_notification).setContentTitle("Badge test").setNumber(5).build())
        fun mine() = nm.activeNotifications.firstOrNull { it.tag == TAG && it.id == 1 }
        repeat(20) { if (mine() == null) delay(100) }
        assertEquals(5, mine()?.notification?.number)

        badge.show(2)
        repeat(20) { if (mine()?.notification?.number != 2) delay(100) }
        assertEquals(2, mine()?.notification?.number)
        assertEquals("Badge test", mine()?.notification?.extras?.getString("android.title"))
        assertEquals(2, badge.last)

        badge.show(0)
        repeat(20) { if (mine() != null) delay(100) }
        assertEquals(null, mine())
    }

    private companion object {
        const val TAG = "badge-test"
    }
}
