package app.mailsail.android

import android.Manifest
import android.content.Intent
import android.net.Uri
import android.view.KeyEvent
import androidx.compose.ui.test.performScrollTo
import androidx.compose.ui.test.assertIsEnabled
import androidx.compose.ui.test.assertIsNotEnabled
import androidx.compose.ui.test.assertIsSelected
import androidx.compose.ui.test.longClick
import androidx.compose.ui.test.performTouchInput
import androidx.compose.ui.test.assertTextEquals
import androidx.compose.ui.test.assertCountEquals
import androidx.compose.ui.test.ComposeTimeoutException
import androidx.compose.ui.test.SemanticsNodeInteractionsProvider
import androidx.compose.ui.test.hasTestTag
import androidx.compose.ui.test.hasText
import androidx.compose.ui.test.junit4.ComposeTestRule
import androidx.compose.ui.test.junit4.createAndroidComposeRule
import androidx.compose.ui.test.junit4.createEmptyComposeRule
import androidx.compose.ui.test.onNodeWithTag
import androidx.compose.ui.test.onRoot
import androidx.compose.ui.test.printToString
import androidx.compose.ui.test.performClick
import androidx.compose.ui.test.performTextInput
import androidx.lifecycle.Lifecycle
import androidx.test.core.app.ActivityScenario
import androidx.test.core.app.ApplicationProvider
import androidx.test.ext.junit.runners.AndroidJUnit4
import androidx.test.platform.app.InstrumentationRegistry
import app.mailsail.android.core.str
import kotlinx.serialization.json.JsonObject
import kotlinx.serialization.json.jsonArray
import org.junit.Assert.assertEquals
import org.junit.Assert.assertTrue
import org.junit.Rule
import org.junit.Test
import org.junit.rules.ExternalResource
import org.junit.rules.RuleChain
import org.junit.runner.RunWith
import java.util.UUID

/** Back to a fresh install before each test, under a device name of its own. */
class FreshApp : ExternalResource() {
    val app: MailsailApp = ApplicationProvider.getApplicationContext()
    var deviceName = ""

    override fun before() {
        val ins = InstrumentationRegistry.getInstrumentation()
        ins.uiAutomation.grantRuntimePermission(app.packageName, Manifest.permission.POST_NOTIFICATIONS)
        deviceName = "UI test ${UUID.randomUUID().toString().take(6)}"
        ins.runOnMainSync {
            app.model.reset()
            app.lock.setEnabled(false)
            app.model.device = app.model.device.copy(name = deviceName)
        }
    }
}

fun ComposeTestRule.waitFor(tag: String, timeout: Long = 10_000) = waitFor(hasTestTag(tag), timeout)

fun ComposeTestRule.waitFor(matcher: androidx.compose.ui.test.SemanticsMatcher, timeout: Long = 10_000) {
    try {
        waitUntil(timeout) { onAllNodes(matcher, useUnmergedTree = true).fetchSemanticsNodes().isNotEmpty() }
    } catch (e: ComposeTimeoutException) {
        val screen = runCatching { onAllNodes(androidx.compose.ui.test.isRoot()).fetchSemanticsNodes().joinToString("\n") { it.config.toString() } }.getOrNull()
        val tree = runCatching { onRoot(useUnmergedTree = false).printToString(maxDepth = 30) }.getOrDefault(screen ?: "")
        throw AssertionError("not shown: ${matcher.description}\non screen:\n$tree", e)
    }
}

fun SemanticsNodeInteractionsProvider.tag(tag: String) = onNodeWithTag(tag, useUnmergedTree = false)

fun ComposeTestRule.signIn(email: String) {
    waitFor("customServer")
    tag("customServer").performClick()
    waitFor("server")
    tag("server").performTextInput(TestServer.url)
    tag("continue").performClick()
    waitFor("email")
    tag("email").performTextInput(email)
    tag("password").performTextInput(TestServer.PASSWORD)
    tag("signIn").performClick()
}

/** Drives the app against a seeded server: apps/android/scripts/test.sh */
@RunWith(AndroidJUnit4::class)
class AppUiTest {
    private val fresh = FreshApp()
    private val compose = createAndroidComposeRule<MainActivity>()

    @get:Rule val rules: RuleChain = RuleChain.outerRule(fresh).around(compose)

    private fun string(id: Int) = fresh.app.getString(id)

    /** M6: the first 50 messages of a huge mailbox (100,000 here) show within 3 seconds of signing in. */
    @Test fun largeMailboxShowsQuickly() {
        compose.signIn("lee@northquay.co")
        val start = System.nanoTime()
        compose.waitFor("message")
        val took = (System.nanoTime() - start) / 1e9
        println("first messages visible after $took s")
        assertTrue("took $took s", took < 3)
    }

    /** With a shared mailbox, the menu says whose folders are whose and switches between them. */
    @Test fun drawerNamesEachMailbox() {
        val admin = Web("owner@northquay.co")
        val address = "a-team-${UUID.randomUUID().toString().take(6)}@northquay.co"
        val shared = admin.sharedMailbox(address)
        admin.setAccess(shared, admin.userId("ana@northquay.co"), "read")
        try {
            compose.signIn("ana@northquay.co")
            compose.waitFor("compose")
            compose.tag("back").performClick()
            compose.waitFor(hasText(address))
            compose.onAllNodes(hasTestTag("mailAccount")).apply {
                assertCountEquals(2)
                get(0).assertTextEquals("ana@northquay.co") // the user's own first
                get(1).assertTextEquals(address)
            }
            compose.onAllNodes(hasTestTag("mailbox-inbox"))[1].performScrollTo().performClick()
            compose.waitFor(hasText(string(R.string.no_mail)))
        } finally {
            admin.json("DELETE", "/api/v1/admin/mailboxes/$shared")
        }
    }

    /** A long press on a folder offers Mark all as read, off when nothing is unread; a tap still opens it. */
    @Test fun folderLongPressMenu() {
        compose.signIn("lee@northquay.co")
        compose.waitFor("message")
        compose.tag("back").performClick()
        compose.waitFor("mailbox-drafts")
        compose.tag("mailbox-drafts").performTouchInput { longClick() }
        compose.waitFor("markAllRead")
        compose.tag("markAllRead").assertIsNotEnabled()
        InstrumentationRegistry.getInstrumentation().sendKeyDownUpSync(KeyEvent.KEYCODE_BACK)
        compose.waitUntil(5_000) { compose.onAllNodes(hasTestTag("markAllRead")).fetchSemanticsNodes().isEmpty() }
        // The long press did not open Drafts.
        compose.tag("mailbox-inbox").assertIsSelected()
        compose.tag("mailbox-inbox").performTouchInput { longClick() }
        compose.waitFor("markAllRead")
        compose.tag("markAllRead").assertIsEnabled()
        InstrumentationRegistry.getInstrumentation().sendKeyDownUpSync(KeyEvent.KEYCODE_BACK)
        compose.waitUntil(5_000) { compose.onAllNodes(hasTestTag("markAllRead")).fetchSemanticsNodes().isEmpty() }
        compose.tag("mailbox-drafts").performClick()
        compose.waitFor(hasText(string(R.string.no_mail)))
    }

    /** Sending, settings, the lock option, account deletion's entry, and signing out (which erases the device). */
    @Test fun sendSettingsAndSignOut() {
        compose.signIn("ana@northquay.co")
        compose.waitFor("compose")
        compose.tag("compose").performClick()
        compose.waitFor("to")
        val subject = "From the Android app ${UUID.randomUUID().toString().take(6)}"
        compose.tag("to").performTextInput("harriet@northquay.co")
        compose.tag("subjectField").performTextInput(subject)
        // The body is a text view of the platform.
        compose.runOnUiThread {
            val body = compose.activity.window.decorView.findViewWithTag<android.widget.EditText>("bodyField")
            body.requestFocus()
            body.text.insert(0, "Sent through the outbox.")
        }
        compose.waitFor("formatBar")
        compose.tag("send").performClick()
        compose.waitFor("compose")
        // Sent mail shows in Sent once the outbox is empty.
        compose.tag("back").performClick()
        compose.waitFor("mailbox-sent")
        compose.tag("mailbox-sent").performClick()
        compose.waitFor(hasText(subject, substring = true), 15_000)
        compose.tag("back").performClick()
        compose.waitFor("settings")
        compose.tag("settings").performClick()
        compose.waitFor("lockToggle")
        compose.tag("deleteAccount").performClick()
        compose.waitFor("deletePassword")
        compose.tag("deletePassword").performTextInput("wrong password")
        compose.tag("deleteButton").performClick()
        compose.waitFor("confirmDelete")
        compose.tag("confirmDelete").performClick()
        compose.waitFor("deleteError")
        compose.tag("back").performClick()
        compose.waitFor("signOut")
        compose.tag("signOut").performClick()
        compose.waitFor("confirmSignOut")
        compose.tag("confirmSignOut").performClick()
        compose.waitFor("email")
        compose.waitFor(hasText(string(R.string.reason_signed_out)))
        assertEquals(null, fresh.app.model.account.value)
    }

    /** M6: signing the phone out from the web makes its next request fail, and the app erases its mail and returns to sign-in. */
    @Test fun signedOutFromTheWeb() {
        compose.signIn("ana@northquay.co")
        compose.waitFor("compose")
        val web = Web("ana@northquay.co")
        val devices = web.json("GET", "/api/v1/account/devices")!!.jsonArray.map { it as JsonObject }
        val id = devices.first { it.str("name") == fresh.deviceName }.str("id")!!
        web.json("DELETE", "/api/v1/account/devices/$id")
        // Leave the app and come back: it syncs on returning to the screen.
        compose.activityRule.scenario.moveToState(Lifecycle.State.CREATED)
        Thread.sleep(1500)
        compose.activityRule.scenario.moveToState(Lifecycle.State.RESUMED)
        compose.waitFor("email", 15_000)
        compose.waitFor(hasText(string(R.string.reason_revoked)))
        val dir = java.io.File(fresh.app.noBackupFilesDir, "mail")
        assertTrue("mail left on the device", dir.listFiles().orEmpty().none { it.name.startsWith("mail.db") })
    }
}

/** The QR code in the web app opens a mailsail://pair link that signs the app in without a password. */
@RunWith(AndroidJUnit4::class)
class PairingTest {
    private val fresh = FreshApp()
    private val compose = createEmptyComposeRule()

    @get:Rule val rules: RuleChain = RuleChain.outerRule(fresh).around(compose)

    @Test fun pairingLink() {
        val web = Web("ana@northquay.co")
        val link = (web.json("POST", "/api/v1/account/devices/pairing") as JsonObject).str("url")!!
        val intent = Intent(Intent.ACTION_VIEW, Uri.parse(link)).setPackage(fresh.app.packageName)
        ActivityScenario.launch<MainActivity>(intent).use {
            compose.waitFor("confirmPair")
            compose.tag("confirmPair").performClick()
            compose.waitFor("compose")
            assertEquals("ana@northquay.co", fresh.app.model.account.value?.user?.email)
        }
    }
}
