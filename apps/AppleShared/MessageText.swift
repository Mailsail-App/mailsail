// Also in the iOS share extension, so only what an extension has.
import Foundation
import MailsailKit

enum MessageText {
    /// The text to show; HTML-only mail is shown as text (no remote
    /// content, no scripts).
    /// nil only while the body has not been fetched; a fetched message
    /// with no body is "" (the sync stores "" for it), not still loading.
    static func plain(_ e: Email) -> String? {
        if let t = e.bodyText, !t.isEmpty {
            return t.contains("</") ? stripHTML(t) : t
        }
        if let h = e.bodyHTML { return stripHTML(h) }
        return e.bodyText
    }

    static func stripHTML(_ html: String) -> String {
        var s = html.replacingOccurrences(of: "(?is)<(script|style)[^>]*>.*?</\\1>", with: "", options: .regularExpression)
        s = s.replacingOccurrences(of: "(?i)<br\\s*/?>|</p>|</div>|</li>|</tr>", with: "\n", options: .regularExpression)
        s = s.replacingOccurrences(of: "<[^>]+>", with: "", options: .regularExpression)
        for (k, v) in ["&nbsp;": " ", "&amp;": "&", "&lt;": "<", "&gt;": ">", "&quot;": "\"", "&#39;": "'"] {
            s = s.replacingOccurrences(of: k, with: v)
        }
        return s.replacingOccurrences(of: "\n{3,}", with: "\n\n", options: .regularExpression).trimmingCharacters(in: .whitespacesAndNewlines)
    }

    /// A whole address, with nothing left to complete.
    static func isAddress(_ s: String) -> Bool {
        s.range(of: #"^[^@\s]+@[^@\s]+\.[A-Za-z]{2,}$"#, options: .regularExpression) != nil
    }

    /// Addresses typed in a To or Cc field.
    static func addresses(_ s: String) -> [Address] {
        s.split(whereSeparator: { $0 == "," || $0 == ";" || $0 == " " })
            .map { $0.trimmingCharacters(in: .whitespaces) }
            .filter { $0.contains("@") && $0.count > 2 }
            .map { Address(email: $0) }
    }

    static func replySubject(_ subject: String) -> String {
        subject.lowercased().hasPrefix("re:") ? subject : "Re: \(subject)"
    }

    static func forwardSubject(_ subject: String) -> String {
        let l = subject.lowercased()
        return l.hasPrefix("fwd:") || l.hasPrefix("fw:") ? subject : "Fwd: \(subject)"
    }

    /// The forwarded message below a blank line to write in, with the
    /// header lines mail apps use.
    static func forwardBody(_ e: Email) -> String {
        "\n\n" + forwardHeader(e).joined(separator: "\n") + "\n\n" + (plain(e) ?? e.preview)
    }

    /// The lines above a forwarded message.
    static func forwardHeader(_ e: Email) -> [String] {
        var head = ["---------- Forwarded message ---------"]
        if let from = e.fromEmail { head.append("From: " + (e.fromName.map { "\($0) <\(from)>" } ?? from)) }
        head.append("Date: " + e.receivedAt.formatted(date: .abbreviated, time: .shortened))
        head.append("Subject: " + e.subject)
        if !e.to.isEmpty { head.append("To: " + e.to.map(\.email).joined(separator: ", ")) }
        if !e.cc.isEmpty { head.append("Cc: " + e.cc.map(\.email).joined(separator: ", ")) }
        return head
    }

    /// A reply's starting text: blank lines to write in, then the message
    /// replied to, quoted with "> " under an "On …, … wrote:" line. Empty
    /// while the message's body has not been fetched.
    static func replyBody(_ r: Email) -> String {
        guard let body = plain(r) else { return "" }
        return Reply.body(quoting: body, header: replyHeader(r))
    }

    /// The "On …, … wrote:" line above a quoted message.
    static func replyHeader(_ r: Email) -> String {
        let who = r.from?.display ?? ""
        return String(localized: "On \(r.receivedAt.formatted(date: .abbreviated, time: .shortened)), \(who) wrote:")
    }
}
