package app.mailsail.android.core

import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.suspendCancellableCoroutine
import kotlinx.coroutines.withContext
import kotlinx.serialization.ExperimentalSerializationApi
import kotlinx.serialization.Serializable
import kotlinx.serialization.builtins.ListSerializer
import kotlinx.serialization.json.Json
import kotlinx.serialization.json.JsonNamingStrategy
import kotlinx.serialization.json.JsonObject
import kotlinx.serialization.json.contentOrNull
import kotlinx.serialization.json.jsonObject
import kotlinx.serialization.json.jsonPrimitive
import okhttp3.Call
import okhttp3.Callback
import okhttp3.HttpUrl
import okhttp3.HttpUrl.Companion.toHttpUrlOrNull
import okhttp3.MediaType.Companion.toMediaType
import okhttp3.OkHttpClient
import okhttp3.Request
import okhttp3.RequestBody.Companion.toRequestBody
import okhttp3.Response
import java.io.IOException
import java.time.Instant
import java.util.concurrent.TimeUnit
import kotlin.coroutines.resume
import kotlin.coroutines.resumeWithException

/** The server's API for apps speaks snake_case. */
@OptIn(ExperimentalSerializationApi::class)
val apiJson = Json {
    namingStrategy = JsonNamingStrategy.SnakeCase
    ignoreUnknownKeys = true
    explicitNulls = false
}

/** JMAP and stored values keep their own (camelCase) names. */
val plainJson = Json {
    ignoreUnknownKeys = true
    explicitNulls = false
}

val defaultHttp: OkHttpClient = OkHttpClient.Builder()
    .connectTimeout(15, TimeUnit.SECONDS)
    .readTimeout(60, TimeUnit.SECONDS)
    .build()

@Serializable
data class ServerInfo(val name: String, val version: String, val jmapUrl: String, val pushRelays: List<String> = emptyList())

/** Describes this device to the server; shown under Security in the web app. */
@Serializable
data class DeviceInput(val name: String, val platform: String, val model: String, val appVersion: String)

@Serializable
data class Device(val id: String, val name: String, val platform: String, val push: Boolean = false)

@Serializable
data class User(val id: String, val email: String, val displayName: String? = null, val role: String? = null)

/** The answer to a sign-in: the device key is shown only this once. */
@Serializable
data class SignIn(val token: String, val device: Device, val user: User, val jmapUrl: String)

@Serializable
data class Workspace(val id: String, val name: String)

@Serializable
data class RemoteLabel(val id: String, val name: String, val keyword: String, val color: String, val unread: Int = 0)

@Serializable
data class Me(val user: User, val workspace: Workspace? = null, val deviceId: String)

@Serializable
data class PushRegistration(
    val platform: String,
    /** The handle the relay sealed the device token into. */
    val token: String,
    val relayUrl: String,
    /** The device's X25519 public key, base64. */
    val publicKey: String,
    val environment: String,
    /** Left out when null: servers from before quiet hours do not know it. */
    val quiet: QuietTime? = null,
)

/** An error the server or relay returned. */
class ApiError(val status: Int, val code: String, override val message: String) : Exception(message) {
    /** The device was signed out (from the web, or the account is gone): the app must wipe what it stored. */
    val isSignedOut get() = status == 401 && (code == "device_signed_out" || code == "unauthorized")

    companion object {
        fun from(status: Int, body: String): ApiError {
            val e = runCatching { plainJson.parseToJsonElement(body).jsonObject["error"]?.jsonObject }.getOrNull()
            val code = e?.get("code")?.jsonPrimitive?.contentOrNull
            if (code != null) return ApiError(status, code, e["message"]?.jsonPrimitive?.contentOrNull ?: code)
            return ApiError(status, if (status == 401) "unauthorized" else "http_$status", "HTTP $status")
        }
    }
}

suspend fun Call.await(): Response = suspendCancellableCoroutine { cont ->
    cont.invokeOnCancellation { cancel() }
    enqueue(object : Callback {
        override fun onFailure(call: Call, e: IOException) = cont.resumeWithException(e)
        override fun onResponse(call: Call, response: Response) = cont.resume(response)
    })
}

private val jsonType = "application/json".toMediaType()

/**
 * Sends a request and returns the body of a 2xx answer, or throws ApiError.
 * Runs on the IO dispatcher, body included: callers may be on the main thread.
 */
suspend fun OkHttpClient.send(method: String, url: HttpUrl, token: String? = null, body: String? = null): String = withContext(Dispatchers.IO) {
    val req = Request.Builder().url(url).method(method, body?.toRequestBody(jsonType) ?: if (method == "POST" || method == "PUT") "".toRequestBody(jsonType) else null)
    if (token != null) req.header("Authorization", "Bearer $token")
    newCall(req.build()).await().use { res ->
        val text = res.body?.string() ?: ""
        if (!res.isSuccessful) throw ApiError.from(res.code, text)
        text
    }
}

/** GETs bytes; null on 404. */
suspend fun OkHttpClient.fetchBytes(url: HttpUrl, token: String? = null): ByteArray? = withContext(Dispatchers.IO) {
    val req = Request.Builder().url(url).get()
    if (token != null) req.header("Authorization", "Bearer $token")
    newCall(req.build()).await().use { res ->
        if (res.code == 404) return@use null
        val data = res.body?.bytes() ?: ByteArray(0)
        if (!res.isSuccessful) throw ApiError.from(res.code, String(data))
        data
    }
}

/** The server's API for apps (`/api/mobile/v1`). Everything else goes through JMAP. */
class MobileApi(val server: HttpUrl, private val token: String? = null, private val http: OkHttpClient = defaultHttp) {
    fun authorized(token: String) = MobileApi(server, token, http)

    private fun url(path: String, query: Map<String, String> = emptyMap()) =
        server.newBuilder().encodedPath("/api/mobile/v1$path").apply { query.forEach { (k, v) -> addQueryParameter(k, v) } }.build()

    private suspend fun call(method: String, path: String, body: String? = null) = http.send(method, url(path), token, body)

    suspend fun info(): ServerInfo = apiJson.decodeFromString(call("GET", "/info"))

    @Serializable
    private data class Login(val email: String, val password: String, val totpCode: String?, val device: DeviceInput)

    suspend fun login(email: String, password: String, totpCode: String?, device: DeviceInput): SignIn =
        apiJson.decodeFromString(call("POST", "/login", apiJson.encodeToString(Login.serializer(), Login(email, password, totpCode, device))))

    @Serializable
    private data class Pair(val code: String, val device: DeviceInput)

    suspend fun pair(code: String, device: DeviceInput): SignIn =
        apiJson.decodeFromString(call("POST", "/pair", apiJson.encodeToString(Pair.serializer(), Pair(code, device))))

    suspend fun me(): Me = apiJson.decodeFromString(call("GET", "/me"))

    /** Signs this device out: its key stops working and its push registration goes with it. */
    suspend fun signOut() { call("DELETE", "/device") }

    suspend fun registerPush(r: PushRegistration) { call("PUT", "/push", apiJson.encodeToString(PushRegistration.serializer(), r)) }

    suspend fun unregisterPush() { call("DELETE", "/push") }

    /** A mailbox's labels (`mailbox` is its JMAP account id). */
    suspend fun labels(mailbox: String): List<RemoteLabel> =
        apiJson.decodeFromString(ListSerializer(RemoteLabel.serializer()), call("GET", "/mailboxes/$mailbox/labels"))

    @Serializable
    private data class NewLabel(val name: String, val color: String)

    suspend fun createLabel(mailbox: String, name: String, color: String = "gray"): RemoteLabel =
        apiJson.decodeFromString(call("POST", "/mailboxes/$mailbox/labels", apiJson.encodeToString(NewLabel.serializer(), NewLabel(name, color))))

    @Serializable
    private data class Found(val name: String? = null, val email: String)

    /** Contacts whose name or address starts with [text]. */
    suspend fun suggest(text: String): List<Address> =
        apiJson.decodeFromString(ListSerializer(Found.serializer()), http.send("GET", url("/contacts/suggest", mapOf("q" to text, "limit" to "8")), token))
            .map { Address(it.name, it.email) }

    /** The invitation in a message; null when it has none. */
    suspend fun invitation(message: String): Invitation? = try {
        apiJson.decodeFromString(Invitation.serializer(), call("GET", "/messages/$message/invitation"))
    } catch (e: ApiError) {
        if (e.status == 404) null else throw e
    }

    @Serializable
    private data class Answer(val status: String)

    /** Answers an invitation (ACCEPTED, TENTATIVE, DECLINED): it goes into the calendar and the organizer is told. */
    suspend fun answer(message: String, status: String): Invitation =
        apiJson.decodeFromString(Invitation.serializer(), call("POST", "/messages/$message/invitation", apiJson.encodeToString(Answer.serializer(), Answer(status))))

    /** The senders a mailbox can unsubscribe from. */
    suspend fun subscriptions(mailbox: String): List<MailSubscription> =
        apiJson.decodeFromString(ListSerializer(MailSubscription.serializer()), call("GET", "/mailboxes/$mailbox/subscriptions"))

    suspend fun unsubscribe(mailbox: String, subscription: String): UnsubscribeResult =
        apiJson.decodeFromString(UnsubscribeResult.serializer(),
            call("POST", "/mailboxes/$mailbox/subscriptions/$subscription/unsubscribe", """{"archive":false,"block":false}"""))

    /** Senders whose mail a mailbox files in Junk. */
    suspend fun blocked(mailbox: String): List<BlockedSender> =
        apiJson.decodeFromString(ListSerializer(BlockedSender.serializer()), call("GET", "/mailboxes/$mailbox/blocked"))

    @Serializable
    private data class Block(val address: String)

    /** Blocks an address, or a domain ("example.com"). */
    suspend fun block(mailbox: String, address: String): BlockedSender =
        apiJson.decodeFromString(BlockedSender.serializer(), call("POST", "/mailboxes/$mailbox/blocked", apiJson.encodeToString(Block.serializer(), Block(address))))

    suspend fun unblock(mailbox: String, id: String) { call("DELETE", "/mailboxes/$mailbox/blocked/$id") }

    /** The user's templates and the workspace's. */
    suspend fun templates(): List<MailTemplate> = apiJson.decodeFromString(ListSerializer(MailTemplate.serializer()), call("GET", "/templates"))

    @Serializable
    private data class TemplateInput(val name: String, val subject: String, val body: String, val shared: Boolean)

    /** Adds a template, or changes it when it has an id. */
    suspend fun saveTemplate(t: MailTemplate): MailTemplate {
        val body = apiJson.encodeToString(TemplateInput.serializer(), TemplateInput(t.name, t.subject, t.body, t.shared))
        val saved = if (t.id.isEmpty()) call("POST", "/templates", body) else call("PUT", "/templates/${t.id}", body)
        return apiJson.decodeFromString(MailTemplate.serializer(), saved)
    }

    suspend fun deleteTemplate(id: String) { call("DELETE", "/templates/$id") }

    suspend fun calendars(): List<EventCalendar> = apiJson.decodeFromString(ListSerializer(EventCalendar.serializer()), call("GET", "/calendars"))

    /** What happens between two times, in every calendar. */
    suspend fun events(from: Instant, to: Instant): List<CalendarEvent> =
        apiJson.decodeFromString(ListSerializer(CalendarEvent.serializer()), http.send("GET", url("/calendars/events", mapOf("from" to from.toString(), "to" to to.toString())), token))

    suspend fun createEvent(calendar: String, event: EventInput) {
        call("POST", "/calendars/$calendar/events", apiJson.encodeToString(EventInput.serializer(), event))
    }

    /** Changes an event: the whole series, or with [only] one occurrence. */
    suspend fun updateEvent(e: CalendarEvent, only: Boolean, input: EventInput) {
        http.send("PATCH", eventUrl(e, only), token, apiJson.encodeToString(EventInput.serializer(), input))
    }

    suspend fun deleteEvent(e: CalendarEvent, only: Boolean) { http.send("DELETE", eventUrl(e, only), token) }

    private fun eventUrl(e: CalendarEvent, only: Boolean) = url("/calendars/${e.calendarId}/events").newBuilder().addPathSegment(e.name)
        .apply { if (only && e.isOccurrence) addQueryParameter("recurrence_id", e.recurrenceId) }.build()

    suspend fun rooms(): List<MeetingRoom> = apiJson.decodeFromString(ListSerializer(MeetingRoom.serializer()), call("GET", "/calendar/rooms"))

    @Serializable
    private data class FreeBusy(val emails: List<String>, val from: String, val to: String, val skipUid: String)

    /** When people and rooms are busy, leaving out the event being changed. */
    suspend fun freeBusy(emails: List<String>, from: Instant, to: Instant, skip: String?): List<Availability> =
        apiJson.decodeFromString(ListSerializer(Availability.serializer()),
            call("POST", "/calendar/free-busy", apiJson.encodeToString(FreeBusy.serializer(), FreeBusy(emails, from.toString(), to.toString(), skip.orEmpty()))))

    @Serializable
    private data class Delete(val password: String)

    /** Deletes the signed-in user and their personal mailboxes. */
    suspend fun deleteAccount(password: String) {
        call("POST", "/account/delete", apiJson.encodeToString(Delete.serializer(), Delete(password)))
    }
}

/** The relay the official apps register with (pushrelay/). */
class RelayClient(private val url: HttpUrl, private val http: OkHttpClient = defaultHttp) {
    @Serializable
    private data class Register(val app: String, val token: String, val environment: String)

    @Serializable
    data class Answer(val handle: String, val platform: String)

    /** Seals a device token into a handle only the relay can open. */
    suspend fun register(app: String, token: String, environment: String): Answer {
        val u = url.newBuilder().addPathSegments("v1/register").build()
        val body = plainJson.encodeToString(Register.serializer(), Register(app, token, environment))
        return plainJson.decodeFromString(http.send("POST", u, body = body))
    }
}

/** Turns what someone types ("mail.example.com") into a server URL. */
object ServerAddress {
    enum class Problem { EMPTY, INVALID, INSECURE }

    class Invalid(val problem: Problem) : Exception(problem.name)

    fun parse(text: String): HttpUrl {
        var s = text.trim()
        if (s.isEmpty()) throw Invalid(Problem.EMPTY)
        if (!s.contains("://")) s = "https://$s"
        val scheme = s.substringBefore("://").lowercase()
        if (scheme != "http" && scheme != "https") throw Invalid(Problem.INVALID)
        val u = s.toHttpUrlOrNull() ?: throw Invalid(Problem.INVALID)
        if (u.host.isEmpty() || u.host.contains(' ')) throw Invalid(Problem.INVALID)
        // Plain HTTP only to this machine (development; adb reverse on an emulator).
        if (u.scheme == "http" && !isLoopback(u.host)) throw Invalid(Problem.INSECURE)
        return u.newBuilder().encodedPath("/").query(null).fragment(null).username("").password("").build()
    }

    fun isLoopback(host: String) = host.lowercase() in setOf("localhost", "127.0.0.1", "::1", "[::1]")
}

/** The link in the web app's QR code: mailsail://pair?code=…&server=… */
data class PairingLink(val server: HttpUrl, val code: String) {
    companion object {
        fun parse(link: String): PairingLink? {
            val uri = runCatching { java.net.URI(link) }.getOrNull() ?: return null
            if (uri.scheme != "mailsail" || uri.host != "pair") return null
            val q = (uri.rawQuery ?: return null).split('&').associate {
                val (k, v) = (it.split('=', limit = 2) + "").take(2)
                java.net.URLDecoder.decode(k, "UTF-8") to java.net.URLDecoder.decode(v, "UTF-8")
            }
            val code = q["code"]?.takeIf { it.isNotEmpty() } ?: return null
            val server = runCatching { ServerAddress.parse(q["server"] ?: return null) }.getOrNull() ?: return null
            return PairingLink(server, code)
        }
    }
}
