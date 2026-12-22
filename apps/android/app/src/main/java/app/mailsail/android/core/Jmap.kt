package app.mailsail.android.core

import kotlinx.serialization.Serializable
import kotlinx.serialization.json.JsonArray
import kotlinx.serialization.json.JsonElement
import kotlinx.serialization.json.JsonObject
import kotlinx.serialization.json.JsonPrimitive
import kotlinx.serialization.json.buildJsonObject
import kotlinx.serialization.json.contentOrNull
import kotlinx.serialization.json.jsonArray
import kotlinx.serialization.json.jsonObject
import kotlinx.serialization.json.jsonPrimitive
import kotlinx.serialization.json.put
import okhttp3.HttpUrl.Companion.toHttpUrl
import okhttp3.MediaType.Companion.toMediaTypeOrNull
import okhttp3.OkHttpClient
import okhttp3.Request
import okhttp3.RequestBody.Companion.toRequestBody
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.withContext

@Serializable
data class JmapSession(
    val apiUrl: String,
    val uploadUrl: String = "",
    val downloadUrl: String = "",
    val accounts: Map<String, Account>,
    val primaryAccounts: Map<String, String> = emptyMap(),
    val username: String = "",
    val state: String = "",
) {
    @Serializable
    data class Account(val name: String, val isPersonal: Boolean = true, val isReadOnly: Boolean = false)

    val primaryMailAccount get() = primaryAccounts[JmapClient.CAP_MAIL]
}

/** A method error (RFC 8620 §3.6.2), or a request-level problem. */
class JmapError(val type: String, val description: String? = null) : Exception(description ?: type)

/** One method call and its answer. */
data class Invocation(val name: String, val arguments: JsonObject, val id: String)

/** Talks JMAP (RFC 8620, 8621) with a device key. */
open class JmapClient(val sessionUrl: String, private val token: String, private val http: OkHttpClient = defaultHttp) {
    companion object {
        const val CAP_CORE = "urn:ietf:params:jmap:core"
        const val CAP_MAIL = "urn:ietf:params:jmap:mail"
        const val CAP_SUBMISSION = "urn:ietf:params:jmap:submission"
        const val CAP_VACATION = "urn:ietf:params:jmap:vacationresponse"
    }

    open suspend fun session(): JmapSession = plainJson.decodeFromString(http.send("GET", sessionUrl.toHttpUrl(), token))

    /** Sends calls in one request; answers come back by call id. */
    open suspend fun call(session: JmapSession, calls: List<Invocation>): Map<String, Invocation> {
        val using = listOf(CAP_CORE, CAP_MAIL, CAP_SUBMISSION) + if (calls.any { it.name.startsWith("VacationResponse/") }) listOf(CAP_VACATION) else emptyList()
        val body = buildJsonObject {
            put("using", JsonArray(using.map(::JsonPrimitive)))
            put("methodCalls", JsonArray(calls.map { JsonArray(listOf(JsonPrimitive(it.name), it.arguments, JsonPrimitive(it.id))) }))
        }
        val out = plainJson.parseToJsonElement(http.send("POST", session.apiUrl.toHttpUrl(), token, body.toString())).jsonObject
        val answers = mutableMapOf<String, Invocation>()
        for (r in out["methodResponses"]?.jsonArray ?: JsonArray(emptyList())) {
            val a = r as? JsonArray ?: continue
            if (a.size != 3) continue
            val id = a[2].jsonPrimitive.content
            answers[id] = Invocation(a[0].jsonPrimitive.content, a[1] as? JsonObject ?: JsonObject(emptyMap()), id)
        }
        return answers
    }

    /**
     * Fetches a sender picture (an email's `avatar`, a path on the user's own
     * server). Null when the server has none (404).
     */
    open suspend fun avatar(path: String): ByteArray? {
        val base = sessionUrl.toHttpUrl()
        val url = base.resolve(path)
        if (!path.startsWith("/jmap/avatar/") || url == null || url.host != base.host || url.port != base.port || url.scheme != base.scheme) {
            throw JmapError("invalidResponse", "Bad avatar URL")
        }
        return http.fetchBytes(url, token)
    }

    /** Uploads a file (RFC 8620 §6.1) to the session's upload URL, on the user's own server. Returns its blobId. */
    open suspend fun upload(session: JmapSession, accountId: String, data: ByteArray, type: String): String = withContext(Dispatchers.IO) {
        val url = sessionUrl.toHttpUrl().resolve(session.uploadUrl.replace("{accountId}", accountId))
            ?: throw JmapError("invalidResponse", "Bad upload URL")
        val req = Request.Builder().url(url)
            .post(data.toRequestBody((type.ifEmpty { "application/octet-stream" }).toMediaTypeOrNull()))
            .header("Authorization", "Bearer $token")
            .build()
        http.newCall(req).await().use { res ->
            val text = res.body?.string() ?: ""
            if (!res.isSuccessful) throw ApiError.from(res.code, text)
            plainJson.parseToJsonElement(text).jsonObject.str("blobId") ?: throw JmapError("invalidResponse", "The upload has no blobId")
        }
    }

    /** Fetches a file of a message (RFC 8620 §6.2) from the user's own server. */
    open suspend fun download(session: JmapSession, accountId: String, part: Part): ByteArray {
        val base = sessionUrl.toHttpUrl()
        val url = base.resolve(
            session.downloadUrl.replace("{accountId}", EmailHtml.encode(accountId)).replace("{blobId}", EmailHtml.encode(part.blobId))
                .replace("{name}", EmailHtml.encode(part.name.ifEmpty { "file" })).replace("{type}", EmailHtml.encode(part.type)),
        )
        // The key goes to the user's own server only.
        if (url == null || url.host != base.host || url.port != base.port || url.scheme != base.scheme) throw JmapError("invalidResponse", "Bad download URL")
        return http.fetchBytes(url, token) ?: throw JmapError("notFound", null)
    }

    /** The arguments of a call's answer, or its error. */
    fun result(answers: Map<String, Invocation>, id: String): JsonObject {
        val a = answers[id] ?: throw JmapError("missingResponse", "No answer to $id")
        if (a.name == "error") throw JmapError(a.arguments.str("type") ?: "serverFail", a.arguments.str("description"))
        return a.arguments
    }
}

// Small helpers for reading JMAP objects.
fun JsonObject.str(key: String): String? = (this[key] as? JsonPrimitive)?.takeIf { it.isString }?.content
fun JsonObject.int(key: String): Int? = (this[key] as? JsonPrimitive)?.contentOrNull?.toDoubleOrNull()?.toInt()
fun JsonObject.bool(key: String): Boolean? = (this[key] as? JsonPrimitive)?.contentOrNull?.toBooleanStrictOrNull()
fun JsonObject.obj(key: String): JsonObject? = this[key] as? JsonObject
fun JsonObject.list(key: String): List<JsonElement> = (this[key] as? JsonArray) ?: emptyList()
fun JsonObject.objects(key: String): List<JsonObject> = list(key).filterIsInstance<JsonObject>()

/** JSON for JMAP arguments: maps, lists, strings, numbers, booleans and null. */
fun json(value: Any?): JsonElement = when (value) {
    null -> kotlinx.serialization.json.JsonNull
    is JsonElement -> value
    is String -> JsonPrimitive(value)
    is Number -> JsonPrimitive(value)
    is Boolean -> JsonPrimitive(value)
    is Map<*, *> -> JsonObject(value.entries.associate { (k, v) -> k.toString() to json(v) })
    is List<*> -> JsonArray(value.map(::json))
    else -> error("not JSON: $value")
}

fun args(vararg pairs: kotlin.Pair<String, Any?>): JsonObject = json(mapOf(*pairs)) as JsonObject

fun ref(resultOf: String, name: String, path: String) = mapOf("resultOf" to resultOf, "name" to name, "path" to path)
