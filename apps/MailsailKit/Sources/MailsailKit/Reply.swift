import Foundation

/// How a reply is addressed and how it quotes the message it answers, as
/// the web app does it.
public enum Reply {
    /// Whom a reply goes to. `mine` are the addresses the person sends
    /// from; they are left out, except that replying to a message you sent
    /// yourself goes back to its recipients. With `all`, everyone else the
    /// message went to is copied.
    public static func recipients(_ e: Email, mine: [String], all: Bool) -> (to: [Address], cc: [Address]) {
        let me = Set(mine.map { $0.lowercased() })
        let fromMe = e.fromEmail.map { me.contains($0.lowercased()) } ?? false
        var to: [Address]
        if fromMe {
            to = e.to
        } else if !e.replyTo.isEmpty {
            to = e.replyTo
        } else {
            to = e.from.map { [$0] } ?? []
        }
        var cc: [Address] = []
        if all {
            cc = (fromMe ? e.cc : e.to + e.cc).filter { !me.contains($0.email.lowercased()) }
        }
        var seen = Set<String>()
        func dedupe(_ list: [Address]) -> [Address] {
            list.filter { a in
                let k = a.email.lowercased()
                if k.isEmpty || (me.contains(k) && !fromMe) { return false }
                return seen.insert(k).inserted
            }
        }
        to = dedupe(to)
        cc = dedupe(cc)
        return (to, cc)
    }

    /// Whether "reply all" would reach anyone "reply" does not.
    public static func hasOthers(_ e: Email, mine: [String]) -> Bool {
        !recipients(e, mine: mine, all: true).cc.isEmpty
    }

    /// The text quoted with "> ", a level deeper for lines already quoted,
    /// without trailing blank lines.
    public static func quote(_ text: String) -> String {
        var t = text
        while let last = t.last, last.isWhitespace { t.removeLast() }
        return t.split(separator: "\n", omittingEmptySubsequences: false)
            .map { $0.hasPrefix(">") ? ">" + String($0) : "> " + String($0) }
            .joined(separator: "\n")
    }

    /// A reply's starting text: blank lines to write in, then `header`
    /// ("On …, … wrote:") and the quoted body. Empty when there is no body
    /// to quote.
    public static func body(quoting text: String, header: String) -> String {
        let q = quote(text)
        if q.isEmpty || q == "> " { return "" }
        return "\n\n" + header + "\n" + q + "\n"
    }
}
