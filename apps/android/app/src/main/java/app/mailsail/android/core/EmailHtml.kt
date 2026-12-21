package app.mailsail.android.core

import java.net.URLDecoder
import java.net.URLEncoder

/**
 * Cleans an HTML mail body for showing in a web view, by the rules of the
 * server's `sanitizeEmailHTML` (internal/jmap/render.go) and the Apple apps'
 * EmailHTML: scripts, event handlers, forms, frames, objects, `<meta>`,
 * `<link>` and `<base>` go; links keep only http, https, mailto and tel;
 * `cid:` images point at [CID_BASE], which the app serves from the user's own
 * server. Remote images stay in the markup and are counted: the web view
 * loads none until the reader asks for them.
 *
 * It is a filter over the tags, not a full HTML parser; the web view runs no
 * scripts and loads nothing from the network anyway.
 */
object EmailHtml {
    /** Where inline images are rewritten to. The host does not exist: the web view asks the app. */
    const val CID_BASE = "https://mailsail-cid.invalid/"

    class Result(
        /** The cleaned markup: `<style>` blocks and the body's content, the `<body>` itself turned into a `<div>`. */
        val html: String,
        val remoteImages: Int,
        /** The Content-IDs its images refer to. */
        val cids: Set<String>,
        /** It paints its own canvas (backgrounds, layout tables): shown on white, also in dark mode. */
        val isRich: Boolean,
    )

    fun cidUrl(id: String) = CID_BASE + encode(id)

    /** The Content-ID in a rewritten image URL. */
    fun cid(url: String): String? = if (url.startsWith(CID_BASE)) decode(url.removePrefix(CID_BASE)) else null

    internal fun encode(s: String): String = URLEncoder.encode(s, "UTF-8").replace("+", "%20").replace("*", "%2A")
    internal fun decode(s: String): String = runCatching { URLDecoder.decode(s.replace("+", "%2B"), "UTF-8") }.getOrDefault(s)

    // Dropped with everything inside them.
    internal val dropWithContent = setOf("script", "iframe", "object", "embed", "applet", "frame", "frameset", "noembed", "noframes", "template",
        "svg", "math", "title", "textarea", "select", "xml", "audio", "video", "canvas", "xmp", "plaintext", "dialog", "portal")
    // Their content is raw text up to the closing tag.
    internal val rawText = setOf("script", "style", "textarea", "title", "xmp", "noembed", "noframes", "iframe", "plaintext", "xml")
    internal val allowed = setOf("a", "abbr", "acronym", "address", "area", "article", "aside", "b", "bdi", "bdo", "big", "blockquote", "br",
        "caption", "center", "cite", "code", "col", "colgroup", "dd", "del", "details", "dfn", "div", "dl", "dt", "em",
        "figcaption", "figure", "font", "footer", "h1", "h2", "h3", "h4", "h5", "h6", "header", "hgroup", "hr", "i", "img",
        "ins", "kbd", "label", "li", "main", "map", "mark", "nav", "ol", "p", "pre", "q", "rp", "rt", "ruby", "s", "samp",
        "section", "small", "span", "strike", "strong", "sub", "summary", "sup", "table", "tbody", "td", "tfoot", "th",
        "thead", "time", "tr", "tt", "u", "ul", "var", "wbr")
    internal val void = setOf("area", "br", "col", "hr", "img", "wbr")
    internal val allowedAttrs = setOf("style", "class", "id", "name", "dir", "align", "valign", "width", "height", "bgcolor", "color", "title", "lang",
        "border", "cellpadding", "cellspacing", "colspan", "rowspan", "nowrap", "face", "size", "alt", "start", "type",
        "reversed", "value", "span", "abbr", "scope", "headers", "datetime", "role", "hspace", "vspace", "frame",
        "rules", "summary", "shape", "coords", "open", "background", "href", "src", "aria-label", "aria-hidden")

    fun sanitize(src: String): Result = Sanitizer(src).run()

    private val someTag = Regex("(?i)<(html|body|div|p|table|br|span|a|font|b|strong)[\\s/>]")

    /** Whether a plain-text body is really HTML (some senders put HTML in their only part). */
    fun looksLikeHtml(s: String) = s.contains("</") && someTag.containsMatchIn(s)

    private val remoteUrl = Regex("(?i)url\\(\\s*['\"]?\\s*(https?:)?//")
    private val cssBad = Regex("(?i)@import[^;]*;?|expression\\s*\\(|-moz-binding|behavior\\s*:|javascript:|vbscript:")
    private val cssCid = Regex("(?i)url\\(\\s*(['\"]?)\\s*cid:([^'\")\\s]+)\\s*\\1\\s*\\)")
    private val background = Regex("(?i)background(?:-color|-image)?\\s*:\\s*([^;}\"]*)")
    private val transparent = Regex("(?i)^(?:transparent|none|inherit|initial|unset|rgba\\(\\s*\\d+\\s*,\\s*\\d+\\s*,\\s*\\d+\\s*,\\s*0(?:\\.0+)?\\s*\\))$")

    internal fun paints(value: String): Boolean {
        val v = value.replace("!important", "", ignoreCase = true).trim()
        return v.isNotEmpty() && !transparent.matches(v)
    }

    internal fun hasBackground(css: String) = background.findAll(css).any { paints(it.groupValues[1]) }

    /** Cleans CSS, counts its remote images and rewrites its cid: images. */
    internal fun css(text: String, onRemote: (Int) -> Unit, onCid: (String) -> Unit): String {
        val t = cssBad.replace(text, "")
        onRemote(remoteUrl.findAll(decodeEntities(t)).count())
        return cssCid.replace(t) { m ->
            val id = decode(m.groupValues[2].trim('<', '>'))
            onCid(id)
            "url(\"${cidUrl(id)}\")"
        }
    }

    private val entity = Regex("&(#[xX][0-9a-fA-F]{1,8}|#[0-9]{1,9}|[a-zA-Z]{1,10});")
    private val named = mapOf("amp" to "&", "lt" to "<", "gt" to ">", "quot" to "\"", "apos" to "'", "colon" to ":", "tab" to "\t",
        "newline" to "\n", "nbsp" to " ", "sol" to "/", "lpar" to "(", "rpar" to ")")

    /** Decodes the entities that matter for checking URLs. */
    internal fun decodeEntities(s: String): String = if ('&' !in s) s else entity.replace(s) { m ->
        val name = m.groupValues[1]
        val code = when {
            name.startsWith("#x") || name.startsWith("#X") -> name.drop(2).toLongOrNull(16)
            name.startsWith("#") -> name.drop(1).toLongOrNull()
            else -> return@replace named[name.lowercase()] ?: m.value
        }
        if (code != null && code in 1..0x10FFFF && code !in 0xD800..0xDFFF) String(Character.toChars(code.toInt())) else m.value
    }

    /** A URL as the browser would read it: entities decoded, controls and whitespace removed. */
    internal fun normalizedUrl(raw: String) = decodeEntities(raw).filter { it.code > 0x20 && it.code != 0x7F }
}

private class Sanitizer(private val s: String) {
    private var i = 0
    private val out = StringBuilder(s.length)
    private var remote = 0
    private val cids = linkedSetOf<String>()
    private var rich = false
    private var tables = 0

    private fun isAlpha(c: Char) = c in 'a'..'z' || c in 'A'..'Z'
    private fun isSpace(c: Char) = c == ' ' || c == '\t' || c == '\n' || c == '\r' || c == '\u000C'

    /** The index just past the next [needle] from [from], or the end. */
    private fun after(needle: String, from: Int): Int = s.indexOf(needle, from).let { if (it < 0) s.length else it + needle.length }

    fun run(): EmailHtml.Result {
        while (i < s.length) {
            val c = s[i]
            if (c != '<') {
                out.append(c)
                i++
                continue
            }
            if (s.startsWith("<!--", i)) {
                i = after("-->", i + 4)
                continue
            }
            val next = s.getOrNull(i + 1)
            if (next == '!' || next == '?') {
                i = after(">", i)
                continue
            }
            val closing = next == '/'
            val start = if (closing) i + 2 else i + 1
            if (start >= s.length || !isAlpha(s[start])) {
                out.append("&lt;")
                i++
                continue
            }
            tag(closing, start)
        }
        return EmailHtml.Result(out.toString(), remote, cids, rich)
    }

    private fun tag(closing: Boolean, nameStart: Int) {
        val n = s.length
        var j = nameStart
        while (j < n && !isSpace(s[j]) && s[j] != '>' && s[j] != '/') j++
        val name = s.substring(nameStart, j).lowercase(java.util.Locale.ROOT)
        val attrs = mutableListOf<kotlin.Pair<String, String?>>()
        var selfClosing = false
        while (j < n) {
            while (j < n && isSpace(s[j])) j++
            if (j >= n) break
            if (s[j] == '>') {
                j++
                break
            }
            if (s[j] == '/') {
                if (s.getOrNull(j + 1) == '>') selfClosing = true
                j++
                continue
            }
            val ns = j
            j++
            while (j < n && !isSpace(s[j]) && s[j] != '=' && s[j] != '>' && s[j] != '/') j++
            val an = s.substring(ns, j).lowercase(java.util.Locale.ROOT)
            while (j < n && isSpace(s[j])) j++
            var value: String? = null
            if (j < n && s[j] == '=') {
                j++
                while (j < n && isSpace(s[j])) j++
                if (j < n && (s[j] == '"' || s[j] == '\'')) {
                    val end = s.indexOf(s[j], j + 1).let { if (it < 0) n else it }
                    value = s.substring(j + 1, end)
                    j = minOf(end + 1, n)
                } else {
                    val vs = j
                    while (j < n && !isSpace(s[j]) && s[j] != '>') j++
                    value = s.substring(vs, j)
                }
            }
            attrs += an to value
        }
        i = j

        if (closing) {
            if (name == "body") {
                out.append("</div>")
            } else if (name in EmailHtml.allowed && name !in EmailHtml.void) {
                if (name == "table") tables = maxOf(0, tables - 1)
                out.append("</").append(name).append('>')
            }
            return
        }
        if (name == "style") {
            val end = s.indexOf("</style", i, ignoreCase = true).let { if (it < 0) n else it }
            val css = css(s.substring(i, end))
            i = after(">", end)
            out.append("<style>").append(css.replace("</", "<\\/")).append("</style>")
            return
        }
        if (name in EmailHtml.dropWithContent) {
            if (!selfClosing) skipContent(name)
            return
        }
        if (name !in EmailHtml.allowed && name != "body") return
        if (name == "table") {
            if (tables > 0 || attrs.any { it.first == "width" }) rich = true
            tables++
        }
        out.append(if (name == "body") "<div class=\"ms-body\"" else "<$name")
        for ((an, value) in attrs) {
            if (an !in EmailHtml.allowedAttrs) continue
            if (value == null) {
                out.append(' ').append(an)
                continue
            }
            val v: String = when (an) {
                "href" -> {
                    if (name != "a" && name != "area") continue
                    val u = EmailHtml.normalizedUrl(value).lowercase(java.util.Locale.ROOT)
                    if (listOf("http:", "https:", "mailto:", "tel:", "//").none { u.startsWith(it) }) continue
                    if (u.startsWith("//")) "https:" + value.trim() else value
                }
                "src", "background" -> {
                    if (an == "src" && name != "img") continue
                    // Built from decoded text, so its & are escaped again.
                    (image(value) ?: continue).replace("&", "&amp;")
                }
                "style" -> css(EmailHtml.decodeEntities(value)).replace("&", "&amp;")
                "bgcolor" -> value.also { if (EmailHtml.paints(it)) rich = true }
                "class" -> if (name == "body") continue else value
                else -> value
            }
            out.append(' ').append(an).append("=\"").append(v.replace("\"", "&quot;")).append('"')
        }
        out.append('>')
    }

    private fun css(text: String): String {
        val css = EmailHtml.css(text, { remote += it }, { cids += it })
        if (EmailHtml.hasBackground(css)) rich = true
        return css
    }

    /** An image URL to keep (rewritten), or null to drop it. */
    private fun image(raw: String): String? {
        val u = EmailHtml.normalizedUrl(raw)
        val l = u.lowercase(java.util.Locale.ROOT)
        return when {
            l.startsWith("cid:") -> {
                val id = EmailHtml.decode(u.drop(4).trim('<', '>'))
                cids += id
                EmailHtml.cidUrl(id)
            }
            l.startsWith("data:image/") -> u
            l.startsWith("http://") || l.startsWith("https://") -> u.also { remote++ }
            l.startsWith("//") -> "https:$u".also { remote++ }
            else -> null
        }
    }

    /** Skips past the end of an element that is dropped with its content. */
    private fun skipContent(name: String) {
        if (name in EmailHtml.rawText) {
            val end = s.indexOf("</$name", i, ignoreCase = true)
            i = if (end < 0) s.length else after(">", end)
            return
        }
        var depth = 1
        var j = i
        while (true) {
            j = s.indexOf('<', j)
            if (j < 0) break
            if (s.startsWith("</$name", j, ignoreCase = true) && boundary(j + name.length + 2)) {
                depth--
                if (depth == 0) {
                    i = after(">", j)
                    return
                }
            } else if (s.startsWith("<$name", j, ignoreCase = true) && boundary(j + name.length + 1)) {
                depth++
            }
            j++
        }
        i = s.length
    }

    private fun boundary(k: Int) = k >= s.length || isSpace(s[k]) || s[k] == '>' || s[k] == '/'
}
