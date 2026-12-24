package app.mailsail.android

import android.Manifest
import android.content.pm.PackageManager
import android.graphics.Bitmap
import androidx.core.app.NotificationCompat
import androidx.core.app.NotificationManagerCompat
import androidx.core.content.ContextCompat
import app.mailsail.android.core.PushNotificationContent
import com.google.firebase.messaging.FirebaseMessagingService
import com.google.firebase.messaging.RemoteMessage
import kotlinx.coroutines.launch
import kotlinx.coroutines.runBlocking
import kotlinx.coroutines.withTimeoutOrNull

/**
 * New-mail pushes arrive as FCM data messages holding only ciphertext ("m");
 * the preview is decrypted here with the device's key, so the relay and
 * Google never see it.
 */
class PushService : FirebaseMessagingService() {
    override fun onNewToken(token: String) {
        mailsail.model.pushToken = token
    }

    override fun onMessageReceived(message: RemoteMessage) {
        val content = PushNotificationContent.from(message.data, mailsail.secrets)
        // Never log the payload: only whether it could be opened.
        if (content == null) android.util.Log.w("Mailsail", "push preview could not be decrypted; showing the stand-in")
        // This is the messaging thread, which may wait. Not for long: the mail matters more.
        show(content, content?.let { runBlocking { withTimeoutOrNull(6_000) { picture(it) } } })
        // Fetch the new mail now, so it is there when the user opens it.
        val model = mailsail.model
        model.scope.launch {
            val owner = content?.let { model.owner(it.emailId, it.accountId) }
            if (owner != null) model.refresh(owner) else model.refreshAll()
            // An invitation can be among it.
            mailsail.reminders.refresh()
        }
    }

    /** The sender's picture from the user's own server. */
    private suspend fun picture(c: PushNotificationContent): Bitmap? {
        val account = mailsail.model.accounts.value.firstOrNull { it.user.id == c.login } ?: return null
        return c.avatar?.let { account.avatars.image(it) }?.let { SenderPicture.round(it) }
    }

    private fun show(c: PushNotificationContent?, picture: Bitmap?) {
        if (ContextCompat.checkSelfPermission(this, Manifest.permission.POST_NOTIFICATIONS) != PackageManager.PERMISSION_GRANTED) return
        val n = NotificationCompat.Builder(this, MailsailApp.CHANNEL)
            .setSmallIcon(R.drawable.ic_notification)
            .setContentTitle(c?.title ?: getString(R.string.app_name))
            .setContentText(c?.subtitle ?: getString(R.string.new_mail))
            .setStyle(c?.let { NotificationCompat.BigTextStyle().bigText("${it.subtitle}\n${it.body}") })
            .setLargeIcon(c?.let { picture ?: SenderPicture.initial(it.title, it.fromEmail) })
            .setGroup(c?.threadId)
            .setAutoCancel(true)
            // The count launchers that show one put on the app icon; see UnreadBadge.
            .setNumber(mailsail.badge.next())
            .setOnlyAlertOnce(true)
            .setContentIntent(MailActions.open(this, c?.emailId, c?.accountId))
            // On the lock screen: who and when, not what.
            .setVisibility(NotificationCompat.VISIBILITY_PRIVATE)
            .setPublicVersion(
                NotificationCompat.Builder(this, MailsailApp.CHANNEL).setSmallIcon(R.drawable.ic_notification)
                    .setContentTitle(getString(R.string.app_name)).setContentText(getString(R.string.new_mail)).build(),
            )
        c?.let { MailActions.add(this, n, it) }
        NotificationManagerCompat.from(this).notify(c?.emailId?.hashCode() ?: 0, n.build())
    }
}
