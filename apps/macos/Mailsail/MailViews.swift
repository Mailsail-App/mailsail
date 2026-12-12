import AppKit
import MailsailKit
import SwiftUI

// MARK: - Gmail Desktop Theme Tokens

enum GmailPalette {
    static let chrome = adaptive(light: 0xF6F8FC, dark: 0x1F1F1F)
    static let surface = adaptive(light: 0xFFFFFF, dark: 0x292A2D)
    static let surfaceSubtle = adaptive(light: 0xF1F4F9, dark: 0x303134)
    static let surfaceHover = adaptive(light: 0xEAEFF7, dark: 0x35363A)
    static let searchBar = adaptive(light: 0xEAF1FB, dark: 0x2D2E30)
    static let searchBarFocused = adaptive(light: 0xFFFFFF, dark: 0x35363A)
    static let activePill = adaptive(light: 0xD3E3FD, dark: 0x31476B)
    static let activePillText = adaptive(light: 0x041E49, dark: 0xD3E3FD)
    static let selectedRow = adaptive(light: 0xEAF1FB, dark: 0x26354D)
    static let composeFill = adaptive(light: 0xC2E7FF, dark: 0x2B4C7E)
    static let composeText = adaptive(light: 0x001D35, dark: 0xD3E3FD)
    static let accent = adaptive(light: 0x1A73E8, dark: 0x8AB4F8)
    static let accentButtonText = adaptive(light: 0xFFFFFF, dark: 0x062E6F)
    static let border = adaptive(light: 0xE1E5EC, dark: 0x3C4043)
    static let hairline = adaptive(light: 0xEEF1F6, dark: 0x323438)
    static let chipFill = adaptive(light: 0xEFF3F8, dark: 0x35363A)
    static let star = adaptive(light: 0xF4B400, dark: 0xFDD663)
    static let danger = adaptive(light: 0xD93025, dark: 0xF28B82)
    static let ink = adaptive(light: 0x1F1F1F, dark: 0xE8EAED)
    static let secondaryText = adaptive(light: 0x5F6368, dark: 0x9AA0A6)

    static let avatarColors: [Color] = [
        Color(red: 0.10, green: 0.45, blue: 0.91),
        Color(red: 0.85, green: 0.19, blue: 0.15),
        Color(red: 0.09, green: 0.50, blue: 0.22),
        Color(red: 0.58, green: 0.20, blue: 0.72),
        Color(red: 0.91, green: 0.44, blue: 0.04),
        Color(red: 0.00, green: 0.54, blue: 0.48),
        Color(red: 0.25, green: 0.32, blue: 0.71),
        Color(red: 0.76, green: 0.09, blue: 0.36),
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
        ZStack {
            Circle().fill(fillColor)
            Text(initials)
                .font(.system(size: size * 0.40, weight: .semibold, design: .rounded))
                .foregroundStyle(.white)
        }
        .frame(width: size, height: size)
        .accessibilityHidden(true)
    }
}

// MARK: - Main Gmail Desktop Shell

/// The main window: top Gmail search bar, collapsible left pill sidebar,
/// and a unified rounded card split between the message list and reader.
struct MailView: View {
    static let allInboxesID = "__all_inboxes__"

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
    @State var sidebarVisible = true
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
                        .frame(width: 224)
                        .transition(.move(edge: .leading).combined(with: .opacity))
                }
                mainCard
                    .padding(.leading, sidebarVisible ? 0 : 12)
                    .padding(.trailing, 12)
                    .padding(.bottom, 12)
            }
            .frame(maxWidth: .infinity, maxHeight: .infinity)
        }
        .background(GmailPalette.chrome)
        .focusedSceneValue(\.mail, MailFocus(account: readerAccount, accountId: email?.accountId ?? activeAccountId, email: email))
        .task {
            do {
                for try await all in MailboxGroup.observe(account) {
                    groups = all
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
            }
        }
    }

    // MARK: Top Gmail Bar

    private var topBar: some View {
        HStack(spacing: 10) {
            // Left sidebar toggle + brand (flush left, aligned with Compose & sidebar width)
            HStack(spacing: 10) {
                Button {
                    withAnimation(.snappy(duration: 0.2)) { sidebarVisible.toggle() }
                } label: {
                    Image(systemName: "line.3.horizontal")
                        .font(.system(size: 14, weight: .medium))
                        .foregroundStyle(GmailPalette.secondaryText)
                        .frame(width: 30, height: 30)
                        .contentShape(Circle())
                }
                .buttonStyle(GmailIconHoverButtonStyle())
                .help("Toggle Sidebar")

                HStack(spacing: 7) {
                    ZStack {
                        RoundedRectangle(cornerRadius: 7, style: .continuous)
                            .fill(GmailPalette.accent)
                            .frame(width: 24, height: 24)
                        Image(systemName: "sailboat.fill")
                            .font(.system(size: 12, weight: .semibold))
                            .foregroundStyle(.white)
                    }
                    Text("Mailsail")
                        .font(.system(size: 16, weight: .semibold))
                        .foregroundStyle(GmailPalette.ink)
                }
            }
            .frame(width: 202, alignment: .leading)

            // Center Gmail pill search bar
            HStack(spacing: 8) {
                Image(systemName: "magnifyingglass")
                    .font(.system(size: 12.5, weight: .medium))
                    .foregroundStyle(GmailPalette.secondaryText)
                TextField("Search in mail", text: $searchText)
                    .textFieldStyle(.plain)
                    .focusEffectDisabled()
                    .font(.system(size: 13))
                    .foregroundStyle(GmailPalette.ink)
                    .focused($searchFocused)
                    .accessibilityIdentifier("search")
                if !searchText.isEmpty {
                    Button {
                        searchText = ""
                    } label: {
                        Image(systemName: "xmark.circle.fill")
                            .font(.system(size: 12.5))
                            .foregroundStyle(GmailPalette.secondaryText)
                    }
                    .buttonStyle(.plain)
                }
            }
            .padding(.horizontal, 13)
            .frame(height: 32)
            .frame(maxWidth: 520)
            .background(
                Capsule()
                    .fill(searchFocused ? GmailPalette.searchBarFocused : GmailPalette.searchBar)
                    .overlay(
                        Capsule()
                            .stroke(searchFocused ? GmailPalette.accent.opacity(0.55) : GmailPalette.border.opacity(0.55), lineWidth: 1)
                    )
            )
            .shadow(color: searchFocused ? .black.opacity(0.10) : .clear, radius: 6, y: 2)

            Spacer(minLength: 12)

            // Right utility icons + account avatar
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
                .accessibilityIdentifier("settings")

                Button {
                    showAccountPopover.toggle()
                } label: {
                    SenderAvatar(name: account.user.displayName ?? "", email: account.user.email, size: 28)
                        .overlay(Circle().stroke(GmailPalette.border, lineWidth: 1))
                        .padding(2)
                }
                .buttonStyle(.plain)
                .help(account.user.email)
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
        .padding(.leading, 12)
        .padding(.trailing, 14)
        .frame(height: 44)
        .background(
            ZStack {
                GmailPalette.chrome
                WindowDragArea()
            }
        )
    }

    // MARK: Left Gmail Sidebar

    private var sidebar: some View {
        VStack(alignment: .leading, spacing: 0) {
            // Signature Gmail Compose pill button
            Button {
                if let id = activeAccountId {
                    openWindow(id: "compose", value: Draft(accountId: id, loginAccountId: account.id))
                }
            } label: {
                HStack(spacing: 10) {
                    Image(systemName: "pencil")
                        .font(.system(size: 15, weight: .semibold))
                    Text("Compose")
                        .font(.system(size: 13.5, weight: .semibold))
                }
                .foregroundStyle(GmailPalette.composeText)
                .padding(.horizontal, 20)
                .frame(height: 44)
                .background(
                    RoundedRectangle(cornerRadius: 14, style: .continuous)
                        .fill(GmailPalette.composeFill)
                )
                .shadow(color: .black.opacity(0.08), radius: 4, y: 1)
            }
            .buttonStyle(.plain)
            .disabled(activeAccountId == nil)
            .padding(.leading, 12)
            .padding(.top, 4)
            .padding(.bottom, 14)
            .help("New Message")
            .accessibilityIdentifier("compose")

            ScrollView {
                VStack(alignment: .leading, spacing: 2) {
                    GmailCustomSidebarRow(
                        title: String(localized: "All Inboxes"),
                        icon: isAllInboxes ? "tray.2.fill" : "tray.2",
                        unreadCount: totalAllInboxesUnread,
                        isSelected: isAllInboxes,
                        identifier: "mailbox-all-inboxes"
                    ) {
                        mailboxID = Self.allInboxesID
                    }
                    .padding(.bottom, 6)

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
                        if groups.count > 1 {
                            Text(group.name.uppercased())
                                .font(.system(size: 10.5, weight: .semibold))
                                .tracking(0.5)
                                .foregroundStyle(GmailPalette.secondaryText)
                                .padding(.horizontal, 20)
                                .padding(.top, 12)
                                .padding(.bottom, 4)
                        }
                        ForEach(group.mailboxes) { m in
                            GmailSidebarRow(
                                mailbox: m,
                                isSelected: mailboxID == m.id
                            ) {
                                mailboxID = m.id
                            }
                        }
                    }
                }
                .padding(.trailing, 10)
                .padding(.bottom, 12)
            }

            StatusBar()
                .clipShape(RoundedRectangle(cornerRadius: 10, style: .continuous))
                .padding(.horizontal, 10)
                .padding(.bottom, 10)
        }
        .background(GmailPalette.chrome)
    }

    // MARK: Rounded Content Card (List + Reader)

    private var mainCard: some View {
        HStack(spacing: 0) {
            Group {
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
            }
            .frame(width: 340)

            Rectangle()
                .fill(GmailPalette.border)
                .frame(width: 1)

            Group {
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
            .frame(maxWidth: .infinity, maxHeight: .infinity)
        }
        .background(GmailPalette.surface)
        .clipShape(RoundedRectangle(cornerRadius: 16, style: .continuous))
        .overlay(
            RoundedRectangle(cornerRadius: 16, style: .continuous)
                .stroke(GmailPalette.border, lineWidth: 1)
        )
    }

    private var emptyReader: some View {
        VStack(spacing: 12) {
            ZStack {
                Circle()
                    .fill(GmailPalette.surfaceSubtle)
                    .frame(width: 56, height: 56)
                Image(systemName: "envelope.open")
                    .font(.system(size: 22, weight: .regular))
                    .foregroundStyle(GmailPalette.secondaryText)
            }
            Text("No message selected")
                .font(.system(size: 14, weight: .medium))
                .foregroundStyle(GmailPalette.secondaryText)
        }
        .frame(maxWidth: .infinity, maxHeight: .infinity)
    }
}

// MARK: - Sidebar Row

private struct GmailCustomSidebarRow: View {
    let title: String
    let icon: String
    let unreadCount: Int
    let isSelected: Bool
    let identifier: String
    let action: () -> Void
    @State private var hovering = false

    var body: some View {
        Button(action: action) {
            HStack(spacing: 12) {
                Image(systemName: icon)
                    .font(.system(size: 14, weight: isSelected ? .semibold : .regular))
                    .frame(width: 18)
                Text(title)
                    .font(.system(size: 13.5, weight: isSelected || unreadCount > 0 ? .semibold : .regular))
                    .lineLimit(1)
                Spacer(minLength: 6)
                if unreadCount > 0 {
                    Text("\(unreadCount)")
                        .font(.system(size: 11.5, weight: .semibold))
                        .monospacedDigit()
                }
            }
            .foregroundStyle(isSelected ? GmailPalette.activePillText : GmailPalette.ink)
            .padding(.leading, 18)
            .padding(.trailing, 14)
            .frame(height: 34)
            .background(
                UnevenRoundedRectangle(
                    topLeadingRadius: 0,
                    bottomLeadingRadius: 0,
                    bottomTrailingRadius: 17,
                    topTrailingRadius: 17,
                    style: .continuous
                )
                .fill(isSelected ? GmailPalette.activePill : (hovering ? GmailPalette.surfaceHover : .clear))
            )
            .contentShape(Rectangle())
        }
        .buttonStyle(.plain)
        .onHover { hovering = $0 }
        .accessibilityIdentifier(identifier)
    }
}

private struct GmailSidebarRow: View {
    let mailbox: Mailbox
    let isSelected: Bool
    let action: () -> Void
    @State private var hovering = false

    private static func iconName(_ role: String?, filled: Bool) -> String {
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

    var body: some View {
        Button(action: action) {
            HStack(spacing: 12) {
                Image(systemName: Self.iconName(mailbox.role, filled: isSelected))
                    .font(.system(size: 14, weight: isSelected ? .semibold : .regular))
                    .frame(width: 18)
                Text(MailboxStyle.name(mailbox))
                    .font(.system(size: 13.5, weight: isSelected || mailbox.unreadEmails > 0 ? .semibold : .regular))
                    .lineLimit(1)
                Spacer(minLength: 6)
                if mailbox.unreadEmails > 0 {
                    Text("\(mailbox.unreadEmails)")
                        .font(.system(size: 11.5, weight: .semibold))
                        .monospacedDigit()
                }
            }
            .foregroundStyle(isSelected ? GmailPalette.activePillText : GmailPalette.ink)
            .padding(.leading, 18)
            .padding(.trailing, 14)
            .frame(height: 34)
            .background(
                UnevenRoundedRectangle(
                    topLeadingRadius: 0,
                    bottomLeadingRadius: 0,
                    bottomTrailingRadius: 17,
                    topTrailingRadius: 17,
                    style: .continuous
                )
                .fill(isSelected ? GmailPalette.activePill : (hovering ? GmailPalette.surfaceHover : .clear))
            )
            .contentShape(Rectangle())
        }
        .buttonStyle(.plain)
        .onHover { hovering = $0 }
        .accessibilityIdentifier(mailbox.role.map { "mailbox-\($0)" } ?? "mailbox")
    }
}

// MARK: - Account Popover (Mailflare / Gmail Style)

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
                                Text(acct.server.host() ?? "")
                                    .font(.system(size: 10.5))
                                    .foregroundStyle(GmailPalette.secondaryText.opacity(0.8))
                                    .lineLimit(1)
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
        VStack(spacing: 0) {
            // Pane header
            HStack(spacing: 8) {
                Text(MailboxStyle.name(mailbox))
                    .font(.system(size: 14, weight: .semibold))
                    .foregroundStyle(GmailPalette.ink)
                    .lineLimit(1)
                Spacer()
                if !filteredEmails.isEmpty {
                    Text("\(filteredEmails.count)")
                        .font(.system(size: 11.5))
                        .monospacedDigit()
                        .foregroundStyle(GmailPalette.secondaryText)
                }
                Button {
                    unreadOnly.toggle()
                } label: {
                    Image(systemName: unreadOnly ? "line.3.horizontal.decrease.circle.fill" : "line.3.horizontal.decrease.circle")
                        .font(.system(size: 13.5))
                        .foregroundStyle(unreadOnly ? GmailPalette.accent : GmailPalette.secondaryText)
                        .frame(width: 26, height: 26)
                }
                .buttonStyle(GmailIconHoverButtonStyle())
                .help(unreadOnly ? "Show all messages" : "Unread only")
            }
            .padding(.horizontal, 14)
            .frame(height: 44)

            Rectangle()
                .fill(GmailPalette.hairline)
                .frame(height: 1)

            // Message rows
            ScrollView {
                LazyVStack(spacing: 0) {
                    ForEach(filteredEmails) { e in
                        GmailDesktopMessageRow(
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
                if filteredEmails.isEmpty {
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
            HStack(spacing: 8) {
                Text("All Inboxes")
                    .font(.system(size: 14, weight: .semibold))
                    .foregroundStyle(GmailPalette.ink)
                    .lineLimit(1)
                Spacer()
                if !items.isEmpty {
                    Text("\(items.count)")
                        .font(.system(size: 11.5))
                        .monospacedDigit()
                        .foregroundStyle(GmailPalette.secondaryText)
                }
                Button {
                    unreadOnly.toggle()
                } label: {
                    Image(systemName: unreadOnly ? "line.3.horizontal.decrease.circle.fill" : "line.3.horizontal.decrease.circle")
                        .font(.system(size: 13.5))
                        .foregroundStyle(unreadOnly ? GmailPalette.accent : GmailPalette.secondaryText)
                        .frame(width: 26, height: 26)
                }
                .buttonStyle(GmailIconHoverButtonStyle())
                .help(unreadOnly ? "Show all messages" : "Unread only")
            }
            .padding(.horizontal, 14)
            .frame(height: 44)

            Rectangle()
                .fill(GmailPalette.hairline)
                .frame(height: 1)

            ScrollView {
                LazyVStack(spacing: 0) {
                    ForEach(items) { item in
                        let isSelected = selectedAccountID == item.account.id && selectedEmailID == item.email.id
                        GmailDesktopMessageRow(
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

private struct GmailDesktopMessageRow: View {
    let email: Email
    var accountBadge: String? = nil
    let isSelected: Bool
    let onSelect: () -> Void
    let onToggleRead: () -> Void
    let onToggleFlag: () -> Void
    let onTrash: () -> Void
    @State private var hovering = false

    var body: some View {
        ZStack(alignment: .leading) {
            Rectangle()
                .fill(isSelected ? GmailPalette.selectedRow : (hovering ? GmailPalette.surfaceHover : .clear))

            if isSelected {
                Rectangle()
                    .fill(GmailPalette.accent)
                    .frame(width: 3)
            }

            HStack(alignment: .top, spacing: 10) {
                SenderAvatar(
                    name: email.fromName ?? "",
                    email: email.fromEmail ?? email.from?.display ?? "",
                    size: 32
                )
                .padding(.top, 2)

                VStack(alignment: .leading, spacing: 2.5) {
                    HStack(alignment: .center, spacing: 6) {
                        if email.isUnread {
                            Circle()
                                .fill(GmailPalette.accent)
                                .frame(width: 6, height: 6)
                        }
                        Text(email.from?.display ?? String(localized: "(no sender)"))
                            .font(.system(size: 13, weight: email.isUnread ? .bold : .medium))
                            .foregroundStyle(GmailPalette.ink)
                            .lineLimit(1)

                        Spacer(minLength: 4)

                        if hovering {
                            HStack(spacing: 2) {
                                rowActionIcon(
                                    email.isUnread ? "envelope.open" : "envelope.badge",
                                    help: email.isUnread ? "Mark as Read" : "Mark as Unread",
                                    action: onToggleRead
                                )
                                rowActionIcon(
                                    email.isFlagged ? "star.fill" : "star",
                                    tint: email.isFlagged ? GmailPalette.star : nil,
                                    help: email.isFlagged ? "Unflag" : "Flag",
                                    action: onToggleFlag
                                )
                                rowActionIcon("trash", tint: GmailPalette.danger, help: "Move to Trash", action: onTrash)
                            }
                        } else {
                            if email.hasAttachment {
                                Image(systemName: "paperclip")
                                    .font(.system(size: 10.5))
                                    .foregroundStyle(GmailPalette.secondaryText)
                            }
                            Text(email.receivedAt, format: MessageRow.dateStyle(email.receivedAt))
                                .font(.system(size: 11, weight: email.isUnread ? .semibold : .regular))
                                .monospacedDigit()
                                .foregroundStyle(email.isUnread ? GmailPalette.accent : GmailPalette.secondaryText)
                        }
                    }

                    HStack(alignment: .top, spacing: 6) {
                        VStack(alignment: .leading, spacing: 2) {
                            Text(email.subject.isEmpty ? String(localized: "(no subject)") : email.subject)
                                .font(.system(size: 12.5, weight: email.isUnread ? .semibold : .regular))
                                .foregroundStyle(email.isUnread ? GmailPalette.ink : GmailPalette.ink.opacity(0.9))
                                .lineLimit(1)

                            if !email.preview.isEmpty {
                                Text(email.preview)
                                    .font(.system(size: 12))
                                    .foregroundStyle(GmailPalette.secondaryText)
                                    .lineLimit(1)
                            }

                            if let accountBadge, !accountBadge.isEmpty {
                                Text(accountBadge)
                                    .font(.system(size: 10, weight: .medium))
                                    .foregroundStyle(GmailPalette.secondaryText)
                                    .lineLimit(1)
                                    .padding(.horizontal, 6)
                                    .padding(.vertical, 1.5)
                                    .background(
                                        Capsule()
                                            .fill(GmailPalette.chipFill)
                                    )
                                    .padding(.top, 2)
                            }
                        }

                        Spacer(minLength: 4)

                        if !hovering && email.isFlagged {
                            Button(action: onToggleFlag) {
                                Image(systemName: "star.fill")
                                    .font(.system(size: 12))
                                    .foregroundStyle(GmailPalette.star)
                            }
                            .buttonStyle(.plain)
                            .padding(.top, 2)
                        }
                    }
                }
            }
            .padding(.horizontal, 14)
            .padding(.vertical, 10)
        }
        .overlay(alignment: .bottom) {
            Rectangle()
                .fill(GmailPalette.hairline)
                .frame(height: 1)
                .padding(.leading, 56)
        }
        .contentShape(Rectangle())
        .onTapGesture(perform: onSelect)
        .onHover { hovering = $0 }
        .accessibilityElement(children: .combine)
        .accessibilityAddTraits(.isButton)
        .accessibilityIdentifier("message")
    }

    private func rowActionIcon(_ systemName: String, tint: Color? = nil, help: String, action: @escaping () -> Void) -> some View {
        Button(action: action) {
            Image(systemName: systemName)
                .font(.system(size: 11.5))
                .foregroundStyle(tint ?? GmailPalette.secondaryText)
                .frame(width: 22, height: 22)
                .background(Circle().fill(GmailPalette.surface.opacity(0.85)))
        }
        .buttonStyle(.plain)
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
    @State private var showDetails = false

    var body: some View {
        let e = email
        VStack(spacing: 0) {
            // Reader top toolbar (Gmail desktop style)
            HStack(spacing: 4) {
                readerToolbarButton(
                    systemName: "arrowshape.turn.up.left",
                    help: "Reply",
                    id: "reply"
                ) {
                    openWindow(id: "compose", value: Draft(accountId: e.accountId, loginAccountId: account.id, replyTo: e.id))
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

                Spacer()
            }
            .padding(.horizontal, 14)
            .frame(height: 44)

            Rectangle()
                .fill(GmailPalette.hairline)
                .frame(height: 1)

            // Scrollable email reading pane
            ScrollView {
                VStack(alignment: .leading, spacing: 20) {
                    // Subject + folder chip + star
                    HStack(alignment: .firstTextBaseline, spacing: 10) {
                        Text(e.subject.isEmpty ? String(localized: "(no subject)") : e.subject)
                            .font(.system(size: 22, weight: .semibold))
                            .foregroundStyle(GmailPalette.ink)
                            .textSelection(.enabled)
                            .accessibilityIdentifier("subject")

                        if let mailboxName {
                            Text(mailboxName)
                                .font(.system(size: 11, weight: .medium))
                                .foregroundStyle(GmailPalette.secondaryText)
                                .padding(.horizontal, 8)
                                .padding(.vertical, 3)
                                .background(
                                    RoundedRectangle(cornerRadius: 6, style: .continuous)
                                        .fill(GmailPalette.chipFill)
                                )
                        }

                        Spacer(minLength: 8)

                        Button {
                            act { try await account.sync.setFlagged(e, !e.isFlagged) }
                        } label: {
                            Image(systemName: e.isFlagged ? "star.fill" : "star")
                                .font(.system(size: 15))
                                .foregroundStyle(e.isFlagged ? GmailPalette.star : GmailPalette.secondaryText)
                        }
                        .buttonStyle(.plain)
                        .help(e.isFlagged ? "Unflag" : "Flag")
                    }

                    // Sender row with avatar & expandable details
                    VStack(alignment: .leading, spacing: 10) {
                        HStack(alignment: .center, spacing: 12) {
                            SenderAvatar(
                                name: e.fromName ?? "",
                                email: e.fromEmail ?? e.from?.display ?? "",
                                size: 38
                            )

                            VStack(alignment: .leading, spacing: 3) {
                                HStack(alignment: .firstTextBaseline, spacing: 6) {
                                    Text(e.from?.display ?? String(localized: "(no sender)"))
                                        .font(.system(size: 14, weight: .semibold))
                                        .foregroundStyle(GmailPalette.ink)
                                    if let addr = e.fromEmail, e.fromName?.isEmpty == false {
                                        Text("<\(addr)>")
                                            .font(.system(size: 12))
                                            .foregroundStyle(GmailPalette.secondaryText)
                                    }
                                }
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

                            Spacer(minLength: 8)

                            Text(e.receivedAt, format: .dateTime.year().month(.abbreviated).day().hour().minute())
                                .font(.system(size: 12))
                                .monospacedDigit()
                                .foregroundStyle(GmailPalette.secondaryText)

                            Button {
                                openWindow(id: "compose", value: Draft(accountId: e.accountId, loginAccountId: account.id, replyTo: e.id))
                            } label: {
                                Image(systemName: "arrowshape.turn.up.left")
                                    .font(.system(size: 13))
                                    .foregroundStyle(GmailPalette.secondaryText)
                                    .frame(width: 28, height: 28)
                            }
                            .buttonStyle(GmailIconHoverButtonStyle())
                            .help("Reply")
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

                    // Body text (seamlessly styled on the reading surface)
                    if let body = MessageText.plain(e) {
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

                    // Bottom Gmail capsule Reply bar
                    HStack(spacing: 10) {
                        Button {
                            openWindow(id: "compose", value: Draft(accountId: e.accountId, loginAccountId: account.id, replyTo: e.id))
                        } label: {
                            HStack(spacing: 6) {
                                Image(systemName: "arrowshape.turn.up.left")
                                    .font(.system(size: 12.5))
                                Text("Reply")
                                    .font(.system(size: 13, weight: .medium))
                            }
                            .foregroundStyle(GmailPalette.ink)
                            .padding(.horizontal, 18)
                            .frame(height: 36)
                            .background(
                                Capsule()
                                    .fill(GmailPalette.surfaceSubtle)
                                    .overlay(Capsule().stroke(GmailPalette.border, lineWidth: 1))
                            )
                        }
                        .buttonStyle(.plain)
                    }
                    .padding(.top, 8)
                }
                .padding(.horizontal, 32)
                .padding(.vertical, 24)
                .frame(maxWidth: 860, alignment: .leading)
                .frame(maxWidth: .infinity, alignment: .center)
            }
        }
        .background(GmailPalette.surface)
        .task {
            if email.isUnread { act { try await account.sync.setUnread(email, false) } }
            if MessageText.plain(email) == nil { try? await account.sync.fetchBodies(account: email.accountId) }
        }
    }

    private func readerToolbarButton(systemName: String, tint: Color? = nil, help: String, id: String? = nil, action: @escaping () -> Void) -> some View {
        Button(action: action) {
            Image(systemName: systemName)
                .font(.system(size: 13.5, weight: .medium))
                .foregroundStyle(tint ?? GmailPalette.secondaryText)
                .frame(width: 30, height: 30)
        }
        .buttonStyle(GmailIconHoverButtonStyle())
        .help(help)
        .accessibilityIdentifier(id ?? help)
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

    func act(_ f: @escaping @MainActor () async throws -> Void) {
        Task { do { try await f() } catch { model.handle(error) } }
    }
}

// MARK: - Compose Window (Gmail Desktop Style)

/// A compose window. Sending puts the message in the outbox: it goes out
/// now, or when the network returns.
struct ComposeWindow: View {
    let draft: Draft
    @Environment(AccountModel.self) var model
    @Environment(\.dismissWindow) var dismissWindow
    @State var to = ""
    @State var cc = ""
    @State var subject = ""
    @State var text = ""
    @State var error: String?
    @State var sending = false
    @State var filled = false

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
        guard let id = draft.replyTo, let r = try? owningAccount?.store.email(id) else { return }
        to = r.fromEmail ?? ""
        subject = MessageText.replySubject(r.subject)
        if let body = MessageText.plain(r) {
            let who = r.from?.display ?? ""
            text = "\n\n" + String(localized: "On \(r.receivedAt.formatted(date: .abbreviated, time: .shortened)), \(who) wrote:") + "\n"
                + body.split(separator: "\n", omittingEmptySubsequences: false).map { "> " + $0 }.joined(separator: "\n")
        }
    }

    func send() async {
        sending = true
        defer { sending = false }
        do {
            try await model.send(account: draft.accountId, loginAccountId: draft.loginAccountId, to: MessageText.addresses(to), cc: MessageText.addresses(cc),
                                 subject: subject, body: text, inReplyTo: nil)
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
