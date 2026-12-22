package app.mailsail.android

import app.mailsail.android.core.AutoReply
import app.mailsail.android.core.Invocation
import app.mailsail.android.core.JmapClient
import app.mailsail.android.core.JmapSession
import app.mailsail.android.core.MailTemplate
import app.mailsail.android.core.MobileApi
import app.mailsail.android.core.args
import app.mailsail.android.core.patch
import app.mailsail.android.core.plainJson
import java.time.LocalDate
import java.time.ZoneId
import kotlinx.coroutines.test.runTest
import kotlinx.serialization.json.JsonObject
import kotlinx.serialization.json.jsonObject
import okhttp3.mockwebserver.MockResponse
import okhttp3.mockwebserver.MockWebServer
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertTrue
import org.junit.Test

class MailSettingsTest {
    private val shanghai = ZoneId.of("Asia/Shanghai")

    private fun stored(json: String) = plainJson.parseToJsonElement(json).jsonObject

    @Test fun theLastDayIsCoveredWhole() {
        val v = stored("""{"id":"singleton","isEnabled":true,"fromDate":"2026-12-23T16:00:00Z","toDate":"2026-12-31T16:00:00Z","subject":null,"textBody":"Away"}""")
        val r = AutoReply.of(v, shanghai)
        assertEquals(AutoReply(true, LocalDate.of(2026, 12, 24), LocalDate.of(2026, 12, 31), "", "Away"), r)
        // Set anew, the days become the same moments.
        val p = r.patch(AutoReply(), shanghai)
        assertEquals("2026-12-23T16:00:00Z", p["fromDate"])
        assertEquals("2026-12-31T16:00:00Z", p["toDate"])
    }

    @Test fun onlyWhatChangedIsSaved() {
        val before = AutoReply(false, LocalDate.of(2026, 1, 1), null, "Away", "Back soon")
        assertEquals(mapOf("isEnabled" to true), before.copy(enabled = true).patch(before, shanghai))
        assertEquals(mapOf("isEnabled" to false, "fromDate" to null, "subject" to null), before.copy(first = null, subject = " ").patch(before, shanghai))
        assertEquals(mapOf("isEnabled" to false, "textBody" to "New", "htmlBody" to null), before.copy(text = "New").patch(before, shanghai))
    }

    @Test fun daysInTheWrongOrder() {
        val day = LocalDate.of(2026, 5, 4)
        assertFalse(AutoReply(first = day, last = day).endsBeforeItStarts)
        assertTrue(AutoReply(first = day, last = day.minusDays(1)).endsBeforeItStarts)
        assertFalse(AutoReply(last = day).endsBeforeItStarts)
    }

    @Test fun talksToTheServer() = runTest {
        val server = MockWebServer()
        server.start()
        try {
            val api = MobileApi(server.url("/"), "key")
            val saved = """{"id":"t1","name":"Thanks","subject":"","body":"Hi","shared":false,"updated_at":"2026-01-01T00:00:00Z"}"""
            repeat(2) { server.enqueue(MockResponse().setBody(saved)) }
            assertEquals("t1", api.saveTemplate(MailTemplate(name = "Thanks", body = "Hi")).id)
            server.takeRequest().let { assertEquals("POST /api/mobile/v1/templates", "${it.method} ${it.path}") }
            api.saveTemplate(MailTemplate(id = "t1", name = "Thanks", body = "Hi"))
            server.takeRequest().let {
                assertEquals("PUT /api/mobile/v1/templates/t1", "${it.method} ${it.path}")
                assertEquals("""{"name":"Thanks","subject":"","body":"Hi","shared":false}""", it.body.readUtf8())
            }
            server.enqueue(MockResponse().setBody("""{"id":"b1","address":"@example.com","created_at":"2026-01-01T00:00:00Z"}"""))
            assertEquals("@example.com", api.block("m1", "example.com").address)
            server.takeRequest().let { assertEquals("POST /api/mobile/v1/mailboxes/m1/blocked", "${it.method} ${it.path}") }
            server.enqueue(MockResponse().setResponseCode(204))
            api.unblock("m1", "b1")
            server.takeRequest().let { assertEquals("DELETE /api/mobile/v1/mailboxes/m1/blocked/b1", "${it.method} ${it.path}") }

            // The auto-reply's capability is asked for only when it is used.
            val client = JmapClient(server.url("/.well-known/jmap").toString(), "key")
            val session = plainJson.decodeFromString(JmapSession.serializer(),
                """{"apiUrl":"${server.url("/jmap")}","accounts":{},"primaryAccounts":{},"uploadUrl":"","downloadUrl":"","username":"","state":"","capabilities":{},"eventSourceUrl":""}""")
            for ((method, vacation) in listOf("Email/get" to false, "VacationResponse/get" to true)) {
                server.enqueue(MockResponse().setBody("""{"methodResponses":[]}"""))
                client.call(session, listOf(Invocation(method, args(), "a")))
                assertEquals(vacation, "vacationresponse" in server.takeRequest().body.readUtf8())
            }
        } finally {
            server.shutdown()
        }
    }
}
