package app.mailsail.android.core

import android.content.Context
import android.security.keystore.KeyGenParameterSpec
import android.security.keystore.KeyProperties
import java.security.KeyStore
import java.security.SecureRandom
import java.util.Base64
import javax.crypto.Cipher
import javax.crypto.KeyGenerator
import javax.crypto.SecretKey
import javax.crypto.spec.GCMParameterSpec

/** Where the app keeps its secrets: the Android Keystore, or memory in tests. */
interface SecretStore {
    fun get(key: String): ByteArray?
    fun set(key: String, value: ByteArray)
    fun remove(key: String)
    fun wipe()

    fun string(key: String) = get(key)?.decodeToString()
    fun setString(key: String, value: String) = set(key, value.toByteArray())

    /** Random bytes kept under a key, made on first use. */
    fun secret(key: String, bytes: Int = 32): ByteArray {
        get(key)?.takeIf { it.size == bytes }?.let { return it }
        val b = ByteArray(bytes).also(SecureRandom()::nextBytes)
        set(key, b)
        return b
    }

    /** The device's push private key (made on first use). */
    fun pushKey(): ByteArray {
        get(Keys.PUSH_KEY)?.takeIf { it.size == 32 }?.let { return it }
        return PushCrypto.newPrivateKey().also { set(Keys.PUSH_KEY, it) }
    }
}

object Keys {
    const val DEVICE_KEY = "device-key"
    const val SERVER = "server"
    const val STORE_KEY = "store-key"
    const val PUSH_KEY = "push-key"
    const val USER = "user"
    const val JMAP_URL = "jmap-url"

    /** The signed-in accounts (JSON) and the one shown. */
    const val ACCOUNTS = "accounts"
    const val ACTIVE_ACCOUNT = "active-account"
    fun deviceKey(account: String) = "device-key.$account"
    fun storeKey(account: String) = "store-key.$account"
}

class MemorySecrets : SecretStore {
    private val values = mutableMapOf<String, ByteArray>()
    @Synchronized override fun get(key: String) = values[key]
    @Synchronized override fun set(key: String, value: ByteArray) { values[key] = value }
    @Synchronized override fun remove(key: String) { values.remove(key) }
    @Synchronized override fun wipe() = values.clear()
}

/**
 * Secrets encrypted with an AES key that never leaves the Android Keystore,
 * kept in a private preferences file excluded from backups.
 */
class KeystoreSecrets(context: Context) : SecretStore {
    private val prefs = context.getSharedPreferences("secrets", Context.MODE_PRIVATE)
    private val alias = "mailsail.secrets"

    // Keystore operations are slow; values already read stay in memory for the process.
    private val cache = mutableMapOf<String, ByteArray>()
    private var secretKey: SecretKey? = null

    private fun key(): SecretKey = secretKey ?: loadKey().also { secretKey = it }

    private fun loadKey(): SecretKey {
        val ks = KeyStore.getInstance("AndroidKeyStore").apply { load(null) }
        (ks.getKey(alias, null) as? SecretKey)?.let { return it }
        val gen = KeyGenerator.getInstance(KeyProperties.KEY_ALGORITHM_AES, "AndroidKeyStore")
        gen.init(
            KeyGenParameterSpec.Builder(alias, KeyProperties.PURPOSE_ENCRYPT or KeyProperties.PURPOSE_DECRYPT)
                .setBlockModes(KeyProperties.BLOCK_MODE_GCM)
                .setEncryptionPaddings(KeyProperties.ENCRYPTION_PADDING_NONE)
                .setKeySize(256)
                .build(),
        )
        return gen.generateKey()
    }

    @Synchronized
    override fun get(key: String): ByteArray? {
        cache[key]?.let { return it }
        val stored = prefs.getString(key, null) ?: return null
        return runCatching {
            val raw = Base64.getDecoder().decode(stored)
            val c = Cipher.getInstance("AES/GCM/NoPadding")
            c.init(Cipher.DECRYPT_MODE, key(), GCMParameterSpec(128, raw, 0, 12))
            c.updateAAD(key.toByteArray())
            c.doFinal(raw, 12, raw.size - 12)
        }.getOrNull()?.also { cache[key] = it }
    }

    @Synchronized
    override fun set(key: String, value: ByteArray) {
        val c = Cipher.getInstance("AES/GCM/NoPadding")
        c.init(Cipher.ENCRYPT_MODE, key())
        c.updateAAD(key.toByteArray())
        val sealed = c.iv + c.doFinal(value)
        check(prefs.edit().putString(key, Base64.getEncoder().encodeToString(sealed)).commit())
        cache[key] = value
    }

    @Synchronized
    override fun remove(key: String) {
        cache.remove(key)
        check(prefs.edit().remove(key).commit())
    }

    @Synchronized
    override fun wipe() {
        cache.clear()
        prefs.edit().clear().commit()
    }
}
