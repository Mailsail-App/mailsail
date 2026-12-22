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
    /** Read back from a draft: [html] is the whole block, header and bar included, and [header] is empty. */
    val whole: Boolean = false,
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
    /** The text, with a [ComposeBody.PLACEHOLDER] for each image. */
    val text: String,
    val original: ComposeOriginal? = null,
    val images: List<Placed> = emptyList(),
    /** The text with its formatting; drafts of older versions have none. */
    val rich: RichText? = null,
) {
    /** The text to edit, given the images it shows, in order. */
    fun content(images: List<InlineImage>): RichText {
        if (rich != null) return rich
        val rest = images.iterator()
        return RichText(RichText.plain(text).lines.map { line ->
            RichText.Line(line.text.split(ComposeBody.PLACEHOLDER).flatMapIndexed { i, part ->
                listOfNotNull(if (i > 0 && rest.hasNext()) RichText.image(rest.next().shown) else null, if (part.isEmpty()) null else RichText.Run(part))
            })
        })
    }

    /** An image among the text: which attachment, and its width in pixels. */
    @Serializable
    data class Placed(val id: String, val width: Int)
}

/** An image shown among the text. One from a draft written elsewhere keeps the Content-ID it has there. */
class InlineImage(file: OutboxAttachment, val width: Int) {
    val file = if (file.cid == null) file.withCid("${file.id}@app.mailsail") else file
    val id get() = file.id
    val cid get() = file.cid.orEmpty()

    /** The image as the text shows it, no wider than mail usually is. */
    val shown get() = RichText.Image(cid, file.name, width.coerceIn(1, 640))
}

/** Builds the two bodies of a message written in the app, as the Apple apps do. */
object ComposeBody {
    /** Stands for an image in the text. */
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

    /** The quote below what was typed in a draft written elsewhere, as [RichText.split] found it. */
    fun wholeQuote(block: String, files: List<QuoteFile>) = Quote(emptyList(), false, block, "\n\n" + RichText.html(block).plain + "\n", files, whole = true)

    /** The plain text to send. */
    fun text(typed: RichText, quote: Quote? = null) = typed.plain + (quote?.text ?: "")

    /** The HTML to send; null when plain text says it all. */
    fun html(typed: RichText, quote: Quote? = null): String? {
        if (quote == null) return if (typed.isPlain) null else typed.html
        if (quote.whole) return typed.html + "<br>" + quote.html
        // Mail apps fold a "gmail_quote" away when they show the conversation.
        return typed.html + "<br><div class=\"gmail_quote\"><div dir=\"auto\">" + quote.header.joinToString("<br>") { escape(it) } + "</div><br>" +
            (if (quote.barred) "<blockquote style=\"${RichText.BAR}\">${quote.html}</blockquote>" else quote.html) + "</div>"
    }

    /** Cleaned HTML whose images are named by Content-ID again. */
    internal fun named(html: String) = shownImage.replace(html) { "cid:" + escape(EmailHtml.decode(it.groupValues[1])) }

    private val shownImage = Regex(Regex.escape(EmailHtml.CID_BASE) + "([A-Za-z0-9._~%-]*)")

    internal fun escape(s: String) = s.replace("&", "&amp;").replace("<", "&lt;").replace(">", "&gt;").replace("\"", "&quot;")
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
