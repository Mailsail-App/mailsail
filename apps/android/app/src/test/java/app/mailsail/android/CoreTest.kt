package app.mailsail.android

import app.mailsail.android.core.ApiError
import app.mailsail.android.core.Keys
import app.mailsail.android.core.MemorySecrets
import app.mailsail.android.core.PairingLink
import app.mailsail.android.core.PushCrypto
import app.mailsail.android.core.PushNotificationContent
import app.mailsail.android.core.PushPreview
import app.mailsail.android.core.ServerAddress
import app.mailsail.android.ui.parseAddresses
import app.mailsail.android.ui.stripHtml
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNull
import org.junit.Assert.assertThrows
import org.junit.Assert.assertTrue
import org.junit.Test
import java.util.Base64

class PushCryptoTest {
    private val key = ByteArray(32) { 1 }

    /** Sealed by the server's Go code (go run ./apps/scripts/pushpayload -key pOCSkrZRwni5dyxWn1+puxPZBrRqtoyd+dwrRAn4ogk= -format raw …). */
    private val fromGo = "NMl/1zK1Bayqjy+dpd2WjQ9hgORTfSSuMnwoabehZxRVrinIblSRJte3TossG+ucFxQ8CogYMcrHSZ583y5roThC8e3OiNI6b9nmlgoSXZzC38m9Pk/iL+RwLhYYIPoXtMVBLvXdRT+l5hhiWv4JbryQY0WpwYHJbFoUJM74bp4S97oHQI0wDIHMGKmHkvdaHRRvnBbdHF8w25tGRWh4QrUnE9mHmFv1c0OFORfig9Bic5SxjaZDxui077bCbrl/H6BjejiAg2L8NVq5Jgr7oa7XDD5vihvWcJGaIJUCcszlnzhIDIrCpg6SSL8lg1RbO4+G0LSKE2gwCXmpXpy2J4SvcI1j/JX1a33PQmiCca9mHSqZ2t9zMG4QQouGLAe9IVyme0hrR2tvwU7XCxn7K1SCt29KddskFDj9Iy4wy3l1qSJaR1VtBRAOVucpoCsI0Mh00feCInjFWxw="

    @Test fun opensWhatTheServerSeals() {
        assertEquals("pOCSkrZRwni5dyxWn1+puxPZBrRqtoyd+dwrRAn4ogk=", Base64.getEncoder().encodeToString(PushCrypto.publicKey(key)))
        val p = PushCrypto.open(fromGo, key)
        assertEquals("Vector 你好", p.subject)
        assertEquals("Pat", p.fromName)
        assertEquals("From Go", p.preview)
    }

    @Test fun rejectsTheWrongKeyAndTampering() {
        assertThrows(Exception::class.java) { PushCrypto.open(fromGo, PushCrypto.newPrivateKey()) }
        assertThrows(Exception::class.java) { PushCrypto.open("not base64!", key) }
        val tampered = Base64.getDecoder().decode(fromGo).also { it[it.size - 1] = (it[it.size - 1].toInt() xor 1).toByte() }
        assertThrows(Exception::class.java) { PushCrypto.open(Base64.getEncoder().encodeToString(tampered), key) }
    }

    @Test fun roundTrip() {
        val k = PushCrypto.newPrivateKey()
        val p = PushPreview(1, "a1", "e1", "t1", "", "pat@example.com", "Hi", "Body", "2026-12-11T00:00:00Z")
        val opened = PushCrypto.open(PushCrypto.seal(p, PushCrypto.publicKey(k)), k)
        assertEquals(p, opened)
        assertEquals("pat@example.com", opened.sender)
    }

    /** What the push service does with an FCM data message shaped like the relay's (pushrelay/fcm.go). */
    @Test fun notificationContent() {
        val secrets = MemorySecrets()
        val data = mapOf("m" to fromGo)
        assertNull(PushNotificationContent.from(data, secrets)) // no key yet: the stand-in
        secrets.set(Keys.PUSH_KEY, key)
        val c = PushNotificationContent.from(data, secrets)!!
        // Servers before sender pictures say nothing of them.
        assertNull(c.avatar)
        assertEquals("Pat", c.title)
        assertEquals("Vector 你好", c.subtitle)
        assertEquals("From Go", c.body)
        assertTrue(c.emailId.isNotEmpty())
        assertNull(PushNotificationContent.from(mapOf("m" to "garbage"), secrets))
        assertNull(PushNotificationContent.from(emptyMap(), secrets))
    }

    @Test fun secretsAreMadeOnce() {
        val s = MemorySecrets()
        val a = s.secret("x")
        assertEquals(32, a.size)
        assertTrue(a.contentEquals(s.secret("x")))
        assertTrue(s.pushKey().contentEquals(s.pushKey()))
        s.wipe()
        assertNull(s.get("x"))
    }
}

class AddressTest {
    @Test fun serverAddresses() {
        assertEquals("https://mail.example.com/", ServerAddress.parse(" Mail.Example.com ").toString())
        assertEquals("https://mail.example.com:8443/", ServerAddress.parse("https://mail.example.com:8443/inbox?x=1#y").toString())
        assertEquals("http://localhost:8765/", ServerAddress.parse("http://localhost:8765").toString())
        for ((text, problem) in listOf(
            "" to ServerAddress.Problem.EMPTY,
            "http://mail.example.com" to ServerAddress.Problem.INSECURE,
            "ftp://mail.example.com" to ServerAddress.Problem.INVALID,
            "https://" to ServerAddress.Problem.INVALID,
        )) {
            val e = assertThrows(ServerAddress.Invalid::class.java) { ServerAddress.parse(text) }
            assertEquals(text, problem, e.problem)
        }
    }

    @Test fun pairingLinks() {
        val l = PairingLink.parse("mailsail://pair?code=abc-123&server=https%3A%2F%2Fmail.example.com")!!
        assertEquals("abc-123", l.code)
        assertEquals("mail.example.com", l.server.host)
        assertNull(PairingLink.parse("mailsail://pair?server=https%3A%2F%2Fmail.example.com"))
        assertNull(PairingLink.parse("mailsail://pair?code=x&server=http%3A%2F%2Fevil.example"))
        assertNull(PairingLink.parse("https://pair?code=x&server=mail.example.com"))
        assertNull(PairingLink.parse("not a link"))
    }

    @Test fun errors() {
        val e = ApiError.from(401, """{"error":{"code":"device_signed_out","message":"Signed out"}}""")
        assertTrue(e.isSignedOut)
        assertEquals("Signed out", e.message)
        assertTrue(ApiError.from(401, "").isSignedOut)
        assertFalse(ApiError.from(403, "").isSignedOut)
        assertEquals("http_500", ApiError.from(500, "<html>").code)
    }

    @Test fun composeHelpers() {
        assertEquals(listOf("a@x.org", "b@y.org"), parseAddresses("a@x.org, b@y.org;nobody").map { it.email })
        assertEquals("Hi\nthere & you", stripHtml("<p>Hi</p><script>x()</script>there &amp; you"))
    }
}
