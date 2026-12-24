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
    static let onAccent = accentButtonText
    static let readerBackground = surfaceSubtle
    static let readerCard = surface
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
        .overlay {
            if let opening = delegate.opening {
                OpeningMailView(opening: opening, retry: { delegate.open(OpeningMail(emailId: opening.emailId, mailbox: opening.mailbox)) },
                                close: { delegate.opening = nil })
            }
        }
        .onChange(of: delegate.calendarLink?.id, initial: true) {
            if delegate.calendarLink != nil { openWindow(id: "calendar") }
        }
        .onReceive(delegate.$openEmail) { id in
            guard let id else { return }
            if let e = try? account.store.email(id) {
                mailboxID = e.mailboxIds.first
                selectedLoginAccountID = account.id
                emailID = e.id
                delegate.openEmail = nil
                delegate.opening = nil
            } else if let owner = model.accounts.first(where: { (try? $0.store.email(id)) != nil }) {
                model.selectAccount(owner.id)
            } else {
                // Not on this Mac (yet): show the account's mail rather than open it later by surprise.
                delegate.openEmail = nil
                delegate.opening = nil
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

                SearchFilterMenu(account: account, text: $searchText)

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
                    openWindow(id: "calendar")
                } label: {
                    Image(systemName: "calendar")
                        .font(.system(size: 13.5, weight: .medium))
                        .foregroundStyle(GmailPalette.secondaryText)
                        .frame(width: 30, height: 30)
                }
                .buttonStyle(GmailIconHoverButtonStyle())
                .help("Calendar")
                .accessibilityLabel("Calendar")
                .accessibilityIdentifier("calendar")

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
                    mailboxName: isAllInboxes ? (selectedMailboxLabel ?? readerAccount.user.email) : mailbox.map(MailboxStyle.name),
                    onLeave: { emailID = nil }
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
        .overlay(alignment: .bottomLeading) { UndoBar() }
        // A message whose sending was undone opens again.
        .onChange(of: model.reopened?.id) {
            guard let r = model.reopened else { return }
            model.reopened = nil
            openWindow(id: "compose", value: Draft.editing(Store.draftRowId(r.draft.item), accountId: r.draft.item.accountId, loginAccountId: r.accountId))
        }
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
                            AccountUnreadCount(account: acct) { unread in
                                HStack(spacing: 10) {
                                    SenderAvatar(name: acct.user.displayName ?? "", email: acct.user.email, size: 28)
                                        .unreadRing(unread > 0)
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
                                    if unread > 0 {
                                        Text(unread, format: .number)
                                            .font(.system(size: 11, weight: .semibold))
                                            .foregroundStyle(GmailPalette.secondaryText)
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
                                    .unreadRing(unread > 0)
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
    @State var emails: [Conversation] = []
    /// Where the stored mail ends.
    @State private var end = MailPage.End()
    @State private var older = OlderLoader()
    @State private var search = MailSearch()
    @State private var mine: Set<String> = []
    /// Chosen with ⌘-click, to act on together.
    @State private var picked: Set<String> = []
    @State private var blocking: BlockTarget?
    @State private var snoozing: [Conversation]?
    /// Waiting for a yes before they are deleted for good.
    @State private var erasing: [Conversation]?
    @State private var labeling: LabelTarget?
    @State var limit = 200

    private var query: String { searchText.trimmingCharacters(in: .whitespacesAndNewlines) }

    /// The mailbox, or what a search found.
    private var rows: [Conversation] {
        let all = query.isEmpty ? emails : search.hits.map { Conversation($0.email) }
        return unreadOnly ? all.filter(\.isUnread) : all
    }

    private var ends: [(account: Account, end: MailPage.End)] { [(account, end)] }

    /// Trash and Junk are searched on their own; from anywhere else, all other mail.
    private var searchTargets: [MailSearch.Target] {
        let alone = mailbox.role == "trash" || mailbox.role == "junk"
        return [MailSearch.Target(account: account, mailAccounts: [mailbox.accountId], folder: alone ? mailbox.id : nil)]
    }

    /// The rows a command on `c` is for: all picked ones when it is among them.
    private func targets(_ c: Conversation) -> [Conversation] {
        picked.count > 1 && picked.contains(c.id) ? rows.filter { picked.contains($0.id) } : [c]
    }

    private func on(_ list: [Conversation], _ f: @escaping @MainActor (Account, [Email]) async throws -> Void) {
        let chosen = Selection(rows: list.map { (account, $0) })
        picked = []
        act { try await chosen.each(f) }
    }

    private func select(_ c: Conversation) {
        if NSEvent.modifierFlags.contains(.command) {
            // The open message counts as the first one picked.
            if picked.isEmpty, let open = rows.first(where: { shows($0) }) { picked.insert(open.id) }
            if picked.remove(c.id) == nil { picked.insert(c.id) }
            return
        }
        picked = []
        if c.email.isDraft {
            openWindow(id: "compose", value: Draft.editing(c.email.id, accountId: c.email.accountId, loginAccountId: account.id))
        } else {
            selection = c.email.id
        }
    }

    /// The reader shows this row.
    private func shows(_ c: Conversation) -> Bool { selection.map(c.memberIds.contains) ?? false }

    var body: some View {
        let items = rows
        VStack(spacing: 0) {
            let count = searchText.isEmpty && !unreadOnly ? mailbox.totalEmails : items.count
            MessageListHeader(title: MailboxStyle.name(mailbox), count: count, unreadOnly: $unreadOnly)
            if query.isEmpty, !emails.isEmpty, mailbox.role == "trash" || mailbox.role == "junk" {
                HStack {
                    Spacer()
                    EmptyMailboxButton(account: account, mailbox: mailbox)
                        .buttonStyle(.plain)
                        .font(.system(size: 12, weight: .medium))
                        .foregroundStyle(GmailPalette.accent)
                }
                .padding(.horizontal, 16)
                .padding(.bottom, 8)
            }

            // Message rows
            ScrollView {
                LazyVStack(spacing: 0) {
                    ForEach(items) { c in
                        DesktopMessageRow(
                            conversation: c,
                            mine: mine,
                            isSelected: picked.isEmpty ? shows(c) : picked.contains(c.id),
                            onSelect: { select(c) }
                        )
                        .contextMenu { menu(c) }
                        .onAppear {
                            if !query.isEmpty, c.id == search.hits.last?.email.id { Task { await search.loadMore() } }
                        }
                    }
                    if !query.isEmpty, search.searching || search.localOnly { SearchStatus(search: search) }
                    if query.isEmpty, OlderMailRow.isNeeded(ends) {
                        OlderMailRow(loader: older, ends: ends, automatic: !unreadOnly) { limit += 200 }
                    }
                }
            }
            .overlay {
                if items.isEmpty, !query.isEmpty || end.isLast {
                    if (model.syncing && emails.isEmpty) || (!query.isEmpty && search.searching) {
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
        .onDeleteKey {
            let chosen = picked.isEmpty ? rows.filter { shows($0) } : rows.filter { picked.contains($0.id) }
            // Nothing brings back what is deleted for good: ask first.
            if mailbox.role == "trash" || chosen.contains(where: { $0.email.isDraft }) {
                if !chosen.isEmpty { erasing = chosen }
            } else if !chosen.isEmpty {
                trash(chosen)
            }
            return !chosen.isEmpty
        }
        .confirmationDialog("Delete for good", isPresented: Binding(get: { erasing != nil }, set: { if !$0 { erasing = nil } }),
                            titleVisibility: .visible, presenting: erasing) { list in
            Button("Delete for good", role: .destructive) { trash(list) }
                .accessibilityIdentifier("confirmErase")
        } message: { _ in
            Text("This cannot be undone.")
        }
        .task(id: "\(mailbox.id)-\(limit)") {
            let id = mailbox.id, count = limit
            mine = Set(((try? account.store.myAddresses()) ?? []).map { $0.lowercased() })
            do {
                for try await list in ValueObservation.tracking({ try Store.page($0, mailbox: id, limit: count) }).values(in: account.store.db) {
                    emails = list.conversations
                    end = list.end
                    search.reload()
                }
            } catch {}
        }
        .task(id: "\(mailbox.id)-\(query)") { await search.run(query, in: searchTargets) }
        .onChange(of: mailbox.id) {
            picked = []
            older.retry()
        }
        .onChange(of: model.syncing) { if model.syncing { older.retry() } }
        .sheet(item: $labeling) { LabelPickerSheet(account: $0.account, emails: $0.emails) }
        .confirmsBlocking($blocking) { t in
            if let selection, t.emails.contains(where: { $0.id == selection }) { self.selection = nil }
        }
        .sheet(isPresented: Binding(get: { snoozing != nil }, set: { if !$0 { snoozing = nil } })) {
            let list = snoozing ?? []
            ScheduleSheet(title: "Snooze") { date in
                on(list) { a, emails in try await model.snooze(emails, until: date, in: a) }
            }
        }
    }

    @ViewBuilder func menu(_ c: Conversation) -> some View {
        let e = c.email
        let list = targets(c)
        let archiveBox = accountMailboxes.first(where: { $0.role == "archive" })
        let junkBox = accountMailboxes.first(where: { $0.role == "junk" })
        let inboxBox = accountMailboxes.first(where: { $0.role == "inbox" })
        let trashBox = accountMailboxes.first(where: { $0.role == "trash" })
        let inJunk = junkBox.map { e.mailboxIds.contains($0.id) } ?? false
        let inTrash = trashBox.map { e.mailboxIds.contains($0.id) } ?? false
        let moveTargets = MailboxStyle.moveTargets(accountMailboxes, from: e.mailboxIds)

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
            on(list) { a, emails in try await a.sync.setUnread(emails, !c.isUnread) }
        } label: {
            Label(c.isUnread ? "Mark as Read" : "Mark as Unread", systemImage: c.isUnread ? "envelope.open" : "envelope.badge")
        }

        Button {
            flag(c)
        } label: {
            Label(c.isFlagged ? "Unflag" : "Flag", systemImage: c.isFlagged ? "star.slash" : "star")
        }

        Divider()

        if let archiveBox, !e.mailboxIds.contains(archiveBox.id) {
            Button {
                closeReader(list)
                on(list) { a, emails in try await model.archive(emails, to: archiveBox.id, in: a) }
            } label: {
                Label("Archive", systemImage: "archivebox")
            }
        }
        if !e.isDraft {
            Button { snoozing = list } label: { Label("Snooze", systemImage: "alarm") }
            Button { labeling = LabelTarget(account: account, emails: list.map(\.email)) } label: { Label("Labels", systemImage: "tag") }
        }

        if !moveTargets.isEmpty {
            Menu {
                ForEach(moveTargets) { target in
                    Button {
                        move(list, to: target.id)
                    } label: {
                        Label(MailboxStyle.name(target), systemImage: MailboxStyle.icon(target.role))
                    }
                }
            } label: {
                Label("Move to", systemImage: "folder")
            }
        }

        if let junkBox {
            if inJunk, inboxBox != nil {
                Button {
                    closeReader(list)
                    on(list) { a, emails in try await model.markJunk(emails, false, in: a) }
                } label: {
                    Label("Not spam", systemImage: "tray")
                }
            } else if !inJunk {
                Button {
                    closeReader(list)
                    on(list) { a, emails in try await model.markJunk(emails, true, in: a) }
                } label: {
                    Label("Report spam", systemImage: "xmark.bin")
                }
            }
        }

        if let target = BlockTarget(account: account, emails: (try? account.store.emails(ids: c.memberIds)) ?? []) {
            Button { blocking = target } label: { Label("Block sender", systemImage: "nosign") }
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
            trash(list)
        } label: {
            Label(inTrash ? "Delete for good" : "Move to Trash", systemImage: "trash")
        }
    }

    private func closeReader(_ list: [Conversation]) {
        if list.contains(where: { shows($0) }) { selection = nil }
    }

    func move(_ list: [Conversation], to targetId: String) {
        if targetId != mailbox.id { closeReader(list) }
        on(list) { a, emails in try await model.move(emails, to: targetId, in: a) }
    }

    private func flag(_ c: Conversation) {
        act { try await account.sync.setFlagged(c.isFlagged ? account.store.conversation(of: c.email) : [c.email], !c.isFlagged) }
    }

    func copyToPasteboard(_ text: String) {
        NSPasteboard.general.clearContents()
        NSPasteboard.general.setString(text, forType: .string)
    }

    func trash(_ list: [Conversation]) {
        closeReader(list)
        on(list) { a, emails in try await model.trash(emails, in: a) }
    }

    func act(_ f: @escaping @MainActor () async throws -> Void) {
        Task { do { try await f() } catch { model.handle(error) } }
    }
}

// MARK: - Unified All Inboxes List (Across All Signed-In Accounts & Mailboxes)

private struct UnifiedInboxItem: Identifiable {
    let id: String
    let account: Account
    let conversation: Conversation
    let accountLabel: String
    let accountMailboxes: [Mailbox]
    var email: Email { conversation.email }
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
    @State private var emailsByAccount: [String: MailPage] = [:]
    @State private var search = MailSearch()
    @State private var mine: Set<String> = []
    @State private var blocking: BlockTarget?
    @State private var snoozing: UnifiedInboxItem?
    @State private var labeling: LabelTarget?
    @State private var groupsByAccount: [String: [MailboxGroup]] = [:]
    @State private var limit = 200
    @State private var older = OlderLoader()

    private var query: String { searchText.trimmingCharacters(in: .whitespacesAndNewlines) }

    private var searchTargets: [MailSearch.Target] {
        accounts.map { a in MailSearch.Target(account: a, mailAccounts: (groupsByAccount[a.id] ?? []).map(\.accountId)) }
    }

    /// Changes when there is something else to search for, or somewhere else.
    private var searchKey: String {
        query.isEmpty ? "" : ([query] + searchTargets.flatMap(\.mailAccounts)).joined(separator: " ")
    }

    private func item(_ c: Conversation, _ acct: Account) -> UnifiedInboxItem {
        let group = groupsByAccount[acct.id]?.first { $0.accountId == c.email.accountId }
        return UnifiedInboxItem(id: "\(acct.id)::\(c.id)", account: acct, conversation: c,
                                accountLabel: (group?.name.isEmpty == false ? group?.name : nil) ?? acct.user.email,
                                accountMailboxes: group?.mailboxes ?? [])
    }

    private var ends: [(account: Account, end: MailPage.End)] {
        accounts.compactMap { a in emailsByAccount[a.id].map { (a, $0.end) } }
    }

    /// Mail older than this waits until every account's mail between is here.
    private var cut: Date {
        accounts.compactMap { a in
            guard let page = emailsByAccount[a.id], page.end.more || !older.failed.contains(a.id) else { return nil }
            return page.cut
        }.max() ?? .distantPast
    }

    private var mergedItems: [UnifiedInboxItem] {
        var all: [UnifiedInboxItem] = []
        if query.isEmpty {
            for a in accounts { all += (emailsByAccount[a.id]?.conversations ?? []).map { item($0, a) } }
            let cut = cut
            all.removeAll { $0.email.receivedAt < cut }
            all.sort { $0.email.receivedAt > $1.email.receivedAt }
        } else {
            all = search.hits.map { item(Conversation($0.email), $0.account) }
        }
        return unreadOnly ? all.filter(\.conversation.isUnread) : all
    }

    /// Does something with a row's messages.
    private func on(_ item: UnifiedInboxItem, _ f: @escaping @MainActor (Account, [Email]) async throws -> Void) {
        let chosen = Selection(rows: [(item.account, item.conversation)])
        act(item.account) { try await chosen.each(f) }
    }

    private func shows(_ item: UnifiedInboxItem) -> Bool {
        selectedAccountID == item.account.id && (selectedEmailID.map(item.conversation.memberIds.contains) ?? false)
    }

    private func closeReader(_ item: UnifiedInboxItem) {
        if shows(item) { selectedEmailID = nil }
    }

    private func flag(_ item: UnifiedInboxItem) {
        let c = item.conversation, acct = item.account
        act(acct) { try await acct.sync.setFlagged(c.isFlagged ? acct.store.conversation(of: c.email) : [c.email], !c.isFlagged) }
    }

    var body: some View {
        let items = mergedItems
        VStack(spacing: 0) {
            MessageListHeader(title: String(localized: "All Inboxes"), count: items.count, unreadOnly: $unreadOnly)

            ScrollView {
                LazyVStack(spacing: 0) {
                    ForEach(items) { item in
                        let isSelected = shows(item)
                        DesktopMessageRow(
                            conversation: item.conversation,
                            mine: mine,
                            accountBadge: item.accountLabel,
                            isSelected: isSelected,
                            onSelect: {
                                if item.email.isDraft {
                                    return openWindow(id: "compose", value: Draft.editing(item.email.id, accountId: item.email.accountId, loginAccountId: item.account.id))
                                }
                                selectedAccountID = item.account.id
                                selectedEmailID = item.email.id
                                selectedLabel = item.accountLabel
                            }
                        )
                        .environment(\.avatarLoader, item.account.avatars)
                        .contextMenu { menu(item) }
                        .onAppear {
                            if !query.isEmpty, item.id == items.last?.id { Task { await search.loadMore() } }
                        }
                    }
                    if !query.isEmpty, search.searching || search.localOnly { SearchStatus(search: search) }
                    if query.isEmpty, OlderMailRow.isNeeded(ends) {
                        OlderMailRow(loader: older, ends: ends, automatic: !unreadOnly) { limit += 200 }
                    }
                }
            }
            .overlay {
                if items.isEmpty, !query.isEmpty || !OlderMailRow.isNeeded(ends) {
                    if (model.syncing && emailsByAccount.values.allSatisfy(\.conversations.isEmpty)) || (!query.isEmpty && search.searching) {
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
        .onDeleteKey {
            guard let item = items.first(where: { shows($0) }) else { return false }
            trash(item)
            return true
        }
        .task(id: searchKey) { await search.run(query, in: searchTargets) }
        .onChange(of: model.syncing) { if model.syncing { older.retry() } }
        .onAppear { mine = Set(accounts.flatMap { (try? $0.store.myAddresses()) ?? [] }.map { $0.lowercased() }) }
        .sheet(item: $labeling) { LabelPickerSheet(account: $0.account, emails: $0.emails) }
        .confirmsBlocking($blocking) { t in
            if t.emails.contains(where: { $0.id == selectedEmailID }) { selectedEmailID = nil }
        }
        .sheet(item: $snoozing) { item in
            ScheduleSheet(title: "Snooze") { date in
                closeReader(item)
                on(item) { a, emails in try await model.snooze(emails, until: date, in: a) }
            }
        }
        .task(id: "\(accounts.map(\.id).joined(separator: ","))-\(limit)") {
            let currentLimit = limit
            let targets = accounts.map { (id: $0.id, db: $0.store.db, stream: MailboxGroup.observe($0)) }
            let activeIds = Set(targets.map(\.id))
            emailsByAccount = emailsByAccount.filter { activeIds.contains($0.key) }
            groupsByAccount = groupsByAccount.filter { activeIds.contains($0.key) }
            await withTaskGroup(of: Void.self) { group in
                for target in targets {
                    let acctId = target.id
                    let db = target.db
                    let stream = target.stream
                    group.addTask {
                        do {
                            for try await list in ValueObservation.tracking({ try Store.inboxPage($0, limit: currentLimit) }).values(in: db) {
                                await MainActor.run {
                                    emailsByAccount[acctId] = list
                                    search.reload()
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
        let moveTargets = MailboxStyle.moveTargets(boxes, from: e.mailboxIds)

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
            on(item) { a, emails in try await a.sync.setUnread(emails, !item.conversation.isUnread) }
        } label: {
            Label(item.conversation.isUnread ? "Mark as Read" : "Mark as Unread", systemImage: item.conversation.isUnread ? "envelope.open" : "envelope.badge")
        }

        Button {
            flag(item)
        } label: {
            Label(item.conversation.isFlagged ? "Unflag" : "Flag", systemImage: item.conversation.isFlagged ? "star.slash" : "star")
        }

        Divider()

        if let archiveBox, !e.mailboxIds.contains(archiveBox.id) {
            Button {
                closeReader(item)
                on(item) { a, emails in try await model.archive(emails, to: archiveBox.id, in: a) }
            } label: {
                Label("Archive", systemImage: "archivebox")
            }
        }

        Button { snoozing = item } label: { Label("Snooze", systemImage: "alarm") }
        Button { labeling = LabelTarget(account: acct, emails: [e]) } label: { Label("Labels", systemImage: "tag") }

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
                closeReader(item)
                on(item) { a, emails in try await model.markJunk(emails, true, in: a) }
            } label: {
                Label("Report spam", systemImage: "xmark.bin")
            }
        }

        if let target = BlockTarget(account: item.account, emails: (try? item.account.store.emails(ids: item.conversation.memberIds)) ?? []) {
            Button { blocking = target } label: { Label("Block sender", systemImage: "nosign") }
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
        closeReader(item)
        on(item) { a, emails in try await model.move(emails, to: targetId, in: a) }
    }

    func trash(_ item: UnifiedInboxItem) {
        closeReader(item)
        on(item) { a, emails in try await model.trash(emails, in: a) }
    }

    func copyToPasteboard(_ text: String) {
        NSPasteboard.general.clearContents()
        NSPasteboard.general.setString(text, forType: .string)
    }

    func act(_ acct: Account, _ f: @escaping @MainActor () async throws -> Void) {
        Task { do { try await f() } catch { model.handle(error, for: acct) } }
    }
}

extension View {
    /// Runs when Delete is pressed in this window and no text is being
    /// edited. The rows never take the keyboard, so `onDeleteCommand` would
    /// not hear it. `perform` says whether there was something to delete.
    fileprivate func onDeleteKey(perform: @escaping @MainActor () -> Bool) -> some View {
        background(DeleteKey(perform: perform))
    }
}

private struct DeleteKey: NSViewRepresentable {
    let perform: @MainActor () -> Bool

    func makeNSView(context _: Context) -> Listener { Listener() }
    func updateNSView(_ view: Listener, context _: Context) { view.perform = perform }

    final class Listener: NSView {
        var perform: @MainActor () -> Bool = { false }
        private var monitor: Any?

        override func viewDidMoveToWindow() {
            super.viewDidMoveToWindow()
            if let monitor { NSEvent.removeMonitor(monitor) }
            monitor = nil
            guard window != nil else { return }
            monitor = NSEvent.addLocalMonitorForEvents(matching: .keyDown) { [weak self] event in
                let handled = MainActor.assumeIsolated { self?.handles(event) ?? false }
                return handled ? nil : event
            }
        }

        private func handles(_ event: NSEvent) -> Bool {
            // Delete and Forward Delete, alone and not held down.
            guard event.keyCode == 51 || event.keyCode == 117, !event.isARepeat,
                  event.modifierFlags.isDisjoint(with: [.command, .option, .control, .shift]),
                  let window, event.window === window, window.attachedSheet == nil,
                  !(window.firstResponder is NSText) else { return false }
            return perform()
        }
    }
}

private struct DesktopMessageRow: View {
    private static let lineHeight: CGFloat = 18
    private static let chipsHeight: CGFloat = 30

    let conversation: Conversation
    /// The user's own addresses, to say "me".
    var mine: Set<String> = []
    var accountBadge: String? = nil
    let isSelected: Bool
    let onSelect: () -> Void
    @State private var hovering = false

    private var email: Email { conversation.email }

    var body: some View {
        HStack(alignment: .top, spacing: 11) {
            SenderAvatar(name: email.fromName ?? "", email: email.fromEmail ?? "", size: 34, picture: email.avatar)
                .overlay(alignment: .topLeading) {
                    if conversation.isUnread {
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
                    conversation.names(mine: mine, ink: GmailPalette.ink, red: GmailPalette.danger)
                        .font(.system(size: 13.5, weight: conversation.isUnread ? .bold : .medium))
                        .lineLimit(1)
                    if conversation.count > 1 {
                        Text(conversation.count, format: .number)
                            .font(.system(size: 11.5))
                            .foregroundStyle(GmailPalette.secondaryText)
                    }
                    Spacer(minLength: 0)
                    HStack(spacing: 6) {
                        if email.isAnswered {
                            Image(systemName: "arrowshape.turn.up.left.fill")
                                .font(.system(size: 10))
                                .foregroundStyle(GmailPalette.secondaryText)
                                .help("Replied")
                                .accessibilityLabel("Replied")
                        }
                        if conversation.isMuted {
                            Image(systemName: "bell.slash")
                                .font(.system(size: 11))
                                .foregroundStyle(GmailPalette.secondaryText)
                                .help("Muted")
                                .accessibilityLabel("Muted")
                        }
                        if email.hasAttachment, conversation.files.isEmpty {
                            Image(systemName: "paperclip")
                                .font(.system(size: 11))
                                .foregroundStyle(GmailPalette.secondaryText)
                        }
                        Text(email.receivedAt, format: MessageRow.dateStyle(email.receivedAt))
                            .font(.system(size: 11.5, weight: conversation.isUnread ? .medium : .regular))
                            .monospacedDigit()
                            .foregroundStyle(conversation.isUnread ? GmailPalette.accent : GmailPalette.secondaryText)
                            .fixedSize()
                    }
                    .fixedSize()
                }
                .frame(height: Self.lineHeight)

                HStack(spacing: 6) {
                    Text(email.subject.isEmpty ? String(localized: "(no subject)") : email.subject)
                        .font(.system(size: 13, weight: conversation.isUnread ? .semibold : .regular))
                        .foregroundStyle(GmailPalette.ink)
                        .lineLimit(1)
                        .frame(maxWidth: .infinity, alignment: .leading)
                    if conversation.isFlagged {
                        Image(systemName: "star.fill")
                            .font(.system(size: 11.5))
                            .foregroundStyle(GmailPalette.star)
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

                if !conversation.files.isEmpty {
                    FileChips(files: conversation.files).frame(height: Self.chipsHeight)
                }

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
        // is selected or marked read.
        .frame(height: (accountBadge?.isEmpty == false ? 106 : 84) + (conversation.files.isEmpty ? 0 : Self.chipsHeight + 3), alignment: .top)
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
}

/// The messages whose labels are being changed.
struct LabelTarget: Identifiable {
    let id = UUID()
    var account: Account
    var emails: [Email]
}

// MARK: - Message Reader

struct MessageView: View {
    let account: Account
    let email: Email
    var mailboxName: String? = nil
    /// The message was put somewhere else: nothing is left to read here.
    var onLeave: () -> Void = {}
    @Environment(AccountModel.self) var model
    @Environment(\.openWindow) var openWindow
    @State private var conversation: [Email] = []
    @State private var expanded: Set<String> = []
    @State private var blocking: BlockTarget?
    @State private var snoozing = false
    @State private var labeling: LabelTarget?
    /// How to leave the list the message came from, if it is one.
    @State private var subscription: MailSubscription?
    @State private var unsubscribing = false
    @State private var unsubscribed = false
    @Environment(\.openURL) private var openURL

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
                    leave { try await model.trash(members, in: account) }
                }

                if let archive = box("archive"), !e.mailboxIds.contains(archive) {
                    readerToolbarButton(systemName: "archivebox", help: "Archive", id: "archive") {
                        leave { try await model.archive(members, to: archive, in: account) }
                    }
                }
                readerToolbarButton(systemName: "alarm", help: "Snooze", id: "snooze") { snoozing = true }
                readerToolbarButton(systemName: "tag", help: "Labels", id: "labels") { labeling = LabelTarget(account: account, emails: [e]) }
                let inJunk = box("junk").map(e.mailboxIds.contains) ?? false
                readerToolbarButton(systemName: inJunk ? "tray" : "xmark.bin", help: inJunk ? "Not spam" : "Report spam", id: "junk") {
                    leave { try await model.markJunk(members, !inJunk, in: account) }
                }
                if let target = BlockTarget(account: account, emails: members) {
                    readerToolbarButton(systemName: "nosign", help: "Block sender", id: "blockSender") { blocking = target }
                }
                let muted = messages.contains(where: \.isMuted)
                readerToolbarButton(systemName: muted ? "bell" : "bell.slash", help: muted ? "Unmute" : "Mute", id: "mute") {
                    act { try await account.sync.setMuted(messages, !muted) }
                }
                readerToolbarButton(systemName: "printer", help: "Print", id: "print") {
                    act { try await MailPrinter.print(messages, account: account) }
                }
                if let subscription, subscription.unsubscribedAt == nil {
                    readerToolbarButton(systemName: "envelope.badge.shield.half.filled", help: "Unsubscribe", id: "unsubscribe") { unsubscribing = true }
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
                            if m.isDraft {
                                FoldedMessage(email: m) {
                                    openWindow(id: "compose", value: Draft.editing(m.id, accountId: m.accountId, loginAccountId: account.id))
                                }
                            } else if messages.count == 1 || expanded.contains(m.id) {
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
        .sheet(item: $labeling) { LabelPickerSheet(account: $0.account, emails: $0.emails) }
        .sheet(isPresented: $snoozing) {
            ScheduleSheet(title: "Snooze") { date in
                leave { try await model.snooze(members, until: date, in: account) }
            }
        }
        .confirmsBlocking($blocking) { _ in leave {} }
        .confirmationDialog("Unsubscribe from \(e.from?.display ?? "")?", isPresented: $unsubscribing, titleVisibility: .visible) {
            Button("Unsubscribe", role: .destructive) { act { try await unsubscribe() } }
        }
        .alert("Unsubscribed", isPresented: $unsubscribed) {
            Button("OK", role: .cancel) {}
        } message: {
            Text("It can take a few days until no more mail arrives.")
        }
        .task(id: "subscription-\(email.id)") {
            subscription = nil
            let sender = email.fromEmail?.lowercased()
            guard sender != nil, let all = try? await account.api.subscriptions(mailbox: email.accountId) else { return }
            subscription = all.first { $0.sender.lowercased() == sender }
        }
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
                for try await list in ValueObservation.tracking({ try Store.conversationWithDrafts($0, of: e) }).values(in: account.store.db) {
                    conversation = list
                    if let last = list.last(where: { !$0.isDraft }) { expanded.insert(last.id) }
                    for m in list where m.isUnread { expanded.insert(m.id) }
                }
            } catch {}
        }
    }

    /// The messages to show, with the selected one as the list has it now.
    private var messages: [Email] {
        (conversation.isEmpty ? [email] : conversation).map { $0.id == email.id ? email : $0 }
    }

    /// Moves the message away, then closes it.
    private func leave(_ f: @escaping @MainActor () async throws -> Void) {
        act {
            try await f()
            onLeave()
        }
    }

    /// The messages in the same mailbox, which archiving and deleting act on.
    private var members: [Email] {
        let here = Set(email.mailboxIds)
        return messages.filter { !$0.isDraft && !here.isDisjoint(with: $0.mailboxIds) }
    }

    private func box(_ role: String) -> String? {
        (try? account.store.mailboxes(account: email.accountId))?.first { $0.role == role }?.id
    }

    /// Leaves the list, or opens the sender's page when it has to be done there.
    private func unsubscribe() async throws {
        guard let subscription else { return }
        let r = try await account.api.unsubscribe(mailbox: email.accountId, subscription.id)
        if r.method == "browser" {
            if let u = r.url.flatMap(URL.init(string:)), u.scheme == "https" || u.scheme == "http" { openURL(u) }
        } else {
            self.subscription?.unsubscribedAt = Date()
            unsubscribed = true
        }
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
    @State private var check: SenderCheck?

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
                        SenderCheckLine(check: check, email: e)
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

            SenderWarning(check: check, email: e)
            InvitationCard(account: account, email: e)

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

            ReceivedAttachments(account: account, email: e)
        }
        .task(id: e.id) { check = await account.sync.senderCheck(e) }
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
                Text(email.isDraft ? String(localized: "Draft") : email.from?.display ?? String(localized: "(no sender)"))
                    .font(.system(size: 13, weight: email.isUnread ? .bold : .semibold))
                    .foregroundStyle(email.isDraft ? GmailPalette.danger : GmailPalette.ink)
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
    @State var bcc = ""
    @State var subject = ""
    @State private var editor = ComposeEditor()
    @State var error: String?
    @State var sending = false
    @State var filled = false
    @State var attachments: [OutboxAttachment] = []
    @State var pickingFiles = false
    /// The files being picked are images to show in the text.
    @State private var pickingImages = false
    @State var dropTargeted = false
    /// The message answered or forwarded, when it has formatting to keep.
    @State private var original: ComposeOriginal?
    /// Fetching what the message quotes and forwards; sending waits for it.
    @State private var loading: Task<Void, Never>?
    /// Names the draft: the same one is saved again and again.
    @State private var draftId = UUID().uuidString.lowercased()
    /// The draft this window was opened with.
    @State private var opened: OutboxItem?
    /// The message as it was when nothing had been written.
    @State private var baseline: Snapshot?
    /// Sent or discarded: nothing is left to keep.
    @State private var finished = false
    @State private var signature = ""
    /// Asking about a forgotten attachment, and when to send without it.
    @State private var askingForFile = false
    @State private var askedTime: Date?
    @State private var scheduling = false
    /// Picking a template to insert.
    @State private var choosing = false
    @Environment(\.scenePhase) private var scenePhase

    private var owningAccount: Account? {
        draft.loginAccountId.flatMap { id in model.accounts.first { $0.id == id } } ?? model.account
    }

    private var canSend: Bool {
        !sending && owningAccount != nil && !(MessageText.addresses(to) + MessageText.addresses(cc) + MessageText.addresses(bcc)).isEmpty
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
                if let owningAccount { RecipientSuggestions(account: owningAccount, field: $to) }
                composeDivider
                composeFieldRow(label: String(localized: "Cc:")) {
                    TextField("", text: $cc)
                        .textFieldStyle(.plain)
                        .font(.system(size: 13.5))
                        .foregroundStyle(GmailPalette.ink)
                        .accessibilityIdentifier("cc")
                }
                if let owningAccount { RecipientSuggestions(account: owningAccount, field: $cc) }
                composeDivider
                composeFieldRow(label: String(localized: "Bcc:")) {
                    TextField("", text: $bcc)
                        .textFieldStyle(.plain)
                        .font(.system(size: 13.5))
                        .foregroundStyle(GmailPalette.ink)
                        .accessibilityIdentifier("bcc")
                }
                if let owningAccount { RecipientSuggestions(account: owningAccount, field: $bcc) }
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
                if editor.text.isEmpty, editor.format.list == nil {
                    Text("Compose email")
                        .font(.system(size: 14))
                        .foregroundStyle(GmailPalette.secondaryText.opacity(0.65))
                        .padding(.horizontal, 21)
                        .padding(.vertical, 12)
                        .allowsHitTesting(false)
                }
                ComposeTextView(editor: editor)
            }
            .frame(maxWidth: .infinity, maxHeight: .infinity)

            // The original, as it goes along under the text.
            if let original, let owningAccount {
                composeDivider
                HStack {
                    Text(original.quote.barred || original.quote.whole == true ? "Original message" : "Forwarded message")
                        .font(.system(size: 12, weight: .medium))
                        .foregroundStyle(GmailPalette.secondaryText)
                    Spacer()
                    Button { self.original = nil } label: {
                        Image(systemName: "xmark").font(.system(size: 11)).foregroundStyle(GmailPalette.secondaryText).frame(width: 24, height: 24)
                    }
                    .buttonStyle(GmailIconHoverButtonStyle())
                    .help("Remove")
                    .accessibilityLabel("Remove")
                    .accessibilityIdentifier("removeQuote")
                }
                .padding(.horizontal, 18)
                .padding(.vertical, 4)
                ScrollView {
                    HTMLMessageBody(account: owningAccount, email: original.email, html: original.html, showsAttachments: false) { _ in }
                        .padding(.horizontal, 21)
                        .padding(.bottom, 12)
                }
                .frame(minHeight: 80, idealHeight: 200, maxHeight: 220)
            }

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

            FormatBar(editor: editor)
                .background(GmailPalette.surfaceSubtle, in: RoundedRectangle(cornerRadius: 10))
                .padding(.horizontal, 12)
                .padding(.top, 8)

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
                    pickingImages = false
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

                Button {
                    pickingImages = true
                    pickingFiles = true
                } label: {
                    Image(systemName: "photo")
                        .font(.system(size: 14))
                        .foregroundStyle(GmailPalette.secondaryText)
                        .frame(width: 30, height: 30)
                }
                .buttonStyle(GmailIconHoverButtonStyle())
                .help("Insert image")
                .accessibilityLabel("Insert image")
                .accessibilityIdentifier("insertImage")

                Button { choosing = true } label: {
                    Image(systemName: "doc.text")
                        .font(.system(size: 14))
                        .foregroundStyle(GmailPalette.secondaryText)
                        .frame(width: 30, height: 30)
                }
                .buttonStyle(GmailIconHoverButtonStyle())
                .disabled(owningAccount == nil)
                .help("Insert a template")
                .accessibilityLabel("Insert a template")
                .accessibilityIdentifier("insertTemplate")

                if canSchedule {
                    Button { scheduling = true } label: {
                        Image(systemName: "calendar.badge.clock")
                            .font(.system(size: 14))
                            .foregroundStyle(GmailPalette.secondaryText)
                            .frame(width: 30, height: 30)
                    }
                    .buttonStyle(GmailIconHoverButtonStyle())
                    .disabled(!canSend)
                    .help("Schedule Send")
                    .accessibilityLabel("Schedule Send")
                    .accessibilityIdentifier("scheduleSend")
                }

                Spacer()

                Button {
                    discard()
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
        .fileImporter(isPresented: $pickingFiles, allowedContentTypes: pickingImages ? [.jpeg, .png, .gif, .heic] : [.item], allowsMultipleSelection: true) { result in
            switch result {
            case let .success(urls): if pickingImages { insertImages(urls) } else { attach(urls) }
            case let .failure(e): error = e.localizedDescription
            }
        }
        // Files dropped anywhere on the window are attached.
        .dropDestination(for: URL.self) { urls, _ in
            let files = urls.filter(\.isFileURL)
            guard !files.isEmpty else { return false }
            attach(files)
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
        .onAppear {
            editor.onPasteImage = { insertPasted($0) }
            editor.onDetach = { attachments.append($0) }
            fill()
        }
        .asksForAttachment($askingForFile) { Task { await send(at: askedTime, asked: true) } }
        .sheet(isPresented: $scheduling) {
            ScheduleSheet(title: "Schedule Send") { date in Task { await send(at: date) } }
        }
        .sheet(isPresented: $choosing) {
            if let owningAccount { TemplatePicker(account: owningAccount, pick: use) }
        }
        // Kept a moment after writing stops, when the app is left, and when
        // the window closes.
        .task(id: snapshot) {
            guard changed else { return }
            try? await Task.sleep(for: .seconds(2))
            if !Task.isCancelled { save() }
        }
        .onChange(of: scenePhase) { _, phase in if phase != .active { save() } }
        .onDisappear {
            save()
            // They hold this view, which holds the editor.
            editor.onPasteImage = { _ in }
            editor.onDetach = { _ in }
        }
        // Signed out while writing: the draft has nowhere to go.
        .onChange(of: owningAccount == nil) { _, out in if out { dismissWindow() } }
    }

    /// Puts a template's text at the cursor, and its subject where there is
    /// none.
    private func use(_ t: MailTemplate) {
        if subject.trimmingCharacters(in: .whitespaces).isEmpty { subject = t.subject }
        if !t.body.isEmpty { editor.insert(RichText(plain: t.body)) }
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

    private func attach(_ urls: [URL]) {
        error = AttachmentChips.add(urls, to: &attachments, besides: editor.imageSize)
    }

    private func insertImages(_ urls: [URL]) {
        var files: [OutboxAttachment] = []
        error = AttachmentChips.add(urls, to: &files, besides: editor.imageSize + attachments.reduce(0) { $0 + $1.size })
        for file in files where !editor.insert(file) { error = String(localized: "The image could not be read.") }
    }

    /// An image pasted into the text.
    private func insertPasted(_ file: OutboxAttachment) {
        if editor.imageSize + attachments.reduce(0, { $0 + $1.size }) + file.size > OutboxAttachment.maxTotalSize {
            error = AttachmentChips.tooLarge
        } else if !editor.insert(file) {
            error = String(localized: "The image could not be read.")
        }
    }

    func fill() {
        guard !filled else { return }
        filled = true
        guard let owner = owningAccount else { return }
        if let id = draft.draftEmail {
            Task { await reopen(id, owner) }
            return
        }
        let sign = owner.store.richSignature(account: draft.accountId)
        signature = sign.text
        editor.restore(sign, images: [])
        if let url = draft.mailto {
            let m = MailtoDraft(url)
            (to, cc, subject) = (m.to, m.cc, m.subject)
            editor.restore(RichText(plain: m.body) + sign, images: [])
        } else if let id = draft.forward, let f = try? owner.store.email(id) {
            subject = MessageText.forwardSubject(f.subject)
            loading = Task { await quote(f, owner, forward: true) }
        } else if let id = draft.replyTo, let r = try? owner.store.email(id) {
            let sync = owner.sync
            Task { inReplyTo = try? await sync.messageIdHeader(of: r) }
            let who = Reply.recipients(r, mine: (try? owner.store.myAddresses()) ?? [], all: draft.replyAll == true)
            to = who.to.map(\.email).joined(separator: ", ")
            cc = who.cc.map(\.email).joined(separator: ", ")
            subject = MessageText.replySubject(r.subject)
            loading = Task { await quote(r, owner, forward: false) }
        }
        baseline = snapshot
    }

    /// Puts the original under the text: as it looks when it has
    /// formatting, else as quoted text.
    private func quote(_ source: Email, _ owner: Account, forward: Bool) async {
        var e = source
        // Mail older than what is kept offline has no body yet.
        if MessageText.plain(e) == nil {
            try? await owner.sync.fetchBody(e)
            e = (try? owner.store.email(source.id)) ?? e
        }
        let html = MessageHTML.source(e)
        var doc: EmailHTML.Result?
        if let html { doc = await Task.detached(priority: .userInitiated) { EmailHTML.sanitize(html) }.value }
        let plain = forward ? MessageText.forwardBody(e) : MessageText.replyBody(e)
        let header = forward ? MessageText.forwardHeader(e) : [MessageText.replyHeader(e)]
        untouched {
            if let html, let doc {
                original = ComposeOriginal(email: e, html: html, quote: ComposeBody.Quote(doc, parts: [], header: header, barred: !forward, text: plain))
            } else {
                editor.append(plain)
            }
        }
        guard forward || !(doc?.cids.isEmpty ?? true) else { return }
        do {
            let parts = try await owner.sync.attachments(of: e)
            if let doc, original != nil {
                original?.quote = ComposeBody.Quote(doc, parts: parts, header: header, barred: !forward, text: plain)
            }
            if forward {
                // The message's files go along; they stay on the server.
                let shown = Set((doc?.cids ?? []).map { $0.lowercased() })
                let files = parts.filter { p in
                    guard let cid = p.cid else { return true }
                    return doc == nil ? p.disposition != "inline" : !shown.contains(cid.lowercased())
                }
                untouched { attachments += files.map { OutboxAttachment(forwarding: $0) } }
            }
        } catch {
            self.error = forward
                ? String(localized: "The attachments of the forwarded message could not be loaded.")
                : String(localized: "The images of the quoted message could not be loaded.")
        }
    }

    // MARK: Draft

    /// What is written, to tell whether it changed.
    private struct Snapshot: Equatable {
        var to, cc, bcc, subject: String
        var content: RichText
        var images, attachments: [String]
        var quoted: Bool
    }

    private var snapshot: Snapshot {
        Snapshot(to: to, cc: cc, bcc: bcc, subject: subject, content: editor.content, images: editor.images.map(\.id), attachments: attachments.map(\.id), quoted: original != nil)
    }

    private var changed: Bool { baseline != nil && snapshot != baseline }

    /// Makes a change of the app's own, which is not writing.
    private func untouched(_ change: () -> Void) {
        let before = changed
        change()
        if !before { baseline = snapshot }
    }

    private func reopen(_ id: String, _ owner: Account) async {
        do {
            guard let row = try owner.store.email(id) else { return dismissWindow() }
            let d = try await owner.sync.draft(for: row)
            let state = d.item.compose
            draftId = d.item.id
            opened = d.item
            inReplyTo = d.item.inReplyTo
            subject = d.item.subject
            to = state?.to ?? d.item.to.map(\.email).joined(separator: ", ")
            cc = state?.cc ?? d.item.cc.map(\.email).joined(separator: ", ")
            bcc = state?.bcc ?? d.item.bcc.map(\.email).joined(separator: ", ")
            original = state?.original
            let placed = state?.images ?? []
            let images = placed.compactMap { p in
                d.attachments.first { $0.id == p.id }.map { ComposeBody.InlineImage(file: $0, width: p.width) }
            }
            editor.restore(state?.content(images) ?? RichText(plain: d.item.body), images: images)
            let elsewhere = Set(placed.map(\.id) + (state?.original?.quote.files.map(\.id) ?? []))
            attachments = d.attachments.filter { !elsewhere.contains($0.id) }.map { a in
                var file = a
                file.cid = nil
                return file
            }
            baseline = snapshot
        } catch {
            self.error = error.localizedDescription
        }
    }

    /// The message as it is now, with its files.
    private func composed() -> (OutboxItem, [OutboxAttachment]) {
        let quote = original?.quote
        // An image copied within the text is sent once.
        var inline: [OutboxAttachment] = []
        for file in editor.images.map(\.file) + (quote?.files ?? []) where !inline.contains(where: { $0.id == file.id }) {
            inline.append(file)
        }
        let state = ComposeState(to: to, cc: cc, bcc: bcc, text: editor.text, images: editor.images.map { .init(id: $0.id, width: $0.width) },
                                 original: original, rich: editor.content)
        let item = OutboxItem(id: draftId, account: draft.accountId, to: MessageText.addresses(to), cc: MessageText.addresses(cc), bcc: MessageText.addresses(bcc),
                              subject: subject, body: ComposeBody.text(editor.content, quote: quote),
                              bodyHTML: ComposeBody.html(editor.content, quote: quote), inReplyTo: inReplyTo,
                              replyEmailId: draft.replyTo ?? opened?.replyEmailId, draftEmailId: opened?.draftEmailId, compose: state)
        return (item, attachments + inline)
    }

    /// Keeps what is written as a draft, unless nothing changed.
    private func save() {
        guard !finished, !sending, changed, let owner = owningAccount else { return }
        baseline = snapshot
        let (item, files) = composed()
        let model = self.model
        let empty = attachments.isEmpty && original == nil && [to, cc, bcc, subject, editor.text == signature ? "" : editor.text]
            .allSatisfy { $0.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty }
        Task {
            if empty {
                await model.discardDraft(item, in: owner)
            } else {
                await model.saveDraft(item, attachments: files, in: owner)
            }
        }
    }

    private func discard() {
        finished = true
        if let owner = owningAccount {
            let (item, _) = composed()
            let model = self.model
            Task { await model.discardDraft(item, in: owner) }
        }
        dismissWindow()
    }

    private var canSchedule: Bool {
        ((try? owningAccount?.store.mailboxes(account: draft.accountId)) ?? []).contains { $0.role == "scheduled" }
    }

    func send(at date: Date? = nil, asked: Bool = false) async {
        if !asked, attachments.isEmpty, editor.images.isEmpty,
           AttachmentReminder.mentions((original == nil ? subject : "") + "\n" + (signature.isEmpty ? editor.text : editor.text.replacingOccurrences(of: signature, with: ""))) {
            // The sheet for the time is still closing.
            if date != nil { try? await Task.sleep(for: .milliseconds(600)) }
            askedTime = date
            askingForFile = true
            return
        }
        guard let owner = owningAccount else { return }
        sending = true
        defer { sending = false }
        let shown = error
        await loading?.value
        // Files or images that could not be fetched meanwhile: say so
        // rather than send without them.
        if error != nil, error != shown { return }
        let (built, files) = composed()
        var item = built
        item.sendAt = date
        do {
            finished = true
            // Sending goes on after the window closes.
            try model.queue(item, attachments: files, from: owner)
            dismissWindow()
        } catch {
            finished = false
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
