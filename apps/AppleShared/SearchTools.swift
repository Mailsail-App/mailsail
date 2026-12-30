import MailsailKit
import SwiftUI

/// The spans a search can be narrowed to, in days.
private enum SearchSpan: Int, CaseIterable, Identifiable {
    case week = 7, month = 30, year = 365
    var id: Int { rawValue }
    var after: String { SearchQuery.after(days: rawValue) }

    var name: LocalizedStringKey {
        switch self {
        case .week: "Past week"
        case .month: "Past month"
        case .year: "Past year"
        }
    }
}

/// Asks whose mail to look for, and writes it into the search.
private struct AskSender: ViewModifier {
    @Binding var asking: Bool
    @Binding var text: String
    @State private var name = ""

    func body(content: Content) -> some View {
        content.alert("From", isPresented: $asking) {
            TextField("Name or address", text: $name)
            Button("Cancel", role: .cancel) { name = "" }
            Button("OK") {
                text = SearchQuery.setting("from", to: name, in: text)
                name = ""
            }
        }
    }
}

/// When the mail arrived, as menu entries.
private struct SpanPicker: View {
    @Binding var text: String

    var body: some View {
        Picker("Any time", selection: Binding(get: { SearchQuery.value(of: "after", in: text) ?? "" }, set: { text = SearchQuery.setting("after", to: $0, in: text) })) {
            Text("Any time").tag("")
            ForEach(SearchSpan.allCases) { Text($0.name).tag($0.after) }
        }
        .pickerStyle(.inline)
        .labelsHidden()
    }
}

#if os(iOS)
/// Conditions to narrow a search with; they are written into the search field.
struct SearchFilters: View {
    @Binding var text: String
    /// Asking whose mail to look for. Kept by `SearchHelp`: the field loses
    /// focus when the question shows, and the filters may go with it.
    @Binding var naming: Bool

    var body: some View {
        let from = SearchQuery.value(of: "from", in: text)
        let after = SearchQuery.value(of: "after", in: text)
        ScrollView(.horizontal) {
            HStack(spacing: 8) {
                chip(on: from != nil, id: "filterFrom") {
                    if from == nil { naming = true } else { text = SearchQuery.setting("from", to: nil, in: text) }
                } label: {
                    if let from { Text("From") + Text(verbatim: ": \(from)") } else { Text("From") }
                }
                condition("Has attachment", "has:attachment")
                condition("Unread", "is:unread")
                condition("Starred", "is:starred")
                Menu {
                    SpanPicker(text: $text)
                } label: {
                    HStack(spacing: 4) {
                        if let span = SearchSpan.allCases.first(where: { $0.after == after }) { Text(span.name) } else if let after { Text(verbatim: after) } else { Text("Any time") }
                        Image(systemName: "chevron.down").font(.caption2.weight(.semibold)).accessibilityHidden(true)
                    }
                    .searchChip(on: after != nil)
                }
                .accessibilityIdentifier("filterDate")
            }
            .padding(.horizontal, 14)
        }
        .scrollIndicators(.hidden)
    }

    private func condition(_ title: LocalizedStringKey, _ condition: String) -> some View {
        chip(on: SearchQuery.has(condition, in: text), id: condition) { text = SearchQuery.toggling(condition, in: text) } label: { Text(title) }
    }

    private func chip(on: Bool, id: String, action: @escaping () -> Void, @ViewBuilder label: () -> some View) -> some View {
        Button(action: action) { label().searchChip(on: on) }
            .buttonStyle(.plain)
            .accessibilityAddTraits(on ? .isSelected : [])
            .accessibilityIdentifier(id)
    }
}

private extension View {
    func searchChip(on: Bool) -> some View {
        self
            .font(.subheadline)
            .lineLimit(1)
            .foregroundStyle(on ? GmailPalette.drawerActiveInk : Color.primary)
            .padding(.horizontal, 12)
            .frame(minHeight: 34)
            .background(on ? GmailPalette.drawerActive : Color.clear, in: Capsule())
            .overlay { Capsule().strokeBorder(Color(uiColor: .separator), lineWidth: on ? 0 : 1) }
            .contentShape(Capsule())
    }
}

/// Under the search field while it is used: the filters, and the last searches.
struct SearchHelp: View {
    let account: Account
    @Binding var text: String
    let focused: Bool
    /// A search was picked: the keyboard can go.
    let picked: () -> Void
    @State private var recent: [String] = []
    @State private var naming = false

    var body: some View {
        let empty = text.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty
        VStack(alignment: .leading, spacing: 0) {
            if focused || !empty || naming { SearchFilters(text: $text, naming: $naming).padding(.bottom, 8) }
            if focused, empty, !recent.isEmpty {
                HStack {
                    Text("Recent searches").font(.footnote.weight(.semibold)).foregroundStyle(.secondary)
                    Spacer()
                    Button("Clear") {
                        try? account.store.forgetSearches()
                        recent = []
                    }
                    .font(.footnote)
                    .accessibilityLabel("Clear recent searches")
                    .accessibilityIdentifier("clearSearches")
                }
                .padding(.horizontal, 20)
                .padding(.vertical, 4)
                ForEach(recent.prefix(5), id: \.self) { q in
                    Button {
                        text = q
                        picked()
                    } label: {
                        HStack(spacing: 14) {
                            Image(systemName: "clock.arrow.circlepath").foregroundStyle(.secondary).accessibilityHidden(true)
                            Text(verbatim: q).lineLimit(1)
                            Spacer(minLength: 0)
                        }
                        .padding(.horizontal, 20)
                        .frame(minHeight: 44)
                        .contentShape(Rectangle())
                    }
                    .buttonStyle(.plain)
                    .accessibilityIdentifier("recentSearch")
                }
                Divider().padding(.top, 4)
            }
        }
        .onChange(of: focused, initial: true) { if focused { recent = account.store.recentSearches() } }
        // Here rather than on the filters, which are not always there.
        .modifier(AskSender(asking: $naming, text: $text))
    }
}
#else
/// The search field's menu: conditions to narrow a search with, which are
/// written into the field, and the last searches.
struct SearchFilterMenu: View {
    let account: Account
    @Binding var text: String
    @State private var naming = false

    private var narrowed: Bool {
        SearchQuery.value(of: "from", in: text) != nil || SearchQuery.value(of: "after", in: text) != nil
            || ["has:attachment", "is:unread", "is:starred"].contains { SearchQuery.has($0, in: text) }
    }

    var body: some View {
        Menu {
            Toggle("From", isOn: Binding(get: { SearchQuery.value(of: "from", in: text) != nil },
                                         set: { if $0 { naming = true } else { text = SearchQuery.setting("from", to: nil, in: text) } }))
            condition("Has attachment", "has:attachment")
            condition("Unread", "is:unread")
            condition("Starred", "is:starred")
            Divider()
            SpanPicker(text: $text)
            let recent = account.store.recentSearches()
            if !recent.isEmpty {
                Section("Recent searches") {
                    ForEach(recent, id: \.self) { q in Button { text = q } label: { Text(verbatim: q) } }
                    Button("Clear recent searches") { try? account.store.forgetSearches() }
                }
            }
        } label: {
            Image(systemName: narrowed ? "line.3.horizontal.decrease.circle.fill" : "line.3.horizontal.decrease.circle")
                .font(.system(size: 13, weight: .medium))
                .foregroundStyle(narrowed ? GmailPalette.accent : GmailPalette.secondaryText)
        }
        .menuStyle(.button)
        .buttonStyle(.plain)
        .menuIndicator(.hidden)
        .fixedSize()
        .help("Search filters")
        .accessibilityLabel("Search filters")
        .accessibilityIdentifier("searchFilters")
        .modifier(AskSender(asking: $naming, text: $text))
    }

    private func condition(_ title: LocalizedStringKey, _ condition: String) -> some View {
        Toggle(title, isOn: Binding(get: { SearchQuery.has(condition, in: text) }, set: { _ in text = SearchQuery.toggling(condition, in: text) }))
    }
}
#endif

/// Deletes all of Trash or Junk for good, once confirmed.
struct EmptyMailboxButton: View {
    let account: Account
    let mailbox: Mailbox
    @Environment(AccountModel.self) private var model
    @State private var asking = false
    @State private var working = false

    private var title: LocalizedStringKey { mailbox.role == "junk" ? "Empty Junk" : "Empty Trash" }

    var body: some View {
        Button(title) { asking = true }
            .disabled(working)
            .accessibilityIdentifier("emptyMailbox")
            // An alert, not a confirmation dialog: as a popover that had no Cancel.
            .alert(title, isPresented: $asking) {
                Button("Cancel", role: .cancel) {}
                Button(title, role: .destructive) { empty() }
            } message: {
                Text("Delete everything here for good? This cannot be undone.")
            }
    }

    private func empty() {
        working = true
        // Goes on when another mailbox is opened.
        Task {
            do { try await account.sync.empty(mailbox) } catch { model.handle(error, for: account) }
            working = false
        }
    }
}

extension View {
    /// Asks before a message that speaks of an attachment goes out without one.
    func asksForAttachment(_ asking: Binding<Bool>, send: @escaping () -> Void) -> some View {
        alert("No attachment", isPresented: asking) {
            Button("Cancel", role: .cancel) {}
            Button("Send anyway", action: send)
        } message: {
            Text("You wrote about an attachment, but there is none.")
        }
    }
}
