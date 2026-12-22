package app.mailsail.android.core

import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.CompletableDeferred

/**
 * Loads sender pictures (an email's `avatar`) with the account's device key
 * and keeps them in memory. A picture the server does not have, or that
 * fails to load, is remembered as missing for a while, so the app draws
 * initials without asking again for every message.
 */
class AvatarLoader(
    private val now: () -> Long = System::currentTimeMillis,
    private val fetch: suspend (String) -> ByteArray?,
) {
    companion object {
        const val MAX_IMAGES = 300
        const val MISSING_FOR_MS = 3_600_000L
    }

    private val images = LinkedHashMap<String, ByteArray>(16, 0.75f, true)
    private val missing = HashMap<String, Long>()
    private val loading = HashMap<String, CompletableDeferred<ByteArray?>>()

    /** The picture already in memory, if any (for drawing without a flash). */
    fun cached(path: String): ByteArray? = synchronized(this) { images[path] }

    /** Forgets every picture. */
    fun clear() = synchronized(this) {
        images.clear()
        missing.clear()
    }

    /** The picture at path, or null to draw initials. */
    suspend fun image(path: String): ByteArray? {
        val (wait, mine) = synchronized(this) {
            images[path]?.let { return it }
            missing[path]?.let { if (it > now()) return null }
            loading[path]?.let { return@synchronized it to false }
            CompletableDeferred<ByteArray?>().also { loading[path] = it } to true
        }
        if (!mine) return wait.await()
        val data = try {
            fetch(path)?.takeIf { it.isNotEmpty() }
        } catch (e: CancellationException) {
            synchronized(this) { loading.remove(path) }
            wait.complete(null)
            throw e
        } catch (e: Exception) {
            null
        }
        synchronized(this) {
            loading.remove(path)
            if (data != null) {
                images[path] = data
                if (images.size > MAX_IMAGES) images.remove(images.keys.first())
            } else {
                if (missing.size >= MAX_IMAGES * 4) missing.clear()
                missing[path] = now() + MISSING_FOR_MS
            }
        }
        wait.complete(data)
        return data
    }
}
