package app.mailsail.android

import android.Manifest
import android.app.PendingIntent
import android.content.BroadcastReceiver
import android.content.Context
import android.content.Intent
import android.content.pm.PackageManager
import android.net.Uri
import android.os.Build
import androidx.core.app.NotificationCompat
import androidx.core.app.NotificationManagerCompat
import androidx.core.app.RemoteInput
import androidx.core.content.ContextCompat
import app.mailsail.android.core.Account
import app.mailsail.android.core.Email
import app.mailsail.android.core.PushNotificationContent
import app.mailsail.android.core.queue
import app.mailsail.android.ui.quickReply
import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.Job
import kotlinx.coroutines.launch
import kotlinx.coroutines.withTimeout
import kotlinx.coroutines.withTimeoutOrNull

/** The buttons on a new-mail notification: reply, archive and mark as read, done without opening the app. */
object MailActions {
    const val REPLY = "app.mailsail.android.REPLY"
    const val ARCHIVE = "app.mailsail.android.ARCHIVE"
    const val READ = "app.mailsail.android.READ"
    const val TEXT = "text"

    fun add(context: Context, builder: NotificationCompat.Builder, c: PushNotificationContent) {
        fun intent(action: String, flags: Int) = PendingIntent.getBroadcast(
            context, 0,
            Intent(action, Uri.fromParts("mail", c.emailId, null), context, MailActionReceiver::class.java)
                .putExtra(MainActivity.EXTRA_EMAIL, c.emailId).putExtra(MainActivity.EXTRA_ACCOUNT, c.accountId),
            flags or PendingIntent.FLAG_UPDATE_CURRENT,
        )
        // The system writes the typed text into this one.
        val typed = if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.S) PendingIntent.FLAG_MUTABLE else 0
        // What sends or files mail asks for the phone to be unlocked.
        builder.addAction(
            NotificationCompat.Action.Builder(R.drawable.ic_notification, context.getString(R.string.reply), intent(REPLY, typed))
                .addRemoteInput(RemoteInput.Builder(TEXT).setLabel(context.getString(R.string.reply)).build())
                .setSemanticAction(NotificationCompat.Action.SEMANTIC_ACTION_REPLY).setShowsUserInterface(false).setAllowGeneratedReplies(false)
                .setAuthenticationRequired(true).build(),
        )
        builder.addAction(
            NotificationCompat.Action.Builder(R.drawable.ic_notification, context.getString(R.string.mb_archive), intent(ARCHIVE, PendingIntent.FLAG_IMMUTABLE))
                .setSemanticAction(NotificationCompat.Action.SEMANTIC_ACTION_ARCHIVE).setShowsUserInterface(false).setAuthenticationRequired(true).build(),
        )
        builder.addAction(
            NotificationCompat.Action.Builder(R.drawable.ic_notification, context.getString(R.string.mark_read), intent(READ, PendingIntent.FLAG_IMMUTABLE))
                .setSemanticAction(NotificationCompat.Action.SEMANTIC_ACTION_MARK_AS_READ).setShowsUserInterface(false).setAuthenticationRequired(true).build(),
        )
    }

    /** Opens the mail of a notification. */
    fun open(context: Context, emailId: String?, mailbox: String?): PendingIntent {
        val open = Intent(context, MainActivity::class.java).apply {
            flags = Intent.FLAG_ACTIVITY_NEW_TASK or Intent.FLAG_ACTIVITY_CLEAR_TOP
            emailId?.let {
                putExtra(MainActivity.EXTRA_EMAIL, it)
                putExtra(MainActivity.EXTRA_ACCOUNT, mailbox)
            }
        }
        return PendingIntent.getActivity(context, emailId.hashCode(), open, PendingIntent.FLAG_IMMUTABLE or PendingIntent.FLAG_UPDATE_CURRENT)
    }

    /** Does what a button says; null when it could not be done. The job goes on sending a reply that is safely kept. */
    suspend fun perform(context: Context, action: String, id: String, mailbox: String?, text: String): Job? {
        val account = context.mailsail.model.locate(id, mailbox).first ?: return null
        val email = account.mail.emailNow(id) ?: return null
        when (action) {
            REPLY -> {
                val draft = quickReply(context, account, email, text) ?: return null
                account.sync.queue(draft.item, draft.attachments)
                // From here on it waits in the outbox, whatever happens.
                return context.mailsail.model.scope.launch {
                    quietly { account.sync.flushOutbox() }
                    quietly { account.sync.setUnread(email, false) }
                }
            }
            ARCHIVE -> archive(account, email)
            READ -> account.sync.setUnread(email, false)
        }
        return Job().apply { complete() }
    }

    /** Archives the conversation's mail that is with this message, as in a list. */
    private suspend fun archive(account: Account, email: Email) {
        val box = checkNotNull(account.mail.roleId(email.accountId, "archive"))
        val all = account.mail.thread(email.accountId, email.threadId).filter { m -> !m.isDraft && box !in m.mailboxIds && m.mailboxIds.any { it in email.mailboxIds } }
        account.sync.move(all, box)
    }

    private suspend fun quietly(block: suspend () -> Unit) {
        try {
            block()
        } catch (e: CancellationException) {
            throw e
        } catch (_: Exception) {
            // The next sync does it, or shows that it was not done.
        }
    }

    /** Says what was not done, with the text of a reply so it can be sent again. */
    fun failed(context: Context, action: String, id: String, mailbox: String?, text: String) {
        // The unread count shows a message still unread.
        if (action == READ) return
        if (Build.VERSION.SDK_INT >= 33 && ContextCompat.checkSelfPermission(context, Manifest.permission.POST_NOTIFICATIONS) != PackageManager.PERMISSION_GRANTED) return
        val body = if (action == REPLY) text else context.getString(R.string.not_archived_hint)
        val n = NotificationCompat.Builder(context, MailsailApp.CHANNEL)
            .setSmallIcon(R.drawable.ic_notification)
            .setContentTitle(context.getString(if (action == REPLY) R.string.reply_not_sent else R.string.not_archived))
            .setContentText(body)
            .setStyle(NotificationCompat.BigTextStyle().bigText(body))
            .setAutoCancel(true)
            .setContentIntent(open(context, id, mailbox))
            .setVisibility(NotificationCompat.VISIBILITY_PRIVATE)
            .build()
        NotificationManagerCompat.from(context).notify(id.hashCode(), n)
    }
}

class MailActionReceiver : BroadcastReceiver() {
    override fun onReceive(context: Context, intent: Intent) {
        val action = intent.action ?: return
        val id = intent.getStringExtra(MainActivity.EXTRA_EMAIL) ?: return
        val mailbox = intent.getStringExtra(MainActivity.EXTRA_ACCOUNT)
        val text = RemoteInput.getResultsFromIntent(intent)?.getCharSequence(MailActions.TEXT)?.toString()?.trim().orEmpty()
        val app = context.applicationContext
        if (action == MailActions.REPLY && text.isEmpty()) return
        NotificationManagerCompat.from(app).cancel(id.hashCode())
        val pending = goAsync()
        app.mailsail.model.scope.launch {
            try {
                // The system stops a receiver that takes a minute.
                val done = try {
                    withTimeout(40_000) { MailActions.perform(app, action, id, mailbox, text) }
                } catch (_: Exception) {
                    null
                }
                if (done == null) MailActions.failed(app, action, id, mailbox, text) else withTimeoutOrNull(12_000) { done.join() }
            } finally {
                pending.finish()
            }
        }
    }
}
