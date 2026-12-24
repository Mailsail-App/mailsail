import MailsailKit
import SwiftUI
import WebKit

/// Prints a conversation, or makes a PDF of it: every message with its
/// sender, recipients and time, on white. Remote images are only loaded
/// when all of its messages may show theirs.
@MainActor final class MailPrinter: NSObject, WKNavigationDelegate {
    /// The one at work, kept until it is done.
    private static var current: MailPrinter?

    private var web: WKWebView?
    private var loaded: CheckedContinuation<Void, Never>?
    private var started = false

    static func print(_ emails: [Email], account: Account) async throws {
        let printer = MailPrinter()
        current = printer
        let title = try await printer.load(emails, account: account)
        guard current === printer, let web = printer.web else { return }
        #if os(iOS)
        let job = UIPrintInfo(dictionary: nil)
        job.jobName = title
        job.outputType = .general
        let controller = UIPrintInteractionController.shared
        controller.printInfo = job
        controller.printPageRenderer = pages(web)
        controller.present(animated: true) { _, _, _ in if current === printer { current = nil } }
        #else
        guard let window = NSApp.keyWindow ?? NSApp.mainWindow else { return }
        let info = NSPrintInfo.shared.copy() as? NSPrintInfo ?? NSPrintInfo()
        info.topMargin = 36
        info.bottomMargin = 36
        info.leftMargin = 36
        info.rightMargin = 36
        info.horizontalPagination = .fit
        info.isVerticallyCentered = false
        let operation = web.printOperation(with: info)
        operation.jobTitle = title
        // Without a size the pages come out empty.
        operation.view?.frame = web.bounds
        operation.runModal(for: window, delegate: printer, didRun: #selector(printed(_:success:context:)), contextInfo: nil)
        #endif
    }

    #if os(iOS)
    static func pdf(_ emails: [Email], account: Account) async throws -> URL {
        let printer = MailPrinter()
        current = printer
        defer { if current === printer { current = nil } }
        let title = try await printer.load(emails, account: account)
        guard let web = printer.web else { throw CocoaError(.fileWriteUnknown) }
        let pages = Self.pages(web), data = NSMutableData()
        UIGraphicsBeginPDFContextToData(data, pages.paperRect, [kCGPDFContextTitle as String: title])
        let count = pages.numberOfPages
        pages.prepare(forDrawingPages: NSRange(location: 0, length: count))
        for i in 0..<count {
            UIGraphicsBeginPDFPage()
            pages.drawPage(at: i, in: UIGraphicsGetPDFContextBounds())
        }
        UIGraphicsEndPDFContext()
        return try OpenedFiles.write(data as Data, name: String(title.prefix(80)) + ".pdf")
    }

    private static func pages(_ web: WKWebView) -> Pages {
        let pages = Pages()
        pages.addPrintFormatter(web.viewPrintFormatter(), startingAtPageAt: 0)
        return pages
    }

    /// Letter where it is used, A4 elsewhere, when no printer says.
    private final class Pages: UIPrintPageRenderer {
        private static let paper: CGSize = Locale.current.measurementSystem == .us ? CGSize(width: 612, height: 792) : CGSize(width: 595, height: 842)

        override var paperRect: CGRect {
            let given = super.paperRect
            return given.isEmpty ? CGRect(origin: .zero, size: Self.paper) : given
        }

        override var printableRect: CGRect {
            let given = super.printableRect
            return given.isEmpty ? paperRect.insetBy(dx: 36, dy: 36) : given.intersection(paperRect.insetBy(dx: 36, dy: 36))
        }
    }
    #else
    @objc private func printed(_ operation: NSPrintOperation, success: Bool, context: UnsafeMutableRawPointer?) {
        if Self.current === self { Self.current = nil }
    }
    #endif

    // MARK: The page

    /// Loads the page to print, and returns its title.
    private func load(_ emails: [Email], account: Account) async throws -> String {
        var mails: [Email] = []
        for e in emails where !e.isDraft {
            // Folded messages may not be here yet.
            if e.bodyText == nil, e.bodyHTML == nil { try await account.sync.fetchBody(e) }
            mails.append(try account.store.email(e.id) ?? e)
        }
        var parts: [String] = [], remote = true
        for e in mails {
            let (html, images) = await Self.message(e, account: account)
            parts.append(html)
            if images, !RemoteImages.allowed.contains(e.id), !account.store.showsImages(of: e) { remote = false }
        }
        let title = mails.first.map { $0.subject.isEmpty ? String(localized: "(no subject)") : $0.subject } ?? "Mailsail"

        let config = WKWebViewConfiguration()
        config.websiteDataStore = .nonPersistent()
        config.defaultWebpagePreferences.allowsContentJavaScript = false
        if let rules = await ContentRules.list(remoteImages: remote) { config.userContentController.add(rules) }
        let web = WKWebView(frame: CGRect(x: 0, y: 0, width: 720, height: 960), configuration: config)
        web.navigationDelegate = self
        self.web = web
        let page = """
            <!DOCTYPE html><html><head><meta charset="utf-8">
            <meta http-equiv="Content-Security-Policy" content="default-src 'none'; img-src data:\(remote ? " https: http:" : ""); style-src 'unsafe-inline'; font-src data:; form-action 'none'; base-uri 'none'">
            <meta name="viewport" content="width=device-width, initial-scale=1">
            <style>html{color-scheme:light;background:#fff}body{margin:0;color:#1f1f1f;font:14px/1.45 -apple-system,"Helvetica Neue",Arial,"PingFang SC",sans-serif;overflow-wrap:break-word}
            img{max-width:100%;height:auto}table{max-width:100%}pre{white-space:pre-wrap;font:inherit;margin:0}
            blockquote{margin:0 0 0 .8ex;border-left:2px solid #d0d7de;padding-left:1ex;color:#59636e}
            .ms-title{font-size:20px;font-weight:600;margin:0 0 12px}.ms-mail{border-top:1px solid #c4c7c5;padding:12px 0 20px}
            .ms-head{margin:0 0 14px;font-size:12px;color:#444746}.ms-head b{color:#1f1f1f}</style>
            </head><body><h1 class="ms-title">\(Self.escape(title))</h1>\(parts.joined())</body></html>
            """
        await withCheckedContinuation { done in
            loaded = done
            web.loadHTMLString(page, baseURL: nil)
            // Remote images that never arrive must not hold it up.
            Task {
                try? await Task.sleep(for: .seconds(20))
                self.finish()
            }
        }
        return title
    }

    private static func message(_ e: Email, account: Account) async -> (html: String, remoteImages: Bool) {
        func line(_ name: String, _ value: String) -> String { value.isEmpty ? "" : "<div>\(escape(name)): \(escape(value))</div>" }
        func people(_ list: [Address]) -> String {
            list.map { a in a.name.flatMap { $0.isEmpty ? nil : "\($0) <\(a.email)>" } ?? a.email }.joined(separator: ", ")
        }
        var head = "<b>\(escape(e.from.map { people([$0]) } ?? ""))</b>"
        head += line(String(localized: "Date"), e.receivedAt.formatted(date: .long, time: .shortened))
        head += line(String(localized: "To"), people(e.to)) + line(String(localized: "Cc"), people(e.cc))
        let files = (e.files ?? []).filter(\.isFile).compactMap(\.name)
        head += line(String(localized: "Attachments"), files.joined(separator: ", "))
        var body = "", remote = false
        if let source = MessageHTML.source(e) {
            let doc = await Task.detached { EmailHTML.sanitize(source) }.value
            body = doc.html
            remote = doc.remoteImages > 0
            // Images in the text come along inside the page.
            let handler = PartSchemeHandler(account: account, email: e)
            let names = Set(body.matches(of: #/mailsail-cid://part/[A-Za-z0-9._~%\-]+/#).map { String($0.output) })
            for name in names.sorted(by: { $0.count > $1.count }) {
                guard let url = URL(string: name), let (data, type) = await handler.load(url), type.hasPrefix("image/") else { continue }
                body = body.replacingOccurrences(of: name, with: "data:\(type);base64,\(data.base64EncodedString())")
            }
        } else {
            body = "<pre>\(escape(e.bodyText ?? e.preview))</pre>"
        }
        return ("<div class=\"ms-mail\"><div class=\"ms-head\">\(head)</div><div>\(body)</div></div>", remote)
    }

    private static func escape(_ s: String) -> String {
        s.replacingOccurrences(of: "&", with: "&amp;").replacingOccurrences(of: "<", with: "&lt;")
            .replacingOccurrences(of: ">", with: "&gt;").replacingOccurrences(of: "\"", with: "&quot;")
    }

    private func finish() {
        loaded?.resume()
        loaded = nil
    }

    // MARK: WKNavigationDelegate

    func webView(_ webView: WKWebView, decidePolicyFor action: WKNavigationAction) async -> WKNavigationActionPolicy {
        guard !started else { return .cancel }
        started = true
        return .allow
    }

    func webView(_ webView: WKWebView, didFinish navigation: WKNavigation!) { finish() }
    func webView(_ webView: WKWebView, didFail navigation: WKNavigation!, withError error: any Error) { finish() }
    func webView(_ webView: WKWebView, didFailProvisionalNavigation navigation: WKNavigation!, withError error: any Error) { finish() }
    func webViewWebContentProcessDidTerminate(_ webView: WKWebView) { finish() }
}
