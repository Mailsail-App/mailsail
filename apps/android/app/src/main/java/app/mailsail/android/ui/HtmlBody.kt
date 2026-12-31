package app.mailsail.android.ui

import android.annotation.SuppressLint
import android.content.ActivityNotFoundException
import android.content.Context
import android.content.Intent
import android.net.Uri
import android.view.ViewGroup
import android.webkit.WebResourceRequest
import android.webkit.WebResourceResponse
import android.webkit.WebSettings
import android.webkit.WebView
import android.webkit.WebViewClient
import androidx.compose.foundation.isSystemInDarkTheme
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.FlowRow
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.Surface
import androidx.compose.material3.Text
import androidx.compose.material3.TextButton
import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.rememberCoroutineScope
import androidx.compose.runtime.getValue
import androidx.compose.runtime.key
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.produceState
import androidx.compose.runtime.remember
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.draw.drawWithContent
import androidx.compose.ui.geometry.Rect
import androidx.compose.ui.layout.boundsInWindow
import androidx.compose.ui.layout.onGloballyPositioned
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.res.stringResource
import androidx.compose.ui.unit.dp
import androidx.compose.ui.viewinterop.AndroidView
import app.mailsail.android.R
import app.mailsail.android.core.Account
import app.mailsail.android.core.Email
import app.mailsail.android.core.EmailHtml
import app.mailsail.android.core.setShowsImages
import app.mailsail.android.core.showsImages
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.launch
import kotlinx.coroutines.runBlocking
import kotlinx.coroutines.withContext
import java.io.ByteArrayInputStream

/** The messages whose remote images the reader asked for, until the app closes. */
private val remoteAllowed = mutableSetOf<String>()

/** The reader asked for this message's remote images. */
internal fun mayShowImages(id: String) = id in remoteAllowed

/**
 * An HTML mail body: cleaned by [EmailHtml], then shown in a web view that
 * runs no scripts and loads nothing over the network until the reader taps
 * "Show images". Inline images come from the user's own server.
 */
@Composable
fun HtmlBody(account: Account, email: Email, html: String, modifier: Modifier = Modifier, onMailto: (String) -> Unit = {}) {
    val doc by produceState<EmailHtml.Result?>(null, html) { value = withContext(Dispatchers.Default) { EmailHtml.sanitize(html) } }
    var remote by remember(email.id) { mutableStateOf(email.id in remoteAllowed) }
    var asked by remember(email.id) { mutableStateOf(remote) }
    LaunchedEffect(email.id) {
        if (!asked && runCatching { account.mail.showsImages(email) }.getOrDefault(false)) remote = true
        asked = true
    }
    val scope = rememberCoroutineScope()
    val dark = isSystemInDarkTheme()
    Column(modifier.fillMaxWidth()) {
        val d = doc
        if (d == null || !asked) {
            Text(stringResource(R.string.getting_mail), color = MaterialTheme.colorScheme.onSurfaceVariant)
            return@Column
        }
        if (d.remoteImages > 0 && !remote) {
            Surface(shape = RoundedCornerShape(12.dp), color = MaterialTheme.colorScheme.surfaceContainerLow, modifier = Modifier.fillMaxWidth().padding(bottom = 12.dp)) {
                Column {
                    Text(
                        stringResource(R.string.images_blocked), Modifier.padding(start = 14.dp, end = 14.dp, top = 10.dp),
                        style = MaterialTheme.typography.bodySmall, color = MaterialTheme.colorScheme.onSurfaceVariant,
                    )
                    FlowRow {
                        TextButton({ remoteAllowed += email.id; remote = true }, Modifier.testTag("showImages")) { Text(stringResource(R.string.show_images)) }
                        email.from?.email?.takeIf { it.isNotBlank() }?.let { from ->
                            TextButton({
                                scope.launch {
                                    // Shown now even if the choice could not be kept.
                                    runCatching { account.mail.setShowsImages(from, true) }
                                    remoteAllowed += email.id
                                    remote = true
                                }
                            }, Modifier.testTag("alwaysShowImages")) { Text(stringResource(R.string.images_always)) }
                        }
                    }
                }
            }
        }
        val page = remember(d, remote, dark) { page(d, remote, dark) }
        // A new view for each page: one that shrinks does not measure itself again.
        key(page) {
            var drawn by remember { mutableStateOf(false) }
            AndroidView(
                factory = { webView(it, account, email, remote, onMailto).apply { loadDataWithBaseURL(null, page, "text/html", "utf-8", null) } },
                modifier = Modifier.fillMaxWidth()
                    .onGloballyPositioned { drawn = canDrawWeb(it.boundsInWindow()) }
                    .drawWithContent { if (drawn) drawContent() }
                    .clip(RoundedCornerShape(if (dark && onWhite(d)) 12.dp else 0.dp)).testTag("htmlBody"),
                onRelease = { it.destroy() },
            )
        }
    }
}

/**
 * Whether a web view with this part on screen may be drawn. Under a fade (going
 * back) or a stretch, Android's GL renderer gives a web view a surface the size
 * of its visible part, and crashes the app when there is none: the surface is
 * null (GLFunctorDrawable::onDraw). So a message scrolled away is not drawn.
 * Two pixels, not one: the screen may shrink a little as it leaves.
 */
internal fun canDrawWeb(visible: Rect) = visible.width >= 2f && visible.height >= 2f

private val ownColour = Regex("(?i)(?<![-\\w])color\\s*[:=]")

/** Mail with a canvas or text colours of its own is shown as designed, on white, so text is never dark on dark. */
private fun onWhite(d: EmailHtml.Result) = d.isRich || ownColour.containsMatchIn(d.html)

private fun page(d: EmailHtml.Result, remote: Boolean, dark: Boolean): String {
    val images = EmailHtml.CID_BASE + " data:" + if (remote) " https: http:" else ""
    val css = when {
        dark && !onWhite(d) -> "html{color-scheme:dark}body{color:#e3e3e3}a{color:#a8c7fa}blockquote{border-left-color:#5f6368;color:#bdc1c6}"
        dark || d.isRich -> "html{color-scheme:light;background:#fff}body{background:#fff;color:#1f1f1f;padding:8px}"
        else -> "html{color-scheme:light}body{color:#1f1f1f}a{color:#0b57d0}"
    }
    return """<!DOCTYPE html><html><head><meta charset="utf-8">
<meta http-equiv="Content-Security-Policy" content="default-src 'none'; img-src $images; style-src 'unsafe-inline'; font-src data:; form-action 'none'; base-uri 'none'">
<meta http-equiv="x-dns-prefetch-control" content="off">
<meta name="viewport" content="width=device-width, initial-scale=1">
<style>body{margin:0;font-family:sans-serif;font-size:16px;line-height:1.45;overflow-wrap:break-word}img{max-width:100%;height:auto}table{max-width:100%}
pre{white-space:pre-wrap}blockquote{margin:0 0 0 .8ex;border-left:2px solid #d0d7de;padding-left:1ex;color:#59636e}$css</style>
</head><body><div style="display:flow-root">${d.html}</div></body></html>"""
}

@SuppressLint("SetJavaScriptEnabled")
private fun webView(context: Context, account: Account, email: Email, remote: Boolean, onMailto: (String) -> Unit) = WebView(context).apply {
    layoutParams = ViewGroup.LayoutParams(ViewGroup.LayoutParams.MATCH_PARENT, ViewGroup.LayoutParams.WRAP_CONTENT)
    setBackgroundColor(android.graphics.Color.TRANSPARENT)
    isVerticalScrollBarEnabled = false
    settings.apply {
        javaScriptEnabled = false
        allowFileAccess = false
        allowContentAccess = false
        domStorageEnabled = false
        cacheMode = WebSettings.LOAD_NO_CACHE
        // Mail wider than the screen is shrunk to fit.
        useWideViewPort = true
        loadWithOverviewMode = true
    }
    webViewClient = object : WebViewClient() {
        override fun shouldOverrideUrlLoading(view: WebView, request: WebResourceRequest): Boolean {
            // Only what the reader taps goes anywhere.
            if (request.hasGesture()) openLink(context, request.url, onMailto)
            return true
        }

        /** Runs off the main thread. Null lets the web view load it. */
        override fun shouldInterceptRequest(view: WebView, request: WebResourceRequest): WebResourceResponse? {
            val url = request.url.toString()
            if (url.startsWith("data:") || url.startsWith("about:")) return null
            val cid = EmailHtml.cid(url)
            if (cid != null) {
                val part = email.files.orEmpty().firstOrNull { it.cid.equals(cid, ignoreCase = true) && it.type.startsWith("image/") }
                val data = part?.let { runCatching { runBlocking { account.sync.download(email.accountId, it) } }.getOrNull() }
                return if (data == null) blocked() else WebResourceResponse(part.type, null, ByteArrayInputStream(data))
            }
            return if (remote && !request.isForMainFrame) null else blocked()
        }
    }
}

private fun blocked() = WebResourceResponse("text/plain", "utf-8", 403, "Blocked", emptyMap(), ByteArrayInputStream(ByteArray(0)))

fun openLink(context: Context, uri: Uri, onMailto: (String) -> Unit = {}) {
    when (uri.scheme?.lowercase()) {
        "mailto" -> onMailto(uri.toString())
        "http", "https", "tel" -> try {
            context.startActivity(Intent(if (uri.scheme == "tel") Intent.ACTION_DIAL else Intent.ACTION_VIEW, uri))
        } catch (_: ActivityNotFoundException) {
        }
    }
}
