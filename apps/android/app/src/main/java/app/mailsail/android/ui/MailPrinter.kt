package app.mailsail.android.ui

import android.content.Context
import android.print.PrintAttributes
import android.print.PrintManager
import android.text.format.DateUtils
import android.util.Base64
import android.webkit.WebResourceRequest
import android.webkit.WebResourceResponse
import android.webkit.WebView
import android.webkit.WebViewClient
import app.mailsail.android.R
import app.mailsail.android.core.Account
import app.mailsail.android.core.Address
import app.mailsail.android.core.Email
import app.mailsail.android.core.EmailHtml
import app.mailsail.android.core.htmlSource
import app.mailsail.android.core.showsImages
import java.io.ByteArrayInputStream
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.flow.first
import kotlinx.coroutines.withContext

/**
 * Prints a conversation, or saves it as a PDF from the system's print
 * screen: every message with its sender, recipients and time, on white.
 * Remote images are only loaded when all of its messages may show theirs.
 */
object MailPrinter {
    /** The page being printed, kept until the system has drawn it. */
    private var web: WebView? = null

    suspend fun print(context: Context, account: Account, emails: List<Email>) {
        val mails = emails.filter { !it.isDraft }.map { e ->
            // Folded messages may not be here yet.
            if (e.files == null || (e.bodyText == null && e.bodyHtml == null)) account.sync.fetchBody(e)
            account.mail.email(e.id).first() ?: e
        }
        if (mails.isEmpty()) return
        val title = mails.first().subject.ifEmpty { context.getString(R.string.no_subject) }
        var remote = true
        val parts = withContext(Dispatchers.IO) {
            mails.map { e ->
                val doc = e.htmlSource()?.let(EmailHtml::sanitize)
                if (doc != null && doc.remoteImages > 0 && !mayShowImages(e.id) && !account.mail.showsImages(e)) remote = false
                message(context, account, e, doc?.html)
            }
        }
        load(context, title, page(title, parts, remote), remote)
    }

    private suspend fun message(context: Context, account: Account, e: Email, html: String?): String {
        fun line(name: Int, value: String) = if (value.isEmpty()) "" else "<div>${escape(context.getString(name))}: ${escape(value)}</div>"
        fun people(list: List<Address>) = list.joinToString { a -> if (a.name.isNullOrEmpty()) a.email else "${a.name} <${a.email}>" }
        val time = DateUtils.formatDateTime(context, e.receivedAt, DateUtils.FORMAT_SHOW_DATE or DateUtils.FORMAT_SHOW_YEAR or DateUtils.FORMAT_SHOW_TIME)
        val head = "<b>${escape(people(listOfNotNull(e.from)))}</b>" + line(R.string.date, time) + line(R.string.to, people(e.to)) + line(R.string.cc, people(e.cc)) +
            line(R.string.attachments, e.attachedFiles.mapNotNull { it.name }.joinToString())
        var body = html ?: "<pre>${escape(e.bodyText ?: e.preview)}</pre>"
        if (html != null) {
            // Images in the text come along inside the page.
            for (url in images.findAll(html).map { it.value }.distinct().sortedByDescending { it.length }) {
                val cid = EmailHtml.cid(url) ?: continue
                val part = e.files.orEmpty().firstOrNull { it.cid.equals(cid, ignoreCase = true) && it.type.startsWith("image/") } ?: continue
                val data = runCatching { account.sync.download(e.accountId, part) }.getOrNull() ?: continue
                body = body.replace(url, "data:${part.type};base64," + Base64.encodeToString(data, Base64.NO_WRAP))
            }
        }
        return "<div class=\"ms-mail\"><div class=\"ms-head\">$head</div><div>$body</div></div>"
    }

    private val images = Regex(Regex.escape(EmailHtml.CID_BASE) + "[A-Za-z0-9._~%-]+")

    internal fun escape(s: String) = s.replace("&", "&amp;").replace("<", "&lt;").replace(">", "&gt;").replace("\"", "&quot;")

    private fun page(title: String, parts: List<String>, remote: Boolean) = """<!DOCTYPE html><html><head><meta charset="utf-8">
<meta http-equiv="Content-Security-Policy" content="default-src 'none'; img-src data:${if (remote) " https: http:" else ""}; style-src 'unsafe-inline'; font-src data:; form-action 'none'; base-uri 'none'">
<style>html{color-scheme:light;background:#fff}body{margin:0;color:#1f1f1f;font:14px/1.45 sans-serif;overflow-wrap:break-word}
img{max-width:100%;height:auto}table{max-width:100%}pre{white-space:pre-wrap;font:inherit;margin:0}
blockquote{margin:0 0 0 .8ex;border-left:2px solid #d0d7de;padding-left:1ex;color:#59636e}
.ms-title{font-size:20px;font-weight:600;margin:0 0 12px}.ms-mail{border-top:1px solid #c4c7c5;padding:12px 0 20px}
.ms-head{margin:0 0 14px;font-size:12px;color:#444746}.ms-head b{color:#1f1f1f}</style>
</head><body><h1 class="ms-title">${escape(title)}</h1>${parts.joinToString("")}</body></html>"""

    private fun load(context: Context, title: String, page: String, remote: Boolean) {
        val view = WebView(context)
        view.settings.apply {
            javaScriptEnabled = false
            allowFileAccess = false
            allowContentAccess = false
        }
        view.webViewClient = object : WebViewClient() {
            private var printed = false

            override fun shouldOverrideUrlLoading(view: WebView, request: WebResourceRequest) = true

            override fun shouldInterceptRequest(view: WebView, request: WebResourceRequest): WebResourceResponse? {
                val scheme = request.url.scheme
                if (scheme == "data" || scheme == "about" || (remote && !request.isForMainFrame)) return null
                return WebResourceResponse("text/plain", "utf-8", 403, "Blocked", emptyMap(), ByteArrayInputStream(ByteArray(0)))
            }

            override fun onPageFinished(view: WebView, url: String?) {
                if (printed) return
                printed = true
                val name = title.take(80).replace(Regex("[/\\\\:\\p{Cntrl}]"), "_")
                context.getSystemService(PrintManager::class.java).print(name, view.createPrintDocumentAdapter(name), PrintAttributes.Builder().build())
            }
        }
        web = view
        view.loadDataWithBaseURL(null, page, "text/html", "utf-8", null)
    }
}
