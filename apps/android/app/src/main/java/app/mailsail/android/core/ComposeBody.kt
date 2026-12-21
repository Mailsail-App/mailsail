package app.mailsail.android.core

import kotlinx.serialization.Serializable

/** An image the quoted message shows; it stays on the server. */
@Serializable
data class QuoteFile(val id: String, val blobId: String, val type: String, val name: String, val size: Long, val cid: String)

/** The message answered or forwarded, kept as HTML. */
@Serializable
data class Quote(
    /** The lines above it: "On …, … wrote:", or a forward's From, Date, …. */
    val header: List<String>,
    /** Set off with a bar, as in a reply; a forward shows it as is. */
    val barred: Boolean,
    /** Its cleaned HTML, ready to send. */
    val html: String,
    /** Header and message as plain text, with blank lines before them. */
    val text: String,
    val files: List<QuoteFile> = emptyList(),
)

/** What compose shows under the text: the message it came from, and what is sent of it. */
@Serializable
data class ComposeOriginal(val emailId: String, val html: String, val quote: Quote)

/** What compose holds, so that a draft opens as it was left. */
@Serializable
data class ComposeState(
    /** The address fields as typed, unfinished addresses included. */
    val to: String,
    val cc: String,
    val bcc: String,
    val text: String,
    val original: ComposeOriginal? = null,
)

/** Builds the two bodies of a message written in the app, as the Apple apps do. */
object ComposeBody {
    /** Where an iPhone draft has an image among the text. */
    const val PLACEHOLDER = '\uFFFC'

    /** [parts] are the message's files: those its HTML shows go along. */
    fun quote(doc: EmailHtml.Result, parts: List<Part>, header: List<String>, barred: Boolean, text: String): Quote {
        val files = linkedMapOf<String, QuoteFile>()
        val html = shownImage.replace(doc.html) { m ->
            val key = EmailHtml.decode(m.groupValues[1]).lowercase()
            val file = files[key] ?: parts.firstOrNull { it.cid?.lowercase() == key }?.let { p ->
                val id = java.util.UUID.randomUUID().toString()
                QuoteFile(id, p.blobId, p.type, p.name, p.size, "$id@app.mailsail").also { files[key] = it }
            }
            "cid:" + (file?.cid ?: m.groupValues[1])
        }
        return Quote(header, barred, html, text, files.values.toList())
    }

    fun text(typed: String, quote: Quote?) = typed + (quote?.text ?: "")

    /** The HTML to send; null when plain text says it all. */
    fun html(typed: String, quote: Quote?): String? {
        if (quote == null) return null
        val out = StringBuilder()
        for (line in typed.replace("\r\n", "\n").split('\n')) {
            out.append("<div dir=\"auto\">").append(linked(line).ifEmpty { "<br>" }).append("</div>\n")
        }
        // Mail apps fold a "gmail_quote" away when they show the conversation.
        out.append("<br><div class=\"gmail_quote\"><div dir=\"auto\">").append(quote.header.joinToString("<br>") { escape(it) }).append("</div><br>\n")
        out.append(if (quote.barred) "<blockquote style=\"margin:0 0 0 .8ex;border-left:1px solid #ccc;padding-left:1ex\">${quote.html}</blockquote>" else quote.html)
        return out.append("</div>\n").toString()
    }

    private val shownImage = Regex(Regex.escape(EmailHtml.CID_BASE) + "([A-Za-z0-9._~%-]*)")
    private val link = Regex("(?i)https?://[^\\s<>\"，。；：！？、）】》」]+")

    internal fun escape(s: String) = s.replace("&", "&amp;").replace("<", "&lt;").replace(">", "&gt;").replace("\"", "&quot;")

    private fun spaced(s: String) = escape(s).replace("\t", "    ").replace("  ", "&nbsp; ")

    /** Escaped text whose web addresses are links and whose spacing is kept. */
    private fun linked(s: String): String {
        val out = StringBuilder()
        var last = 0
        for (m in link.findAll(s)) {
            val url = m.value.trimEnd('.', ',', ';', ':', '!', '?', ')', '\'')
            out.append(spaced(s.substring(last, m.range.first))).append("<a href=\"").append(escape(url)).append("\">").append(escape(url)).append("</a>")
            last = m.range.first + url.length
        }
        return out.append(spaced(s.substring(last))).toString()
    }
}

/** How a reply is addressed and how it quotes the message it answers, as the web app does it. */
object Reply {
    /**
     * Whom a reply goes to: (to, cc). [mine] are the addresses the person
     * sends from; they are left out, except that replying to a message you
     * sent yourself goes back to its recipients. With [all], everyone else
     * the message went to is copied.
     */
    fun recipients(from: Address?, replyTo: List<Address>, to: List<Address>, cc: List<Address>, mine: Collection<String>, all: Boolean): kotlin.Pair<List<Address>, List<Address>> {
        val me = mine.map { it.lowercase() }.toSet()
        val fromMe = from != null && from.email.lowercase() in me
        val first = if (fromMe) to else replyTo.ifEmpty { listOfNotNull(from) }
        val copied = if (!all) emptyList() else (if (fromMe) cc else to + cc).filter { it.email.lowercase() !in me }
        val seen = mutableSetOf<String>()
        fun once(list: List<Address>) = list.filter { a ->
            val k = a.email.lowercase()
            k.isNotEmpty() && (fromMe || k !in me) && seen.add(k)
        }
        val a = once(first)
        return a to once(copied)
    }

    /** The text quoted with "> ", a level deeper for lines already quoted, without trailing blank lines. */
    fun quote(text: String) = text.trimEnd().split('\n').joinToString("\n") { if (it.startsWith(">")) ">$it" else "> $it" }

    /** A reply's starting text: blank lines to write in, then [header] and the quoted body. Empty when there is nothing to quote. */
    fun body(text: String, header: String) = if (text.isBlank()) "" else "\n\n" + header + "\n" + quote(text.replace("\r\n", "\n")) + "\n"
}

fun Email.replyRecipients(mine: Collection<String>, all: Boolean) = Reply.recipients(from, replyTo, to, cc, mine, all)

/** Whether "reply all" would reach anyone "reply" does not. */
fun Email.hasOthers(mine: Collection<String>) = replyRecipients(mine, true).second.isNotEmpty()

/** The HTML to show, or null to show the plain text. */
fun Email.htmlSource(): String? = bodyHtml?.takeIf { it.isNotBlank() } ?: bodyText?.takeIf(EmailHtml::looksLikeHtml)
