import MailsailKit
import SwiftUI

/// A font offered, as on the web: what mail says, and what shows it here.
struct MailFont: Identifiable {
    let name: LocalizedStringKey
    /// The CSS font-family; nil for the usual font.
    let css: String?
    let families: [String]
    let id: String

    init(_ id: String, _ name: LocalizedStringKey, _ css: String?, _ families: [String]) {
        self.id = id
        self.name = name
        self.css = css
        self.families = families
    }

    @MainActor static let all: [MailFont] = [
        MailFont("sans", "Sans Serif", nil, []),
        MailFont("serif", "Serif", "times new roman, serif", ["Times New Roman"]),
        MailFont("fixed", "Fixed Width", "monospace", ["Menlo", "Courier New"]),
        MailFont("wide", "Wide", "arial black, sans-serif", ["Arial Black", "Arial Rounded MT Bold"]),
        MailFont("narrow", "Narrow", "arial narrow, sans-serif", ["Arial Narrow", "Avenir Next Condensed"]),
        MailFont("comic", "Comic Sans MS", "comic sans ms, sans-serif", ["Comic Sans MS", "Chalkboard SE"]),
        MailFont("garamond", "Garamond", "garamond, times new roman, serif", ["Garamond", "Apple Garamond", "Baskerville"]),
        MailFont("georgia", "Georgia", "georgia, serif", ["Georgia"]),
        MailFont("tahoma", "Tahoma", "tahoma, sans-serif", ["Tahoma", "Verdana"]),
        MailFont("trebuchet", "Trebuchet MS", "trebuchet ms, sans-serif", ["Trebuchet MS"]),
        MailFont("verdana", "Verdana", "verdana, sans-serif", ["Verdana"]),
    ]

    @MainActor static func named(_ css: String?) -> MailFont? {
        guard let css else { return nil }
        func bare(_ s: String) -> [String] {
            s.lowercased().split(separator: ",").map { $0.trimmingCharacters(in: CharacterSet(charactersIn: "\"' ")) }
        }
        let wanted = bare(css)
        if let same = all.first(where: { $0.css.map(bare) == wanted }) { return same }
        // One from elsewhere: the first of its names known here.
        for name in wanted {
            if name == "serif" { return all[1] }
            if ["monospace", "courier new", "courier", "menlo", "consolas"].contains(name) { return all[2] }
            if let found = all.dropFirst().first(where: { $0.css.map(bare)?.first == name }) { return found }
        }
        return nil
    }
}

struct MailSize: Identifiable {
    let id: String
    let name: LocalizedStringKey
    let css: String?

    @MainActor static let all = [
        MailSize(id: "small", name: "Small", css: "x-small"), MailSize(id: "normal", name: "Normal", css: nil),
        MailSize(id: "large", name: "Large", css: "large"), MailSize(id: "huge", name: "Huge", css: "xx-large"),
    ]
}

enum MailColors {
    static let rows: [[String]] = [
        "#000000 #444444 #666666 #999999 #cccccc #eeeeee #f3f3f3 #ffffff",
        "#ff0000 #ff9900 #ffff00 #00ff00 #00ffff #0000ff #9900ff #ff00ff",
        "#f4cccc #fce5cd #fff2cc #d9ead3 #d0e0e3 #cfe2f3 #d9d2e9 #ead1dc",
        "#ea9999 #f9cb9c #ffe599 #b6d7a8 #a2c4c9 #9fc5e8 #b4a7d6 #d5a6bd",
        "#e06666 #f6b26b #ffd966 #93c47d #76a5af #6fa8dc #8e7cc3 #c27ba0",
        "#cc0000 #e69138 #f1c232 #6aa84f #45818e #3d85c6 #674ea7 #a64d79",
        "#990000 #b45f06 #bf9000 #38761d #134f5c #0b5394 #351c75 #741b47",
    ].map { $0.split(separator: " ").map(String.init) }

    static func same(_ a: String?, _ b: String?) -> Bool {
        guard let x = RichText.rgb(a), let y = RichText.rgb(b) else { return RichText.rgb(a) == nil && RichText.rgb(b) == nil }
        return x == y
    }
}

/// The formatting bar, laid out like Gmail's. It scrolls sideways where it
/// does not fit; colors take its place while one is picked, so that the
/// keyboard stays.
struct FormatBar: View {
    @Bindable var editor: RichEditor
    @State private var coloring: Coloring?
    @State private var link: (range: NSRange, text: String, url: String) = (NSRange(), "", "")
    @State private var linkText = ""
    @State private var linkURL = ""
    /// How wide the tools are, how much of them shows, and how far they are
    /// scrolled: whether more of them lie past the trailing edge.
    @State private var toolsWidth: CGFloat = 0
    @State private var barWidth: CGFloat = 0
    @State private var scrolled: CGFloat = 0
    private var moreTools: Bool { toolsWidth - scrolled - barWidth > 1 }

    enum Coloring { case text, background }

    #if os(iOS)
    private let side: CGFloat = 40
    #else
    private let side: CGFloat = 28
    #endif

    var body: some View {
        Group {
            if let coloring { colors(coloring) } else { tools }
        }
        .frame(height: side + 6)
        .alert("Insert link", isPresented: $editor.isLinking) {
            TextField("Text to show", text: $linkText)
            TextField("Link", text: $linkURL)
                #if os(iOS)
                .keyboardType(.URL)
                .textInputAutocapitalization(.never)
                #endif
                .autocorrectionDisabled()
            Button("Apply") {
                if !linkURL.trimmingCharacters(in: .whitespaces).isEmpty { editor.setLink(link.range, text: linkText, url: linkURL) }
                editor.focus()
            }
            if !link.url.isEmpty, link.range.length > 0 {
                Button("Remove link", role: .destructive) {
                    editor.setLink(link.range, text: link.text, url: "")
                    editor.focus()
                }
            }
            Button("Cancel", role: .cancel) { editor.focus() }
        }
    }

    private var tools: some View {
        ScrollView(.horizontal, showsIndicators: false) {
            HStack(spacing: 2) {
                Menu {
                    ForEach(MailFont.all) { font in
                        choice(font.name, on: font.id == (MailFont.named(editor.style.font)?.id ?? "sans")) { editor.apply { $0.font = font.css } }
                    }
                } label: { icon("textformat") }
                    .modifier(BarMenu(label: "Font"))
                Menu {
                    ForEach(MailSize.all) { size in
                        choice(size.name, on: size.css == editor.style.size) { editor.apply { $0.size = size.css } }
                    }
                } label: { icon("textformat.size") }
                    .modifier(BarMenu(label: "Size"))
                line
                tool("Bold", "bold", on: editor.style.bold, key: "b") { editor.toggle(\.bold) }
                tool("Italic", "italic", on: editor.style.italic, key: "i") { editor.toggle(\.italic) }
                tool("Underline", "underline", on: editor.style.underline, key: "u") { editor.toggle(\.underline) }
                tool("Text color", "character", tint: RichEditor.color(editor.style.color)) { coloring = .text }
                tool("Background color", "highlighter", tint: RichEditor.color(editor.style.background)) { coloring = .background }
                line
                Menu {
                    choice("Left", on: editor.format.align == nil) { editor.setAlign(nil) }
                    choice("Center", on: editor.format.align == .center) { editor.setAlign(.center) }
                    choice("Right", on: editor.format.align == .right) { editor.setAlign(.right) }
                } label: {
                    icon(editor.format.align == .center ? "text.aligncenter" : editor.format.align == .right ? "text.alignright" : "text.alignleft")
                }
                .modifier(BarMenu(label: "Align"))
                tool("Numbered list", "list.number", on: editor.format.list == .number, key: "7", [.command, .shift]) { editor.toggleList(.number) }
                tool("Bulleted list", "list.bullet", on: editor.format.list == .bullet, key: "8", [.command, .shift]) { editor.toggleList(.bullet) }
                tool("Indent less", "decrease.indent", key: "[") { editor.indent(-1) }
                tool("Indent more", "increase.indent", key: "]") { editor.indent(1) }
                tool("Quote", "text.quote", on: editor.format.quote > 0, key: "9", [.command, .shift]) { editor.toggleQuote() }
                line
                tool("Insert link", "link", on: editor.style.link != nil, key: "k") {
                    link = editor.linkAtSelection()
                    (linkText, linkURL) = (link.text, link.url)
                    editor.isLinking = true
                }
                tool("Strikethrough", "strikethrough", on: editor.style.strike, key: "x", [.command, .shift]) { editor.toggle(\.strike) }
                tool("Remove formatting", "eraser", key: "\\") { editor.clear() }
            }
            .padding(.horizontal, 8)
            .onGeometryChange(for: CGFloat.self) { $0.size.width } action: { toolsWidth = $0 }
        }
        // A fade at the trailing edge while there are more tools to scroll to.
        .onGeometryChange(for: CGFloat.self) { $0.size.width } action: { barWidth = $0 }
        .onScrollGeometryChange(for: CGFloat.self) { $0.contentOffset.x + $0.contentInsets.leading } action: { _, x in scrolled = x }
        .mask {
            HStack(spacing: 0) {
                Rectangle()
                LinearGradient(colors: [.black, .black.opacity(moreTools ? 0 : 1)], startPoint: .leading, endPoint: .trailing)
                    .frame(width: 24)
            }
        }
        .accessibilityElement(children: .contain)
        .accessibilityLabel("Formatting")
        .accessibilityIdentifier("formatBar")
    }

    private func colors(_ what: Coloring) -> some View {
        let now = what == .text ? editor.style.color : editor.style.background
        return HStack(spacing: 0) {
            tool("Back", "chevron.left") { coloring = nil }
            ScrollView(.horizontal, showsIndicators: false) {
                HStack(spacing: 8) {
                    tool("No color", "circle.slash", on: now == nil) { pick(nil, what) }
                    ForEach(MailColors.rows.flatMap { $0 }, id: \.self) { css in
                        Button { pick(css, what) } label: {
                            Circle()
                                .fill(Color(RichEditor.color(css) ?? .clear))
                                .overlay { Circle().strokeBorder(Color.secondary.opacity(0.4), lineWidth: 0.5) }
                                .frame(width: side - 12, height: side - 12)
                                .overlay {
                                    if MailColors.same(now, css) { Circle().strokeBorder(GmailPalette.accent, lineWidth: 2.5).padding(-3) }
                                }
                                .frame(minWidth: side - 8, minHeight: side)
                                .contentShape(Rectangle())
                        }
                        .buttonStyle(.plain)
                        .accessibilityLabel(Text(verbatim: css))
                        .accessibilityAddTraits(MailColors.same(now, css) ? .isSelected : [])
                    }
                }
                .padding(.trailing, 8)
            }
        }
        .padding(.leading, 4)
        .accessibilityElement(children: .contain)
        .accessibilityLabel(what == .text ? "Text color" : "Background color")
    }

    private func pick(_ css: String?, _ what: Coloring) {
        editor.apply { if what == .text { $0.color = css } else { $0.background = css } }
        coloring = nil
    }

    private var line: some View { Divider().frame(height: side * 0.5).padding(.horizontal, 3) }

    private func icon(_ name: String, tint: PlatformColor? = nil, on: Bool = false) -> some View {
        Image(systemName: name)
            .font(.system(size: side * 0.42, weight: .medium))
            .foregroundStyle(on ? GmailPalette.accent : Color.secondary)
            .frame(width: side, height: side)
            .overlay(alignment: .bottom) {
                if let tint { Capsule().fill(Color(tint)).frame(width: side * 0.5, height: 3).padding(.bottom, side * 0.1) }
            }
            .background(on ? GmailPalette.accent.opacity(0.14) : Color.clear, in: RoundedRectangle(cornerRadius: 8))
            .contentShape(Rectangle())
    }

    @ViewBuilder
    private func tool(_ label: LocalizedStringKey, _ name: String, on: Bool = false, tint: PlatformColor? = nil, key: KeyEquivalent? = nil,
                      _ modifiers: EventModifiers = .command, action: @escaping () -> Void) -> some View {
        let button = Button(action: action) { icon(name, tint: tint, on: on) }
            .buttonStyle(.plain)
            .help(Text(label))
            .accessibilityLabel(Text(label))
            .accessibilityAddTraits(on ? .isSelected : [])
        if let key { button.keyboardShortcut(key, modifiers: modifiers) } else { button }
    }

    private func choice(_ label: LocalizedStringKey, on: Bool, action: @escaping () -> Void) -> some View {
        Button(action: action) {
            if on { Label(label, systemImage: "checkmark") } else { Text(label) }
        }
    }
}

private struct BarMenu: ViewModifier {
    let label: LocalizedStringKey

    func body(content: Content) -> some View {
        content
            #if os(macOS)
            .menuStyle(.button)
            .buttonStyle(.plain)
            .menuIndicator(.hidden)
            #endif
            .fixedSize()
            .help(Text(label))
            .accessibilityLabel(Text(label))
    }
}
