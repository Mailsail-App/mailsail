package app.mailsail.android

import androidx.test.platform.app.InstrumentationRegistry
import app.mailsail.android.core.ApiError
import app.mailsail.android.core.plainJson
import app.mailsail.android.core.str
import kotlinx.serialization.json.JsonElement
import kotlinx.serialization.json.jsonArray
import kotlinx.serialization.json.jsonObject
import okhttp3.HttpUrl.Companion.toHttpUrl
import okhttp3.MediaType.Companion.toMediaType
import okhttp3.OkHttpClient
import okhttp3.Request
import okhttp3.RequestBody.Companion.toRequestBody

/**
 * The seeded server the tests run against (apps/scripts/with-test-server.sh),
 * reached from the emulator through `adb reverse tcp:8765 tcp:8765`.
 */
object TestServer {
    val url: String = InstrumentationRegistry.getArguments().getString("MAILSAIL_TEST_SERVER") ?: "http://localhost:8765"
    const val PASSWORD = "correct horse battery staple"
}

/** The web app's API, signed in with a session cookie, as a browser would. */
class Web(email: String, password: String = TestServer.PASSWORD) {
    private val base = TestServer.url.trimEnd('/')
    private val http = OkHttpClient()
    private val cookies = mutableMapOf<String, String>()

    init {
        json("POST", "/api/v1/auth/login", """{"email":"$email","password":"$password"}""")
    }

    fun userId(email: String): String =
        json("GET", "/api/v1/admin/members")!!.jsonArray.map { it.jsonObject }.first { it.str("email") == email }.str("id")!!

    /** Creates a shared mailbox nobody can open yet, and returns its id. */
    fun sharedMailbox(address: String): String =
        json("POST", "/api/v1/admin/mailboxes", """{"address":"$address","display_name":"Team","type":"shared"}""")!!.jsonObject.str("id")!!

    fun setAccess(mailbox: String, user: String, permission: String) {
        json("PUT", "/api/v1/admin/mailboxes/$mailbox/members/$user", """{"permission":"$permission"}""")
    }

    fun json(method: String, path: String, body: String? = null): JsonElement? {
        val req = Request.Builder().url("$base$path".toHttpUrl())
            .method(method, body?.toRequestBody("application/json".toMediaType()) ?: if (method == "POST") "".toRequestBody() else null)
            .header("Origin", base)
        if (cookies.isNotEmpty()) req.header("Cookie", cookies.entries.joinToString("; ") { "${it.key}=${it.value}" })
        http.newCall(req.build()).execute().use { res ->
            res.headers("Set-Cookie").map { it.substringBefore(';') }.forEach { cookies[it.substringBefore('=')] = it.substringAfter('=') }
            val text = res.body?.string() ?: ""
            if (!res.isSuccessful) throw ApiError.from(res.code, text)
            return if (text.isBlank()) null else plainJson.parseToJsonElement(text)
        }
    }
}
