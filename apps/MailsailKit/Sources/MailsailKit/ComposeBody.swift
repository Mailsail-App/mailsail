import Foundation

/// Builds the two bodies of a message written in the app. The text typed
/// holds a `placeholder` where each image sits; the HTML shows the images
/// there and the message answered below, formatted as it came. The plain
/// text says the same for mail apps that show no HTML.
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
            self.file.cid = "\(file.id)@app.mailsail"
            self.width = width
        }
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

        /// `parts` are the message's files: those its HTML shows go along.
        public init(_ doc: EmailHTML.Result, parts: [Sync.Part], header: [String], barred: Bool, text: String) {
            self.header = header
            self.barred = barred
            self.text = text
            (html, files) = ComposeBody.sendable(doc, parts: parts)
        }
    }

    /// The plain text to send.
    public static func text(_ typed: String, images: [InlineImage] = [], quote: Quote? = nil) -> String {
        var rest = images[...]
        var out = ""
        for ch in typed {
            if ch != placeholder {
                out.append(ch)
            } else if let image = rest.popFirst() {
                out += "[\(image.file.name)]"
            }
        }
        return out + (quote?.text ?? "")
    }

    /// The HTML to send; nil when plain text says it all.
    public static func html(_ typed: String, images: [InlineImage] = [], quote: Quote? = nil) -> String? {
        if images.isEmpty, quote == nil { return nil }
        var rest = images[...]
        var out = ""
        let lines = typed.replacingOccurrences(of: "\r\n", with: "\n").split(separator: "\n", omittingEmptySubsequences: false)
        for line in lines {
            var content = "", run = ""
            for ch in line {
                if ch != placeholder {
                    run.append(ch)
                    continue
                }
                content += linked(run)
                run = ""
                if let image = rest.popFirst() { content += tag(image) }
            }
            content += linked(run)
            out += "<div dir=\"auto\">" + (content.isEmpty ? "<br>" : content) + "</div>\n"
        }
        if let quote {
            let header = quote.header.map { escape($0) }.joined(separator: "<br>")
            // Mail apps fold a "gmail_quote" away when they show the conversation.
            out += "<br><div class=\"gmail_quote\"><div dir=\"auto\">\(header)</div><br>\n"
            out += quote.barred
                ? "<blockquote style=\"margin:0 0 0 .8ex;border-left:1px solid #ccc;padding-left:1ex\">\(quote.html)</blockquote>"
                : quote.html
            out += "</div>\n"
        }
        return out
    }

    // MARK: Pieces

    private static func tag(_ image: InlineImage) -> String {
        // The width attribute is for mail apps that ignore max-width.
        "<img src=\"cid:\(image.file.cid ?? "")\" alt=\"\(escape(image.file.name))\" width=\"\(min(max(image.width, 1), 640))\" "
            + "style=\"max-width:100%;height:auto\">"
    }

    static func escape(_ s: String) -> String {
        s.replacingOccurrences(of: "&", with: "&amp;")
            .replacingOccurrences(of: "<", with: "&lt;")
            .replacingOccurrences(of: ">", with: "&gt;")
            .replacingOccurrences(of: "\"", with: "&quot;")
    }

    private static let link = try! NSRegularExpression(pattern: "https?://[^\\s<>\"，。；：！？、）】》」]+", options: .caseInsensitive)

    /// Escaped text whose web addresses are links and whose spacing is kept.
    private static func linked(_ s: String) -> String {
        var out = ""
        var last = s.startIndex
        for m in link.matches(in: s, range: NSRange(s.startIndex..., in: s)) {
            guard let r = Range(m.range, in: s) else { continue }
            var url = String(s[r])
            while let end = url.last, ".,;:!?)'".contains(end) { url.removeLast() }
            out += spaced(String(s[last..<r.lowerBound])) + "<a href=\"\(escape(url))\">\(escape(url))</a>"
            last = s.index(r.lowerBound, offsetBy: url.count)
        }
        return out + spaced(String(s[last...]))
    }

    private static func spaced(_ s: String) -> String {
        escape(s).replacingOccurrences(of: "\t", with: "    ").replacingOccurrences(of: "  ", with: "&nbsp; ")
    }

    private static let shownImage = try! NSRegularExpression(pattern: EmailHTML.cidScheme + "://part/([A-Za-z0-9._~%-]*)")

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
