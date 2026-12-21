import AppKit
import MailsailKit
import SwiftUI

// MARK: - Window and content colors

enum GmailPalette {
    static let chrome = adaptive(light: 0xF3F6FB, dark: 0x181A1F)
    static let surface = adaptive(light: 0xFFFFFF, dark: 0x22252B)
    static let surfaceSubtle = adaptive(light: 0xF5F7FB, dark: 0x2A2E36)
    static let surfaceHover = adaptive(light: 0xE9EFF8, dark: 0x303640)
    static let searchBar = adaptive(light: 0xE7EDF6, dark: 0x292D35)
    static let activePill = adaptive(light: 0xDCE9FE, dark: 0x243F67)
    static let activePillText = adaptive(light: 0x184FBF, dark: 0xB8D5FF)
    static let selectedRow = adaptive(light: 0xEBF3FF, dark: 0x243B59)
    static let accent = adaptive(light: 0x245FDE, dark: 0x8EB9FF)
    static let accentButtonText = adaptive(light: 0xFFFFFF, dark: 0x092550)
    static let border = adaptive(light: 0xDBE2ED, dark: 0x393F49)
    static let hairline = adaptive(light: 0xE9EDF4, dark: 0x333841)
    static let chipFill = adaptive(light: 0xEDF1F7, dark: 0x353B45)
    static let star = adaptive(light: 0xEEA412, dark: 0xFDD663)
    static let danger = adaptive(light: 0xC73036, dark: 0xFF918B)
    static let ink = adaptive(light: 0x192336, dark: 0xEFF2F8)
    static let secondaryText = adaptive(light: 0x59677B, dark: 0xADB8C9)

    static let avatarColors = [
        adaptive(light: 0x235CC1, dark: 0x90B9FF),
        adaptive(light: 0xB34453, dark: 0xFFA7B0),
        adaptive(light: 0x127454, dark: 0x75DBB5),
        adaptive(light: 0x7645B7, dark: 0xCBACFF),
        adaptive(light: 0xAA5313, dark: 0xFFBF86),
        adaptive(light: 0x08717B, dark: 0x7DD8E3),
        adaptive(light: 0x4C57B6, dark: 0xABB6FF),
        adaptive(light: 0xAD356C, dark: 0xF6A3CE),
    ]

    private static func adaptive(light: UInt32, dark: UInt32) -> Color {
        Color(nsColor: NSColor(name: nil) { appearance in
            let isDark = appearance.bestMatch(from: [.darkAqua, .aqua]) == .darkAqua
            return nsColor(hex: isDark ? dark : light)
        })
    }

    private static func nsColor(hex: UInt32) -> NSColor {
        NSColor(
            srgbRed: CGFloat((hex >> 16) & 0xFF) / 255.0,
            green: CGFloat((hex >> 8) & 0xFF) / 255.0,
            blue: CGFloat(hex & 0xFF) / 255.0,
            alpha: 1
        )
    }
}

struct SenderAvatar: View {
    let name: String
    let email: String
    var size: CGFloat = 34
    /// The sender's picture on the server (`Email.avatar`), shown instead
    /// of the initials when it loads.
    var picture: String? = nil

    private var seed: String {
        let base = email.isEmpty ? name : email
        return base.trimmingCharacters(in: .whitespacesAndNewlines).lowercased()
    }

    private var initials: String {
        let source = name.trimmingCharacters(in: .whitespacesAndNewlines)
        if !source.isEmpty {
            let parts = source.split(whereSeparator: \.isWhitespace)
            if parts.count >= 2, let a = parts.first?.first, let b = parts.last?.first {
                return "\(a)\(b)".uppercased()
            }
            if let ch = source.first {
                return String(ch).uppercased()
            }
        }
        let cleaned = email.trimmingCharacters(in: .whitespacesAndNewlines)
        return cleaned.first.map { String($0).uppercased() } ?? "?"
    }

    private var fillColor: Color {
        var hash: UInt64 = 5381
        for byte in seed.utf8 {
            hash = ((hash << 5) &+ hash) &+ UInt64(byte)
        }
        let idx = Int(hash % UInt64(GmailPalette.avatarColors.count))
        return GmailPalette.avatarColors[idx]
    }

    var body: some View {
        AvatarPicture(path: picture, size: size) {
            ZStack {
                Circle().fill(fillColor.opacity(0.14))
                Text(initials)
                    .font(.system(size: size * 0.38, weight: .semibold, design: .rounded))
                    .foregroundStyle(fillColor)
            }
            .frame(width: size, height: size)
            .accessibilityHidden(true)
        }
    }
}

// MARK: - Mail window

struct MailsailMark: View {
    let size: CGFloat

    var body: some View {
        Image(nsImage: NSApplication.shared.applicationIconImage)
            .resizable()
            .frame(width: size, height: size)
            .accessibilityHidden(true)
    }
}

struct MailView: View {
    static let allInboxesID = "__all_inboxes__"
    private static let sidebarWidth: CGFloat = 224

    let account: Account
    @Environment(AccountModel.self) var model
    @EnvironmentObject var delegate: AppDelegate
    @Environment(\.openWindow) var openWindow
    @Environment(\.openSettings) var openSettings
    @State var groups: [MailboxGroup] = []
    @State var mailboxID: String?
    @State var emailID: String?
    @State var selectedLoginAccountID: String?
    @State var selectedMailboxLabel: String?
    @State var email: Email?
    @State var allInboxUnreadByAccount: [String: Int] = [:]
    @AppStorage("mail.sidebarVisible") private var sidebarVisible = true
    @State var searchText = ""
    @State var unreadOnly = false
    @State var showAccountPopover = false
    @FocusState var searchFocused: Bool

    var isAllInboxes: Bool {
        mailboxID == Self.allInboxesID
    }

    var mailbox: Mailbox? {
        guard !isAllInboxes else { return nil }
        return groups.lazy.flatMap(\.mailboxes).first { $0.id == mailboxID }
    }

    var activeAccountId: String? {
        mailbox?.accountId ?? groups.first?.accountId
    }

    var readerAccount: Account {
        if let id = selectedLoginAccountID, let match = model.accounts.first(where: { $0.id == id }) {
            return match
        }
        return account
    }

    var totalAllInboxesUnread: Int {
        allInboxUnreadByAccount.values.reduce(0, +)
    }

    var body: some View {
        VStack(spacing: 0) {
            topBar
            HStack(spacing: 0) {
                if sidebarVisible {
                    sidebar
                        .frame(width: Self.sidebarWidth)
                        .transition(.move(edge: .leading).combined(with: .opacity))
                }
                mainCard
                    .padding(.leading, sidebarVisible ? 0 : 12)
                    .padding(.trailing, 12)
                    .padding(.bottom, 12)
            }
            .frame(maxWidth: .infinity, maxHeight: .infinity)
        }
        .ignoresSafeArea(.container, edges: .top)
        .background(GmailPalette.chrome)
        .environment(\.avatarLoader, account.avatars)
        .focusedSceneValue(\.mail, MailFocus(account: readerAccount, accountId: email?.accountId ?? activeAccountId, email: email))
        .task {
            do {
                for try await all in MailboxGroup.observe(account) {
                    let shown = activeAccountId
                    groups = all
                    // The mailbox shown is no longer open to the user: back to the first.
                    if !isAllInboxes, let shown, !all.isEmpty, !all.contains(where: { $0.accountId == shown }) {
                        mailboxID = nil
                    }
                    if mailboxID == nil,
                       let inbox = all.first?.mailboxes.first(where: { $0.role == "inbox" }) ?? all.first?.mailboxes.first {
                        mailboxID = inbox.id
                    }
                }
            } catch {}
        }
        .task(id: model.accounts.map(\.id)) {
            let entries = model.accounts.map { (id: $0.id, db: $0.store.db) }
            allInboxUnreadByAccount = [:]
            await withTaskGroup(of: Void.self) { group in
                for entry in entries {
                    let acctId = entry.id
                    let db = entry.db
                    group.addTask {
                        let req = Store.inboxUnreadCountRequest()
                        do {
                            for try await count in ValueObservation.tracking({ try req.fetchOne($0) ?? 0 }).values(in: db) {
                                await MainActor.run {
                                    allInboxUnreadByAccount[acctId] = count
                                }
                            }
                        } catch {}
                    }
                }
            }
        }
        .task(id: "\(selectedLoginAccountID ?? account.id)-\(emailID ?? "")") {
            guard let emailID else {
                email = nil
                return
            }
            let target = readerAccount
            do {
                for try await fresh in ValueObservation.tracking({ try Email.fetchOne($0, key: emailID) }).values(in: target.store.db) {
                    email = fresh
                }
            } catch {}
        }
        .onAppear {
            DispatchQueue.main.async {
                searchFocused = false
                NSApp.keyWindow?.makeFirstResponder(nil)
            }
        }
        .onChange(of: mailboxID) {
            emailID = nil
            selectedLoginAccountID = nil
            selectedMailboxLabel = nil
            searchText = ""
        }
        .onReceive(delegate.$openEmail) { id in
            guard let id else { return }
            if let e = try? account.store.email(id) {
                mailboxID = e.mailboxIds.first
                selectedLoginAccountID = account.id
                emailID = e.id
                delegate.openEmail = nil
            } else if let owner = model.accounts.first(where: { (try? $0.store.email(id)) != nil }) {
                model.selectAccount(owner.id)
            } else {
                // Not on this Mac (yet): show the account's mail rather than open it later by surprise.
                delegate.openEmail = nil
            }
        }
    }

    // MARK: Toolbar

    private var topBar: some View {
        HStack(spacing: 10) {
            HStack(spacing: 8) {
                Button {
                    withAnimation(.snappy(duration: 0.2)) { sidebarVisible.toggle() }
                } label: {
                    Image(systemName: "sidebar.left")
                        .font(.system(size: 15, weight: .medium))
                        .foregroundStyle(GmailPalette.secondaryText)
                        .frame(width: 30, height: 30)
                }
                .buttonStyle(GmailIconHoverButtonStyle())
                .keyboardShortcut("s", modifiers: [.command, .control])
                .help("Toggle Sidebar")
                .accessibilityLabel("Toggle Sidebar")
                .accessibilityIdentifier("toggleSidebar")

                Text("Mailsail")
                    .font(.system(size: 16, weight: .semibold))
                    .foregroundStyle(GmailPalette.ink)
            }
            // Leave room for the native window buttons in the hidden title bar.
            .padding(.leading, 86)
            .frame(width: Self.sidebarWidth - 10, alignment: .leading)

            HStack(spacing: 8) {
                Button {
                    searchFocused = true
                } label: {
                    Image(systemName: "magnifyingglass")
                        .font(.system(size: 13, weight: .medium))
                        .foregroundStyle(searchFocused ? GmailPalette.accent : GmailPalette.secondaryText)
                }
                .buttonStyle(.plain)
                .keyboardShortcut("f")
                .accessibilityLabel("Search in mail")
                .help("Search in mail")

                TextField("Search in mail", text: $searchText)
                    .textFieldStyle(.plain)
                    .focusEffectDisabled()
                    .font(.system(size: 13))
                    .foregroundStyle(GmailPalette.ink)
                    .focused($searchFocused)
                    .accessibilityIdentifier("search")
                    .onExitCommand {
                        if searchText.isEmpty { searchFocused = false }
                        else { searchText = "" }
                    }
                if !searchText.isEmpty {
                    Button {
                        searchText = ""
                        searchFocused = true
                    } label: {
                        Image(systemName: "xmark.circle.fill")
                            .font(.system(size: 12.5))
                            .foregroundStyle(GmailPalette.secondaryText)
                    }
                    .buttonStyle(.plain)
                    .accessibilityLabel("Show all messages")
                    .accessibilityIdentifier("clearSearch")
                } else if !searchFocused {
                    Text(verbatim: "⌘F")
                        .font(.system(size: 11, weight: .medium))
                        .foregroundStyle(GmailPalette.secondaryText)
                        .padding(.horizontal, 5)
                        .padding(.vertical, 2)
                        .background(GmailPalette.surface.opacity(0.75), in: RoundedRectangle(cornerRadius: 5))
                        .accessibilityHidden(true)
                }
            }
            .padding(.horizontal, 12)
            .frame(maxWidth: 540, minHeight: 32)
            .background(searchFocused ? GmailPalette.surface : GmailPalette.searchBar, in: RoundedRectangle(cornerRadius: 10))
            .overlay {
                RoundedRectangle(cornerRadius: 10)
                    .strokeBorder(searchFocused ? GmailPalette.accent : .clear, lineWidth: 1.5)
            }

            Spacer(minLength: 12)

            HStack(spacing: 4) {
                Button {
                    Task { await model.refreshAll() }
                } label: {
                    Image(systemName: "arrow.clockwise")
                        .font(.system(size: 13.5, weight: .medium))
                        .foregroundStyle(GmailPalette.secondaryText)
                        .frame(width: 30, height: 30)
                        .rotationEffect(.degrees(model.syncing ? 360 : 0))
                        .animation(model.syncing ? .linear(duration: 1).repeatForever(autoreverses: false) : .default, value: model.syncing)
                }
                .buttonStyle(GmailIconHoverButtonStyle())
                .help("Get New Mail")
                .accessibilityLabel("Get New Mail")

                Button {
                    openSettings()
                } label: {
                    Image(systemName: "gearshape")
                        .font(.system(size: 13.5, weight: .medium))
                        .foregroundStyle(GmailPalette.secondaryText)
                        .frame(width: 30, height: 30)
                }
                .buttonStyle(GmailIconHoverButtonStyle())
                .help("Settings")
                .accessibilityLabel("Settings")
                .accessibilityIdentifier("settings")

                Button {
                    showAccountPopover.toggle()
                } label: {
                    SenderAvatar(name: account.user.displayName ?? "", email: account.user.email, size: 31)
                        .padding(2)
                }
                .buttonStyle(.plain)
                .help(account.user.email)
                .accessibilityLabel(account.user.email)
                .accessibilityIdentifier("accountAvatar")
                .popover(isPresented: $showAccountPopover, arrowEdge: .bottom) {
                    AccountPopover(
                        account: account,
                        accounts: model.accounts,
                        groups: groups,
                        activeAccountId: activeAccountId,
                        onSelectLoginAccount: { target in
                            showAccountPopover = false
                            model.selectAccount(target.id)
                        },
                        onSelectMailboxGroup: { group in
                            if let inbox = group.mailboxes.first(where: { $0.role == "inbox" }) ?? group.mailboxes.first {
                                mailboxID = inbox.id
                            }
                            showAccountPopover = false
                        },
                        onAddAccount: {
                            showAccountPopover = false
                            delegate.addingAccount = true
                        },
                        onOpenSettings: {
                            showAccountPopover = false
                            openSettings()
                        },
                        onSignOut: {
                            showAccountPopover = false
                            Task { await model.signOut(account) }
                        }
                    )
                }
            }
        }
        .padding(.trailing, 14)
        .frame(height: 46)
        .background(
            ZStack {
                GmailPalette.chrome
                WindowDragArea()
            }
        )
    }

    // MARK: Mailboxes

    private var sidebar: some View {
        VStack(alignment: .leading, spacing: 0) {
            Button {
                if let id = activeAccountId {
                    openWindow(id: "compose", value: Draft(accountId: id, loginAccountId: account.id))
                }
            } label: {
                HStack(spacing: 9) {
                    Image(systemName: "square.and.pencil")
                        .font(.system(size: 15, weight: .semibold))
                    Text("Compose")
                        .font(.system(size: 13.5, weight: .semibold))
                    Spacer()
                    Text(verbatim: "⌘N")
                        .font(.system(size: 11, weight: .medium))
                        .opacity(0.85)
                        .accessibilityHidden(true)
                }
            }
            .buttonStyle(PrimaryMailButtonStyle())
            .disabled(activeAccountId == nil)
            .padding(.horizontal, 14)
            .padding(.top, 3)
            .padding(.bottom, 16)
            .help("New Message")
            .accessibilityIdentifier("compose")

            ScrollView {
                VStack(alignment: .leading, spacing: 2) {
                    MailboxButton(
                        title: String(localized: "All Inboxes"),
                        icon: isAllInboxes ? "tray.2.fill" : "tray.2",
                        unreadCount: totalAllInboxesUnread,
                        isSelected: isAllInboxes,
                        identifier: "mailbox-all-inboxes"
                    ) {
                        mailboxID = Self.allInboxesID
                    }
                    .contextMenu {
                        Button("Mark All as Read", systemImage: "envelope.open") { markAllInboxesRead() }
                            .disabled(totalAllInboxesUnread == 0)
                    }

                    if groups.isEmpty && model.syncing {
                        HStack(spacing: 8) {
                            ProgressView().controlSize(.small)
                            Text("Getting your mail…")
                                .font(.footnote)
                                .foregroundStyle(GmailPalette.secondaryText)
                        }
                        .padding(.horizontal, 18)
                        .padding(.vertical, 12)
                    }

                    ForEach(groups, id: \.accountId) { group in
                        let fallback = groups.count == 1 ? account.user.email : group.accountId
                        let name = group.name.isEmpty ? fallback : group.name
                        Text(name)
                            .font(.system(size: 11.5, weight: .medium))
                            .foregroundStyle(GmailPalette.secondaryText)
                            .lineLimit(1)
                            .truncationMode(.middle)
                            .help(name)
                            .padding(.horizontal, 11)
                            .padding(.top, 14)
                            .padding(.bottom, 5)
                        ForEach(group.mailboxes) { m in
                            let active = mailboxID == m.id
                            MailboxButton(
                                title: MailboxStyle.name(m),
                                icon: MailboxButton.iconName(m.role, filled: active),
                                unreadCount: m.unreadEmails,
                                isSelected: active,
                                identifier: m.role.map { "mailbox-\($0)" } ?? "mailbox"
                            ) { mailboxID = m.id }
                            .contextMenu {
                                Button("Mark All as Read", systemImage: "envelope.open") { markAllRead(m) }
                                    .disabled(m.unreadEmails == 0)
                            }
                        }
                    }
                }
                .padding(.horizontal, 12)
                .padding(.bottom, 12)
            }

            StatusBar()
                .clipShape(RoundedRectangle(cornerRadius: 10, style: .continuous))
                .padding(.horizontal, 10)
                .padding(.bottom, 10)
        }
        .background(GmailPalette.chrome)
    }

    func markAllRead(_ m: Mailbox) {
        let sync = account.sync
        Task {
            do { try await sync.markAllRead(account: m.accountId, mailbox: m.id) } catch { model.handle(error, for: account) }
        }
    }

    /// Every inbox of every signed-in account.
    func markAllInboxesRead() {
        for acct in model.accounts {
            let sync = acct.sync, store = acct.store
            Task {
                do {
                    let inboxes = try await store.db.read { db in
                        try Mailbox.filter(Column("role") == "inbox" && Column("unreadEmails") > 0).fetchAll(db)
                    }
                    for m in inboxes { try await sync.markAllRead(account: m.accountId, mailbox: m.id) }
                } catch { model.handle(error, for: acct) }
            }
        }
    }

    // MARK: Message list and reader

    private var mainCard: some View {
        MailPanes {
            if isAllInboxes {
                AllInboxesMessageList(
                    accounts: model.accounts,
                    searchText: searchText,
                    unreadOnly: $unreadOnly,
                    selectedAccountID: $selectedLoginAccountID,
                    selectedEmailID: $emailID,
                    selectedLabel: $selectedMailboxLabel,
                    onSearchSender: { sender in searchText = sender }
                )
            } else if let mailbox {
                let accountMailboxes = groups.first(where: { $0.accountId == mailbox.accountId })?.mailboxes ?? []
                MessageList(
                    account: account,
                    mailbox: mailbox,
                    accountMailboxes: accountMailboxes,
                    searchText: searchText,
                    unreadOnly: $unreadOnly,
                    selection: $emailID,
                    onSearchSender: { sender in searchText = sender }
                )
            } else {
                ContentUnavailableView("Choose a mailbox", systemImage: "tray")
                    .frame(maxWidth: .infinity, maxHeight: .infinity)
            }
        } reader: {
            if let email {
                MessageView(
                    account: readerAccount,
                    email: email,
                    mailboxName: isAllInboxes ? (selectedMailboxLabel ?? readerAccount.user.email) : mailbox.map(MailboxStyle.name)
                )
                .id("\(readerAccount.id)-\(email.id)")
            } else {
                emptyReader
            }
        }
        .background(GmailPalette.surface)
        .clipShape(RoundedRectangle(cornerRadius: 16, style: .continuous))
        .overlay(
            RoundedRectangle(cornerRadius: 16, style: .continuous)
                .stroke(GmailPalette.border, lineWidth: 1)
        )
    }

    private var emptyReader: some View {
        VStack(spacing: 16) {
            Image(systemName: "envelope.open.fill")
                .symbolRenderingMode(.hierarchical)
                .font(.system(size: 44))
                .foregroundStyle(GmailPalette.accent)
                .frame(width: 92, height: 92)
                .background(GmailPalette.selectedRow, in: Circle())
                .accessibilityHidden(true)
            Text("No message selected")
                .font(.system(size: 17, weight: .semibold))
                .foregroundStyle(GmailPalette.ink)

            VStack(spacing: 4) {
                shortcut("New Message", symbol: "square.and.pencil", keys: "⌘N") {
                    if let id = activeAccountId {
                        openWindow(id: "compose", value: Draft(accountId: id, loginAccountId: account.id))
                    }
                }
                .disabled(activeAccountId == nil)
                shortcut("Search in mail", symbol: "magnifyingglass", keys: "⌘F") {
                    searchFocused = true
                }
            }
            .frame(width: 208)
        }
        .frame(maxWidth: .infinity, maxHeight: .infinity)
    }

    private func shortcut(_ title: LocalizedStringKey, symbol: String, keys: String,
                          action: @escaping () -> Void) -> some View {
        Button(action: action) {
            HStack(spacing: 9) {
                Image(systemName: symbol).frame(width: 16)
                Text(title)
                Spacer()
                Text(verbatim: keys)
                    .font(.system(size: 11, weight: .medium))
                    .frame(width: 32, height: 21)
                    .background(GmailPalette.chipFill, in: RoundedRectangle(cornerRadius: 5))
            }
            .font(.system(size: 13))
            .foregroundStyle(GmailPalette.secondaryText)
            .padding(.vertical, 4)
            .contentShape(Rectangle())
        }
        .buttonStyle(.plain)
    }
}

/// Limit the list on small windows without overwriting the preferred width.
private struct MailPanes<ListContent: View, Reader: View>: View {
    @ViewBuilder let list: ListContent
    @ViewBuilder let reader: Reader
    private static var defaultWidth: Double { 356 }
    @AppStorage("mail.listWidth") private var preferredWidth = Self.defaultWidth
    @GestureState private var offset: CGFloat = 0
    @State private var hovering = false

    var body: some View {
        GeometryReader { bounds in
            let range = 280.0...max(280, min(520, bounds.size.width - 410))
            let start = range.clamp(preferredWidth)
            let width = range.clamp(start + offset)
            HStack(spacing: 0) {
                list.frame(width: width)
                reader.frame(maxWidth: .infinity, maxHeight: .infinity)
            }
            .overlay(alignment: .leading) {
                let active = hovering || offset != 0
                Rectangle()
                    .fill(active ? GmailPalette.accent : GmailPalette.border)
                    .frame(width: active ? 2 : 1)
                    .frame(width: 8)
                    .contentShape(Rectangle())
                    .pointerStyle(.columnResize)
                    .onHover { hovering = $0 }
                    .gesture(DragGesture(minimumDistance: 1, coordinateSpace: .global)
                        .updating($offset) { drag, state, _ in state = drag.translation.width }
                        .onEnded { drag in
                            preferredWidth = range.clamp(start + drag.translation.width)
                        })
                    .onTapGesture(count: 2) { preferredWidth = Self.defaultWidth }
                    .accessibilityElement()
                    .accessibilityLabel("Message list width")
                    .help("Drag to resize the message list. Double-click to reset.")
                    .accessibilityIdentifier("listDivider")
                    .accessibilityValue(Text(width, format: .number.precision(.fractionLength(0))))
                    .accessibilityAdjustableAction { direction in
                        preferredWidth = range.clamp(width + (direction == .increment ? 20 : -20))
                    }
                    .offset(x: width - 4)
            }
        }
    }
}

private extension ClosedRange where Bound == CGFloat {
    func clamp(_ value: CGFloat) -> CGFloat { Swift.min(Swift.max(value, lowerBound), upperBound) }
}

// MARK: - Mailbox controls

struct PrimaryMailButtonStyle: ButtonStyle {
    @Environment(\.isEnabled) private var isEnabled

    func makeBody(configuration: ButtonStyleConfiguration) -> some View {
        configuration.label
            .foregroundStyle(isEnabled ? GmailPalette.accentButtonText : GmailPalette.activePillText)
            .padding(.horizontal, 14)
            .frame(maxWidth: .infinity, minHeight: 38)
            .background(isEnabled ? GmailPalette.accent : GmailPalette.activePill, in: RoundedRectangle(cornerRadius: 10))
            .opacity(configuration.isPressed ? 0.75 : 1)
            .contentShape(Rectangle())
    }
}

private struct MailboxButton: View {
    let title: String
    let icon: String
    let unreadCount: Int
    let isSelected: Bool
    let identifier: String
    let action: () -> Void
    @State private var hovering = false

    var body: some View {
        Button(action: action) {
            HStack(spacing: 10) {
                Image(systemName: icon)
                    .font(.system(size: 14, weight: isSelected ? .semibold : .regular))
                    .foregroundStyle(isSelected ? GmailPalette.accent : GmailPalette.secondaryText)
                    .frame(width: 18)
                Text(title)
                    .font(.system(size: 13, weight: isSelected || unreadCount > 0 ? .semibold : .regular))
                    .lineLimit(1)
                Spacer(minLength: 2)
                if unreadCount > 0 {
                    Text(unreadCount, format: .number)
                        .font(.system(size: 11, weight: .semibold))
                        .monospacedDigit()
                        .lineLimit(1)
                        .fixedSize()
                        .foregroundStyle(isSelected ? GmailPalette.accentButtonText : GmailPalette.secondaryText)
                        .padding(.horizontal, 6)
                        .frame(minWidth: 20, minHeight: 18)
                        .background(isSelected ? GmailPalette.accent : GmailPalette.border.opacity(0.7), in: Capsule())
                }
            }
            .foregroundStyle(isSelected ? GmailPalette.activePillText : GmailPalette.ink)
            .padding(.horizontal, 10)
            .frame(height: 33)
            .background(isSelected ? GmailPalette.activePill : (hovering ? GmailPalette.surfaceHover : .clear),
                        in: RoundedRectangle(cornerRadius: 9))
            .contentShape(Rectangle())
        }
        .buttonStyle(.plain)
        .onHover { hovering = $0 }
        .accessibilityAddTraits(isSelected ? .isSelected : [])
        .accessibilityIdentifier(identifier)
    }

    static func iconName(_ role: String?, filled: Bool) -> String {
        switch role {
        case "inbox": filled ? "tray.fill" : "tray"
        case "drafts": filled ? "doc.fill" : "doc"
        case "sent": filled ? "paperplane.fill" : "paperplane"
        case "archive": filled ? "archivebox.fill" : "archivebox"
        case "junk": filled ? "xmark.bin.fill" : "xmark.bin"
        case "trash": filled ? "trash.fill" : "trash"
        case "scheduled": "calendar.badge.clock"
        case "snoozed": filled ? "alarm.fill" : "alarm"
        default: filled ? "folder.fill" : "folder"
        }
    }
}

// MARK: - Account popover

private struct AccountPopover: View {
    let account: Account
    let accounts: [Account]
    let groups: [MailboxGroup]
    let activeAccountId: String?
    let onSelectLoginAccount: (Account) -> Void
    let onSelectMailboxGroup: (MailboxGroup) -> Void
    let onAddAccount: () -> Void
    let onOpenSettings: () -> Void
    let onSignOut: () -> Void

    var body: some View {
        let otherAccounts = accounts.filter { $0.id != account.id }
        VStack(alignment: .leading, spacing: 10) {
            // Active profile card
            HStack(spacing: 12) {
                SenderAvatar(name: account.user.displayName ?? "", email: account.user.email, size: 42)
                VStack(alignment: .leading, spacing: 2) {
                    Text((account.user.displayName?.isEmpty == false ? account.user.displayName : nil) ?? account.user.email)
                        .font(.system(size: 14, weight: .semibold))
                        .foregroundStyle(GmailPalette.ink)
                        .lineLimit(1)
                    Text(account.user.email)
                        .font(.system(size: 12))
                        .foregroundStyle(GmailPalette.secondaryText)
                        .lineLimit(1)
                    Text(account.server.host() ?? account.server.absoluteString)
                        .font(.system(size: 11))
                        .foregroundStyle(GmailPalette.secondaryText.opacity(0.85))
                        .lineLimit(1)
                }
                Spacer(minLength: 4)
                Image(systemName: "checkmark")
                    .font(.system(size: 12, weight: .semibold))
                    .foregroundStyle(GmailPalette.accent)
            }
            .padding(12)
            .background(
                RoundedRectangle(cornerRadius: 12, style: .continuous)
                    .fill(GmailPalette.surfaceSubtle)
            )

            // Other signed-in accounts switcher
            if !otherAccounts.isEmpty {
                VStack(alignment: .leading, spacing: 4) {
                    Text("Accounts")
                        .font(.system(size: 11, weight: .semibold))
                        .foregroundStyle(GmailPalette.secondaryText)
                        .padding(.horizontal, 6)
                    ForEach(otherAccounts) { acct in
                        Button {
                            onSelectLoginAccount(acct)
                        } label: {
                            HStack(spacing: 10) {
                                SenderAvatar(name: acct.user.displayName ?? "", email: acct.user.email, size: 28)
                                VStack(alignment: .leading, spacing: 1) {
                                    Text((acct.user.displayName?.isEmpty == false ? acct.user.displayName : nil) ?? acct.user.email)
                                        .font(.system(size: 12.5, weight: .medium))
                                        .foregroundStyle(GmailPalette.ink)
                                        .lineLimit(1)
                                    Text(acct.user.email)
                                        .font(.system(size: 11))
                                        .foregroundStyle(GmailPalette.secondaryText)
                                        .lineLimit(1)
                                }
                                Spacer(minLength: 4)
                                AccountUnreadCount(account: acct) { unread in
                                    if unread > 0 {
                                        Text(unread, format: .number)
                                            .font(.system(size: 11, weight: .semibold))
                                            .foregroundStyle(GmailPalette.activePillText)
                                            .padding(.horizontal, 7)
                                            .padding(.vertical, 2)
                                            .background(GmailPalette.activePill, in: Capsule())
                                            .accessibilityLabel(Text("\(unread) unread"))
                                    } else {
                                        Text(acct.server.host() ?? "")
                                            .font(.system(size: 10.5))
                                            .foregroundStyle(GmailPalette.secondaryText.opacity(0.8))
                                            .lineLimit(1)
                                    }
                                }
                            }
                            .padding(.horizontal, 8)
                            .padding(.vertical, 6)
                            .background(
                                RoundedRectangle(cornerRadius: 8, style: .continuous)
                                    .fill(GmailPalette.surfaceSubtle.opacity(0.55))
                            )
                            .contentShape(Rectangle())
                        }
                        .buttonStyle(.plain)
                    }
                }
            }

            if groups.count > 1 {
                VStack(alignment: .leading, spacing: 4) {
                    Text("Mailboxes")
                        .font(.system(size: 11, weight: .semibold))
                        .foregroundStyle(GmailPalette.secondaryText)
                        .padding(.horizontal, 6)
                    ForEach(groups, id: \.accountId) { group in
                        let unread = group.mailboxes.first(where: { $0.role == "inbox" })?.unreadEmails ?? 0
                        Button {
                            onSelectMailboxGroup(group)
                        } label: {
                            HStack(spacing: 10) {
                                SenderAvatar(name: group.name, email: group.name, size: 26)
                                Text(group.name)
                                    .font(.system(size: 13, weight: group.accountId == activeAccountId ? .semibold : .regular))
                                    .foregroundStyle(GmailPalette.ink)
                                    .lineLimit(1)
                                Spacer()
                                if unread > 0 {
                                    Text("\(unread)")
                                        .font(.system(size: 11, weight: .semibold))
                                        .foregroundStyle(GmailPalette.secondaryText)
                                }
                                if group.accountId == activeAccountId {
                                    Image(systemName: "checkmark")
                                        .font(.system(size: 11, weight: .semibold))
                                        .foregroundStyle(GmailPalette.accent)
                                }
                            }
                            .padding(.horizontal, 8)
                            .padding(.vertical, 6)
                            .background(
                                RoundedRectangle(cornerRadius: 8, style: .continuous)
                                    .fill(group.accountId == activeAccountId ? GmailPalette.activePill.opacity(0.4) : .clear)
                            )
                            .contentShape(Rectangle())
                        }
                        .buttonStyle(.plain)
                    }
                }
            }

            Button {
                onAddAccount()
            } label: {
                HStack(spacing: 10) {
                    Image(systemName: "person.badge.plus")
                        .font(.system(size: 13))
                        .foregroundStyle(GmailPalette.accent)
                    Text("Add another account")
                        .font(.system(size: 13, weight: .medium))
                        .foregroundStyle(GmailPalette.ink)
                    Spacer()
                    Text("⇧⌘A")
                        .font(.system(size: 11))
                        .foregroundStyle(GmailPalette.secondaryText)
                }
                .padding(.horizontal, 10)
                .padding(.vertical, 8)
                .background(
                    RoundedRectangle(cornerRadius: 10, style: .continuous)
                        .fill(GmailPalette.surfaceSubtle)
                )
                .contentShape(Rectangle())
            }
            .buttonStyle(.plain)
            .accessibilityIdentifier("addAccount")

            Divider()

            VStack(spacing: 2) {
                Button {
                    onOpenSettings()
                } label: {
                    HStack(spacing: 10) {
                        Image(systemName: "gearshape")
                            .font(.system(size: 13))
                            .foregroundStyle(GmailPalette.secondaryText)
                        Text("Settings")
                            .font(.system(size: 13, weight: .medium))
                            .foregroundStyle(GmailPalette.ink)
                        Spacer()
                        Text("⌘,")
                            .font(.system(size: 11))
                            .foregroundStyle(GmailPalette.secondaryText)
                    }
                    .padding(.horizontal, 8)
                    .padding(.vertical, 6)
                    .contentShape(Rectangle())
                }
                .buttonStyle(.plain)

                Button {
                    onSignOut()
                } label: {
                    HStack(spacing: 10) {
                        Image(systemName: "rectangle.portrait.and.arrow.right")
                            .font(.system(size: 13))
                            .foregroundStyle(GmailPalette.secondaryText)
                        Text("Sign Out")
                            .font(.system(size: 13, weight: .medium))
                            .foregroundStyle(GmailPalette.ink)
                        Spacer()
                    }
                    .padding(.horizontal, 8)
                    .padding(.vertical, 6)
                    .contentShape(Rectangle())
                }
                .buttonStyle(.plain)
            }
        }
        .padding(14)
        .frame(width: 304)
        .background(GmailPalette.surface)
    }
}

// MARK: - Message List

private struct MessageListHeader: View {
    let title: String
    let count: Int
    @Binding var unreadOnly: Bool

    var body: some View {
        HStack(spacing: 8) {
            Text(title)
                .font(.system(size: 16, weight: .semibold))
                .foregroundStyle(GmailPalette.ink)
                .lineLimit(1)
            if count > 0 {
                Text(count, format: .number)
                    .font(.system(size: 11.5, weight: .medium))
                    .monospacedDigit()
                    .foregroundStyle(GmailPalette.secondaryText)
                    .padding(.horizontal, 7)
                    .frame(height: 20)
                    .background(GmailPalette.chipFill, in: Capsule())
                    .fixedSize()
            }
            Spacer(minLength: 0)
            Button {
                unreadOnly.toggle()
            } label: {
                HStack(spacing: 5) {
                    Image(systemName: unreadOnly ? "line.3.horizontal.decrease.circle.fill" : "line.3.horizontal.decrease.circle")
                        .font(.system(size: 14, weight: .medium))
                    Text("Unread")
                        .font(.system(size: 12, weight: .medium))
                }
                .foregroundStyle(unreadOnly ? GmailPalette.activePillText : GmailPalette.secondaryText)
                .padding(.horizontal, 8)
                .frame(height: 27)
                .background(unreadOnly ? GmailPalette.activePill : GmailPalette.surfaceSubtle, in: RoundedRectangle(cornerRadius: 8))
                .contentShape(Rectangle())
            }
            .fixedSize()
            .buttonStyle(.plain)
            .help(unreadOnly ? "Show all messages" : "Unread only")
            .accessibilityAddTraits(unreadOnly ? .isSelected : [])
            .accessibilityIdentifier("unreadOnly")
        }
        .padding(.leading, 16)
        .padding(.trailing, 12)
        .frame(height: 48)
        .overlay(alignment: .bottom) { GmailPalette.border.frame(height: 1) }
    }
}

struct MessageList: View {
    let account: Account
    let mailbox: Mailbox
    var accountMailboxes: [Mailbox] = []
    let searchText: String
    @Binding var unreadOnly: Bool
    @Binding var selection: String?
    var onSearchSender: ((String) -> Void)? = nil
    @Environment(AccountModel.self) var model
    @Environment(\.openWindow) var openWindow
    @State var emails: [Email] = []
    @State var limit = 200

    private var filteredEmails: [Email] {
        let q = searchText.trimmingCharacters(in: .whitespacesAndNewlines).lowercased()
        if q.isEmpty && !unreadOnly { return emails }
        return emails.filter { e in
            if unreadOnly && !e.isUnread { return false }
            if q.isEmpty { return true }
            return (e.fromName?.lowercased().contains(q) == true)
                || (e.fromEmail?.lowercased().contains(q) == true)
                || e.subject.lowercased().contains(q)
                || e.preview.lowercased().contains(q)
        }
    }

    var body: some View {
        let items = filteredEmails
        VStack(spacing: 0) {
            let count = searchText.isEmpty && !unreadOnly ? mailbox.totalEmails : items.count
            MessageListHeader(title: MailboxStyle.name(mailbox), count: count, unreadOnly: $unreadOnly)

            // Message rows
            ScrollView {
                LazyVStack(spacing: 0) {
                    ForEach(items) { e in
                        DesktopMessageRow(
                            email: e,
                            isSelected: selection == e.id,
                            onSelect: { selection = e.id },
                            onToggleRead: { act { try await account.sync.setUnread(e, !e.isUnread) } },
                            onToggleFlag: { act { try await account.sync.setFlagged(e, !e.isFlagged) } },
                            onTrash: { trash(e) }
                        )
                        .contextMenu { menu(e) }
                        .onAppear {
                            if e.id == emails.last?.id, emails.count >= limit { limit += 200 }
                        }
                    }
                }
            }
            .overlay {
                if items.isEmpty {
                    if model.syncing && emails.isEmpty {
                        ProgressView()
                    } else {
                        ContentUnavailableView(
                            searchText.isEmpty && !unreadOnly ? "No mail" : "No matches",
                            systemImage: searchText.isEmpty && !unreadOnly ? "tray" : "magnifyingglass"
                        )
                    }
                }
            }
        }
        .environment(\.avatarLoader, account.avatars)
        .onDeleteCommand {
            if let e = emails.first(where: { $0.id == selection }) { trash(e) }
        }
        .task(id: "\(mailbox.id)-\(limit)") {
            let request = Store.emailRequest(mailbox: mailbox.id, limit: limit)
            do {
                for try await list in ValueObservation.tracking({ try request.fetchAll($0) }).values(in: account.store.db) {
                    emails = list
                }
            } catch {}
        }
    }

    @ViewBuilder func menu(_ e: Email) -> some View {
        let archiveBox = accountMailboxes.first(where: { $0.role == "archive" })
        let junkBox = accountMailboxes.first(where: { $0.role == "junk" })
        let inboxBox = accountMailboxes.first(where: { $0.role == "inbox" })
        let trashBox = accountMailboxes.first(where: { $0.role == "trash" })
        let inJunk = junkBox.map { e.mailboxIds.contains($0.id) } ?? false
        let inTrash = trashBox.map { e.mailboxIds.contains($0.id) } ?? false
        let moveTargets = accountMailboxes.filter { m in
            m.role != "drafts" && m.role != "sent" && !e.mailboxIds.contains(m.id)
        }

        Button {
            openWindow(id: "compose", value: Draft(accountId: e.accountId, loginAccountId: account.id, replyTo: e.id))
        } label: {
            Label("Reply", systemImage: "arrowshape.turn.up.left")
        }
        if Reply.hasOthers(e, mine: (try? account.store.myAddresses()) ?? []) {
            Button {
                openWindow(id: "compose", value: Draft(accountId: e.accountId, loginAccountId: account.id, replyTo: e.id, replyAll: true))
            } label: {
                Label("Reply All", systemImage: "arrowshape.turn.up.left.2")
            }
        }
        Button {
            openWindow(id: "compose", value: Draft(accountId: e.accountId, loginAccountId: account.id, forward: e.id))
        } label: {
            Label("Forward", systemImage: "arrowshape.turn.up.right")
        }

        Divider()

        Button {
            act { try await account.sync.setUnread(e, !e.isUnread) }
        } label: {
            Label(e.isUnread ? "Mark as Read" : "Mark as Unread", systemImage: e.isUnread ? "envelope.open" : "envelope.badge")
        }

        Button {
            act { try await account.sync.setFlagged(e, !e.isFlagged) }
        } label: {
            Label(e.isFlagged ? "Unflag" : "Flag", systemImage: e.isFlagged ? "star.slash" : "star")
        }

        Divider()

        if let archiveBox, !e.mailboxIds.contains(archiveBox.id) {
            Button {
                move(e, to: archiveBox.id)
            } label: {
                Label("Archive", systemImage: "archivebox")
            }
        }

        if !moveTargets.isEmpty {
            Menu {
                ForEach(moveTargets) { target in
                    Button {
                        move(e, to: target.id)
                    } label: {
                        Label(MailboxStyle.name(target), systemImage: MailboxStyle.icon(target.role))
                    }
                }
            } label: {
                Label("Move to", systemImage: "folder")
            }
        }

        if let junkBox {
            if inJunk, let inboxBox {
                Button {
                    move(e, to: inboxBox.id)
                } label: {
                    Label("Not spam", systemImage: "tray")
                }
            } else if !inJunk {
                Button {
                    move(e, to: junkBox.id)
                } label: {
                    Label("Report spam", systemImage: "xmark.bin")
                }
            }
        }

        if let sender = e.fromEmail, !sender.isEmpty {
            Divider()
            if let onSearchSender {
                Button {
                    onSearchSender(sender)
                } label: {
                    Label("Find emails from sender", systemImage: "magnifyingglass")
                }
            }
            Button {
                copyToPasteboard(sender)
            } label: {
                Label("Copy sender address", systemImage: "doc.on.doc")
            }
        }

        if !e.subject.isEmpty {
            Button {
                copyToPasteboard(e.subject)
            } label: {
                Label("Copy subject", systemImage: "doc.on.doc")
            }
        }

        Divider()

        Button(role: .destructive) {
            trash(e)
        } label: {
            Label(inTrash ? "Delete for good" : "Move to Trash", systemImage: "trash")
        }
    }

    func move(_ e: Email, to targetId: String) {
        if selection == e.id, targetId != mailbox.id { selection = nil }
        act { try await account.sync.move(e, to: targetId) }
    }

    func copyToPasteboard(_ text: String) {
        NSPasteboard.general.clearContents()
        NSPasteboard.general.setString(text, forType: .string)
    }

    func trash(_ e: Email) {
        if selection == e.id { selection = nil }
        act { try await account.sync.trash(e) }
    }

    func act(_ f: @escaping @MainActor () async throws -> Void) {
        Task { do { try await f() } catch { model.handle(error) } }
    }
}

// MARK: - Unified All Inboxes List (Across All Signed-In Accounts & Mailboxes)

private struct UnifiedInboxItem: Identifiable {
    let id: String
    let account: Account
    let email: Email
    let accountLabel: String
    let accountMailboxes: [Mailbox]
}

private struct AllInboxesMessageList: View {
    let accounts: [Account]
    let searchText: String
    @Binding var unreadOnly: Bool
    @Binding var selectedAccountID: String?
    @Binding var selectedEmailID: String?
    @Binding var selectedLabel: String?
    var onSearchSender: ((String) -> Void)? = nil
    @Environment(AccountModel.self) var model
    @Environment(\.openWindow) var openWindow
    @State private var emailsByAccount: [String: [Email]] = [:]
    @State private var groupsByAccount: [String: [MailboxGroup]] = [:]
    @State private var limit = 200

    private var mergedItems: [UnifiedInboxItem] {
        var out: [UnifiedInboxItem] = []
        let q = searchText.trimmingCharacters(in: .whitespacesAndNewlines).lowercased()
        for acct in accounts {
            let groups = groupsByAccount[acct.id] ?? []
            let groupByJmapId = Dictionary(uniqueKeysWithValues: groups.map { ($0.accountId, $0) })
            for e in emailsByAccount[acct.id] ?? [] {
                if unreadOnly && !e.isUnread { continue }
                let group = groupByJmapId[e.accountId]
                let label = (group?.name.isEmpty == false ? group?.name : nil) ?? acct.user.email
                if !q.isEmpty {
                    let matches = (e.fromName?.lowercased().contains(q) == true)
                        || (e.fromEmail?.lowercased().contains(q) == true)
                        || e.subject.lowercased().contains(q)
                        || e.preview.lowercased().contains(q)
                        || label.lowercased().contains(q)
                    if !matches { continue }
                }
                out.append(UnifiedInboxItem(
                    id: "\(acct.id)::\(e.id)",
                    account: acct,
                    email: e,
                    accountLabel: label,
                    accountMailboxes: group?.mailboxes ?? []
                ))
            }
        }
        return out.sorted { $0.email.receivedAt > $1.email.receivedAt }
    }

    var body: some View {
        let items = mergedItems
        VStack(spacing: 0) {
            MessageListHeader(title: String(localized: "All Inboxes"), count: items.count, unreadOnly: $unreadOnly)

            ScrollView {
                LazyVStack(spacing: 0) {
                    ForEach(items) { item in
                        let isSelected = selectedAccountID == item.account.id && selectedEmailID == item.email.id
                        DesktopMessageRow(
                            email: item.email,
                            accountBadge: item.accountLabel,
                            isSelected: isSelected,
                            onSelect: {
                                selectedAccountID = item.account.id
                                selectedEmailID = item.email.id
                                selectedLabel = item.accountLabel
                            },
                            onToggleRead: { act(item.account) { try await item.account.sync.setUnread(item.email, !item.email.isUnread) } },
                            onToggleFlag: { act(item.account) { try await item.account.sync.setFlagged(item.email, !item.email.isFlagged) } },
                            onTrash: { trash(item) }
                        )
                        .environment(\.avatarLoader, item.account.avatars)
                        .contextMenu { menu(item) }
                        .onAppear {
                            if item.id == items.last?.id, items.count >= limit { limit += 200 }
                        }
                    }
                }
            }
            .overlay {
                if items.isEmpty {
                    if model.syncing && emailsByAccount.values.allSatisfy(\.isEmpty) {
                        ProgressView()
                    } else {
                        ContentUnavailableView(
                            searchText.isEmpty && !unreadOnly ? "No mail" : "No matches",
                            systemImage: searchText.isEmpty && !unreadOnly ? "tray" : "magnifyingglass"
                        )
                    }
                }
            }
        }
        .onDeleteCommand {
            if let item = items.first(where: { $0.account.id == selectedAccountID && $0.email.id == selectedEmailID }) {
                trash(item)
            }
        }
        .task(id: "\(accounts.map(\.id).joined(separator: ","))-\(limit)") {
            let currentLimit = limit
            let targets = accounts.map { (id: $0.id, db: $0.store.db, stream: MailboxGroup.observe($0)) }
            emailsByAccount = [:]
            groupsByAccount = [:]
            await withTaskGroup(of: Void.self) { group in
                for target in targets {
                    let acctId = target.id
                    let db = target.db
                    let stream = target.stream
                    group.addTask {
                        let req = Store.allInboxEmailsRequest(limit: currentLimit)
                        do {
                            for try await list in ValueObservation.tracking({ try req.fetchAll($0) }).values(in: db) {
                                await MainActor.run {
                                    emailsByAccount[acctId] = list
                                }
                            }
                        } catch {}
                    }
                    group.addTask {
                        do {
                            for try await all in stream {
                                await MainActor.run {
                                    groupsByAccount[acctId] = all
                                }
                            }
                        } catch {}
                    }
                }
            }
        }
    }

    @ViewBuilder func menu(_ item: UnifiedInboxItem) -> some View {
        let e = item.email
        let acct = item.account
        let boxes = item.accountMailboxes
        let archiveBox = boxes.first(where: { $0.role == "archive" })
        let junkBox = boxes.first(where: { $0.role == "junk" })
        let moveTargets = boxes.filter { m in
            m.role != "drafts" && m.role != "sent" && !e.mailboxIds.contains(m.id)
        }

        Button {
            openWindow(id: "compose", value: Draft(accountId: e.accountId, loginAccountId: acct.id, replyTo: e.id))
        } label: {
            Label("Reply", systemImage: "arrowshape.turn.up.left")
        }
        if Reply.hasOthers(e, mine: (try? acct.store.myAddresses()) ?? []) {
            Button {
                openWindow(id: "compose", value: Draft(accountId: e.accountId, loginAccountId: acct.id, replyTo: e.id, replyAll: true))
            } label: {
                Label("Reply All", systemImage: "arrowshape.turn.up.left.2")
            }
        }
        Button {
            openWindow(id: "compose", value: Draft(accountId: e.accountId, loginAccountId: acct.id, forward: e.id))
        } label: {
            Label("Forward", systemImage: "arrowshape.turn.up.right")
        }

        Divider()

        Button {
            act(acct) { try await acct.sync.setUnread(e, !e.isUnread) }
        } label: {
            Label(e.isUnread ? "Mark as Read" : "Mark as Unread", systemImage: e.isUnread ? "envelope.open" : "envelope.badge")
        }

        Button {
            act(acct) { try await acct.sync.setFlagged(e, !e.isFlagged) }
        } label: {
            Label(e.isFlagged ? "Unflag" : "Flag", systemImage: e.isFlagged ? "star.slash" : "star")
        }

        Divider()

        if let archiveBox, !e.mailboxIds.contains(archiveBox.id) {
            Button {
                move(item, to: archiveBox.id)
            } label: {
                Label("Archive", systemImage: "archivebox")
            }
        }

        if !moveTargets.isEmpty {
            Menu {
                ForEach(moveTargets) { target in
                    Button {
                        move(item, to: target.id)
                    } label: {
                        Label(MailboxStyle.name(target), systemImage: MailboxStyle.icon(target.role))
                    }
                }
            } label: {
                Label("Move to", systemImage: "folder")
            }
        }

        if let junkBox {
            Button {
                move(item, to: junkBox.id)
            } label: {
                Label("Report spam", systemImage: "xmark.bin")
            }
        }

        if let sender = e.fromEmail, !sender.isEmpty {
            Divider()
            if let onSearchSender {
                Button {
                    onSearchSender(sender)
                } label: {
                    Label("Find emails from sender", systemImage: "magnifyingglass")
                }
            }
            Button {
                copyToPasteboard(sender)
            } label: {
                Label("Copy sender address", systemImage: "doc.on.doc")
            }
        }

        if !e.subject.isEmpty {
            Button {
                copyToPasteboard(e.subject)
            } label: {
                Label("Copy subject", systemImage: "doc.on.doc")
            }
        }

        Divider()

        Button(role: .destructive) {
            trash(item)
        } label: {
            Label("Move to Trash", systemImage: "trash")
        }
    }

    func move(_ item: UnifiedInboxItem, to targetId: String) {
        if selectedAccountID == item.account.id && selectedEmailID == item.email.id {
            selectedEmailID = nil
        }
        act(item.account) { try await item.account.sync.move(item.email, to: targetId) }
    }

    func trash(_ item: UnifiedInboxItem) {
        if selectedAccountID == item.account.id && selectedEmailID == item.email.id {
            selectedEmailID = nil
        }
        act(item.account) { try await item.account.sync.trash(item.email) }
    }

    func copyToPasteboard(_ text: String) {
        NSPasteboard.general.clearContents()
        NSPasteboard.general.setString(text, forType: .string)
    }

    func act(_ acct: Account, _ f: @escaping @MainActor () async throws -> Void) {
        Task { do { try await f() } catch { model.handle(error, for: acct) } }
    }
}

private struct DesktopMessageRow: View {
    private static let lineHeight: CGFloat = 18

    let email: Email
    var accountBadge: String? = nil
    let isSelected: Bool
    let onSelect: () -> Void
    let onToggleRead: () -> Void
    let onToggleFlag: () -> Void
    let onTrash: () -> Void
    @State private var hovering = false

    var body: some View {
        HStack(alignment: .top, spacing: 11) {
            SenderAvatar(name: email.fromName ?? "", email: email.fromEmail ?? "", size: 34, picture: email.avatar)
                .overlay(alignment: .topLeading) {
                    if email.isUnread {
                        Circle()
                            .fill(GmailPalette.accent)
                            .frame(width: 8, height: 8)
                            .overlay(Circle().stroke(GmailPalette.surface, lineWidth: 1.5))
                            .accessibilityLabel("Unread")
                    }
                }
                .padding(.top, 2)

            VStack(alignment: .leading, spacing: 3) {
                HStack(spacing: 6) {
                    Text(email.from?.display ?? String(localized: "(no sender)"))
                        .font(.system(size: 13.5, weight: email.isUnread ? .bold : .medium))
                        .foregroundStyle(GmailPalette.ink)
                        .lineLimit(1)
                    Spacer(minLength: 0)
                    ZStack(alignment: .trailing) {
                        HStack(spacing: 6) {
                            if email.isAnswered {
                                Image(systemName: "arrowshape.turn.up.left.fill")
                                    .font(.system(size: 10))
                                    .foregroundStyle(GmailPalette.secondaryText)
                                    .help("Replied")
                                    .accessibilityLabel("Replied")
                            }
                            if email.hasAttachment {
                                Image(systemName: "paperclip")
                                    .font(.system(size: 11))
                                    .foregroundStyle(GmailPalette.secondaryText)
                            }
                            Text(email.receivedAt, format: MessageRow.dateStyle(email.receivedAt))
                                .font(.system(size: 11.5, weight: email.isUnread ? .medium : .regular))
                                .monospacedDigit()
                                .foregroundStyle(email.isUnread ? GmailPalette.accent : GmailPalette.secondaryText)
                                .fixedSize()
                        }
                        .opacity(hovering ? 0 : 1)
                        .accessibilityHidden(hovering)

                        HStack(spacing: 1) {
                            rowActionIcon(email.isUnread ? "envelope.open" : "envelope.badge",
                                          help: email.isUnread ? "Mark as Read" : "Mark as Unread", action: onToggleRead)
                            rowActionIcon(email.isFlagged ? "star.fill" : "star",
                                          tint: email.isFlagged ? GmailPalette.star : nil,
                                          help: email.isFlagged ? "Unflag" : "Flag", action: onToggleFlag)
                            rowActionIcon("trash", tint: GmailPalette.danger, help: "Move to Trash", action: onTrash)
                        }
                        .opacity(hovering ? 1 : 0)
                        .allowsHitTesting(hovering)
                        .accessibilityHidden(!hovering)
                    }
                    .fixedSize()
                }
                .frame(height: Self.lineHeight)

                HStack(spacing: 6) {
                    Text(email.subject.isEmpty ? String(localized: "(no subject)") : email.subject)
                        .font(.system(size: 13, weight: email.isUnread ? .semibold : .regular))
                        .foregroundStyle(GmailPalette.ink)
                        .lineLimit(1)
                        .frame(maxWidth: .infinity, alignment: .leading)
                    if email.isFlagged {
                        Image(systemName: "star.fill")
                            .font(.system(size: 11.5))
                            .foregroundStyle(GmailPalette.star)
                            .opacity(hovering ? 0 : 1)
                            .accessibilityHidden(hovering)
                            .accessibilityLabel("Flag")
                    }
                }
                .frame(height: Self.lineHeight)

                // Keep the snippet's space even while it is empty or syncing.
                Text(email.preview)
                    .font(.system(size: 12.5))
                    .foregroundStyle(GmailPalette.secondaryText)
                    .lineLimit(1)
                    .frame(height: Self.lineHeight)

                if let accountBadge, !accountBadge.isEmpty {
                    Text(accountBadge)
                        .font(.system(size: 10.5, weight: .medium))
                        .foregroundStyle(GmailPalette.secondaryText)
                        .lineLimit(1)
                        .truncationMode(.middle)
                        .padding(.horizontal, 7)
                        .padding(.vertical, 2)
                        .background(GmailPalette.chipFill, in: Capsule())
                        .padding(.top, 2)
                        .frame(height: 19)
                }
            }
        }
        .padding(.horizontal, 14)
        .padding(.vertical, 12)
        // Stable bounds also keep LazyVStack's scroll position when a message
        // is selected, marked read, or reveals its hover actions.
        .frame(height: accountBadge?.isEmpty == false ? 106 : 84, alignment: .top)
        .background(isSelected ? GmailPalette.selectedRow : (hovering ? GmailPalette.surfaceSubtle : .clear))
        .overlay(alignment: .leading) {
            if isSelected {
                Capsule().fill(GmailPalette.accent).frame(width: 3).padding(.vertical, 9)
            }
        }
        .overlay(alignment: .bottom) {
            GmailPalette.hairline.frame(height: 1).padding(.leading, 59).padding(.trailing, 14)
        }
        .contentShape(Rectangle())
        .onTapGesture(perform: onSelect)
        .onHover { hovering = $0 }
        .accessibilityElement(children: .combine)
        .accessibilityAddTraits(isSelected ? [.isButton, .isSelected] : .isButton)
        .accessibilityIdentifier("message")
    }

    private func rowActionIcon(_ systemName: String, tint: Color? = nil, help: LocalizedStringKey,
                               action: @escaping () -> Void) -> some View {
        Button(action: action) {
            Image(systemName: systemName)
                .font(.system(size: 12))
                .foregroundStyle(tint ?? GmailPalette.secondaryText)
                .frame(width: 23, height: 23)
        }
        .buttonStyle(GmailIconHoverButtonStyle())
        .accessibilityLabel(Text(help))
        .help(help)
    }
}

// MARK: - Message Reader

struct MessageView: View {
    let account: Account
    let email: Email
    var mailboxName: String? = nil
    @Environment(AccountModel.self) var model
    @Environment(\.openWindow) var openWindow
    @State private var conversation: [Email] = []
    @State private var expanded: Set<String> = []

    var body: some View {
        let e = email
        VStack(spacing: 0) {
            HStack(spacing: 4) {
                readerToolbarButton(
                    systemName: "arrowshape.turn.up.left",
                    help: "Reply",
                    id: "reply"
                ) {
                    openWindow(id: "compose", value: Draft(accountId: e.accountId, loginAccountId: account.id, replyTo: e.id))
                }

                if Reply.hasOthers(e, mine: (try? account.store.myAddresses()) ?? []) {
                    readerToolbarButton(
                        systemName: "arrowshape.turn.up.left.2",
                        help: "Reply All",
                        id: "replyAll"
                    ) {
                        openWindow(id: "compose", value: Draft(accountId: e.accountId, loginAccountId: account.id, replyTo: e.id, replyAll: true))
                    }
                }

                readerToolbarButton(
                    systemName: "arrowshape.turn.up.right",
                    help: "Forward",
                    id: "forward"
                ) {
                    openWindow(id: "compose", value: Draft(accountId: e.accountId, loginAccountId: account.id, forward: e.id))
                }

                readerToolbarButton(
                    systemName: e.isUnread ? "envelope.open" : "envelope.badge",
                    help: e.isUnread ? "Mark as Read" : "Mark as Unread"
                ) {
                    act { try await account.sync.setUnread(e, !e.isUnread) }
                }

                readerToolbarButton(
                    systemName: e.isFlagged ? "star.fill" : "star",
                    tint: e.isFlagged ? GmailPalette.star : nil,
                    help: e.isFlagged ? "Unflag" : "Flag"
                ) {
                    act { try await account.sync.setFlagged(e, !e.isFlagged) }
                }

                Rectangle()
                    .fill(GmailPalette.border)
                    .frame(width: 1, height: 16)
                    .padding(.horizontal, 4)

                readerToolbarButton(
                    systemName: "trash",
                    tint: GmailPalette.danger,
                    help: "Move to Trash",
                    id: "trash"
                ) {
                    act { try await account.sync.trash(e) }
                }

                Spacer(minLength: 8)

                if let mailboxName {
                    Label(mailboxName, systemImage: "folder")
                        .labelStyle(.titleAndIcon)
                        .font(.system(size: 11.5, weight: .medium))
                        .lineLimit(1)
                        .truncationMode(.middle)
                        .foregroundStyle(GmailPalette.secondaryText)
                        .help(mailboxName)
                }
            }
            .padding(.horizontal, 16)
            .frame(height: 48)
            .overlay(alignment: .bottom) { GmailPalette.border.frame(height: 1) }

            ScrollView {
                VStack(alignment: .leading, spacing: 20) {
                    Text(e.subject.isEmpty ? String(localized: "(no subject)") : e.subject)
                        .font(.system(size: 22, weight: .semibold))
                        .foregroundStyle(GmailPalette.ink)
                        .fixedSize(horizontal: false, vertical: true)
                        .textSelection(.enabled)
                        .accessibilityIdentifier("subject")

                    // The conversation, oldest first, on a rounded card:
                    // replies in Sent show here too. Earlier messages fold
                    // to one line.
                    VStack(alignment: .leading, spacing: 18) {
                        ForEach(Array(messages.enumerated()), id: \.element.id) { i, m in
                            if i > 0 { GmailPalette.hairline.frame(height: 1) }
                            if messages.count == 1 || expanded.contains(m.id) {
                                ConversationMessage(account: account, email: m)
                            } else {
                                FoldedMessage(email: m) {
                                    withAnimation(.easeInOut(duration: 0.16)) { _ = expanded.insert(m.id) }
                                }
                            }
                        }
                    }
                    .padding(22)
                    .frame(maxWidth: .infinity, alignment: .leading)
                    .background(GmailPalette.surface, in: RoundedRectangle(cornerRadius: 22, style: .continuous))
                    .overlay(RoundedRectangle(cornerRadius: 22, style: .continuous).strokeBorder(GmailPalette.hairline, lineWidth: 1))

                    HStack(spacing: 8) {
                        bottomReplyButton("Reply", systemImage: "arrowshape.turn.up.left") {
                            openWindow(id: "compose", value: Draft(accountId: e.accountId, loginAccountId: account.id, replyTo: e.id))
                        }
                        if Reply.hasOthers(e, mine: (try? account.store.myAddresses()) ?? []) {
                            bottomReplyButton("Reply All", systemImage: "arrowshape.turn.up.left.2") {
                                openWindow(id: "compose", value: Draft(accountId: e.accountId, loginAccountId: account.id, replyTo: e.id, replyAll: true))
                            }
                        }
                        bottomReplyButton("Forward", systemImage: "arrowshape.turn.up.right") {
                            openWindow(id: "compose", value: Draft(accountId: e.accountId, loginAccountId: account.id, forward: e.id))
                        }
                    }
                    .padding(.top, 6)
                }
                .padding(.horizontal, 26)
                .padding(.vertical, 24)
                .frame(maxWidth: 860, alignment: .leading)
                .frame(maxWidth: .infinity, alignment: .center)
            }
        }
        .background(GmailPalette.chrome)
        .environment(\.avatarLoader, account.avatars)
        .task(id: email.id) {
            conversation = []
            expanded = [email.id]
            if email.isUnread { act { try await account.sync.setUnread(email, false) } }
            let e = email
            let sync = account.sync
            Task {
                do {
                    try await sync.loadConversation(e)
                } catch {
                    if MessageText.plain(e) == nil { try? await sync.fetchBody(e) }
                }
            }
            // Follows the conversation as mail arrives: a reply sent from
            // here shows once it is in Sent. The newest and unread messages open.
            do {
                for try await list in ValueObservation.tracking({ try Store.conversation($0, of: e) }).values(in: account.store.db) {
                    conversation = list
                    if let last = list.last { expanded.insert(last.id) }
                    for m in list where m.isUnread { expanded.insert(m.id) }
                }
            } catch {}
        }
    }

    /// The messages to show, with the selected one as the list has it now.
    private var messages: [Email] {
        (conversation.isEmpty ? [email] : conversation).map { $0.id == email.id ? email : $0 }
    }

    /// Reply, Reply All or Forward under a message.
    private func bottomReplyButton(_ title: LocalizedStringKey, systemImage: String, action: @escaping () -> Void) -> some View {
        Button(action: action) {
            Label(title, systemImage: systemImage)
                .font(.system(size: 13, weight: .semibold))
                .foregroundStyle(GmailPalette.accentButtonText)
                .padding(.horizontal, 18)
                .frame(height: 36)
                .background(GmailPalette.accent, in: Capsule())
                .shadow(color: .black.opacity(0.12), radius: 4, y: 1)
                .contentShape(Capsule())
        }
        .buttonStyle(.plain)
    }

    private func readerToolbarButton(systemName: String, tint: Color? = nil, help: LocalizedStringKey, id: String? = nil, action: @escaping () -> Void) -> some View {
        Button(action: action) {
            Image(systemName: systemName)
                .font(.system(size: 13.5, weight: .medium))
                .foregroundStyle(tint ?? GmailPalette.secondaryText)
                .frame(width: 30, height: 30)
        }
        .buttonStyle(GmailIconHoverButtonStyle())
        .help(help)
        .accessibilityLabel(Text(help))
        .accessibilityIdentifier(id ?? systemName)
    }

    func act(_ f: @escaping @MainActor () async throws -> Void) {
        Task { do { try await f() } catch { model.handle(error) } }
    }
}

/// One open message of a conversation: who sent it to whom, when, and its body.
private struct ConversationMessage: View {
    let account: Account
    let email: Email
    @Environment(AccountModel.self) var model
    @Environment(\.openWindow) var openWindow
    @State private var showDetails = false

    var body: some View {
        let e = email
        VStack(alignment: .leading, spacing: 20) {
            VStack(alignment: .leading, spacing: 12) {
                HStack(alignment: .top, spacing: 11) {
                    SenderAvatar(name: e.fromName ?? "", email: e.fromEmail ?? "", size: 38, picture: e.avatar)
                    VStack(alignment: .leading, spacing: 4) {
                        ViewThatFits(in: .horizontal) {
                            HStack(alignment: .firstTextBaseline, spacing: 6) { sender }
                            VStack(alignment: .leading, spacing: 3) { sender }
                        }
                        .lineLimit(1)
                        .truncationMode(.middle)
                        .textSelection(.enabled)

                        Button {
                            withAnimation(.easeInOut(duration: 0.16)) { showDetails.toggle() }
                        } label: {
                            HStack(spacing: 4) {
                                Text(e.to.isEmpty
                                     ? String(localized: "to me")
                                     : String(localized: "To \(e.to.map(\.display).formatted(.list(type: .and)))"))
                                    .font(.system(size: 12))
                                    .foregroundStyle(GmailPalette.secondaryText)
                                    .lineLimit(1)
                                Image(systemName: showDetails ? "chevron.up" : "chevron.down")
                                    .font(.system(size: 9.5, weight: .semibold))
                                    .foregroundStyle(GmailPalette.secondaryText)
                            }
                        }
                        .buttonStyle(.plain)
                    }

                    Spacer(minLength: 0)
                    Text(e.receivedAt, format: MessageRow.dateStyle(e.receivedAt))
                        .font(.system(size: 12))
                        .monospacedDigit()
                        .foregroundStyle(GmailPalette.secondaryText)
                        .fixedSize()
                        .help(e.receivedAt.formatted(date: .long, time: .shortened))
                }

                if showDetails {
                    VStack(alignment: .leading, spacing: 6) {
                        detailRow(label: String(localized: "From"), value: e.from.map { addr in
                            if let n = addr.name, !n.isEmpty { return "\(n) <\(addr.email)>" }
                            return addr.email
                        } ?? "")
                        if !e.to.isEmpty {
                            detailRow(label: String(localized: "To"), value: e.to.map(\.display).joined(separator: ", "))
                        }
                        if !e.cc.isEmpty {
                            detailRow(label: String(localized: "Cc"), value: e.cc.map(\.display).joined(separator: ", "))
                        }
                        detailRow(label: String(localized: "Date"), value: e.receivedAt.formatted(date: .long, time: .shortened))
                    }
                    .padding(12)
                    .frame(maxWidth: .infinity, alignment: .leading)
                    .background(
                        RoundedRectangle(cornerRadius: 12, style: .continuous)
                            .fill(GmailPalette.surfaceSubtle)
                            .overlay(
                                RoundedRectangle(cornerRadius: 12, style: .continuous)
                                    .stroke(GmailPalette.border.opacity(0.7), lineWidth: 1)
                            )
                    )
                    .textSelection(.enabled)
                }
            }

            if let html = MessageHTML.source(e) {
                HTMLMessageBody(account: account, email: e, html: html) { url in
                    openWindow(id: "compose", value: Draft(accountId: e.accountId, loginAccountId: account.id, mailto: url))
                }
            } else if let body = MessageText.plain(e) {
                Text(body)
                    .font(.system(size: 14))
                    .lineSpacing(5)
                    .foregroundStyle(GmailPalette.ink)
                    .textSelection(.enabled)
                    .frame(maxWidth: .infinity, alignment: .leading)
                    .accessibilityIdentifier("body")
            } else if model.online {
                ProgressView()
                    .frame(maxWidth: .infinity)
                    .padding(.vertical, 24)
            } else {
                VStack(alignment: .leading, spacing: 8) {
                    Text(e.preview)
                        .font(.system(size: 14))
                        .foregroundStyle(GmailPalette.secondaryText)
                    Text("The full message is not stored on this device.")
                        .font(.footnote)
                        .foregroundStyle(GmailPalette.secondaryText)
                }
            }
        }
    }

    @ViewBuilder private var sender: some View {
        Text(email.from?.display ?? String(localized: "(no sender)"))
            .font(.system(size: 14, weight: .semibold))
            .foregroundStyle(GmailPalette.ink)
        if let address = email.fromEmail, email.fromName?.isEmpty == false {
            Text(verbatim: address)
                .font(.system(size: 12))
                .foregroundStyle(GmailPalette.secondaryText)
                .help(address)
        }
    }

    private func detailRow(label: String, value: String) -> some View {
        HStack(alignment: .top, spacing: 10) {
            Text(label)
                .font(.system(size: 12))
                .foregroundStyle(GmailPalette.secondaryText)
                .frame(width: 48, alignment: .trailing)
            Text(value)
                .font(.system(size: 12))
                .foregroundStyle(GmailPalette.ink)
                .frame(maxWidth: .infinity, alignment: .leading)
        }
    }
}

/// An earlier message of a conversation, folded to one line; a click opens it.
private struct FoldedMessage: View {
    let email: Email
    let onOpen: () -> Void

    var body: some View {
        Button(action: onOpen) {
            HStack(spacing: 11) {
                SenderAvatar(name: email.fromName ?? "", email: email.fromEmail ?? "", size: 28, picture: email.avatar)
                Text(email.from?.display ?? String(localized: "(no sender)"))
                    .font(.system(size: 13, weight: email.isUnread ? .bold : .semibold))
                    .foregroundStyle(GmailPalette.ink)
                    .lineLimit(1)
                    .layoutPriority(1)
                Text(email.preview)
                    .font(.system(size: 13))
                    .foregroundStyle(GmailPalette.secondaryText)
                    .lineLimit(1)
                    .frame(maxWidth: .infinity, alignment: .leading)
                Text(email.receivedAt, format: MessageRow.dateStyle(email.receivedAt))
                    .font(.system(size: 12))
                    .monospacedDigit()
                    .foregroundStyle(GmailPalette.secondaryText)
                    .fixedSize()
            }
            .contentShape(Rectangle())
        }
        .buttonStyle(.plain)
        .accessibilityIdentifier("foldedMessage")
    }
}

// MARK: - Compose Window (Gmail Desktop Style)

/// A compose window. Sending puts the message in the outbox: it goes out
/// now, or when the network returns.
struct ComposeWindow: View {
    let draft: Draft
    @Environment(AccountModel.self) var model
    @Environment(\.dismissWindow) var dismissWindow
    @State private var inReplyTo: String?
    @State var to = ""
    @State var cc = ""
    @State var subject = ""
    @State var text = ""
    @State var error: String?
    @State var sending = false
    @State var filled = false
    @State var attachments: [OutboxAttachment] = []
    @State var pickingFiles = false
    @State var dropTargeted = false

    private var owningAccount: Account? {
        draft.loginAccountId.flatMap { id in model.accounts.first { $0.id == id } } ?? model.account
    }

    private var canSend: Bool {
        !sending && owningAccount != nil && !MessageText.addresses(to).isEmpty
    }

    var body: some View {
        VStack(spacing: 0) {
            // Clean hairline-divided header fields
            VStack(spacing: 0) {
                composeFieldRow(label: String(localized: "To:")) {
                    TextField("", text: $to)
                        .textFieldStyle(.plain)
                        .font(.system(size: 13.5))
                        .foregroundStyle(GmailPalette.ink)
                        .accessibilityIdentifier("to")
                }
                composeDivider
                composeFieldRow(label: String(localized: "Cc:")) {
                    TextField("", text: $cc)
                        .textFieldStyle(.plain)
                        .font(.system(size: 13.5))
                        .foregroundStyle(GmailPalette.ink)
                        .accessibilityIdentifier("cc")
                }
                composeDivider
                composeFieldRow(label: String(localized: "Subject:")) {
                    TextField("", text: $subject)
                        .textFieldStyle(.plain)
                        .font(.system(size: 13.5, weight: .medium))
                        .foregroundStyle(GmailPalette.ink)
                        .accessibilityIdentifier("subjectField")
                }
                composeDivider
            }

            // Full-bleed editor
            ZStack(alignment: .topLeading) {
                if text.isEmpty {
                    Text("Compose email")
                        .font(.system(size: 14))
                        .foregroundStyle(GmailPalette.secondaryText.opacity(0.65))
                        .padding(.horizontal, 21)
                        .padding(.vertical, 16)
                        .allowsHitTesting(false)
                }
                TextEditor(text: $text)
                    .font(.system(size: 14))
                    .foregroundStyle(GmailPalette.ink)
                    .scrollContentBackground(.hidden)
                    .padding(.horizontal, 16)
                    .padding(.vertical, 12)
                    .accessibilityIdentifier("bodyField")
            }
            .frame(maxWidth: .infinity, maxHeight: .infinity)

            if !attachments.isEmpty {
                composeDivider
                AttachmentChips(attachments: $attachments)
            }

            if let error {
                HStack(spacing: 6) {
                    Image(systemName: "exclamationmark.circle.fill")
                        .foregroundStyle(GmailPalette.danger)
                    Text(error)
                        .font(.system(size: 12.5))
                        .foregroundStyle(GmailPalette.danger)
                        .accessibilityIdentifier("sendError")
                    Spacer()
                }
                .padding(.horizontal, 18)
                .padding(.vertical, 8)
                .background(GmailPalette.danger.opacity(0.1))
            }

            composeDivider

            // Bottom Gmail Compose bar
            HStack(spacing: 12) {
                Button {
                    Task { await send() }
                } label: {
                    HStack(spacing: 7) {
                        if sending {
                            ProgressView().controlSize(.small)
                        } else {
                            Image(systemName: "paperplane.fill")
                                .font(.system(size: 12))
                        }
                        Text("Send")
                            .font(.system(size: 13, weight: .semibold))
                    }
                    .foregroundStyle(canSend ? GmailPalette.accentButtonText : GmailPalette.secondaryText)
                    .padding(.horizontal, 20)
                    .frame(height: 34)
                    .background(
                        Capsule()
                            .fill(canSend ? GmailPalette.accent : GmailPalette.surfaceSubtle)
                    )
                }
                .buttonStyle(.plain)
                .keyboardShortcut(.return, modifiers: [.command, .shift])
                .help("Send")
                .disabled(!canSend)
                .accessibilityIdentifier("send")

                Text("⇧⌘↩")
                    .font(.system(size: 11))
                    .foregroundStyle(GmailPalette.secondaryText)

                Button {
                    pickingFiles = true
                } label: {
                    Image(systemName: "paperclip")
                        .font(.system(size: 14))
                        .foregroundStyle(GmailPalette.secondaryText)
                        .frame(width: 30, height: 30)
                }
                .buttonStyle(GmailIconHoverButtonStyle())
                .keyboardShortcut("a", modifiers: [.command, .shift])
                .help("Attach files")
                .accessibilityLabel("Attach")
                .accessibilityIdentifier("attach")

                Spacer()

                Button {
                    dismissWindow()
                } label: {
                    Image(systemName: "trash")
                        .font(.system(size: 13.5))
                        .foregroundStyle(GmailPalette.secondaryText)
                        .frame(width: 30, height: 30)
                }
                .buttonStyle(GmailIconHoverButtonStyle())
                .help("Discard draft")
            }
            .padding(.horizontal, 16)
            .padding(.vertical, 10)
            .background(GmailPalette.surface)
        }
        .background(GmailPalette.surface)
        .fileImporter(isPresented: $pickingFiles, allowedContentTypes: [.item], allowsMultipleSelection: true) { result in
            switch result {
            case let .success(urls): error = AttachmentChips.add(urls, to: &attachments)
            case let .failure(e): error = e.localizedDescription
            }
        }
        // Files dropped anywhere on the window are attached.
        .dropDestination(for: URL.self) { urls, _ in
            let files = urls.filter(\.isFileURL)
            guard !files.isEmpty else { return false }
            error = AttachmentChips.add(files, to: &attachments)
            return true
        } isTargeted: { dropTargeted = $0 }
        .overlay {
            if dropTargeted {
                RoundedRectangle(cornerRadius: 10)
                    .strokeBorder(GmailPalette.accent, style: StrokeStyle(lineWidth: 2, dash: [6]))
                    .padding(6)
                    .allowsHitTesting(false)
            }
        }
        .navigationTitle(subject.isEmpty ? (draft.replyTo == nil ? String(localized: "New Message") : String(localized: "Reply")) : subject)
        .onAppear(perform: fill)
        // Signed out while writing: the draft has nowhere to go.
        .onChange(of: owningAccount == nil) { _, out in if out { dismissWindow() } }
    }

    private var composeDivider: some View {
        Rectangle()
            .fill(GmailPalette.hairline)
            .frame(height: 1)
    }

    private func composeFieldRow<Field: View>(label: String, @ViewBuilder field: () -> Field) -> some View {
        HStack(spacing: 10) {
            Text(label)
                .font(.system(size: 13))
                .foregroundStyle(GmailPalette.secondaryText)
                .frame(width: 56, alignment: .leading)
            field()
        }
        .padding(.horizontal, 18)
        .frame(height: 40)
    }

    func fill() {
        guard !filled else { return }
        filled = true
        if let url = draft.mailto {
            let m = MailtoDraft(url)
            (to, cc, subject, text) = (m.to, m.cc, m.subject, m.body)
            return
        }
        guard let owner = owningAccount else { return }
        if let id = draft.forward, let f = try? owner.store.email(id) {
            subject = MessageText.forwardSubject(f.subject)
            text = MessageText.forwardBody(f)
            fetchBodyIfNeeded(f, owner: owner) { MessageText.forwardBody($0) }
            // The message's files go along; they stay on the server.
            Task {
                do {
                    let parts = try await owner.sync.attachments(of: f)
                    attachments = parts.filter { $0.disposition != "inline" || $0.cid == nil }.map(OutboxAttachment.init(forwarding:)) + attachments
                } catch {
                    self.error = String(localized: "The attachments of the forwarded message could not be loaded.")
                }
            }
            return
        }
        guard let id = draft.replyTo, let r = try? owner.store.email(id) else { return }
        let sync = owner.sync
        Task { inReplyTo = try? await sync.messageIdHeader(of: r) }
        let who = Reply.recipients(r, mine: (try? owner.store.myAddresses()) ?? [], all: draft.replyAll == true)
        to = who.to.map(\.email).joined(separator: ", ")
        cc = who.cc.map(\.email).joined(separator: ", ")
        subject = MessageText.replySubject(r.subject)
        text = MessageText.replyBody(r)
        fetchBodyIfNeeded(r, owner: owner) { MessageText.replyBody($0) }
    }

    /// Mail older than what is kept offline has no body yet: fetch it and
    /// fill the text again, unless writing has started.
    private func fetchBodyIfNeeded(_ e: Email, owner: Account, text make: @escaping (Email) -> String) {
        guard MessageText.plain(e) == nil else { return }
        let start = text
        Task {
            try? await owner.sync.fetchBody(e)
            if text == start, let fresh = try? owner.store.email(e.id) { text = make(fresh) }
        }
    }

    func send() async {
        sending = true
        defer { sending = false }
        do {
            try await model.send(account: draft.accountId, loginAccountId: draft.loginAccountId, to: MessageText.addresses(to), cc: MessageText.addresses(cc),
                                 subject: subject, body: text, inReplyTo: inReplyTo,
                                 replyTo: draft.replyTo.flatMap { try? owningAccount?.store.email($0) }, attachments: attachments)
            dismissWindow()
        } catch {
            self.error = error.localizedDescription
        }
    }
}

// MARK: - Shared Hover Button Style

struct GmailIconHoverButtonStyle: ButtonStyle {
    func makeBody(configuration: ButtonStyleConfiguration) -> some View {
        GmailIconHoverBody(configuration: configuration)
    }
}

struct GmailIconHoverBody: View {
    let configuration: ButtonStyleConfiguration
    @State private var hovering = false

    var body: some View {
        configuration.label
            .background(
                Circle()
                    .fill(configuration.isPressed ? GmailPalette.activePill.opacity(0.6) : (hovering ? GmailPalette.surfaceHover : .clear))
            )
            .contentShape(Circle())
            .onHover { hovering = $0 }
    }
}

/// Allows dragging the hidden-titlebar macOS window by empty areas of the custom top bar.
struct WindowDragArea: NSViewRepresentable {
    func makeNSView(context: Context) -> DragView { DragView() }
    func updateNSView(_ nsView: DragView, context: Context) {}

    final class DragView: NSView {
        override var mouseDownCanMoveWindow: Bool { true }
    }
}
