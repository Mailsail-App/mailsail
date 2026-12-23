package app.mailsail.android.core

import com.google.crypto.tink.InsecureSecretKeyAccess
import com.google.crypto.tink.hybrid.HpkeParameters
import com.google.crypto.tink.hybrid.HpkePrivateKey
import com.google.crypto.tink.hybrid.HpkePublicKey
import com.google.crypto.tink.hybrid.internal.HpkeDecrypt
import com.google.crypto.tink.hybrid.internal.HpkeEncrypt
import com.google.crypto.tink.subtle.X25519
import com.google.crypto.tink.util.Bytes
import com.google.crypto.tink.util.SecretBytes
import kotlinx.serialization.Serializable
import java.util.Base64

/** The decrypted contents of a new-mail push. */
@Serializable
data class PushPreview(
    val v: Int,
    val accountId: String,
    val emailId: String,
    val threadId: String,
    val fromName: String,
    val fromEmail: String,
    val subject: String,
    val preview: String,
    val receivedAt: String,
    /** Whom it is for, and the sender's picture on their server; not from older servers. */
    val userId: String? = null,
    val avatar: String? = null,
) {
    val sender get() = fromName.ifEmpty { fromEmail }
}

/**
 * Push previews are sealed on the server to this device's X25519 key with
 * HPKE (RFC 9180: DHKEM(X25519, HKDF-SHA256), HKDF-SHA256,
 * ChaCha20-Poly1305). The relay and Google carry only ciphertext.
 */
object PushCrypto {
    val info = "mailsail push v1".toByteArray()

    private val params: HpkeParameters = HpkeParameters.builder()
        .setKemId(HpkeParameters.KemId.DHKEM_X25519_HKDF_SHA256)
        .setKdfId(HpkeParameters.KdfId.HKDF_SHA256)
        .setAeadId(HpkeParameters.AeadId.CHACHA20_POLY1305)
        .setVariant(HpkeParameters.Variant.NO_PREFIX)
        .build()

    fun newPrivateKey(): ByteArray = X25519.generatePrivateKey()

    fun publicKey(privateKey: ByteArray): ByteArray = X25519.publicFromPrivate(privateKey)

    private fun public(key: ByteArray) = HpkePublicKey.create(params, Bytes.copyFrom(key), null)

    /** Opens a payload: base64 of the encapsulated key (32 bytes) followed by the ciphertext. */
    fun open(payload: String, privateKey: ByteArray): PushPreview {
        val data = Base64.getDecoder().decode(payload)
        require(data.size > 32) { "too short" }
        val key = HpkePrivateKey.create(public(publicKey(privateKey)), SecretBytes.copyFrom(privateKey, InsecureSecretKeyAccess.get()))
        val plain = HpkeDecrypt.create(key).decrypt(data, info)
        return apiJson.decodeFromString(PushPreview.serializer(), plain.decodeToString())
    }

    /** Seals a payload as the server does (for tests). */
    fun seal(preview: PushPreview, publicKey: ByteArray): String {
        val plain = apiJson.encodeToString(PushPreview.serializer(), preview).toByteArray()
        return Base64.getEncoder().encodeToString(HpkeEncrypt.create(public(publicKey)).encrypt(plain, info))
    }
}

/** What a new-mail notification shows, from an FCM data message; null means show the stand-in. */
data class PushNotificationContent(
    val title: String,
    val subtitle: String,
    val body: String,
    val threadId: String,
    val emailId: String,
    val accountId: String = "",
    val fromEmail: String = "",
    /** The user it is for, and where on their server the sender's picture is. */
    val login: String? = null,
    val avatar: String? = null,
) {
    companion object {
        fun from(data: Map<String, String>, secrets: SecretStore): PushNotificationContent? {
            val sealed = data["m"] ?: return null
            val key = secrets.get(Keys.PUSH_KEY) ?: return null
            val p = runCatching { PushCrypto.open(sealed, key) }.getOrNull() ?: return null
            return PushNotificationContent(p.sender, p.subject, p.preview, p.threadId, p.emailId, p.accountId, p.fromEmail, p.userId, p.avatar)
        }
    }
}
