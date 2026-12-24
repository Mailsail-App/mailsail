package app.mailsail.android

import android.content.ContentResolver
import android.content.Context
import android.content.Intent
import android.net.Uri
import androidx.core.content.IntentCompat

/** What another app shared: files to attach, and what to fill in. */
data class Shared(val to: String = "", val cc: String = "", val bcc: String = "", val subject: String = "", val text: String = "", val files: List<Uri> = emptyList()) {
    companion object {
        /** Null when it is not a share, or an empty one. */
        fun from(context: Context, intent: Intent): Shared? {
            if (intent.action != Intent.ACTION_SEND && intent.action != Intent.ACTION_SEND_MULTIPLE) return null
            val streams = if (intent.action == Intent.ACTION_SEND) {
                listOfNotNull(IntentCompat.getParcelableExtra(intent, Intent.EXTRA_STREAM, Uri::class.java))
            } else {
                IntentCompat.getParcelableArrayListExtra(intent, Intent.EXTRA_STREAM, Uri::class.java).orEmpty()
            }
            fun people(extra: String) = intent.getStringArrayExtra(extra)?.filter { it.isNotBlank() }?.joinToString("") { "$it, " }.orEmpty()
            val shared = Shared(
                people(Intent.EXTRA_EMAIL), people(Intent.EXTRA_CC), people(Intent.EXTRA_BCC),
                intent.getStringExtra(Intent.EXTRA_SUBJECT).orEmpty().replace(Regex("\\s+"), " ").trim(),
                intent.getCharSequenceExtra(Intent.EXTRA_TEXT)?.toString().orEmpty(),
                streams.filter { allowed(context, it) },
            )
            return shared.takeIf { it != Shared() }
        }

        /** Only what the other app may give: a path, or our own provider, could name this app's private files. */
        private fun allowed(context: Context, uri: Uri): Boolean {
            // "10@authority" names another user's provider; the part after it counts.
            val authority = uri.authority?.substringAfterLast('@') ?: return false
            return uri.scheme == ContentResolver.SCHEME_CONTENT && authority != context.packageName && !authority.startsWith(context.packageName + ".")
        }
    }
}
