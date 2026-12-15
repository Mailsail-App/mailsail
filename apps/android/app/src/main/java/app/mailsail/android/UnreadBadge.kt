package app.mailsail.android

import android.app.Notification
import android.content.Context
import androidx.core.app.NotificationManagerCompat
import app.mailsail.android.core.AccountModel
import kotlinx.coroutines.flow.filterNotNull
import kotlinx.coroutines.launch

/**
 * The unread count on the app icon: unread mail in the inboxes of every
 * signed-in account, as on iPhone and Mac.
 *
 * Android has no call to set it. Launchers that show a number (Samsung,
 * Xiaomi and others) take it from the app's notifications, so each new-mail
 * notification carries the total, and the ones still up are updated as mail
 * is read elsewhere or here. Launchers that show only a dot (Pixel) show it
 * while a notification is up; once every inbox is read the notifications go.
 */
class UnreadBadge(private val context: Context) {
    private val prefs = context.getSharedPreferences("badge", Context.MODE_PRIVATE)

    /** The last total the stores reported. */
    var last: Int
        get() = prefs.getInt("count", 0)
        private set(value) = prefs.edit().putInt("count", value).apply()

    /** For a new mail's notification, before sync has fetched it: one more. */
    @Synchronized
    fun next(): Int = (last + 1).also { last = it }

    /** Follows the stores' total for as long as the app runs. */
    fun keep(model: AccountModel) {
        model.scope.launch { model.unreadTotal.filterNotNull().collect { show(it) } }
    }

    @Synchronized
    fun show(total: Int) {
        last = total
        val nm = NotificationManagerCompat.from(context)
        val shown = try {
            nm.activeNotifications.filter { it.notification.channelId == MailsailApp.CHANNEL }
        } catch (_: SecurityException) {
            return
        }
        if (total == 0) {
            shown.forEach { nm.cancel(it.tag, it.id) }
            return
        }
        for (sbn in shown) {
            if (sbn.notification.number == total) continue
            val n = Notification.Builder.recoverBuilder(context, sbn.notification)
                .setNumber(total)
                .setOnlyAlertOnce(true)
                .build()
            try {
                nm.notify(sbn.tag, sbn.id, n)
            } catch (_: SecurityException) {
                return
            }
        }
    }
}
