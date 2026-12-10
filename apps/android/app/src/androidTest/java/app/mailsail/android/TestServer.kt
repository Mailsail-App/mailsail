package app.mailsail.android

import androidx.test.platform.app.InstrumentationRegistry
import app.mailsail.android.core.ApiError
import app.mailsail.android.core.plainJson
import kotlinx.serialization.json.JsonElement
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
    private var cookie = ""

    init {
        json("POST", "/api/v1/auth/login", """{"email":"$email","password":"$password"}""")
    }

    fun json(method: String, path: String, body: String? = null): JsonElement? {
        val req = Request.Builder().url("$base$path".toHttpUrl())
            .method(method, body?.toRequestBody("application/json".toMediaType()) ?: if (method == "POST") "".toRequestBody() else null)
            .header("Origin", base)
        if (cookie.isNotEmpty()) req.header("Cookie", cookie)
        http.newCall(req.build()).execute().use { res ->
            res.header("Set-Cookie")?.substringBefore(';')?.let { cookie = it }
            val text = res.body?.string() ?: ""
            if (!res.isSuccessful) throw ApiError.from(res.code, text)
            return if (text.isBlank()) null else plainJson.parseToJsonElement(text)
        }
    }
}
