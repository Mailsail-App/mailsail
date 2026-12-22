import Foundation

/// Builds the two bodies of a message written in the app: the HTML shows
/// the text with its formatting and images, and the message answered below
/// as it came. The plain text says the same for mail apps that show no HTML.
public enum ComposeBody {
    /// Stands for an image in the text (the character text views use).
    public static let placeholder: Character = "\u{FFFC}"

    /// An image shown among the text.
    public struct InlineImage: Sendable, Equatable, Identifiable {
        /// The image, with the Content-ID the HTML refers to it by.
        public var file: OutboxAttachment
        /// Its width in pixels.
        public var width: Int
        public var id: String { file.id }

        public init(file: OutboxAttachment, width: Int) {
            self.file = file
            // One from a draft written elsewhere keeps the name it has there.
            self.file.cid = file.cid ?? "\(file.id)@app.mailsail"
            self.width = width
        }

        /// The image as the text shows it, no wider than mail usually is.
        public var shown: RichText.Image { RichText.Image(cid: file.cid ?? "", name: file.name, width: min(max(width, 1), 640)) }
    }

    /// The message answered or forwarded, kept as HTML.
    public struct Quote: Codable, Sendable, Equatable {
        /// The lines above it: "On …, … wrote:", or a forward's From, Date, ….
        public var header: [String]
        /// Set off with a bar, as in a reply; a forward shows it as is.
        public var barred: Bool
        /// Its cleaned HTML, ready to send.
        public var html: String
        /// Header and message as plain text, with blank lines before them.
        public var text: String
        /// The images its HTML shows; they stay on the server.
        public var files: [OutboxAttachment]
        /// Read back from a draft: `html` is the whole block, header and bar
        /// included, and `header` is empty.
        public var whole: Bool?

        /// `parts` are the message's files: those its HTML shows go along.
        public init(_ doc: EmailHTML.Result, parts: [Sync.Part], header: [String], barred: Bool, text: String) {
            self.header = header
            self.barred = barred
            self.text = text
            (html, files) = ComposeBody.sendable(doc, parts: parts)
        }

        /// The block below what was typed in a draft written elsewhere, as
        /// `RichText.split` found it. `files` are the images it shows.
        init(whole block: String, files: [OutboxAttachment]) {
            header = []
            barred = false
            text = "\n\n" + RichText(html: block).plain + "\n"
            html = block
            self.files = files
            whole = true
        }
    }

    /// The plain text to send.
    public static func text(_ typed: RichText, quote: Quote? = nil) -> String { typed.plain + (quote?.text ?? "") }

    /// The HTML to send; nil when plain text says it all.
    public static func html(_ typed: RichText, quote: Quote? = nil) -> String? {
        if typed.isPlain, quote == nil { return nil }
        guard let quote else { return typed.html }
        if quote.whole == true { return typed.html + "<br>" + quote.html }
        let header = quote.header.map { escape($0) }.joined(separator: "<br>")
        // Mail apps fold a "gmail_quote" away when they show the conversation.
        return typed.html + "<br><div class=\"gmail_quote\"><div dir=\"auto\">\(header)</div><br>"
            + (quote.barred ? "<blockquote style=\"\(RichText.bar)\">\(quote.html)</blockquote>" : quote.html) + "</div>"
    }

    // MARK: Pieces

    static func escape(_ s: String) -> String {
        s.replacingOccurrences(of: "&", with: "&amp;")
            .replacingOccurrences(of: "<", with: "&lt;")
            .replacingOccurrences(of: ">", with: "&gt;")
            .replacingOccurrences(of: "\"", with: "&quot;")
    }

    private static let shownImage = try! NSRegularExpression(pattern: EmailHTML.cidScheme + "://part/([A-Za-z0-9._~%-]*)")

    /// Cleaned HTML whose images are named by Content-ID again.
    static func named(_ html: String) -> String {
        var out = ""
        var last = html.startIndex
        for m in shownImage.matches(in: html, range: NSRange(html.startIndex..., in: html)) {
            guard let r = Range(m.range, in: html), let idr = Range(m.range(at: 1), in: html) else { continue }
            let id = String(html[idr])
            out += html[last..<r.lowerBound] + "cid:" + escape(id.removingPercentEncoding ?? id)
            last = r.upperBound
        }
        return out + html[last...]
    }

    /// A cleaned message's HTML with its images under new Content-IDs, and
    /// those images.
    static func sendable(_ doc: EmailHTML.Result, parts: [Sync.Part]) -> (String, [OutboxAttachment]) {
        var files: [String: OutboxAttachment] = [:]
        var order: [String] = []
        var out = ""
        var last = doc.html.startIndex
        for m in shownImage.matches(in: doc.html, range: NSRange(doc.html.startIndex..., in: doc.html)) {
            guard let r = Range(m.range, in: doc.html), let idr = Range(m.range(at: 1), in: doc.html) else { continue }
            let encoded = String(doc.html[idr])
            let key = (encoded.removingPercentEncoding ?? encoded).lowercased()
            if files[key] == nil, let part = parts.first(where: { $0.cid?.lowercased() == key }) {
                var file = OutboxAttachment(forwarding: part)
                file.cid = "\(file.id)@app.mailsail"
                files[key] = file
                order.append(key)
            }
            out += String(doc.html[last..<r.lowerBound])
            out += "cid:" + (files[key]?.cid ?? encoded)
            last = r.upperBound
        }
        out += String(doc.html[last...])
        return (out, order.compactMap { files[$0] })
    }
}
