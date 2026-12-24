package app.mailsail.android

import app.mailsail.android.core.Notices
import app.mailsail.android.core.PushRegistration
import app.mailsail.android.core.QuietTime
import app.mailsail.android.core.SenderCheck
import app.mailsail.android.core.apiJson
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Test

class NoticesTest {
    private fun sent(n: Notices) =
        apiJson.encodeToString(PushRegistration.serializer(), PushRegistration("fcm", "t", "https://push.example", "k", "production", n.quiet("UTC")))

    @Test fun quietTimesForTheServer() {
        assertNull(Notices().quiet())
        assertFalse(sent(Notices()).contains("quiet")) // older servers refuse it
        assertEquals(QuietTime(0, 0, true, "UTC"), Notices(weekends = true).quiet("UTC"))
        assertTrue(sent(Notices(hours = true)).contains("\"quiet\":{\"from\":1320,\"to\":420,\"weekends\":false,\"time_zone\":\"UTC\"}"))
    }

    @Test fun judgesSenders() {
        fun check(dmarc: String, policy: String) = SenderCheck("none", "none", dmarc, policy)
        assertEquals(SenderCheck.Verdict.VERIFIED, check("pass", "reject").verdict)
        assertEquals(SenderCheck.Verdict.UNPROVEN, check("temperror", "reject").verdict)
        assertTrue(check("fail", "reject").suspicious)
        assertFalse(check("fail", "none").suspicious)
    }
}
