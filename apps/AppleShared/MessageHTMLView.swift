import MailsailKit
import SwiftUI
import WebKit
#if canImport(UIKit)
import UIKit
typealias PlatformViewRepresentable = UIViewRepresentable
#else
import AppKit
typealias PlatformViewRepresentable = NSViewRepresentable
#endif

// HTML mail in the reader, on iOS and macOS. The body is cleaned by EmailHTML (the same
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
            .ms-attachment{display:block;margin:12px 0 0}#ms-wrap{display:flow-root}#ms-end{clear:both}\(css)</style>
            </head><body><div id="ms-wrap">\(doc.html)\(extra)</div><div id="ms-end"></div></body></html>
            """
    }

    /// Run in the app's own script world (page scripts are off): shrinks a
    /// page wider than the view to fit, and returns its height. The wrapper
    /// holds floats (a layout table with align="left" floats), so the end
    /// marker sits under all of the mail. Blank lines and empty blocks at the
    /// end of the mail are left out first, and the last block's bottom
    /// margin, so no gap is left under the text.
    static let fit = """
        (function(){var b=document.body,d=document.documentElement;if(!b)return 0;b.style.zoom='';
        var wr=document.getElementById('ms-wrap');
        function blank(n){if(n.nodeType===3)return !/\\S/.test(n.textContent);if(n.nodeType===8)return true;if(n.nodeType!==1)return false;
        if(/^(IMG|TABLE|HR|SVG|VIDEO|IFRAME|INPUT|OBJECT)$/.test(n.tagName))return false;
        return !/\\S/.test(n.textContent)&&!n.querySelector('img,table,hr,svg,video,iframe,input,object')}
        function trim(el,depth){if(!el||depth>12)return;while(el.lastChild&&blank(el.lastChild)){el.removeChild(el.lastChild)}
        var l=el.lastChild;if(l&&l.nodeType===1){if(getComputedStyle(l).display!=='inline')l.style.marginBottom='0';trim(l,depth+1)}}
        if(wr&&!wr.getAttribute('data-ms-trimmed')){wr.setAttribute('data-ms-trimmed','1');trim(wr,0)}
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
    /// Show image attachments the HTML does not refer to under it.
    var showsAttachments = true
    var onMailto: (URL) -> Void
    @Environment(\.colorScheme) private var colorScheme
    @State private var doc: EmailHTML.Result?
    @State private var height: CGFloat = 0
    /// The page has drawn at its measured height (not only been measured).
    @State private var painted = false
    @State private var remote = false

    var body: some View {
        VStack(alignment: .leading, spacing: 12) {
            if let doc {
                if doc.remoteImages > 0, !remote {
                    RemoteImagesBar(hasSender: email.fromEmail != nil, always: { alwaysShow() }, show: { showRemote() })
                }
                let card = doc.isRich && colorScheme == .dark
                // The placeholder and the page share one spot: when the page reports its height it
                // fades in and the placeholder goes in the same transaction, so nothing below jumps.
                let visible = height > 0 && painted
                ZStack(alignment: .topLeading) {
                    MessageWebView(account: account, email: email, doc: doc, remote: remote, dark: colorScheme == .dark, showsAttachments: showsAttachments,
                                   height: $height, onMailto: onMailto, onPainted: { painted = true })
                        .frame(height: max(height, 1))
                        .clipShape(RoundedRectangle(cornerRadius: card ? 12 : 0, style: .continuous))
                        .padding(.horizontal, doc.isRich ? -10 : 0)
                        .opacity(visible ? 1 : 0)
                        .accessibilityHidden(!visible)
                        .accessibilityIdentifier("htmlBody")
                    if !visible {
                        BodyPlaceholder()
                            .transition(.opacity)
                    }
                }
            } else {
                BodyPlaceholder()
            }
        }
        .animation(.easeOut(duration: 0.15), value: height > 0 && painted)
        .task(id: html) {
            remote = RemoteImages.allowed.contains(email.id) || account.store.showsImages(of: email)
            let source = html
            doc = await Task.detached(priority: .userInitiated) { EmailHTML.sanitize(source) }.value
        }
    }

    private func showRemote() {
        RemoteImages.allowed.insert(email.id)
        remote = true
    }

    private func alwaysShow() {
        // Shown now even if the choice could not be kept.
        if let from = email.fromEmail { try? account.store.setShowsImages(from: from, true) }
        showRemote()
    }
}

/// "Remote images are blocked" with buttons to show them, once or always.
struct RemoteImagesBar: View {
    /// Whether there is a sender to remember.
    let hasSender: Bool
    let always: () -> Void
    var show: () -> Void
    #if canImport(UIKit)
    static let fill = GmailPalette.subtleCard
    #else
    static let fill = GmailPalette.surfaceSubtle
    #endif

    var body: some View {
        VStack(alignment: .leading, spacing: 8) {
            HStack(spacing: 10) {
                Image(systemName: "photo.badge.exclamationmark")
                    .foregroundStyle(GmailPalette.accent)
                    .accessibilityHidden(true)
                Text("Remote images are blocked to protect your privacy.")
                    .font(.footnote)
                    .foregroundStyle(.secondary)
                    .frame(maxWidth: .infinity, alignment: .leading)
            }
            // Side by side, or one under the other where a language or text size needs it.
            ViewThatFits(in: .horizontal) {
                HStack(spacing: 20) { buttons }
                VStack(alignment: .leading, spacing: 10) { buttons }
            }
            .font(.footnote.weight(.semibold))
            .foregroundStyle(GmailPalette.accent)
            .buttonStyle(.borderless)
        }
        .padding(.horizontal, 12)
        .padding(.vertical, 10)
        .background(RemoteImagesBar.fill, in: RoundedRectangle(cornerRadius: 12, style: .continuous))
    }

    @ViewBuilder private var buttons: some View {
        Button("Show images", action: show).accessibilityIdentifier("showImages")
        if hasSender {
            Button("Always from this sender", action: always).accessibilityIdentifier("alwaysShowImages")
        }
    }
}

struct MessageWebView: PlatformViewRepresentable {
    let account: Account
    let email: Email
    let doc: EmailHTML.Result
    let remote: Bool
    let dark: Bool
    var showsAttachments = true
    @Binding var height: CGFloat
    var onMailto: (URL) -> Void
    /// Called once the page has drawn at its measured height, so it can be shown without
    /// an empty (white) frame first.
    var onPainted: () -> Void = {}

    func makeCoordinator() -> Coordinator { Coordinator(account: account, email: email) }

    #if canImport(UIKit)
    func makeUIView(context: Context) -> FittingWebView { make(context.coordinator) }
    func updateUIView(_ web: FittingWebView, context: Context) { update(web, context.coordinator) }
    static func dismantleUIView(_ web: FittingWebView, coordinator: Coordinator) { dismantle(web, coordinator) }
    #else
    func makeNSView(context: Context) -> FittingWebView { make(context.coordinator) }
    func updateNSView(_ web: FittingWebView, context: Context) { update(web, context.coordinator) }
    static func dismantleNSView(_ web: FittingWebView, coordinator: Coordinator) { dismantle(web, coordinator) }
    #endif

    private func make(_ c: Coordinator) -> FittingWebView {
        let config = WKWebViewConfiguration()
        config.websiteDataStore = .nonPersistent()
        config.defaultWebpagePreferences.allowsContentJavaScript = false
        config.preferences.javaScriptCanOpenWindowsAutomatically = false
        config.mediaTypesRequiringUserActionForPlayback = .all
        #if canImport(UIKit)
        config.dataDetectorTypes = []
        config.allowsInlineMediaPlayback = false
        #endif
        config.setURLSchemeHandler(c.parts, forURLScheme: EmailHTML.cidScheme)
        let web = FittingWebView(frame: .zero, configuration: config)
        web.navigationDelegate = c
        web.uiDelegate = c
        web.allowsLinkPreview = false
        web.allowsBackForwardNavigationGestures = false
        web.onWidthChange = { [weak c] in c?.measure() }
        c.observe(web)
        #if canImport(UIKit)
        web.scrollView.isScrollEnabled = false
        web.scrollView.bounces = false
        web.scrollView.contentInsetAdjustmentBehavior = .never
        web.scrollView.showsHorizontalScrollIndicator = false
        web.scrollView.showsVerticalScrollIndicator = false
        #endif
        return web
    }

    private func update(_ web: FittingWebView, _ c: Coordinator) {
        c.setHeight = { h in if abs(h - height) > 0.5 { height = h } }
        c.onMailto = onMailto
        c.onPainted = onPainted
        c.showsAttachments = showsAttachments
        // Mail with its own canvas keeps its light design on the white card,
        // also when it has dark-mode styles of its own.
        // The view itself is always see-through, so nothing white shows before the page
        // paints; rich mail brings its own white card (page CSS and a SwiftUI background).
        #if canImport(UIKit)
        web.isOpaque = false
        web.overrideUserInterfaceStyle = doc.isRich ? .light : .unspecified
        web.backgroundColor = .clear
        web.scrollView.backgroundColor = .clear
        #else
        web.setValue(doc.isRich, forKey: "drawsBackground")
        web.appearance = doc.isRich ? NSAppearance(named: .aqua) : nil
        web.underPageBackgroundColor = doc.isRich ? .white : .clear
        #endif
        c.show(Coordinator.Content(doc: doc, remote: remote, dark: dark), in: web)
    }

    private static func dismantle(_ web: FittingWebView, _ coordinator: Coordinator) {
        coordinator.stopObserving(web)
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
        var showsAttachments = true
        var setHeight: (CGFloat) -> Void = { _ in }
        var onMailto: (URL) -> Void = { _ in }
        var onPainted: () -> Void = {}
        /// The current page finished loading: only then is its height worth reporting
        /// (a half-loaded page measures a few points tall).
        private var loaded = false
        private var paintReported = false
        #if canImport(UIKit)
        var sizeObservation: NSKeyValueObservation?
        #endif
        private var shown: Content?
        private var loadingAllowed = false
        private var generation = 0
        private weak var web: WKWebView?
        private var measuring = false

        init(account: Account, email: Email) {
            parts = PartSchemeHandler(account: account, email: email)
            hasAttachment = email.hasAttachment
        }

        #if canImport(UIKit)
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

        func stopObserving(_ web: WKWebView) { sizeObservation = nil }
        #else
        /// A macOS web view has no scroll view to watch: a script in the app's
        /// own world (page scripts stay off) reports when the page resizes,
        /// such as when an image arrives.
        func observe(_ web: WKWebView) {
            self.web = web
            let ucc = web.configuration.userContentController
            ucc.add(self, contentWorld: .defaultClient, name: "msResize")
            ucc.addUserScript(WKUserScript(source: Self.resizeScript, injectionTime: .atDocumentEnd,
                                           forMainFrameOnly: true, in: .defaultClient))
        }

        func stopObserving(_ web: WKWebView) {
            web.configuration.userContentController.removeScriptMessageHandler(forName: "msResize", contentWorld: .defaultClient)
        }

        static let resizeScript = """
            (function(){var t=null;new ResizeObserver(function(){clearTimeout(t);t=setTimeout(function(){
            window.webkit.messageHandlers.msResize.postMessage(0)},60)}).observe(document.getElementById('ms-wrap')||document.body)})()
            """
        #endif

        func show(_ content: Content, in web: WKWebView) {
            guard content != shown else { return }
            shown = content
            generation += 1
            let gen = generation
            Task {
                // Image attachments not referenced by the HTML are shown under it.
                var extra = ""
                if showsAttachments, hasAttachment || !content.doc.cids.isEmpty {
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
                loaded = false
                web.loadHTMLString(MessageHTML.page(content.doc, extra: extra, remote: content.remote, dark: content.dark), baseURL: nil)
            }
        }

        func measure() {
            guard let web, loaded, web.bounds.width > 0, !measuring else { return }
            measuring = true
            let adapt = shown.map { $0.dark && !$0.doc.isRich } ?? false
            Task {
                defer { measuring = false }
                if adapt { _ = try? await web.evaluateJavaScript(MessageHTML.adaptDark, in: nil, contentWorld: .defaultClient) }
                let h = (try? await web.evaluateJavaScript(MessageHTML.fit, in: nil, contentWorld: .defaultClient)) as? NSNumber
                #if canImport(UIKit)
                let height = h.map { CGFloat($0.doubleValue) } ?? web.scrollView.contentSize.height
                #else
                let height = h.map { CGFloat($0.doubleValue) } ?? 0
                #endif
                if height > 0 {
                    setHeight(height)
                    reportPainted(web)
                }
            }
        }

        /// After the first height: two animation frames in the page (the web view has been
        /// resized and drawn), or 400 ms at most, then the reader shows the page.
        private func reportPainted(_ web: WKWebView) {
            guard !paintReported else { return }
            paintReported = true
            Task { [weak self, weak web] in
                _ = try? await web?.callAsyncJavaScript(
                    "await new Promise(function(r){requestAnimationFrame(function(){requestAnimationFrame(r)})}); return 1",
                    arguments: [:], in: nil, contentWorld: .defaultClient)
                try? await Task.sleep(for: .milliseconds(32))
                self?.deliverPainted()
            }
            Task { [weak self] in
                try? await Task.sleep(for: .milliseconds(400))
                self?.deliverPainted()
            }
        }

        private var paintDelivered = false

        private func deliverPainted() {
            guard !paintDelivered else { return }
            paintDelivered = true
            onPainted()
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
            loaded = true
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
            #if canImport(UIKit)
            case "http", "https", "tel": UIApplication.shared.open(url)
            #else
            case "http", "https", "tel": NSWorkspace.shared.open(url)
            #endif
            case "mailto": onMailto(url)
            default: break
            }
        }
    }
}

#if canImport(AppKit) && !canImport(UIKit)
extension MessageWebView.Coordinator: WKScriptMessageHandler {
    func userContentController(_ ucc: WKUserContentController, didReceive message: WKScriptMessage) {
        measure()
    }
}
#endif

/// Tells when its width changes, so the page is fitted again.
final class FittingWebView: WKWebView {
    var onWidthChange: (() -> Void)?
    private var lastWidth: CGFloat = 0

    #if canImport(UIKit)
    override func layoutSubviews() {
        super.layoutSubviews()
        widthMayHaveChanged()
    }
    #else
    override func layout() {
        super.layout()
        widthMayHaveChanged()
    }

    /// The page is as tall as its content, so the reader's scroll view
    /// scrolls, not the page.
    override func scrollWheel(with event: NSEvent) {
        nextResponder?.scrollWheel(with: event)
    }
    #endif

    private func widthMayHaveChanged() {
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

/// A compose draft from a mailto: link.
struct MailtoDraft: Identifiable {
    let id = UUID()
    var to = "", cc = "", subject = "", body = ""

    init(_ url: URL) {
        let c = URLComponents(url: url, resolvingAgainstBaseURL: false)
        var to = [c?.path ?? ""]
        for item in c?.queryItems ?? [] {
            let v = item.value ?? ""
            switch item.name.lowercased() {
            case "to": to.append(v)
            case "cc": cc = v
            case "subject": subject = v
            case "body": body = v
            default: break
            }
        }
        self.to = to.filter { !$0.isEmpty }.joined(separator: " ")
    }
}

/// Three grey bars while the message body downloads, in the list skeleton's style.
struct BodyPlaceholder: View {
    static let fractions: [CGFloat] = [1.0, 0.92, 0.6]

    var body: some View {
        GeometryReader { g in
            VStack(alignment: .leading, spacing: 10) {
                ForEach(Self.fractions, id: \.self) { fraction in
                    SkeletonBar(width: g.size.width * fraction, height: 17)
                }
            }
        }
        .frame(height: 17 * 3 + 10 * 2)
        .skeletonBreathing()
        .padding(.vertical, 4)
        .frame(maxWidth: .infinity, minHeight: 120, alignment: .topLeading)
        .accessibilityElement(children: .ignore)
        .accessibilityLabel(Text("Loading message…"))
    }
}
