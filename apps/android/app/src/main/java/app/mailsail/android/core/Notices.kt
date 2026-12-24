package app.mailsail.android.core

import java.time.ZoneId
import kotlinx.serialization.Serializable

/** When the server is not to push to this device, on the device's clock. Minutes after midnight. */
@Serializable
data class QuietTime(val from: Int, val to: Int, val weekends: Boolean, val timeZone: String)

/** One account's new-mail notifications on this device. */
@Serializable
data class Notices(
    val on: Boolean = true,
    val hours: Boolean = false,
    val from: Int = 22 * 60,
    val to: Int = 7 * 60,
    val weekends: Boolean = false,
) {
    /** For the server; null when no time is quiet. */
    fun quiet(zone: String = ZoneId.systemDefault().id): QuietTime? =
        if (!hours && !weekends) null else QuietTime(if (hours) from else 0, if (hours) to else 0, weekends, zone)
}

private const val NOTICES = "notifications"

suspend fun MailDao.notices(): Notices =
    state(NOTICES)?.let { runCatching { plainJson.decodeFromString<Notices>(it) }.getOrNull() } ?: Notices()

internal suspend fun MailDao.setNotices(n: Notices) = setState(NOTICES, plainJson.encodeToString(Notices.serializer(), n))
