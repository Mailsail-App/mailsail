import MailsailKit
import SwiftUI
import UIKit
import WebKit

// HTML mail in the reader. The body is cleaned by EmailHTML (the same
// rules as the server's sanitizer for the web client), then shown in a web
// view that runs no page scripts, never navigates after the first load,
// and loads nothing from the network: a content blocker and the page's CSP
// stop every http(s) load, so remote images, fonts, stylesheets and
// tracking pixels stay off until the reader taps "Show images" (for that
// message, this session). Inline (cid:) images and image attachments come
// from the user's own server through JMAP.
//
// Dark mode: mail that paints its own canvas (backgrounds, layout tables)
// is shown as designed, on a white card; plain HTML mail without colours
// of its own is recoloured for the dark background, with dark text made
// light. So text is never dark on dark — the web client does the same.

/// The messages whose remote images the reader asked for.
@MainActor enum RemoteImages {
    static var allowed: Set<String> = []
}

enum MessageHTML {
    /// The HTML to show, or nil to show the plain text.
    static func source(_ e: Email) -> String? {
        if let h = e.bodyHTML, !h.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty { return h }
        if let t = e.bodyText, EmailHTML.looksLikeHTML(t) { return t }
        return nil
    }

    static func page(_ doc: EmailHTML.Result, extra: String, remote: Bool, dark: Bool) -> String {
        let img = remote ? "\(EmailHTML.cidScheme): data: https: http:" : "\(EmailHTML.cidScheme): data:"
        let csp = "default-src 'none'; img-src \(img); style-src 'unsafe-inline'; font-src data:; media-src 'none'; "
            + "form-action 'none'; base-uri 'none'"
        let adapt = dark && !doc.isRich
        let css: String
        if doc.isRich {
            css = "html{color-scheme:light;background:#fff}body{background:#fff;color:#1f1f1f}#ms-wrap{padding:8px 6px}"
        } else if adapt {
            css = "html{color-scheme:dark;background:transparent}body{background:transparent;color:#e3e3e3}"
                + "a{color:#a8c7fa}blockquote{border-left-color:#5f6368;color:#bdc1c6}hr{border-color:#5f6368}"
        } else {
            css = "html{color-scheme:light;background:transparent}body{background:transparent;color:#1f1f1f}a{color:#0b57d0}"
        }
        return """
            <!DOCTYPE html><html><head><meta charset="utf-8">
            <meta http-equiv="Content-Security-Policy" content="\(csp)">
            <meta http-equiv="x-dns-prefetch-control" content="off">
            <meta name="viewport" content="width=device-width, initial-scale=1, maximum-scale=1, user-scalable=no">
            <meta name="format-detection" content="telephone=no, date=no, address=no, email=no">
            <style>html{-webkit-text-size-adjust:100%}body{margin:0;font:-apple-system-body;
            font-family:-apple-system,"Helvetica Neue",Helvetica,Arial,"PingFang SC",sans-serif;line-height:1.45;
            overflow-wrap:break-word;word-wrap:break-word}img{max-width:100%;height:auto}table{max-width:100%}
            pre{white-space:pre-wrap}blockquote{margin:0 0 0 .8ex;border-left:2px solid #d0d7de;padding-left:1ex;color:#59636e}
            .ms-attachment{display:block;margin:12px 0 0}\(css)</style>
            </head><body><div id="ms-wrap">\(doc.html)\(extra)</div><div id="ms-end"></div></body></html>
            """
    }

    /// Run in the app's own script world (page scripts are off): shrinks a
    /// page wider than the view to fit, and returns its height.
    static let fit = """
        (function(){var b=document.body,d=document.documentElement;if(!b)return 0;b.style.zoom='';
        var w=d.clientWidth,sw=Math.max(b.scrollWidth,d.scrollWidth);
        if(w>0&&sw>w+1){b.style.zoom=String(Math.max(0.25,w/sw));}
        var e=document.getElementById('ms-end');var z=parseFloat(b.style.zoom)||1;
        var h=e?(e.offsetTop*z):d.scrollHeight;return Math.ceil(h);})()
        """

    /// Dark mode for mail without colours of its own: dark text set by the
    /// sender becomes light; accents stay, lightened when too dark.
    static let adaptDark = """
        (function(){function rgb(c){var m=c.match(/rgba?\\(\\s*(\\d+)\\s*,\\s*(\\d+)\\s*,\\s*(\\d+)/);return m?[+m[1],+m[2],+m[3]]:null}
        function bg(el){for(var n=el;n&&n!==document.body;n=n.parentElement){var c=getComputedStyle(n).backgroundColor;
        if(c&&c!=='transparent'&&!/rgba\\([^)]*,\\s*0\\)$/.test(c))return true}return false}
        var all=document.body.querySelectorAll('*');for(var i=0;i<all.length;i++){var el=all[i];
        if(el.tagName==='A'||el.tagName==='MARK')continue;var c=rgb(getComputedStyle(el).color);if(!c)continue;
        var l=(0.299*c[0]+0.587*c[1]+0.114*c[2])/255,ch=Math.max(c[0],c[1],c[2])-Math.min(c[0],c[1],c[2]);
        if(l>=0.5||bg(el))continue;
        if(ch<=45){el.style.setProperty('color',l<0.25?'#e3e3e3':'#bdc1c6','important')}
        else{el.style.setProperty('color','rgb('+c.map(function(v){return Math.round(v+(255-v)*0.6)}).join(',')+')','important')}}
        return true})()
        """
}

/// Content blockers: nothing over the network, or only images.
@MainActor enum ContentRules {
    private static var cache: [Bool: WKContentRuleList] = [:]

    static func list(remoteImages: Bool) async -> WKContentRuleList? {
        if let l = cache[remoteImages] { return l }
        let types = remoteImages
            ? #","resource-type":["document","style-sheet","script","font","raw","svg-document","media","popup","ping","fetch","websocket","other"]"#
            : ""
        let rules = ["^https?:", "^wss?:", "^ftp:"].map {
            #"{"trigger":{"url-filter":"\#($0)"\#(types)},"action":{"type":"block"}}"#
        }
        let json = "[" + rules.joined(separator: ",") + "]"
        do {
            let l = try await WKContentRuleListStore.default().compileContentRuleList(
                forIdentifier: remoteImages ? "mailsail-images-only-v1" : "mailsail-block-all-v1", encodedContentRuleList: json)
            cache[remoteImages] = l
            return l
        } catch {
            return nil
        }
    }
}

struct HTMLMessageBody: View {
    let account: Account
    let email: Email
    let html: String
    var onMailto: (URL) -> Void
    @Environment(\.colorScheme) private var colorScheme
    @State private var doc: EmailHTML.Result?
    @State private var height: CGFloat = 0
    @State private var remote = false

    var body: some View {
        VStack(alignment: .leading, spacing: 12) {
            if let doc {
                if doc.remoteImages > 0, !remote {
                    RemoteImagesBar {
                        RemoteImages.allowed.insert(email.id)
                        remote = true
                    }
                }
                let card = doc.isRich && colorScheme == .dark
                MessageWebView(account: account, email: email, doc: doc, remote: remote, dark: colorScheme == .dark,
                               height: $height, onMailto: onMailto)
                    .frame(height: max(height, 1))
                    .clipShape(RoundedRectangle(cornerRadius: card ? 12 : 0, style: .continuous))
                    .padding(.horizontal, doc.isRich ? -10 : 0)
                    .opacity(height > 0 ? 1 : 0)
                    .accessibilityIdentifier("htmlBody")
                if height == 0 { BodyPlaceholder() }
            } else {
                BodyPlaceholder()
            }
        }
        .task(id: html) {
            remote = RemoteImages.allowed.contains(email.id)
            let source = html
            doc = await Task.detached(priority: .userInitiated) { EmailHTML.sanitize(source) }.value
        }
    }
}

/// "Remote images are blocked" with a button to show them.
struct RemoteImagesBar: View {
    var show: () -> Void

    var body: some View {
        HStack(spacing: 10) {
            Image(systemName: "photo.badge.exclamationmark")
                .foregroundStyle(GmailPalette.accent)
                .accessibilityHidden(true)
            Text("Remote images are blocked to protect your privacy.")
                .font(.footnote)
                .foregroundStyle(.secondary)
                .frame(maxWidth: .infinity, alignment: .leading)
            Button("Show images", action: show)
                .font(.footnote.weight(.semibold))
                .foregroundStyle(GmailPalette.accent)
                .buttonStyle(.borderless)
                .accessibilityIdentifier("showImages")
        }
        .padding(.horizontal, 12)
        .padding(.vertical, 10)
        .background(GmailPalette.subtleCard, in: RoundedRectangle(cornerRadius: 12, style: .continuous))
    }
}

struct MessageWebView: UIViewRepresentable {
    let account: Account
    let email: Email
    let doc: EmailHTML.Result
    let remote: Bool
    let dark: Bool
    @Binding var height: CGFloat
    var onMailto: (URL) -> Void

    func makeCoordinator() -> Coordinator { Coordinator(account: account, email: email) }

    func makeUIView(context: Context) -> FittingWebView {
        let c = context.coordinator
        let config = WKWebViewConfiguration()
        config.websiteDataStore = .nonPersistent()
        config.defaultWebpagePreferences.allowsContentJavaScript = false
        config.preferences.javaScriptCanOpenWindowsAutomatically = false
        config.dataDetectorTypes = []
        config.allowsInlineMediaPlayback = false
        config.mediaTypesRequiringUserActionForPlayback = .all
        config.setURLSchemeHandler(c.parts, forURLScheme: EmailHTML.cidScheme)
        let web = FittingWebView(frame: .zero, configuration: config)
        web.navigationDelegate = c
        web.uiDelegate = c
        web.allowsLinkPreview = false
        web.allowsBackForwardNavigationGestures = false
        web.scrollView.isScrollEnabled = false
        web.scrollView.bounces = false
        web.scrollView.contentInsetAdjustmentBehavior = .never
        web.scrollView.showsHorizontalScrollIndicator = false
        web.scrollView.showsVerticalScrollIndicator = false
        web.onWidthChange = { [weak c] in c?.measure() }
        c.observe(web)
        return web
    }

    func updateUIView(_ web: FittingWebView, context: Context) {
        let c = context.coordinator
        c.setHeight = { h in if abs(h - height) > 0.5 { height = h } }
        c.onMailto = onMailto
        web.isOpaque = doc.isRich
        // Mail with its own canvas keeps its light design on the white card,
        // also when it has dark-mode styles of its own.
        web.overrideUserInterfaceStyle = doc.isRich ? .light : .unspecified
        web.backgroundColor = doc.isRich ? .white : .clear
        web.scrollView.backgroundColor = web.backgroundColor
        c.show(Coordinator.Content(doc: doc, remote: remote, dark: dark), in: web)
    }

    static func dismantleUIView(_ web: FittingWebView, coordinator: Coordinator) {
        coordinator.sizeObservation = nil
        web.stopLoading()
    }

    @MainActor final class Coordinator: NSObject, WKNavigationDelegate, WKUIDelegate {
        struct Content: Equatable {
            var doc: EmailHTML.Result
            var remote: Bool
            var dark: Bool
        }

        let parts: PartSchemeHandler
        let hasAttachment: Bool
        var setHeight: (CGFloat) -> Void = { _ in }
        var onMailto: (URL) -> Void = { _ in }
        var sizeObservation: NSKeyValueObservation?
        private var shown: Content?
        private var loadingAllowed = false
        private var generation = 0
        private weak var web: WKWebView?
        private var measuring = false

        init(account: Account, email: Email) {
            parts = PartSchemeHandler(account: account, email: email)
            hasAttachment = email.hasAttachment
        }

        func observe(_ web: WKWebView) {
            self.web = web
            sizeObservation = web.scrollView.observe(\.contentSize, options: [.new]) { [weak self] sv, _ in
                MainActor.assumeIsolated {
                    let size = sv.contentSize
                    guard let self, let web = self.web else { return }
                    // Images arriving or a layout wider than the view: fit again.
                    if size.width > web.bounds.width + 1 || size.height > web.bounds.height + 1 { self.measure() }
                }
            }
        }

        func show(_ content: Content, in web: WKWebView) {
            guard content != shown else { return }
            shown = content
            generation += 1
            let gen = generation
            Task {
                // Image attachments not referenced by the HTML are shown under it.
                var extra = ""
                if hasAttachment || !content.doc.cids.isEmpty {
                    let all = await parts.list()
                    for p in all where p.type.hasPrefix("image/") && !(p.cid.map(content.doc.cids.contains) ?? false) && p.size < 15 << 20 {
                        extra += "<img class=\"ms-attachment\" alt=\"\" src=\"\(PartSchemeHandler.url(blobId: p.blobId))\">"
                    }
                }
                let rules = await ContentRules.list(remoteImages: content.remote)
                guard gen == generation else { return }
                let ucc = web.configuration.userContentController
                ucc.removeAllContentRuleLists()
                if let rules { ucc.add(rules) }
                loadingAllowed = true
                web.loadHTMLString(MessageHTML.page(content.doc, extra: extra, remote: content.remote, dark: content.dark), baseURL: nil)
            }
        }

        func measure() {
            guard let web, web.bounds.width > 0, !measuring else { return }
            measuring = true
            let adapt = shown.map { $0.dark && !$0.doc.isRich } ?? false
            Task {
                defer { measuring = false }
                if adapt { _ = try? await web.evaluateJavaScript(MessageHTML.adaptDark, in: nil, contentWorld: .defaultClient) }
                let h = (try? await web.evaluateJavaScript(MessageHTML.fit, in: nil, contentWorld: .defaultClient)) as? NSNumber
                let height = h.map { CGFloat($0.doubleValue) } ?? web.scrollView.contentSize.height
                if height > 0 { setHeight(height) }
            }
        }

        // MARK: WKNavigationDelegate

        func webView(_ webView: WKWebView, decidePolicyFor action: WKNavigationAction) async -> WKNavigationActionPolicy {
            let url = action.request.url
            if loadingAllowed, action.navigationType == .other, url?.absoluteString == "about:blank" {
                loadingAllowed = false
                return .allow
            }
            if action.navigationType == .linkActivated, let url { open(url) }
            return .cancel
        }

        func webView(_ webView: WKWebView, didFinish navigation: WKNavigation!) {
            measure()
            // Late layout (fonts, data: images): once more.
            Task {
                try? await Task.sleep(for: .milliseconds(350))
                measure()
            }
        }

        func webViewWebContentProcessDidTerminate(_ webView: WKWebView) {
            let s = shown
            shown = nil
            if let s { show(s, in: webView) }
        }

        // MARK: WKUIDelegate

        func webView(_ webView: WKWebView, createWebViewWith configuration: WKWebViewConfiguration, for action: WKNavigationAction,
                     windowFeatures: WKWindowFeatures) -> WKWebView? {
            if let url = action.request.url { open(url) }
            return nil
        }

        /// Links open outside the reader: the browser, the app's compose, the phone.
        func open(_ url: URL) {
            switch url.scheme?.lowercased() {
            case "http", "https", "tel": UIApplication.shared.open(url)
            case "mailto": onMailto(url)
            default: break
            }
        }
    }
}

/// Tells when its width changes, so the page is fitted again.
final class FittingWebView: WKWebView {
    var onWidthChange: (() -> Void)?
    private var lastWidth: CGFloat = 0

    override func layoutSubviews() {
        super.layoutSubviews()
        if abs(bounds.width - lastWidth) > 0.5 {
            lastWidth = bounds.width
            onWidthChange?()
        }
    }
}

/// Serves inline (cid:) images and image attachments from the user's own
/// server, through JMAP.
@MainActor final class PartSchemeHandler: NSObject, WKURLSchemeHandler {
    let account: Account
    let email: Email
    private var parts: Task<[Sync.Part], Never>?
    private var data: [String: Data] = [:]
    private var running: Set<ObjectIdentifier> = []

    init(account: Account, email: Email) {
        self.account = account
        self.email = email
    }

    static func url(blobId: String) -> String {
        "\(EmailHTML.cidScheme)://blob/" + (blobId.addingPercentEncoding(withAllowedCharacters: .alphanumerics.union(CharacterSet(charactersIn: "-._~"))) ?? "")
    }

    func list() async -> [Sync.Part] {
        if parts == nil {
            let sync = account.sync, email = email
            parts = Task { (try? await sync.attachments(of: email)) ?? [] }
        }
        return await parts?.value ?? []
    }

    func load(_ url: URL) async -> (Data, String)? {
        let all = await list()
        let part: Sync.Part?
        if let cid = EmailHTML.cid(from: url) {
            part = all.first { $0.cid == cid } ?? all.first { $0.cid?.lowercased() == cid.lowercased() }
        } else if url.host == "blob", let blob = url.path.dropFirst().removingPercentEncoding {
            part = all.first { $0.blobId == blob }
        } else {
            part = nil
        }
        guard let part else { return nil }
        if let d = data[part.blobId] { return (d, part.type) }
        guard let d = try? await account.sync.download(part, accountId: email.accountId) else { return nil }
        data[part.blobId] = d
        return (d, part.type)
    }

    func webView(_ webView: WKWebView, start task: any WKURLSchemeTask) {
        let key = ObjectIdentifier(task)
        running.insert(key)
        guard let url = task.request.url else { return }
        Task {
            let result = await load(url)
            guard running.remove(key) != nil else { return }
            if let (d, type) = result {
                task.didReceive(URLResponse(url: url, mimeType: type, expectedContentLength: d.count, textEncodingName: nil))
                task.didReceive(d)
                task.didFinish()
            } else {
                task.didFailWithError(URLError(.fileDoesNotExist))
            }
        }
    }

    func webView(_ webView: WKWebView, stop task: any WKURLSchemeTask) {
        running.remove(ObjectIdentifier(task))
    }
}
