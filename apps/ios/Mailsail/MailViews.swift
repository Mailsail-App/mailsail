import MailsailKit
import QuickLook
import SwiftUI
import UIKit

// MARK: - Gmail-inspired visual palette & avatar helpers

enum GmailPalette {
    static let canvas = Color(UIColor { $0.userInterfaceStyle == .dark ? UIColor(red: 0.122, green: 0.122, blue: 0.122, alpha: 1) : .systemBackground })
    static let searchPill = Color(UIColor { $0.userInterfaceStyle == .dark ? UIColor(red: 0.176, green: 0.180, blue: 0.188, alpha: 1) : UIColor(red: 0.918, green: 0.945, blue: 0.984, alpha: 1) })
    static let drawerBg = Color(UIColor { $0.userInterfaceStyle == .dark ? UIColor(red: 0.145, green: 0.149, blue: 0.157, alpha: 1) : .systemBackground })
    static let drawerActive = Color(UIColor { $0.userInterfaceStyle == .dark ? UIColor(red: 0.192, green: 0.278, blue: 0.420, alpha: 1) : UIColor(red: 0.827, green: 0.890, blue: 0.992, alpha: 1) })
    static let drawerActiveInk = Color(UIColor { $0.userInterfaceStyle == .dark ? UIColor(red: 0.659, green: 0.780, blue: 0.980, alpha: 1) : UIColor(red: 0.043, green: 0.341, blue: 0.816, alpha: 1) })
    static let fabBg = Color(UIColor { $0.userInterfaceStyle == .dark ? UIColor(red: 0.192, green: 0.278, blue: 0.420, alpha: 1) : UIColor(red: 0.761, green: 0.906, blue: 1.0, alpha: 1) })
    static let fabInk = Color(UIColor { $0.userInterfaceStyle == .dark ? UIColor(red: 0.827, green: 0.890, blue: 0.992, alpha: 1) : UIColor(red: 0.0, green: 0.114, blue: 0.208, alpha: 1) })
    static let subtleCard = Color(UIColor { $0.userInterfaceStyle == .dark ? UIColor(red: 0.165, green: 0.169, blue: 0.176, alpha: 1) : UIColor(red: 0.965, green: 0.973, blue: 0.988, alpha: 1) })
    static let starGold = Color(red: 0.945, green: 0.706, blue: 0.118)
    /// Only for the Mailsail logo square; everything interactive uses `accent`.
    static let sailBlue = Color(red: 0.145, green: 0.388, blue: 0.922)
    /// The one accent colour of the app: links, toggles, checkmarks, the caret.
    static let accent = dynamic(0x0B57D0, 0xA8C7FA)
    /// Text and icons drawn on a solid `accent` background.
    static let onAccent = dynamic(0xFFFFFF, 0x062E6F)
    /// Behind a message: the subject sits on it, the message on a card.
    static let readerBackground = dynamic(0xF0F4F9, 0x131314)
    /// The message card in the reader.
    static let readerCard = dynamic(0xFFFFFF, 0x1F1F1F)
    /// The folder chip beside a subject.
    static let folderChip = dynamic(0xD3E3FD, 0x0B305F)
    static let folderChipInk = dynamic(0x0B57D0, 0xD3E3FD)
    /// The search bar's menu icon (Gmail grey, not the accent).
    static let menuIcon = dynamic(0x444746, 0xC4C7C5)

    /// Avatar background / letter pairs; dark mode uses deep fills with light letters.
    static let avatarTints: [(bg: Color, fg: Color)] = [
        (dynamic(0xC2E7FF, 0x004A77), dynamic(0x001D35, 0xC2E7FF)),
        (dynamic(0xC4EED0, 0x0F5223), dynamic(0x072711, 0xC4EED0)),
        (dynamic(0xFFDDB3, 0x6A3B00), dynamic(0x2B1700, 0xFFDDB3)),
        (dynamic(0xE8DEF8, 0x4A4458), dynamic(0x1D192B, 0xE8DEF8)),
        (dynamic(0xFDD8E0, 0x7A1F3A), dynamic(0x4F0E20, 0xFFD8E4)),
        (dynamic(0xD3E3FD, 0x1E3A73), dynamic(0x041E49, 0xD3E3FD)),
    ]

    /// Drawer open/close motion.
    static let drawerSpring = Animation.spring(response: 0.32, dampingFraction: 0.86)

    static func dynamic(_ light: UInt32, _ dark: UInt32) -> Color {
        func ui(_ hex: UInt32) -> UIColor {
            UIColor(red: CGFloat((hex >> 16) & 0xFF) / 255, green: CGFloat((hex >> 8) & 0xFF) / 255,
                    blue: CGFloat(hex & 0xFF) / 255, alpha: 1)
        }
        let l = ui(light), d = ui(dark)
        return Color(UIColor { $0.userInterfaceStyle == .dark ? d : l })
    }

    static func tint(for seed: String) -> (bg: Color, fg: Color) {
        var hash: UInt64 = 5381
        for scalar in seed.lowercased().unicodeScalars {
            hash = ((hash << 5) &+ hash) &+ UInt64(scalar.value)
        }
        return avatarTints[Int(hash % UInt64(avatarTints.count))]
    }
}

extension View {
    /// A floating control filled with the accent: tinted Liquid Glass on
    /// iOS 26, a solid fill with a soft shadow before.
    @ViewBuilder
    func floatingAccent<S: Shape>(in shape: S) -> some View {
        if #available(iOS 26.0, *) {
            self.glassEffect(.regular.tint(GmailPalette.accent).interactive(), in: shape)
        } else {
            self.background(GmailPalette.accent, in: shape)
                .shadow(color: .black.opacity(0.18), radius: 8, y: 3)
        }
    }
}

struct SenderAvatar: View {
    let name: String
    let email: String
    var size: CGFloat = 40
    /// The sender's picture on the server (`Email.avatar`), shown instead
    /// of the initials when it loads.
    var picture: String? = nil

    private var initial: String {
        let trimmed = (name.isEmpty ? email : name).trimmingCharacters(in: .whitespacesAndNewlines)
        return trimmed.first.map { String($0).uppercased() } ?? "?"
    }

    var body: some View {
        AvatarPicture(path: picture, size: size) {
            let pair = GmailPalette.tint(for: email.isEmpty ? name : email)
            Text(initial)
                .font(.system(size: size * 0.43, weight: .semibold, design: .rounded))
                .foregroundStyle(pair.fg)
                .frame(width: size, height: size)
                .background(pair.bg, in: Circle())
                .accessibilityHidden(true)
        }
    }
}

// MARK: - Root & Lock

struct RootView: View {
    @Environment(AccountModel.self) var model
    @Environment(AppLock.self) var lock
    @EnvironmentObject var delegate: AppDelegate
    @State var pairingError: String?

    var body: some View {
        ZStack {
            Group {
                if let account = model.account {
                    if lock.locked {
                        LockView()
                    } else {
                        // A fresh view per account (and per sign-in, which reopens its store),
                        // so the mailbox, list, reader and their observations all start over.
                        MailView(account: account)
                            .id(ObjectIdentifier(account))
                            .environment(\.splashCovering, delegate.splash.active)
                            .environment(\.firstSyncStart, delegate.splash.syncStarted(for: account))
                            .accessibilityHidden(delegate.splash.active)
                    }
                } else {
                    OnboardingView()
                }
            }
            // Signing in to the splash: no crossfade underneath it (the mail would show through).
            .animation(delegate.splash.active ? nil : .default, value: model.account == nil)

            // The first-open splash, over the whole window (the iPad split view too) and opaque
            // from its first frame, like the launch screen it follows.
            if delegate.splash.active, let account = model.account, !lock.locked {
                FirstOpenSplashView(account: account)
                    .id(ObjectIdentifier(account))
            }
        }
        .tint(GmailPalette.accent)
        .sheet(isPresented: $delegate.addingAccount) {
            OnboardingView(isAddingAccount: true, onFinished: { delegate.addingAccount = false })
                .tint(GmailPalette.accent)
        }
        .alert(model.account == nil ? LocalizedStringKey("Sign in to this server?") : LocalizedStringKey("Add account from this server?"),
               isPresented: Binding(get: { delegate.pendingPairing != nil },
                                    set: { if !$0 { delegate.pendingPairing = nil } }),
               presenting: delegate.pendingPairing) { link in
            Button("Sign in") { Task { await pair(link) } }
            Button("Cancel", role: .cancel) {}
        } message: { link in
            if model.account != nil {
                Text("\(link.server.host() ?? link.server.absoluteString) — this adds the account alongside your existing accounts.")
            } else {
                Text(link.server.host() ?? link.server.absoluteString)
            }
        }
        .alert("Could not sign in", isPresented: Binding(get: { pairingError != nil }, set: { if !$0 { pairingError = nil } })) {
            Button("OK") {}
        } message: {
            Text(pairingError ?? "")
        }
    }

    func pair(_ link: PairingLink) async {
        if model.account == nil { delegate.splash.armForSignIn() }
        do {
            try await model.pair(link)
            await delegate.enablePush()
        } catch {
            delegate.splash.disarm()
            pairingError = error.localizedDescription
        }
    }
}

struct LockView: View {
    @Environment(AppLock.self) var lock

    var body: some View {
        VStack(spacing: 18) {
            Image(systemName: "lock.fill")
                .font(.system(size: 36, weight: .semibold))
                .foregroundStyle(.white)
                .frame(width: 72, height: 72)
                .background(GmailPalette.sailBlue.gradient, in: RoundedRectangle(cornerRadius: 20, style: .continuous))
                .accessibilityHidden(true)
            Text("Mailsail is locked").font(.title2.bold())
            Button { Task { await unlock() } } label: {
                Text("Unlock").foregroundStyle(GmailPalette.onAccent)
            }
                .buttonStyle(.borderedProminent)
                .controlSize(.large)
                .clipShape(Capsule())
        }
        .frame(maxWidth: .infinity, maxHeight: .infinity)
        .background(GmailPalette.canvas.ignoresSafeArea())
        .task { await unlock() }
    }

    func unlock() async {
        await lock.unlock(reason: String(localized: "Unlock to see your mail."))
    }
}

// MARK: - Mail Shell (Gmail Drawer on iPhone, Split View on iPad)

struct SelectedMessage: Hashable {
    var loginAccountId: String
    var email: Email
    var folderName: String?
}

struct MailView: View {
    let account: Account
    @Environment(AccountModel.self) var model
    @EnvironmentObject var delegate: AppDelegate
    @Environment(\.horizontalSizeClass) var sizeClass
    @State var groups: [MailboxGroup] = []
    @State var mailbox: Mailbox?
    @State var showingAllInboxes = false
    @State var selectedMessage: SelectedMessage?
    @State var path: [SelectedMessage] = []
    @State var allInboxUnreadByAccount: [String: Int] = [:]
    @State var drawerOpen = false
    @State var accountSheet = false
    /// What to do once the account panel has slid away.
    @State var afterAccountSheet: AccountSheetAction?
    @State var settings = false
    @State private var calendar = false
    @State var searchText = ""
    /// Picking the mailbox shown again scrolls its list to the top.
    @State private var topRequests = 0

    init(account: Account) {
        self.account = account
        // Open straight to the cached Inbox: after a sign-in or an account switch this view is
        // rebuilt (`.id(ObjectIdentifier(account))`), and waiting for `MailboxGroup.observe`
        // would mean waiting for the server's session first.
        _mailbox = State(initialValue: Self.cachedInbox(account))
    }

    /// Where the JMAP account that is the user's own (not a shared mailbox) is remembered.
    private static func ownAccountKey(_ account: Account) -> String { "ownMailAccount.\(account.id)" }

    /// The default Inbox from the local store, or nil when nothing is stored yet (or when
    /// several inboxes are stored and the user's own one is not known yet).
    static func cachedInbox(_ account: Account) -> Mailbox? {
        guard let inboxes = try? account.store.db.read({ db in
            try Mailbox.filter(Column("role") == "inbox").fetchAll(db)
        }), !inboxes.isEmpty else { return nil }
        if inboxes.count == 1 { return inboxes[0] }
        let own = UserDefaults.standard.string(forKey: ownAccountKey(account))
        return inboxes.first { $0.accountId == own }
    }

    private var totalAllInboxesUnread: Int {
        allInboxUnreadByAccount.values.reduce(0, +)
    }

    private func ownerAccount(for loginAccountId: String) -> Account {
        model.accounts.first(where: { $0.id == loginAccountId }) ?? account
    }

    var body: some View {
        Group {
            if sizeClass == .regular {
                iPadShell
            } else {
                iPhoneGmailShell
            }
        }
        .environment(\.avatarLoader, account.avatars)
        .overlay(alignment: .bottom) { UndoBar() }
        .sheet(item: Bindable(model).reopened) { r in
            ComposeView(account: ownerAccount(for: r.accountId), accountId: r.draft.item.accountId, draft: r.draft)
        }
        .sheet(isPresented: $settings) { SettingsView(account: account) }
        .fullScreenCover(isPresented: $calendar) { CalendarView(account: account, link: $delegate.calendarLink).tint(GmailPalette.accent) }
        .sheet(isPresented: $accountSheet, onDismiss: runAfterAccountSheet) {
            AccountSwitcherSheet(
                account: account,
                accounts: model.accounts,
                groups: groups,
                activeAccountId: mailbox?.accountId,
                onSwitchAccount: { target in
                    afterAccountSheet = .switchTo(target.id)
                    accountSheet = false
                },
                onAddAccount: {
                    afterAccountSheet = .addAccount
                    accountSheet = false
                },
                onSelectAccount: { group in
                    showingAllInboxes = false
                    if let inbox = group.mailboxes.first(where: { $0.role == "inbox" }) ?? group.mailboxes.first {
                        mailbox = inbox
                        path = []
                        selectedMessage = nil
                    }
                    accountSheet = false
                },
                onOpenSettings: {
                    afterAccountSheet = .settings
                    accountSheet = false
                }
            )
            .presentationDragIndicator(.visible)
            .presentationCornerRadius(28)
        }
        .task {
            do {
                for try await all in MailboxGroup.observe(account) {
                    groups = all
                    // Start in the signed-in user's own inbox, not a shared mailbox that sorts first.
                    let named = all.first { $0.name.caseInsensitiveCompare(account.user.email) == .orderedSame }
                    if let named {
                        UserDefaults.standard.set(named.accountId, forKey: Self.ownAccountKey(account))
                    }
                    let own = named ?? all.first
                    // The mailbox shown is no longer open to the user: back to their own.
                    if let current = mailbox, !all.isEmpty, !all.contains(where: { $0.accountId == current.accountId }) {
                        mailbox = nil
                    }
                    if mailbox == nil,
                       let inbox = own?.mailboxes.first(where: { $0.role == "inbox" }) ?? own?.mailboxes.first {
                        mailbox = inbox
                    } else if let current = mailbox,
                              let updated = all.flatMap(\.mailboxes).first(where: { $0.id == current.id }) {
                        mailbox = updated
                    }
                }
            } catch {}
        }
        .task(id: model.accounts.map(\.id)) {
            let targets = model.accounts.map { (id: $0.id, db: $0.store.db) }
            let activeIds = Set(targets.map(\.id))
            allInboxUnreadByAccount = allInboxUnreadByAccount.filter { activeIds.contains($0.key) }
            await withTaskGroup(of: Void.self) { group in
                for target in targets {
                    let acctId = target.id
                    let db = target.db
                    group.addTask {
                        let request = Store.inboxUnreadCountRequest()
                        do {
                            for try await count in ValueObservation.tracking({ try request.fetchOne($0) ?? 0 }).values(in: db) {
                                await MainActor.run {
                                    allInboxUnreadByAccount[acctId] = count
                                }
                            }
                        } catch {}
                    }
                }
            }
        }
        .overlay {
            if let opening = delegate.opening {
                OpeningMailView(opening: opening, retry: { delegate.open(OpeningMail(emailId: opening.emailId, mailbox: opening.mailbox)) },
                                close: { delegate.opening = nil })
            }
        }
        .onChange(of: delegate.opening != nil, initial: true) { _, isOpening in
            if isOpening {
                settings = false
                accountSheet = false
                calendar = false
            }
        }
        .onChange(of: delegate.calendarLink?.id, initial: true) {
            // For another account, its own view opens it.
            guard delegate.calendarLink?.account == account.id else { return }
            settings = false
            accountSheet = false
            calendar = true
        }
        .onReceive(delegate.$openEmail) { id in
            guard let id else { return }
            guard let e = try? account.store.email(id) else {
                // The mail belongs to another signed-in account: switch to it; its view opens the mail.
                if let owner = model.accounts.first(where: { $0.id != account.id && (try? $0.store.email(id)) != nil }) {
                    model.selectAccount(owner.id)
                } else {
                    // Not on this device (yet): show the account's mail rather than open it later by surprise.
                    delegate.openEmail = nil
                    delegate.opening = nil
                }
                return
            }
            calendar = false
            showingAllInboxes = false
            if let mb = try? account.store.db.read({ db in
                try Mailbox.filter(Column("id") == e.mailboxIds.first ?? "").fetchOne(db)
            }) { mailbox = mb }
            let selected = SelectedMessage(loginAccountId: account.id, email: e, folderName: mailbox.map(MailboxStyle.name))
            // The loading screen gives way to the message, with no slide in between.
            var still = Transaction()
            still.disablesAnimations = delegate.opening != nil
            withTransaction(still) {
                if sizeClass == .regular {
                    selectedMessage = selected
                } else {
                    path = [selected]
                }
            }
            delegate.openEmail = nil
            delegate.opening = nil
        }
    }

    enum AccountSheetAction: Equatable {
        case switchTo(String)
        case addAccount
        case settings
    }

    private func runAfterAccountSheet() {
        let action = afterAccountSheet
        afterAccountSheet = nil
        switch action {
        case .switchTo(let id): model.selectAccount(id)
        case .addAccount: delegate.addingAccount = true
        case .settings: settings = true
        case nil: break
        }
    }

    private var iPhoneGmailShell: some View {
        ZStack(alignment: .leading) {
            NavigationStack(path: $path) {
                Group {
                    if showingAllInboxes {
                        GmailAllInboxesList(
                            account: account,
                            accounts: model.accounts,
                            groups: groups,
                            searchText: $searchText,
                            totalUnread: totalAllInboxesUnread,
                            onOpenDrawer: { withAnimation(GmailPalette.drawerSpring) { drawerOpen = true } },
                            onOpenAccount: { accountSheet = true },
                            onOpenMessage: { path.append($0) },
                            scrollToTop: topRequests
                        )
                    } else {
                        // Also without a mailbox yet (first sync): the list then shows its
                        // loading layout with the real search bar, so nothing moves later.
                        GmailMessageList(
                            account: account,
                            mailbox: mailbox,
                            groups: groups,
                            searchText: $searchText,
                            onOpenDrawer: { withAnimation(GmailPalette.drawerSpring) { drawerOpen = true } },
                            onOpenAccount: { accountSheet = true },
                            onOpenMessage: { e in
                                path.append(SelectedMessage(loginAccountId: account.id, email: e, folderName: mailbox.map(MailboxStyle.name)))
                            },
                            scrollToTop: topRequests
                        )
                    }
                }
                .navigationDestination(for: SelectedMessage.self) { msg in
                    MessageView(
                        account: ownerAccount(for: msg.loginAccountId),
                        email: msg.email,
                        folderName: msg.folderName
                    )
                    // Another message in the same place, as from a notification, starts over.
                    .id("\(msg.loginAccountId)::\(msg.email.id)")
                }
            }

            if drawerOpen {
                Color.black.opacity(0.32)
                    .ignoresSafeArea()
                    .onTapGesture {
                        withAnimation(GmailPalette.drawerSpring) { drawerOpen = false }
                    }
                    .transition(.opacity)
                    .zIndex(1)

                GmailDrawer(
                    account: account,
                    groups: groups,
                    selection: showingAllInboxes ? nil : mailbox,
                    isAllInboxesSelected: showingAllInboxes,
                    allInboxesUnread: totalAllInboxesUnread,
                    onSelectAllInboxes: {
                        if showingAllInboxes { topRequests += 1 }
                        showingAllInboxes = true
                        path = []
                        searchText = ""
                        withAnimation(GmailPalette.drawerSpring) { drawerOpen = false }
                    },
                    onSelect: { mb in
                        if !showingAllInboxes, mailbox?.id == mb.id { topRequests += 1 }
                        showingAllInboxes = false
                        mailbox = mb
                        path = []
                        searchText = ""
                        withAnimation(GmailPalette.drawerSpring) { drawerOpen = false }
                    },
                    onOpenCalendar: {
                        withAnimation(GmailPalette.drawerSpring) { drawerOpen = false }
                        calendar = true
                    },
                    onOpenSettings: {
                        withAnimation(GmailPalette.drawerSpring) { drawerOpen = false }
                        settings = true
                    }
                )
                .frame(width: 296)
                .transition(.move(edge: .leading))
                .zIndex(2)
            }
        }
        .gesture(
            DragGesture(minimumDistance: 24)
                .onEnded { value in
                    if !drawerOpen && path.isEmpty && value.startLocation.x < 32 && value.translation.width > 60 {
                        withAnimation(GmailPalette.drawerSpring) { drawerOpen = true }
                    } else if drawerOpen && value.translation.width < -50 {
                        withAnimation(GmailPalette.drawerSpring) { drawerOpen = false }
                    }
                }
        )
    }

    private var iPadShell: some View {
        NavigationSplitView {
            GmailDrawer(
                account: account,
                groups: groups,
                selection: showingAllInboxes ? nil : mailbox,
                isAllInboxesSelected: showingAllInboxes,
                allInboxesUnread: totalAllInboxesUnread,
                onSelectAllInboxes: {
                    if showingAllInboxes { topRequests += 1 }
                    showingAllInboxes = true
                    selectedMessage = nil
                },
                onSelect: { mb in
                    if !showingAllInboxes, mailbox?.id == mb.id { topRequests += 1 }
                    showingAllInboxes = false
                    mailbox = mb
                    selectedMessage = nil
                },
                onOpenCalendar: { calendar = true },
                onOpenSettings: { settings = true }
            )
            .navigationBarHidden(true)
        } content: {
            if showingAllInboxes {
                GmailAllInboxesList(
                    account: account,
                    accounts: model.accounts,
                    groups: groups,
                    searchText: $searchText,
                    totalUnread: totalAllInboxesUnread,
                    showMenuButton: false,
                    onOpenDrawer: {},
                    onOpenAccount: { accountSheet = true },
                    onOpenMessage: { selectedMessage = $0 },
                    scrollToTop: topRequests
                )
            } else {
                GmailMessageList(
                    account: account,
                    mailbox: mailbox,
                    groups: groups,
                    searchText: $searchText,
                    showMenuButton: false,
                    onOpenDrawer: {},
                    onOpenAccount: { accountSheet = true },
                    onOpenMessage: { e in
                        selectedMessage = SelectedMessage(loginAccountId: account.id, email: e, folderName: mailbox.map(MailboxStyle.name))
                    },
                    scrollToTop: topRequests
                )
            }
        } detail: {
            if let selectedMessage {
                MessageView(
                    account: ownerAccount(for: selectedMessage.loginAccountId),
                    email: selectedMessage.email,
                    folderName: selectedMessage.folderName
                )
                .id("\(selectedMessage.loginAccountId)::\(selectedMessage.email.id)")
            } else {
                ContentUnavailableView("No message selected", systemImage: "envelope")
            }
        }
    }
}

// MARK: - Gmail Navigation Drawer

struct GmailDrawer: View {
    let account: Account
    @Environment(AccountModel.self) var model
    let groups: [MailboxGroup]
    let selection: Mailbox?
    let isAllInboxesSelected: Bool
    let allInboxesUnread: Int
    let onSelectAllInboxes: () -> Void
    let onSelect: (Mailbox) -> Void
    let onOpenCalendar: () -> Void
    let onOpenSettings: () -> Void

    /// Marks a folder's mail read, including mail not stored on the phone.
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

    var body: some View {
        VStack(alignment: .leading, spacing: 0) {
            HStack(spacing: 10) {
                Image(systemName: "sailboat.fill")
                    .font(.system(size: 16, weight: .semibold))
                    .foregroundStyle(.white)
                    .frame(width: 30, height: 30)
                    .background(GmailPalette.sailBlue, in: RoundedRectangle(cornerRadius: 8, style: .continuous))
                    .accessibilityHidden(true)
                Text("Mailsail")
                    .font(.title3.weight(.bold))
                    .foregroundStyle(.primary)
                Spacer()
            }
            .padding(.horizontal, 20)
            .padding(.top, 12)
            .padding(.bottom, 8)

            ScrollView {
                LazyVStack(alignment: .leading, spacing: 2) {
                    Button(action: onSelectAllInboxes) {
                        HStack(spacing: 14) {
                            Image(systemName: isAllInboxesSelected ? "tray.2.fill" : "tray.2")
                                .font(.system(size: 17, weight: isAllInboxesSelected ? .semibold : .regular))
                                .frame(width: 24)
                            Text("All Inboxes")
                                .font(.subheadline.weight(isAllInboxesSelected ? .semibold : .medium))
                                .lineLimit(1)
                            Spacer()
                            if allInboxesUnread > 0 {
                                Text(allInboxesUnread, format: .number)
                                    .font(.caption.weight(isAllInboxesSelected ? .bold : .medium))
                                    .monospacedDigit()
                                    .foregroundStyle(isAllInboxesSelected ? GmailPalette.drawerActiveInk : Color.secondary)
                            }
                        }
                        .foregroundStyle(isAllInboxesSelected ? GmailPalette.drawerActiveInk : Color.primary)
                        .padding(.horizontal, 18)
                        .padding(.vertical, 14)
                        .background(
                            isAllInboxesSelected
                                ? AnyShapeStyle(GmailPalette.drawerActive)
                                : AnyShapeStyle(Color.clear),
                            in: UnevenRoundedRectangle(
                                topLeadingRadius: 0,
                                bottomLeadingRadius: 0,
                                bottomTrailingRadius: 24,
                                topTrailingRadius: 24
                            )
                        )
                        .contentShape(Rectangle())
                    }
                    .buttonStyle(.plain)
                    .padding(.trailing, 14)
                    .accessibilityIdentifier("mailbox-all-inboxes")
                    .contextMenu {
                        Button("Mark All as Read", systemImage: "envelope.open") { markAllInboxesRead() }
                            .disabled(allInboxesUnread == 0)
                    }

                    Divider().padding(.vertical, 6)

                    ForEach(groups, id: \.accountId) { group in
                        if groups.count > 1 {
                            Text(group.name.uppercased())
                                .font(.caption2.weight(.semibold))
                                .foregroundStyle(.secondary)
                                .padding(.horizontal, 20)
                                .padding(.top, 14)
                                .padding(.bottom, 4)
                        }
                        ForEach(group.mailboxes) { m in
                            let active = !isAllInboxesSelected && selection?.id == m.id
                            Button {
                                onSelect(m)
                            } label: {
                                HStack(spacing: 14) {
                                    Image(systemName: Self.drawerIcon(m.role, active: active))
                                        .font(.system(size: 17, weight: active ? .semibold : .regular))
                                        .frame(width: 24)
                                    Text(MailboxStyle.name(m))
                                        .font(.subheadline.weight(active ? .semibold : .medium))
                                        .lineLimit(1)
                                    Spacer()
                                    if m.unreadEmails > 0 {
                                        Text(m.unreadEmails, format: .number)
                                            .font(.caption.weight(active ? .bold : .medium))
                                            .monospacedDigit()
                                            .foregroundStyle(active ? GmailPalette.drawerActiveInk : Color.secondary)
                                    }
                                }
                                .foregroundStyle(active ? GmailPalette.drawerActiveInk : Color.primary)
                                .padding(.horizontal, 18)
                                .padding(.vertical, 14)
                                .background(
                                    active
                                        ? AnyShapeStyle(GmailPalette.drawerActive)
                                        : AnyShapeStyle(Color.clear),
                                    in: UnevenRoundedRectangle(
                                        topLeadingRadius: 0,
                                        bottomLeadingRadius: 0,
                                        bottomTrailingRadius: 24,
                                        topTrailingRadius: 24
                                    )
                                )
                                .contentShape(Rectangle())
                            }
                            .buttonStyle(.plain)
                            .padding(.trailing, 14)
                            .accessibilityIdentifier(m.role.map { "mailbox-\($0)" } ?? "mailbox")
                            .contextMenu {
                                Button("Mark All as Read", systemImage: "envelope.open") { markAllRead(m) }
                                    .disabled(m.unreadEmails == 0)
                            }
                        }
                        if !group.labels.isEmpty {
                            Text("Labels")
                                .font(.caption2.weight(.semibold))
                                .foregroundStyle(.secondary)
                                .textCase(.uppercase)
                                .padding(.horizontal, 20)
                                .padding(.top, 12)
                                .padding(.bottom, 2)
                            ForEach(group.labels) { l in
                                let active = !isAllInboxesSelected && selection?.id == l.listId
                                Button {
                                    onSelect(l.asMailbox)
                                } label: {
                                    HStack(spacing: 14) {
                                        Image(systemName: active ? "tag.fill" : "tag")
                                            .font(.system(size: 16, weight: active ? .semibold : .regular))
                                            .foregroundStyle(LabelColor.color(l.color))
                                            .frame(width: 24)
                                        Text(l.name)
                                            .font(.subheadline.weight(active ? .semibold : .medium))
                                            .lineLimit(1)
                                        Spacer()
                                        if l.unread > 0 {
                                            Text(l.unread, format: .number)
                                                .font(.caption.weight(active ? .bold : .medium))
                                                .monospacedDigit()
                                                .foregroundStyle(active ? GmailPalette.drawerActiveInk : Color.secondary)
                                        }
                                    }
                                    .foregroundStyle(active ? GmailPalette.drawerActiveInk : Color.primary)
                                    .padding(.horizontal, 18)
                                    .padding(.vertical, 14)
                                    .background(
                                        active ? AnyShapeStyle(GmailPalette.drawerActive) : AnyShapeStyle(Color.clear),
                                        in: UnevenRoundedRectangle(topLeadingRadius: 0, bottomLeadingRadius: 0, bottomTrailingRadius: 24, topTrailingRadius: 24)
                                    )
                                    .contentShape(Rectangle())
                                }
                                .buttonStyle(.plain)
                                .padding(.trailing, 14)
                                .accessibilityIdentifier("label")
                            }
                        }
                    }

                    Divider().padding(.vertical, 10)

                    Button {
                        onOpenCalendar()
                    } label: {
                        HStack(spacing: 14) {
                            Image(systemName: "calendar")
                                .font(.system(size: 17))
                                .frame(width: 24)
                            Text("Calendar")
                                .font(.subheadline.weight(.medium))
                            Spacer()
                        }
                        .foregroundStyle(.primary)
                        .padding(.horizontal, 18)
                        .padding(.vertical, 14)
                        .contentShape(Rectangle())
                    }
                    .buttonStyle(.plain)
                    .accessibilityIdentifier("calendar")

                    Button {
                        onOpenSettings()
                    } label: {
                        HStack(spacing: 14) {
                            Image(systemName: "gearshape")
                                .font(.system(size: 17))
                                .frame(width: 24)
                            Text("Settings")
                                .font(.subheadline.weight(.medium))
                            Spacer()
                        }
                        .foregroundStyle(.primary)
                        .padding(.horizontal, 18)
                        .padding(.vertical, 14)
                        .contentShape(Rectangle())
                    }
                    .buttonStyle(.plain)
                    .accessibilityIdentifier("settings")
                }
                .padding(.top, 8)
                .padding(.bottom, 20)
            }
        }
        .frame(maxHeight: .infinity)
        // Shadow only the panel itself, so it does not leak onto the rows.
        .background(GmailPalette.drawerBg.shadow(.drop(color: .black.opacity(0.16), radius: 18, x: 4)))
    }

    private static func drawerIcon(_ role: String?, active: Bool) -> String {
        switch role {
        case "inbox": active ? "tray.fill" : "tray"
        case "drafts": active ? "doc.fill" : "doc"
        case "sent": active ? "paperplane.fill" : "paperplane"
        case "archive": active ? "archivebox.fill" : "archivebox"
        case "junk": active ? "xmark.bin.fill" : "xmark.bin"
        case "trash": active ? "trash.fill" : "trash"
        case "scheduled": "calendar.badge.clock"
        case "snoozed": active ? "alarm.fill" : "alarm"
        default: active ? "folder.fill" : "folder"
        }
    }
}

// MARK: - Gmail Account Switcher Sheet

struct AccountSwitcherSheet: View {
    let account: Account
    /// Every signed-in account; the active one is `account`.
    let accounts: [Account]
    let groups: [MailboxGroup]
    let activeAccountId: String?
    let onSwitchAccount: (Account) -> Void
    let onAddAccount: () -> Void
    let onSelectAccount: (MailboxGroup) -> Void
    let onOpenSettings: () -> Void
    /// Measured height of the panel's content, so the sheet hugs it.
    @State private var contentHeight: CGFloat = 288

    var body: some View {
        let activeGroup = groups.first(where: { $0.accountId == activeAccountId }) ?? groups.first
        let otherGroups = groups.filter { $0.accountId != activeGroup?.accountId }
        let activeEmail = activeGroup?.name.isEmpty == false ? activeGroup!.name : account.user.email
        let activeName = (account.user.displayName?.isEmpty == false ? account.user.displayName! : activeEmail)
        let otherAccounts = accounts.filter { $0.id != account.id }

        ScrollView {
            VStack(spacing: 14) {
                VStack(spacing: 0) {
                    HStack(spacing: 14) {
                        SenderAvatar(name: activeName, email: activeEmail, size: 50)
                        VStack(alignment: .leading, spacing: 2) {
                            Text(activeName).font(.headline).lineLimit(1)
                            Text(activeEmail).font(.subheadline).foregroundStyle(.secondary).lineLimit(1)
                        }
                        Spacer()
                        Image(systemName: "checkmark")
                            .font(.subheadline.weight(.semibold))
                            .foregroundStyle(GmailPalette.accent)
                    }
                    .padding(16)

                    if !otherGroups.isEmpty {
                        Divider().padding(.horizontal, 16)
                        VStack(alignment: .leading, spacing: 2) {
                            Text("Mailboxes")
                                .font(.caption.weight(.semibold))
                                .foregroundStyle(.secondary)
                                .padding(.horizontal, 16)
                                .padding(.top, 10)
                                .padding(.bottom, 4)
                            ForEach(otherGroups, id: \.accountId) { group in
                                let unread = group.mailboxes.first(where: { $0.role == "inbox" })?.unreadEmails ?? 0
                                Button {
                                    onSelectAccount(group)
                                } label: {
                                    HStack(spacing: 12) {
                                        SenderAvatar(name: group.name, email: group.name, size: 36)
                                            .unreadRing(unread > 0)
                                        Text(group.name)
                                            .font(.subheadline.weight(.medium))
                                            .foregroundStyle(.primary)
                                            .lineLimit(1)
                                        Spacer()
                                        if unread > 0 {
                                            Text(unread, format: .number)
                                                .font(.subheadline)
                                                .monospacedDigit()
                                                .foregroundStyle(.secondary)
                                        }
                                    }
                                    .padding(.horizontal, 16)
                                    .padding(.vertical, 10)
                                    .contentShape(Rectangle())
                                }
                                .buttonStyle(.plain)
                            }
                        }
                        .padding(.bottom, 8)
                    }
                }
                .background(GmailPalette.subtleCard, in: RoundedRectangle(cornerRadius: 20, style: .continuous))

                // The other signed-in accounts, then a way to add one (Gmail's account list).
                VStack(spacing: 0) {
                    ForEach(otherAccounts) { other in
                        Button {
                            onSwitchAccount(other)
                        } label: {
                            AccountUnreadCount(account: other) { unread in
                                HStack(spacing: 14) {
                                    SenderAvatar(name: Self.displayName(other), email: other.user.email, size: 36)
                                        .unreadRing(unread > 0)
                                    VStack(alignment: .leading, spacing: 1) {
                                        Text(Self.displayName(other))
                                            .font(.subheadline.weight(.medium))
                                            .foregroundStyle(.primary)
                                            .lineLimit(1)
                                        Text(other.user.email)
                                            .font(.footnote)
                                            .foregroundStyle(.secondary)
                                            .lineLimit(1)
                                    }
                                    Spacer(minLength: 0)
                                    if unread > 0 {
                                        Text(unread, format: .number)
                                            .font(.subheadline)
                                            .monospacedDigit()
                                            .foregroundStyle(.secondary)
                                            .accessibilityLabel(Text("\(unread) unread"))
                                    }
                                }
                            }
                            .padding(.horizontal, 16)
                            .padding(.vertical, 10)
                            .frame(maxWidth: .infinity, alignment: .leading)
                            .contentShape(Rectangle())
                        }
                        .buttonStyle(RowPressStyle())
                        .accessibilityIdentifier("otherAccount")
                        Divider().padding(.leading, 66)
                    }

                    Button {
                        onAddAccount()
                    } label: {
                        // Lined up with the account avatars above it, or with the Settings row when it stands alone.
                        let alone = otherAccounts.isEmpty
                        HStack(spacing: alone ? 12 : 14) {
                            Image(systemName: "person.crop.circle.badge.plus")
                                .foregroundStyle(GmailPalette.accent)
                                .frame(width: alone ? nil : 36, height: alone ? nil : 36)
                                .accessibilityHidden(true)
                            Text("Add another account")
                                .font(.subheadline.weight(.medium))
                                .foregroundStyle(.primary)
                            Spacer(minLength: 0)
                        }
                        .padding(.horizontal, 16)
                        .padding(.vertical, alone ? 16 : 10)
                        .frame(maxWidth: .infinity, alignment: .leading)
                        .contentShape(Rectangle())
                    }
                    .buttonStyle(RowPressStyle())
                    .accessibilityIdentifier("addAccount")
                }
                .clipShape(RoundedRectangle(cornerRadius: 20, style: .continuous))
                .background(GmailPalette.subtleCard, in: RoundedRectangle(cornerRadius: 20, style: .continuous))

                Button {
                    onOpenSettings()
                } label: {
                    HStack(spacing: 12) {
                        Image(systemName: "gearshape")
                            .foregroundStyle(.secondary)
                        Text("Settings")
                            .font(.subheadline.weight(.medium))
                            .foregroundStyle(.primary)
                        Spacer()
                        Image(systemName: "chevron.right")
                            .font(.caption.weight(.semibold))
                            .foregroundStyle(.tertiary)
                    }
                    .padding(16)
                    .background(GmailPalette.subtleCard, in: RoundedRectangle(cornerRadius: 20, style: .continuous))
                    .contentShape(Rectangle())
                }
                .buttonStyle(.plain)

                Text(account.server.host() ?? account.server.absoluteString)
                    .font(.footnote)
                    .foregroundStyle(.secondary)
                    .padding(.top, 4)
            }
            .padding(20)
            .onGeometryChange(for: CGFloat.self) { $0.size.height } action: { contentHeight = $0 }
        }
        .scrollBounceBehavior(.basedOnSize)
        .background(GmailPalette.canvas.ignoresSafeArea())
        .presentationDetents([.height(max(contentHeight + 12, 200))])
    }

    static func displayName(_ account: Account) -> String {
        account.user.displayName?.isEmpty == false ? account.user.displayName! : account.user.email
    }
}

// MARK: - Gmail Message List

struct GmailMessageList: View {
    let account: Account
    /// nil until the first sync has stored a mailbox: the list then shows its loading layout.
    let mailbox: Mailbox?
    let groups: [MailboxGroup]
    @Binding var searchText: String
    var showMenuButton: Bool = true
    let onOpenDrawer: () -> Void
    let onOpenAccount: () -> Void
    let onOpenMessage: (Email) -> Void
    /// Goes up by one when the mailbox shown is picked again: back to the top.
    var scrollToTop = 0
    private let listTop = "listTop"

    @Environment(AccountModel.self) var model
    @Environment(\.dynamicTypeSize) private var typeSize
    @Environment(\.splashCovering) private var splashCovering
    @State var emails: [Conversation] = []
    /// Where the stored mail ends.
    @State private var end = MailPage.End()
    @State private var older = OlderLoader()
    @State private var search = MailSearch()
    @FocusState private var searchFocused: Bool
    @State private var mine: Set<String> = []
    /// The mailbox `emails` were read for; nil before the first read.
    @State private var loadedMailboxId: String?
    @State private var phase = LoadPhase.waiting(since: .now)
    /// Nothing at all stored yet when the skeleton appeared: shows the progress text too.
    @State private var firstSync = false
    @State private var listHeight: CGFloat = 0
    @State var limit = 200
    @State var composing = false
    @State private var editing: EditedDraft?
    @State private var selected: Set<String> = []
    @State private var snoozing = false
    @State private var moving = false
    @State private var fabCollapsed = false
    @State private var scrollAnchor: CGFloat = 0

    private var query: String { searchText.trimmingCharacters(in: .whitespacesAndNewlines) }

    /// The mailbox, or what a search found.
    private var rows: [Conversation] {
        query.isEmpty ? emails : search.hits.map { Conversation($0.email) }
    }

    private var ends: [(account: Account, end: MailPage.End)] { [(account, end)] }

    /// Trash and Junk are searched on their own; from anywhere else, all other mail.
    private var searchTargets: [MailSearch.Target] {
        guard let mailbox else { return [] }
        let alone = mailbox.role == "trash" || mailbox.role == "junk"
        return [MailSearch.Target(account: account, mailAccounts: [mailbox.accountId], folder: alone ? mailbox.id : nil)]
    }

    private var activeGroupName: String {
        groups.first(where: { $0.accountId == mailbox?.accountId })?.name ?? account.user.email
    }

    // MARK: Loading

    /// Waiting (blank, the first 300 ms), the skeleton (kept at least 400 ms), then the content.
    enum LoadPhase: Equatable {
        case waiting(since: Date)
        case skeleton(since: Date)
        case content
    }

    /// The list (or its empty or offline state) can be shown.
    private var contentReady: Bool {
        guard let mailbox else {
            // No mailbox stored yet: still loading while the sync runs or is about to.
            return !model.online || (!model.syncing && (!groups.isEmpty || model.lastError != nil))
        }
        guard loadedMailboxId == mailbox.id else { return false }
        return !emails.isEmpty || !model.syncing || !model.online
    }

    private var showSkeleton: Bool {
        if case .skeleton = phase { true } else { false }
    }

    private var showContent: Bool {
        switch phase {
        case .content: true
        case .waiting: contentReady
        case .skeleton: false
        }
    }

    private struct GateKey: Hashable {
        var mailboxId: String?
        var ready: Bool
    }

    private func advance(ready: Bool) async {
        switch phase {
        case .content:
            // Without a mailbox the "content" (offline, choose a mailbox) is only a resting state.
            guard mailbox == nil, !ready else { return }
            phase = .waiting(since: .now)
            await advance(ready: false)
        case .waiting(let since):
            if ready {
                phase = .content
                return
            }
            let wait = 0.3 - Date.now.timeIntervalSince(since)
            if wait > 0 {
                try? await Task.sleep(for: .seconds(wait))
                if Task.isCancelled { return }
            }
            firstSync = ((try? account.store.emailCount()) ?? 0) == 0
            phase = .skeleton(since: .now)
        case .skeleton(let since):
            guard ready else { return }
            // Under the first-open splash: ready at once, and the splash announces it.
            if splashCovering {
                phase = .content
                return
            }
            let hold = 0.4 - Date.now.timeIntervalSince(since)
            if hold > 0 {
                try? await Task.sleep(for: .seconds(hold))
                if Task.isCancelled { return }
            }
            withAnimation(.easeOut(duration: 0.2)) { phase = .content }
            AccessibilityNotification.Announcement(String(localized: "Mail loaded")).post()
        }
    }

    /// Reads the stored mail of the mailbox at once, so a cached folder shows without a blank frame.
    private func loadCached() {
        guard let mailbox, loadedMailboxId != mailbox.id else { return }
        let page = try? account.store.page(mailbox: mailbox.id, limit: limit)
        emails = page?.conversations ?? []
        end = page?.end ?? .init()
        mine = Set(((try? account.store.myAddresses()) ?? []).map { $0.lowercased() })
        loadedMailboxId = mailbox.id
    }

    /// The account has never finished a sync of this mailbox's JMAP account.
    private var neverSynced: Bool {
        guard let mailbox else { return true }
        return (try? account.store.state("email:\(mailbox.accountId)")) == nil
    }

    private var skeletonRows: Int {
        let row = MessageListSkeleton.rowHeight(typeSize: typeSize)
        return max(12, Int((listHeight / row).rounded(.up)) + 1)
    }

    var body: some View {
        ZStack(alignment: .bottomTrailing) {
            VStack(spacing: 0) {
                topBar
                    .padding(.horizontal, 14)
                    .padding(.top, 8)
                    .padding(.bottom, 8)
                if selected.isEmpty {
                    SearchHelp(account: account, text: $searchText, focused: searchFocused) { searchFocused = false }
                }

                ScrollViewReader { proxy in
                List {
                    // The mailbox title scrolls away with the list (a pinned plain-list
                    // header let rows show through behind it).
                    if let mailbox {
                        HStack(spacing: 8) {
                            // Explicit colour: list headers dim a hierarchical `.secondary` once more.
                            Text(MailboxStyle.name(mailbox))
                                .font(.subheadline.weight(.semibold))
                                .foregroundStyle(Color(uiColor: .secondaryLabel))
                            if mailbox.unreadEmails > 0 {
                                Text("\(mailbox.unreadEmails)")
                                    .font(.caption2.weight(.semibold))
                                    .foregroundStyle(GmailPalette.drawerActiveInk)
                                    .padding(.horizontal, 7)
                                    .padding(.vertical, 2)
                                    .background(GmailPalette.drawerActive, in: Capsule())
                            }
                            Spacer()
                            if query.isEmpty, !emails.isEmpty, mailbox.role == "trash" || mailbox.role == "junk" {
                                EmptyMailboxButton(account: account, mailbox: mailbox)
                                    .font(.subheadline)
                                    .buttonStyle(.borderless)
                                    .foregroundStyle(GmailPalette.accent)
                            }
                        }
                        .textCase(nil)
                        .id(listTop)
                        .padding(.top, 12)
                        .padding(.bottom, 6)
                        .padding(.horizontal, 16)
                        .listRowInsets(EdgeInsets())
                        .listRowSeparator(.hidden)
                        .listRowBackground(GmailPalette.canvas)
                    }
                    if showSkeleton {
                        // One row, so the whole block breathes together; the heading bar stands in
                        // for the mailbox name until there is one.
                        MessageListSkeleton(showsHeading: mailbox == nil, rows: skeletonRows)
                            .accessibilityHidden(firstSync)
                            .listRowInsets(EdgeInsets())
                            .listRowSeparator(.hidden)
                            .listRowBackground(GmailPalette.canvas)
                            .transition(.opacity)
                    } else if showContent {
                        ForEach(rows) { e in
                            row(e)
                                .listRowInsets(EdgeInsets())
                                .listRowSeparator(.hidden)
                                .listRowBackground(GmailPalette.canvas)
                                .transition(.opacity)
                        }
                        if !query.isEmpty, search.searching || search.localOnly {
                            SearchStatus(search: search)
                                .listRowInsets(EdgeInsets())
                                .listRowSeparator(.hidden)
                                .listRowBackground(GmailPalette.canvas)
                        }
                        if query.isEmpty, OlderMailRow.isNeeded(ends) {
                            OlderMailRow(loader: older, ends: ends) { limit += 200 }
                                .listRowInsets(EdgeInsets())
                                .listRowSeparator(.hidden)
                                .listRowBackground(GmailPalette.canvas)
                        }
                    }
                }
                .listStyle(.plain)
                .scrollDismissesKeyboard(.immediately)
                .scrollDisabled(showSkeleton)
                .onGeometryChange(for: CGFloat.self) { $0.size.height } action: { listHeight = $0 }
                .contentMargins(.top, 0, for: .scrollContent)
                .scrollContentBackground(.hidden)
                .background(GmailPalette.canvas)
                .refreshable {
                    older.retry()
                    await model.refresh()
                }
                .onScrollGeometryChange(for: CGFloat.self) { geo in
                    geo.contentOffset.y + geo.contentInsets.top
                } action: { _, offset in
                    trackScroll(offset)
                }
                .overlay {
                    if showContent && rows.isEmpty && (query.isEmpty ? end.isLast : !search.searching) {
                        emptyState
                            .offset(y: -40)
                            .ignoresSafeArea(.keyboard)
                    }
                }
                .overlay {
                    if showSkeleton && firstSync {
                        GeometryReader { g in
                            FirstSyncProgress()
                                .position(x: g.size.width / 2, y: g.size.height * 0.4)
                        }
                        .transition(.opacity)
                    }
                }
                .safeAreaInset(edge: .bottom) {
                    VStack(spacing: 0) {
                        Spacer().frame(height: 68)
                        StatusBar(hideBackfill: showSkeleton)
                    }
                }
                .onChange(of: scrollToTop) { withAnimation { proxy.scrollTo(listTop, anchor: .top) } }
                }
            }
            .background(GmailPalette.canvas.ignoresSafeArea())

            // Gmail-style floating Compose button; shrinks to its icon while scrolling down.
            Button {
                composing = true
            } label: {
                HStack(spacing: 10) {
                    Image(systemName: "pencil")
                        .font(.system(size: 18, weight: .semibold))
                    if !fabCollapsed {
                        Text("Compose")
                            .font(.body.weight(.semibold))
                            .fixedSize()
                            .transition(.opacity)
                    }
                }
                .foregroundStyle(GmailPalette.fabInk)
                .padding(.horizontal, fabCollapsed ? 0 : 20)
                .padding(.vertical, fabCollapsed ? 0 : 16)
                .frame(minWidth: 56, minHeight: 56)
                .background(GmailPalette.fabBg, in: RoundedRectangle(cornerRadius: 16, style: .continuous))
                .shadow(color: .black.opacity(0.12), radius: 8, x: 0, y: 3)
                .contentShape(RoundedRectangle(cornerRadius: 16, style: .continuous))
            }
            .buttonStyle(.plain)
            // Keep the floating button from covering the list at accessibility sizes; long-press shows it large.
            .dynamicTypeSize(...DynamicTypeSize.xxxLarge)
            .accessibilityShowsLargeContentViewer()
            .sensoryFeedback(.impact(weight: .light), trigger: composing) { _, new in new }
            .animation(.snappy(duration: 0.25), value: fabCollapsed)
            .padding(.trailing, 18)
            .padding(.bottom, 22)
            .accessibilityLabel("Compose")
            .accessibilityIdentifier("compose")
            // Where it always is while the mailbox loads, but dimmed and not tappable.
            .opacity(composeEnabled ? 1 : 0.5)
            .disabled(!composeEnabled)
        }
        .environment(\.avatarLoader, account.avatars)
        .toolbar(.hidden, for: .navigationBar)
        .sheet(isPresented: $composing) {
            ComposeView(account: account, accountId: mailbox?.accountId ?? "")
        }
        .sheet(item: $editing) { DraftView(edited: $0) }
        .sheet(isPresented: $moving) {
            if let place = selection.place {
                MoveSheet(account: place.account, accountId: place.accountId, current: place.mailboxIds) { box in
                    onSelected { a, emails in try await model.move(emails, to: box.id, in: a) }
                }
            }
        }
        .sheet(isPresented: $snoozing) {
            ScheduleSheet(title: "Snooze") { date in
                onSelected { a, emails in try await model.snooze(emails, until: date, in: a) }
            }
        }
        .sensoryFeedback(.selection, trigger: selected)
        .task(id: "\(mailbox?.id ?? "")-\(limit)") {
            guard let id = mailbox?.id else { return }
            let limit = limit
            do {
                for try await list in ValueObservation.tracking({ try Store.page($0, mailbox: id, limit: limit) }).values(in: account.store.db) {
                    guard id == mailbox?.id else { return }
                    emails = list.conversations
                    end = list.end
                    search.reload()
                    loadedMailboxId = id
                }
            } catch {}
        }
        .task(id: "\(mailbox?.id ?? "")-\(query)") { await search.run(query, in: searchTargets) }
        .onAppear { loadCached() }
        .onChange(of: mailbox?.id) { old, _ in
            fabCollapsed = false
            scrollAnchor = 0
            selected = []
            older.retry()
            // Another folder: start over (a cached one is ready at once and skips the skeleton).
            // The first mailbox arriving during the first sync keeps the skeleton where it is.
            if old != nil, phase == .content { phase = .waiting(since: .now) }
            loadCached()
        }
        .task(id: GateKey(mailboxId: mailbox?.id, ready: contentReady)) {
            await advance(ready: contentReady)
        }
    }

    private var composeEnabled: Bool { mailbox != nil && showContent }

    /// Collapses the Compose button after scrolling down a little, expands it after scrolling back up.
    private func trackScroll(_ offset: CGFloat) {
        if offset <= 0 {
            fabCollapsed = false
            scrollAnchor = 0
        } else if fabCollapsed {
            scrollAnchor = max(scrollAnchor, offset)
            if scrollAnchor - offset > 24 { fabCollapsed = false; scrollAnchor = offset }
        } else {
            scrollAnchor = min(scrollAnchor, offset)
            if offset - scrollAnchor > 24 { fabCollapsed = true; scrollAnchor = offset }
        }
    }

    @ViewBuilder
    private var emptyState: some View {
        if !model.online && emails.isEmpty && neverSynced {
            EmptyMailState(title: Text("You’re offline"), icon: "wifi.slash",
                           detail: Text("Your mail will show up here when you’re back online."))
        } else if let mailbox {
            mailboxEmptyState(mailbox, query: query)
        } else {
            ContentUnavailableView("Choose a mailbox", systemImage: "tray")
        }
    }

    @ViewBuilder
    private func mailboxEmptyState(_ mailbox: Mailbox, query: String) -> some View {
        let name = MailboxStyle.name(mailbox)
        if !query.isEmpty {
            EmptyMailState(title: Text("No matches"), icon: "magnifyingglass",
                           detail: Text("No mail matches “\(query)”."))
        } else {
            switch mailbox.role {
            case "inbox":
                EmptyMailState(title: Text("No mail"), icon: "tray", detail: Text("New mail will show up here."))
            case "archive":
                EmptyMailState(title: Text("No mail in \(name)"), icon: "archivebox", detail: Text("Archived mail will show up here."))
            case "drafts":
                EmptyMailState(title: Text("No drafts"), icon: "doc")
            case "sent":
                EmptyMailState(title: Text("No sent mail"), icon: "paperplane", detail: Text("Mail you send will show up here."))
            case "junk":
                EmptyMailState(title: Text("No junk mail"), icon: "xmark.bin")
            case "trash":
                EmptyMailState(title: Text("Trash is empty"), icon: "trash")
            default:
                EmptyMailState(title: Text("No mail in \(name)"), icon: MailboxStyle.icon(mailbox.role))
            }
        }
    }

    private var searchBar: some View {
        HStack(spacing: 10) {
            if showMenuButton {
                Button(action: onOpenDrawer) {
                    Image(systemName: "line.3.horizontal")
                        .font(.system(size: 18, weight: .medium))
                        .foregroundStyle(GmailPalette.menuIcon)
                        .frame(width: 36, height: 44)
                        .contentShape(Rectangle())
                }
                .buttonStyle(.plain)
                .accessibilityLabel("Mailboxes")
                .accessibilityIdentifier("menu")
            }

            TextField(text: $searchText, prompt: Text("Search in mail").foregroundStyle(Color(uiColor: .secondaryLabel))) {
                Text("Search in mail")
            }
                .font(.body)
                .textInputAutocapitalization(.never)
                .autocorrectionDisabled()
                .submitLabel(.search)
                .focused($searchFocused)
                // There from the start, usable once the mailbox is.
                .disabled(mailbox == nil || !showContent)

            if !searchText.isEmpty {
                Button {
                    searchText = ""
                    // Otherwise the field keeps focus, and the keyboard comes back over the list (and the Undo bar).
                    searchFocused = false
                } label: {
                    Image(systemName: "xmark.circle.fill")
                        .foregroundStyle(.secondary)
                        .frame(width: 28, height: 44)
                        .contentShape(Rectangle())
                }
                .buttonStyle(.plain)
                .accessibilityLabel("Clear")
            }

            Button(action: onOpenAccount) {
                SenderAvatar(
                    name: account.user.displayName ?? activeGroupName,
                    email: activeGroupName,
                    size: 32
                )
                .frame(width: 44, height: 44)
                .contentShape(Rectangle())
            }
            .buttonStyle(.plain)
            .padding(.trailing, -6)
            .accessibilityLabel("Account")
            .accessibilityIdentifier("accountAvatar")
        }
        .padding(.horizontal, 12)
        .frame(minHeight: 48)
        .background(GmailPalette.searchPill, in: Capsule())
    }

    /// Search, or what to do with the selected messages.
    @ViewBuilder private var topBar: some View {
        if selected.isEmpty {
            searchBar
        } else {
            SelectionBar(count: selected.count, unread: selection.isUnread, inJunk: mailbox?.role == "junk", canArchive: mailbox?.role != "archive",
                         cancel: { selected = [] },
                         archive: {
                             onSelected { a, emails in
                                 if let id = Selection.archiveId(a, emails) { try await model.archive(emails, to: id, in: a) }
                             }
                         },
                         trash: { onSelected { a, emails in try await model.trash(emails, in: a) } },
                         toggleRead: {
                             let unread = !selection.isUnread
                             onSelected { a, emails in try await a.sync.setUnread(emails, unread) }
                         },
                         move: selection.place == nil ? nil : { moving = true },
                         snooze: { snoozing = true },
                         junk: { onSelected { a, emails in try await model.markJunk(emails, !(mailbox?.role == "junk"), in: a) } },
                         selectAll: { selected = Set(rows.map(\.id)) })
        }
    }

    private var selection: Selection {
        Selection(rows: rows.filter { selected.contains($0.id) }.map { (account, $0) })
    }

    /// Does something with what is selected, and ends the selection.
    private func onSelected(_ f: @escaping @MainActor (Account, [Email]) async throws -> Void) {
        let chosen = selection
        selected = []
        Task { await act { try await chosen.each(f) } }
    }

    private func row(_ c: Conversation) -> some View {
        let e = c.email
        return Button {
            if !selected.isEmpty { return toggle(c.id) }
            searchFocused = false
            if e.isDraft { editing = EditedDraft(account: account, email: e) } else { onOpenMessage(e) }
        } label: {
            GmailMessageRow(conversation: c, mine: mine, labels: groups.first { $0.accountId == e.accountId }?.labels ?? [],
                            selected: selected.contains(c.id), onSelect: { toggle(c.id) }) {
                Task { await act { try await account.sync.setFlagged(c.isFlagged ? account.store.conversation(of: e) : [e], !c.isFlagged) } }
            }
        }
        .buttonStyle(RowPressStyle())
        .accessibilityIdentifier("message")
        // What each swipe does is chosen in Settings › Swipe actions.
        .messageSwipeActions(c, account: account, groups: groups) { model.handle($0) }
        .onAppear {
            if !query.isEmpty, e.id == search.hits.last?.email.id { Task { await search.loadMore() } }
        }
    }

    private func toggle(_ id: String) {
        if selected.remove(id) == nil { selected.insert(id) }
    }

    func act(_ f: () async throws -> Void) async {
        do { try await f() } catch { model.handle(error) }
    }
}

// MARK: - Unified All Inboxes List

private struct IOSUnifiedInboxItem: Identifiable {
    let id: String
    let account: Account
    let conversation: Conversation
    let accountLabel: String
}

struct GmailAllInboxesList: View {
    let account: Account
    let accounts: [Account]
    let groups: [MailboxGroup]
    @Binding var searchText: String
    let totalUnread: Int
    var showMenuButton: Bool = true
    let onOpenDrawer: () -> Void
    let onOpenAccount: () -> Void
    let onOpenMessage: (SelectedMessage) -> Void
    /// Goes up by one when All Inboxes is picked again: back to the top.
    var scrollToTop = 0
    private let listTop = "listTop"

    @Environment(AccountModel.self) var model
    @State private var emailsByAccount: [String: MailPage] = [:]
    @State private var search = MailSearch()
    @FocusState private var searchFocused: Bool
    @State private var mine: Set<String> = []
    @State private var groupsByAccount: [String: [MailboxGroup]] = [:]
    @State private var limit = 200
    @State private var older = OlderLoader()
    @State private var composing = false
    @State private var editing: EditedDraft?
    @State private var selected: Set<String> = []
    @State private var snoozing = false
    @State private var moving = false
    @State private var fabCollapsed = false
    @State private var scrollAnchor: CGFloat = 0

    private var query: String { searchText.trimmingCharacters(in: .whitespacesAndNewlines) }

    private var searchTargets: [MailSearch.Target] {
        accounts.map { a in
            MailSearch.Target(account: a, mailAccounts: (groupsByAccount[a.id] ?? []).map(\.accountId))
        }
    }

    /// Changes when there is something else to search for, or somewhere else.
    private var searchKey: String {
        query.isEmpty ? "" : ([query] + searchTargets.flatMap(\.mailAccounts)).joined(separator: " ")
    }

    private func item(_ c: Conversation, _ acct: Account) -> IOSUnifiedInboxItem {
        let name = groupsByAccount[acct.id]?.first { $0.accountId == c.email.accountId }?.name
        return IOSUnifiedInboxItem(id: "\(acct.id)::\(c.id)", account: acct, conversation: c,
                                   accountLabel: (name?.isEmpty == false ? name : nil) ?? acct.user.email)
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

    private var mergedItems: [IOSUnifiedInboxItem] {
        guard query.isEmpty else { return search.hits.map { item(Conversation($0.email), $0.account) } }
        let cut = cut
        return accounts.flatMap { a in (emailsByAccount[a.id]?.conversations ?? []).map { item($0, a) } }
            .filter { $0.conversation.email.receivedAt >= cut }
            .sorted { $0.conversation.email.receivedAt > $1.conversation.email.receivedAt }
    }

    private var nothingLoaded: Bool { emailsByAccount.values.allSatisfy(\.conversations.isEmpty) }

    private var defaultComposeAccountId: String {
        let own = groups.first { $0.name.caseInsensitiveCompare(account.user.email) == .orderedSame } ?? groups.first
        return own?.accountId ?? ""
    }

    var body: some View {
        let items = mergedItems
        ZStack(alignment: .bottomTrailing) {
            VStack(spacing: 0) {
                topBar
                    .padding(.horizontal, 14)
                    .padding(.top, 8)
                    .padding(.bottom, 8)
                if selected.isEmpty {
                    SearchHelp(account: account, text: $searchText, focused: searchFocused) { searchFocused = false }
                }

                ScrollViewReader { proxy in
                List {
                    HStack(spacing: 8) {
                        Text("All Inboxes")
                            .font(.subheadline.weight(.semibold))
                            .foregroundStyle(Color(uiColor: .secondaryLabel))
                        if totalUnread > 0 {
                            Text("\(totalUnread)")
                                .font(.caption2.weight(.semibold))
                                .foregroundStyle(GmailPalette.drawerActiveInk)
                                .padding(.horizontal, 7)
                                .padding(.vertical, 2)
                                .background(GmailPalette.drawerActive, in: Capsule())
                        }
                        Spacer()
                    }
                    .textCase(nil)
                    .id(listTop)
                    .padding(.top, 12)
                    .padding(.bottom, 6)
                    .padding(.horizontal, 16)
                    .listRowInsets(EdgeInsets())
                    .listRowSeparator(.hidden)
                    .listRowBackground(GmailPalette.canvas)

                    if items.isEmpty && model.syncing && nothingLoaded {
                        MessageListSkeleton()
                            .listRowInsets(EdgeInsets())
                            .listRowSeparator(.hidden)
                            .listRowBackground(GmailPalette.canvas)
                    } else {
                        ForEach(items) { item in
                            row(item, lastId: items.last?.id)
                                .listRowInsets(EdgeInsets())
                                .listRowSeparator(.hidden)
                                .listRowBackground(GmailPalette.canvas)
                        }
                        if !query.isEmpty, search.searching || search.localOnly {
                            SearchStatus(search: search)
                                .listRowInsets(EdgeInsets())
                                .listRowSeparator(.hidden)
                                .listRowBackground(GmailPalette.canvas)
                        }
                        if query.isEmpty, OlderMailRow.isNeeded(ends) {
                            OlderMailRow(loader: older, ends: ends) { limit += 200 }
                                .listRowInsets(EdgeInsets())
                                .listRowSeparator(.hidden)
                                .listRowBackground(GmailPalette.canvas)
                        }
                    }
                }
                .listStyle(.plain)
                .scrollDismissesKeyboard(.immediately)
                .contentMargins(.top, 0, for: .scrollContent)
                .scrollContentBackground(.hidden)
                .background(GmailPalette.canvas)
                .refreshable {
                    older.retry()
                    await model.refreshAll()
                }
                .onScrollGeometryChange(for: CGFloat.self) { geo in
                    geo.contentOffset.y + geo.contentInsets.top
                } action: { _, offset in
                    trackScroll(offset)
                }
                .overlay {
                    if items.isEmpty && (query.isEmpty ? !(model.syncing && nothingLoaded) && !OlderMailRow.isNeeded(ends) : !search.searching) {
                        emptyState
                            .offset(y: -40)
                            .ignoresSafeArea(.keyboard)
                    }
                }
                .safeAreaInset(edge: .bottom) {
                    VStack(spacing: 0) {
                        Spacer().frame(height: 68)
                        StatusBar(hideBackfill: model.syncing && nothingLoaded)
                    }
                }
                .onChange(of: scrollToTop) { withAnimation { proxy.scrollTo(listTop, anchor: .top) } }
                }
            }
            .background(GmailPalette.canvas.ignoresSafeArea())

            Button {
                composing = true
            } label: {
                HStack(spacing: 10) {
                    Image(systemName: "pencil")
                        .font(.system(size: 18, weight: .semibold))
                    if !fabCollapsed {
                        Text("Compose")
                            .font(.body.weight(.semibold))
                            .fixedSize()
                            .transition(.opacity)
                    }
                }
                .foregroundStyle(GmailPalette.fabInk)
                .padding(.horizontal, fabCollapsed ? 0 : 20)
                .padding(.vertical, fabCollapsed ? 0 : 16)
                .frame(minWidth: 56, minHeight: 56)
                .background(GmailPalette.fabBg, in: RoundedRectangle(cornerRadius: 16, style: .continuous))
                .shadow(color: .black.opacity(0.12), radius: 8, x: 0, y: 3)
                .contentShape(RoundedRectangle(cornerRadius: 16, style: .continuous))
            }
            .buttonStyle(.plain)
            .dynamicTypeSize(...DynamicTypeSize.xxxLarge)
            .accessibilityShowsLargeContentViewer()
            .sensoryFeedback(.impact(weight: .light), trigger: composing) { _, new in new }
            .animation(.snappy(duration: 0.25), value: fabCollapsed)
            .padding(.trailing, 18)
            .padding(.bottom, 22)
            .accessibilityLabel("Compose")
            .accessibilityIdentifier("compose")
        }
        .toolbar(.hidden, for: .navigationBar)
        .sheet(isPresented: $composing) {
            ComposeView(account: account, accountId: defaultComposeAccountId)
        }
        .sheet(item: $editing) { DraftView(edited: $0) }
        .sheet(isPresented: $moving) {
            if let place = selection.place {
                MoveSheet(account: place.account, accountId: place.accountId, current: place.mailboxIds) { box in
                    onSelected { a, emails in try await model.move(emails, to: box.id, in: a) }
                }
            }
        }
        .sheet(isPresented: $snoozing) {
            ScheduleSheet(title: "Snooze") { date in
                onSelected { a, emails in try await model.snooze(emails, until: date, in: a) }
            }
        }
        .sensoryFeedback(.selection, trigger: selected)
        .task(id: searchKey) { await search.run(query, in: searchTargets) }
        .onAppear {
            mine = Set(accounts.flatMap { (try? $0.store.myAddresses()) ?? [] }.map { $0.lowercased() })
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
                            for try await list in stream {
                                await MainActor.run {
                                    groupsByAccount[acctId] = list
                                }
                            }
                        } catch {}
                    }
                }
            }
        }
    }

    private func trackScroll(_ offset: CGFloat) {
        if offset <= 0 {
            fabCollapsed = false
            scrollAnchor = 0
        } else if fabCollapsed {
            scrollAnchor = max(scrollAnchor, offset)
            if scrollAnchor - offset > 24 { fabCollapsed = false; scrollAnchor = offset }
        } else {
            scrollAnchor = min(scrollAnchor, offset)
            if offset - scrollAnchor > 24 { fabCollapsed = true; scrollAnchor = offset }
        }
    }

    @ViewBuilder
    private var emptyState: some View {
        if !query.isEmpty {
            EmptyMailState(title: Text("No matches"), icon: "magnifyingglass",
                           detail: Text("No mail matches “\(query)”."))
        } else {
            EmptyMailState(title: Text("No mail"), icon: "tray", detail: Text("New mail will show up here."))
        }
    }

    private var searchBar: some View {
        HStack(spacing: 10) {
            if showMenuButton {
                Button(action: onOpenDrawer) {
                    Image(systemName: "line.3.horizontal")
                        .font(.system(size: 18, weight: .medium))
                        .foregroundStyle(GmailPalette.menuIcon)
                        .frame(width: 36, height: 44)
                        .contentShape(Rectangle())
                }
                .buttonStyle(.plain)
                .accessibilityLabel("Mailboxes")
                .accessibilityIdentifier("menu")
            }

            TextField(text: $searchText, prompt: Text("Search in mail").foregroundStyle(Color(uiColor: .secondaryLabel))) {
                Text("Search in mail")
            }
            .font(.body)
            .textInputAutocapitalization(.never)
            .autocorrectionDisabled()
            .submitLabel(.search)
                .focused($searchFocused)

            if !searchText.isEmpty {
                Button {
                    searchText = ""
                    // Otherwise the field keeps focus, and the keyboard comes back over the list (and the Undo bar).
                    searchFocused = false
                } label: {
                    Image(systemName: "xmark.circle.fill")
                        .foregroundStyle(.secondary)
                        .frame(width: 28, height: 44)
                        .contentShape(Rectangle())
                }
                .buttonStyle(.plain)
                .accessibilityLabel("Clear")
            }

            Button(action: onOpenAccount) {
                SenderAvatar(
                    name: account.user.displayName ?? account.user.email,
                    email: account.user.email,
                    size: 32
                )
                .frame(width: 44, height: 44)
                .contentShape(Rectangle())
            }
            .buttonStyle(.plain)
            .padding(.trailing, -6)
            .accessibilityLabel("Account")
            .accessibilityIdentifier("accountAvatar")
        }
        .padding(.horizontal, 12)
        .frame(minHeight: 48)
        .background(GmailPalette.searchPill, in: Capsule())
    }

    /// Search, or what to do with the selected messages.
    @ViewBuilder private var topBar: some View {
        if selected.isEmpty {
            searchBar
        } else {
            SelectionBar(count: selected.count, unread: selection.isUnread, inJunk: false, canArchive: true,
                         cancel: { selected = [] },
                         archive: {
                             onSelected { a, emails in
                                 if let id = Selection.archiveId(a, emails) { try await model.archive(emails, to: id, in: a) }
                             }
                         },
                         trash: { onSelected { a, emails in try await model.trash(emails, in: a) } },
                         toggleRead: {
                             let unread = !selection.isUnread
                             onSelected { a, emails in try await a.sync.setUnread(emails, unread) }
                         },
                         move: selection.place == nil ? nil : { moving = true },
                         snooze: { snoozing = true },
                         junk: { onSelected { a, emails in try await model.markJunk(emails, !(false), in: a) } },
                         selectAll: { selected = Set(mergedItems.map(\.id)) })
        }
    }

    private var selection: Selection {
        Selection(rows: mergedItems.filter { selected.contains($0.id) }.map { ($0.account, $0.conversation) })
    }

    /// Does something with what is selected, and ends the selection.
    private func onSelected(_ f: @escaping @MainActor (Account, [Email]) async throws -> Void) {
        let chosen = selection
        selected = []
        Task { await act { try await chosen.each(f) } }
    }

    private func row(_ item: IOSUnifiedInboxItem, lastId: String?) -> some View {
        let c = item.conversation
        let e = c.email
        let acct = item.account
        return Button {
            if !selected.isEmpty { return toggle(item.id) }
            searchFocused = false
            if e.isDraft { return editing = EditedDraft(account: acct, email: e) }
            onOpenMessage(SelectedMessage(loginAccountId: acct.id, email: e, folderName: item.accountLabel))
        } label: {
            GmailMessageRow(conversation: c, mine: mine, labels: groupsByAccount[acct.id]?.first { $0.accountId == e.accountId }?.labels ?? [],
                            selected: selected.contains(item.id), onSelect: { toggle(item.id) }) {
                Task { await act { try await acct.sync.setFlagged(c.isFlagged ? acct.store.conversation(of: e) : [e], !c.isFlagged) } }
            }
            .environment(\.avatarLoader, acct.avatars)
        }
        .buttonStyle(RowPressStyle())
        .accessibilityIdentifier("message")
        // What each swipe does is chosen in Settings › Swipe actions.
        .messageSwipeActions(c, account: acct, groups: groupsByAccount[acct.id] ?? []) { model.handle($0) }
        .onAppear {
            if !query.isEmpty, item.id == lastId { Task { await search.loadMore() } }
        }
    }

    private func toggle(_ id: String) {
        if selected.remove(id) == nil { selected.insert(id) }
    }

    private func act(_ f: () async throws -> Void) async {
        do { try await f() } catch { model.handle(error) }
    }
}

/// Full-width, square-cornered highlight while a list row is held down.
struct RowPressStyle: ButtonStyle {
    func makeBody(configuration: ButtonStyleConfiguration) -> some View {
        configuration.label
            .frame(maxWidth: .infinity, alignment: .leading)
            .contentShape(Rectangle())
            .background(configuration.isPressed ? Color(uiColor: .systemFill) : Color.clear)
    }
}

/// An empty mailbox or search, nudged up away from the Compose button.
struct EmptyMailState: View {
    let title: Text
    let icon: String
    var detail: Text? = nil

    var body: some View {
        ContentUnavailableView {
            Label {
                title
            } icon: {
                Image(systemName: icon).foregroundStyle(.secondary)
            }
        } description: {
            if let detail { detail }
        }
    }
}

/// The inbox before its mail arrives: grey bars in the exact geometry of `GmailMessageRow`
/// (40 pt avatar, 14 gap, three lines, 12/16 padding), breathing as one block.
struct MessageListSkeleton: View {
    /// A grey bar where the mailbox name goes, while there is no mailbox yet.
    var showsHeading = false
    var rows = 12
    @ScaledMetric(relativeTo: .callout) private var senderLine: CGFloat = 21
    @ScaledMetric(relativeTo: .subheadline) private var subheadlineLine: CGFloat = 20

    /// Sender, subject and preview widths, as fractions of the text column, cycled row by row.
    static let widths: [(sender: CGFloat, subject: CGFloat, preview: CGFloat)] = [
        (0.46, 0.74, 0.86), (0.58, 0.66, 0.90), (0.38, 0.88, 0.82),
        (0.52, 0.70, 0.92), (0.42, 0.80, 0.84), (0.55, 0.62, 0.88),
    ]

    /// The height of one skeleton row (and of a one-line-preview message row).
    static func rowHeight(typeSize: DynamicTypeSize) -> CGFloat {
        let scale = UIFontMetrics(forTextStyle: .body).scaledValue(for: 1,
            compatibleWith: UITraitCollection(preferredContentSizeCategory: UIContentSizeCategory(typeSize)))
        return 21 * scale + 20 * scale * 2 + 4 + 24
    }

    var body: some View {
        VStack(alignment: .leading, spacing: 0) {
            if showsHeading {
                // Where the mailbox name sits: same padding and line height as the real heading.
                SkeletonBar(width: 56, height: 14)
                    .frame(height: subheadlineLine)
                    .padding(.top, 12)
                    .padding(.bottom, 6)
                    .padding(.horizontal, 16)
            }
            ForEach(0..<rows, id: \.self) { i in
                row(Self.widths[i % Self.widths.count])
            }
        }
        .frame(maxWidth: .infinity, alignment: .topLeading)
        .skeletonBreathing()
        .allowsHitTesting(false)
        .accessibilityElement(children: .ignore)
        .accessibilityLabel(Text("Getting your mail…"))
    }

    private func row(_ w: (sender: CGFloat, subject: CGFloat, preview: CGFloat)) -> some View {
        HStack(alignment: .top, spacing: 14) {
            Circle()
                .fill(SkeletonBar.fill)
                .frame(width: 40, height: 40)
                .padding(.top, 2)
            GeometryReader { g in
                VStack(alignment: .leading, spacing: 2) {
                    HStack(spacing: 0) {
                        SkeletonBar(width: g.size.width * w.sender, height: senderLine)
                        Spacer(minLength: 4)
                        SkeletonBar(width: 32, height: 10)
                    }
                    .frame(height: senderLine)
                    SkeletonBar(width: g.size.width * w.subject, height: subheadlineLine)
                    SkeletonBar(width: g.size.width * w.preview, height: subheadlineLine)
                }
            }
            .frame(height: senderLine + subheadlineLine * 2 + 4)
        }
        .padding(.horizontal, 16)
        .padding(.vertical, 12)
    }
}

/// "Getting your mail…" over the skeleton while nothing is stored yet; after 8 s it says why it takes a while.
struct FirstSyncProgress: View {
    /// Counted from the start of the sync when the splash saw it (it covered the first seconds).
    @Environment(\.firstSyncStart) private var syncStart
    @State private var slow = false

    var body: some View {
        HStack(spacing: 6) {
            ProgressView()
                .controlSize(.small)
            Text(slow ? "Still getting your mail. This takes longer when there’s a lot of it." : "Getting your mail…")
                .multilineTextAlignment(.leading)
                .fixedSize(horizontal: false, vertical: true)
        }
        .font(.footnote)
        .foregroundStyle(.secondary)
        .padding(.horizontal, 12)
        .padding(.vertical, 6)
        .background(GmailPalette.canvas, in: RoundedRectangle(cornerRadius: 10, style: .continuous))
        .padding(.horizontal, 32)
        .accessibilityElement(children: .combine)
        .task {
            let wait = 8 - (syncStart.map { Date.now.timeIntervalSince($0) } ?? 0)
            if wait > 0 { try? await Task.sleep(for: .seconds(wait)) }
            if !Task.isCancelled { slow = true }
        }
    }
}

struct GmailMessageRow: View {
    let conversation: Conversation
    /// The user's own addresses, to say "me".
    var mine: Set<String> = []
    var accountBadge: String? = nil
    /// The account's labels, to show the ones the message carries.
    var labels: [MailLabel] = []
    /// Chosen in a selection; tapping the picture adds or removes it.
    var selected = false
    var onSelect: () -> Void = {}
    let onToggleStar: () -> Void
    @Environment(\.dynamicTypeSize) var typeSize

    private var email: Email { conversation.email }

    /// Sender and time on one line, stacked at accessibility text sizes so the name is not cut short.
    private var headerLayout: AnyLayout {
        typeSize.isAccessibilitySize
            ? AnyLayout(VStackLayout(alignment: .leading, spacing: 2))
            : AnyLayout(HStackLayout(alignment: .firstTextBaseline, spacing: 6))
    }

    var body: some View {
        HStack(alignment: .top, spacing: 14) {
            Button(action: onSelect) {
                if selected {
                    Image(systemName: "checkmark.circle.fill")
                        .resizable()
                        .foregroundStyle(GmailPalette.accent)
                        .frame(width: 40, height: 40)
                } else {
                    SenderAvatar(
                        name: email.fromName ?? "",
                        email: email.fromEmail ?? email.from?.display ?? "",
                        size: 40,
                        picture: email.avatar
                    )
                }
            }
            .buttonStyle(.plain)
            .accessibilityLabel("Select")
            .accessibilityAddTraits(selected ? .isSelected : [])
            .accessibilityIdentifier("select")
            .padding(.top, 2)

            VStack(alignment: .leading, spacing: 2) {
                headerLayout {
                    conversation.names(mine: mine, ink: .primary, red: .red)
                        .font(.callout.weight(conversation.isUnread ? .semibold : .regular))
                        .lineLimit(typeSize.isAccessibilitySize ? 2 : 1)
                    if conversation.count > 1 {
                        Text(conversation.count, format: .number)
                            .font(.footnote)
                            .foregroundStyle(.secondary)
                    }
                    if !typeSize.isAccessibilitySize { Spacer(minLength: 4) }
                    HStack(alignment: .firstTextBaseline, spacing: 6) {
                        if conversation.isMuted {
                            Image(systemName: "bell.slash")
                                .font(.footnote)
                                .foregroundStyle(.secondary)
                                .accessibilityLabel("Muted")
                        }
                        if email.hasAttachment, conversation.files.isEmpty {
                            Image(systemName: "paperclip")
                                .font(.footnote)
                                .foregroundStyle(.secondary)
                        }
                        Text(email.receivedAt, format: MessageRow.dateStyle(email.receivedAt))
                            .font(.footnote.weight(conversation.isUnread ? .semibold : .regular))
                            .foregroundStyle(conversation.isUnread ? GmailPalette.accent : Color.secondary)
                            .lineLimit(1)
                    }
                }

                // The star sits on the last text line: the preview, or the subject when there is no preview.
                if email.preview.isEmpty {
                    HStack(alignment: .firstTextBaseline, spacing: 8) {
                        subject
                        Spacer(minLength: 0)
                        star
                    }
                } else {
                    subject
                    HStack(alignment: .firstTextBaseline, spacing: 8) {
                        Text(email.preview)
                            .font(.subheadline)
                            .foregroundStyle(.secondary)
                            .lineLimit(1)
                        Spacer(minLength: 0)
                        star
                    }
                }

                FileChips(files: conversation.files)

                if let badge = accountBadge, !badge.isEmpty {
                    Text(badge)
                        .font(.caption2.weight(.medium))
                        .foregroundStyle(.secondary)
                        .lineLimit(1)
                        .padding(.horizontal, 7)
                        .padding(.vertical, 2)
                        .background(GmailPalette.subtleCard, in: Capsule())
                        .padding(.top, 3)
                }
            }
        }
        .padding(.horizontal, 16)
        .padding(.vertical, 12)
        .background(selected ? GmailPalette.drawerActive.opacity(0.5) : Color.clear)
    }

    private var subject: some View {
        HStack(spacing: 6) {
            Text(email.subject.isEmpty ? String(localized: "(no subject)") : email.subject)
                .font(.subheadline.weight(conversation.isUnread ? .semibold : .regular))
                .foregroundStyle(conversation.isUnread ? Color.primary : Color.secondary)
                .lineLimit(1)
                .layoutPriority(1)
            LabelChips(keywords: email.labels, labels: labels, max: 2)
        }
    }

    private var star: some View {
        Button(action: onToggleStar) {
            Image(systemName: conversation.isFlagged ? "star.fill" : "star")
                .font(.system(size: 18))
                .foregroundStyle(conversation.isFlagged ? GmailPalette.starGold : Color.secondary)
                .symbolEffect(.bounce, value: conversation.isFlagged)
                .frame(width: 44, height: 44)
                .contentShape(Rectangle())
        }
        .buttonStyle(.plain)
        // 44×44 target, but the star's right edge lines up with the time and the row keeps its height.
        .padding(.trailing, -13)
        .padding(.vertical, -13)
        .sensoryFeedback(.selection, trigger: conversation.isFlagged)
        .accessibilityLabel(conversation.isFlagged ? "Unstar" : "Star")
    }
}

// MARK: - Gmail Message Reader

struct MessageView: View {
    let account: Account
    let email: Email
    var folderName: String? = nil
    @Environment(AccountModel.self) var model
    @Environment(\.dismiss) var dismiss
    @State var current: Email?
    /// The conversation it is in, oldest first, with replies being written.
    @State private var thread: [Email] = []
    @State private var open: Set<String> = []
    @State private var replying: ReplyTarget?
    @State private var editing: EditedDraft?
    @State private var snoozing = false
    @State private var moving = false
    /// How to leave the list the message came from, if it is one.
    @State private var subscription: MailSubscription?
    @State private var unsubscribing = false
    @State private var blocking: BlockTarget?
    @State private var unsubscribed = false
    @Environment(\.openURL) private var openURL
    @State var mailto: MailtoDraft?
    @State var labels: [MailLabel] = []
    @State var labeling = false
    @State var forwarding: Email?
    @State private var pdf: URL?
    @Environment(\.dynamicTypeSize) var typeSize

    private var messages: [Email] { thread.isEmpty ? [current ?? email] : thread }

    /// What the buttons at the bottom answer: the newest message.
    private var latest: Email { messages.last { !$0.isDraft } ?? current ?? email }

    /// The messages in the same mailbox, which archiving, deleting and
    /// marking unread act on.
    private var members: [Email] {
        let here = Set((current ?? email).mailboxIds)
        return messages.filter { !$0.isDraft && !here.isDisjoint(with: $0.mailboxIds) }
    }

    /// The folder, the labels and whether the conversation is muted: one
    /// row of chips of one size, wrapping when they do not fit.
    @ViewBuilder private func chips(_ e: Email) -> some View {
        let on = labels.filter { e.labels.contains($0.keyword) }
        // A label's name shows with the other labels.
        let folder = folderName.flatMap { name in name.isEmpty || on.contains { $0.name == name } ? nil : name }
        let muted = messages.contains(where: \.isMuted)
        if folder != nil || !on.isEmpty || muted {
            ChipFlow(spacing: 6) {
                if let folder {
                    ReaderChip(ink: GmailPalette.folderChipInk, fill: GmailPalette.folderChip) { Text(verbatim: folder) }
                }
                ForEach(on, id: \.id) { l in
                    ReaderChip(ink: LabelColor.color(l.color), fill: LabelColor.color(l.color).opacity(0.16)) { Text(verbatim: l.name) }
                }
                if muted {
                    ReaderChip(ink: Color(uiColor: .secondaryLabel), fill: GmailPalette.subtleCard, icon: "bell.slash") { Text("Muted") }
                        .accessibilityIdentifier("readerMuted")
                }
            }
            .accessibilityElement(children: .combine)
        }
    }

    var body: some View {
        let e = current ?? email
        ScrollView {
            VStack(alignment: .leading, spacing: 14) {
                // Subject + folder pill + star, on the tinted background.
                HStack(alignment: .top, spacing: 10) {
                    VStack(alignment: .leading, spacing: 8) {
                        Text(e.subject.isEmpty ? String(localized: "(no subject)") : e.subject)
                            .font(.title2)
                            .foregroundStyle(.primary)
                            .textSelection(.enabled)
                            .accessibilityIdentifier("subject")
                        chips(e)
                    }
                    Spacer(minLength: 8)
                    Button {
                        Task { await act { try await account.sync.setFlagged(e, !e.isFlagged) } }
                    } label: {
                        Image(systemName: e.isFlagged ? "star.fill" : "star")
                            .font(.system(size: 20))
                            .foregroundStyle(e.isFlagged ? GmailPalette.starGold : .secondary)
                            .symbolEffect(.bounce, value: e.isFlagged)
                            .frame(width: 44, height: 44)
                            .contentShape(Rectangle())
                    }
                    .buttonStyle(.plain)
                    .padding(.trailing, -12)
                    .padding(.top, -8)
                    .sensoryFeedback(.selection, trigger: e.isFlagged)
                    .accessibilityLabel(e.isFlagged ? "Unstar" : "Star")
                }
                .padding(.horizontal, 20)
                .padding(.top, 8)

                ForEach(messages) { m in
                    MessageCard(account: account, email: m, expanded: messages.count == 1 || open.contains(m.id), alone: messages.count == 1,
                                toggle: { withAnimation(.easeInOut(duration: 0.16)) { toggle(m.id) } },
                                reply: { replying = $0 }, forward: { forwarding = $0 },
                                edit: { editing = EditedDraft(account: account, email: $0) },
                                onMailto: { mailto = MailtoDraft($0) }, onError: { model.handle($0) })
                }
            }
            .frame(maxWidth: .infinity, alignment: .leading)
            // Room for the floating reply buttons.
            .padding(.bottom, 12)
        }
        .background(GmailPalette.readerBackground)
        .environment(\.avatarLoader, account.avatars)
        .navigationBarTitleDisplayMode(.inline)
        // One group, so iOS 26 draws it as a single glass capsule next to
        // the back button.
        .toolbar {
            ToolbarItemGroup(placement: .topBarTrailing) {
                if let archive = archiveMailbox(for: e) {
                    Button {
                        Task {
                            await act { try await model.archive(members, to: archive, in: account) }
                            dismiss()
                        }
                    } label: {
                        Image(systemName: "archivebox")
                    }
                    .accessibilityLabel("Move to Archive")
                    .accessibilityIdentifier("archive")
                }

                Button {
                    Task {
                        await act { try await model.trash(members, in: account) }
                        dismiss()
                    }
                } label: {
                    Image(systemName: "trash")
                }
                .accessibilityLabel("Move to Trash")

                Button {
                    Task {
                        await act { try await account.sync.setUnread([latest], true) }
                        dismiss()
                    }
                } label: {
                    Image(systemName: "envelope.badge")
                }
                .accessibilityLabel("Mark as unread")

                Menu {
                    if !labels.isEmpty || model.online {
                        Button { labeling = true } label: { Label("Labels", systemImage: "tag") }
                            .accessibilityIdentifier("labels")
                    }
                    Button { moving = true } label: { Label("Move to", systemImage: "folder") }
                        .accessibilityIdentifier("move")
                    Button { snoozing = true } label: { Label("Snooze", systemImage: "alarm") }
                        .accessibilityIdentifier("snooze")
                    let inJunk = role(of: e) == "junk"
                    Button {
                        Task {
                            await act { try await model.markJunk(members, !inJunk, in: account) }
                            dismiss()
                        }
                    } label: {
                        Label(inJunk ? "Not junk" : "Mark as junk", systemImage: inJunk ? "tray" : "xmark.bin")
                    }
                    .accessibilityIdentifier("junk")
                    if let target = BlockTarget(account: account, emails: members) {
                        Button { blocking = target } label: { Label("Block sender", systemImage: "nosign") }
                            .accessibilityIdentifier("blockSender")
                    }
                    if let subscription, subscription.unsubscribedAt == nil {
                        Button { unsubscribing = true } label: { Label("Unsubscribe", systemImage: "envelope.badge.shield.half.filled") }
                            .accessibilityIdentifier("unsubscribe")
                    }
                    let muted = messages.contains(where: \.isMuted)
                    Button { Task { await act { try await account.sync.setMuted(messages, !muted) } } } label: {
                        Label(muted ? "Unmute" : "Mute", systemImage: muted ? "bell" : "bell.slash")
                    }
                    .accessibilityIdentifier("mute")
                    Divider()
                    Button { Task { await act { try await MailPrinter.print(messages, account: account) } } } label: { Label("Print", systemImage: "printer") }
                        .accessibilityIdentifier("print")
                    Button {
                        Task { await act { pdf = try await MailPrinter.pdf(messages, account: account) } }
                    } label: { Label("Save as PDF", systemImage: "doc.richtext") }
                        .accessibilityIdentifier("savePDF")
                } label: {
                    Image(systemName: "ellipsis")
                }
                .accessibilityLabel("More")
                .accessibilityIdentifier("readerMore")
            }
        }
        // Shows the PDF, to be shared or saved from there.
        .quickLookPreview($pdf)
        .onChange(of: pdf) { _, url in if url == nil { OpenedFiles.clear() } }
        // Floating over the message, Gmail-style: no bar behind them.
        .safeAreaInset(edge: .bottom) {
            HStack(spacing: 10) {
                if Reply.hasOthers(latest, mine: (try? account.store.myAddresses()) ?? []) {
                    replyCircle("Reply", systemImage: "arrowshape.turn.up.left", id: "reply") { replying = ReplyTarget(email: latest) }
                    replyButton("Reply all", systemImage: "arrowshape.turn.up.left.2", id: "replyAll") { replying = ReplyTarget(email: latest, all: true) }
                } else {
                    replyButton("Reply", systemImage: "arrowshape.turn.up.left", id: "reply") { replying = ReplyTarget(email: latest) }
                }
                replyButton("Forward", systemImage: "arrowshape.turn.up.right", id: "forward") { forwarding = latest }
            }
            .padding(.horizontal, 16)
            .padding(.top, 6)
            .padding(.bottom, 8)
        }
        .sheet(item: $replying) { r in
            ComposeView(account: account, accountId: r.email.accountId, replyTo: r.email, replyAll: r.all)
        }
        .sheet(item: $forwarding) { m in
            ComposeView(account: account, accountId: m.accountId, forwarding: m, subject: MessageText.forwardSubject(m.subject))
        }
        .sheet(item: $editing) { DraftView(edited: $0) }
        .sheet(isPresented: $moving) {
            MoveSheet(account: account, accountId: email.accountId, current: Set((current ?? email).mailboxIds)) { box in
                Task {
                    await act { try await model.move(members, to: box.id, in: account) }
                    dismiss()
                }
            }
        }
        .sheet(isPresented: $snoozing) {
            ScheduleSheet(title: "Snooze") { date in
                Task {
                    await act { try await model.snooze(members, until: date, in: account) }
                    dismiss()
                }
            }
        }
        .confirmsBlocking($blocking) { _ in dismiss() }
        .confirmationDialog("Unsubscribe from \(latest.from?.display ?? "")?", isPresented: $unsubscribing, titleVisibility: .visible) {
            Button("Unsubscribe", role: .destructive) { Task { await act(unsubscribe) } }
        }
        .alert("Unsubscribed", isPresented: $unsubscribed) {
            Button("OK", role: .cancel) {}
        } message: {
            Text("It can take a few days until no more mail arrives.")
        }
        .task(id: email.id) {
            let sender = email.fromEmail?.lowercased()
            guard sender != nil, let all = try? await account.api.subscriptions(mailbox: email.accountId) else { return }
            subscription = all.first { $0.sender.lowercased() == sender }
        }
        .sheet(isPresented: $labeling) {
            LabelPickerSheet(account: account, emails: [e])
                .presentationDetents([.medium, .large])
        }
        .task(id: email.accountId) {
            let accountId = email.accountId
            do {
                for try await list in ValueObservation.tracking({ db in
                    try MailLabel.filter(Column("accountId") == accountId).order(Column("name")).fetchAll(db)
                }).values(in: account.store.db) {
                    labels = list
                }
            } catch {}
        }
        .sheet(item: $mailto) { d in
            ComposeView(account: account, accountId: e.accountId, to: d.to, cc: d.cc, showCc: !d.cc.isEmpty, subject: d.subject, text: d.body)
        }
        .task(id: email.id) {
            await act { try await account.sync.setUnread([email], false) }
            do {
                // All of it, whatever its age: earlier mail and replies in Sent.
                try await account.sync.loadConversation(email)
            } catch {
                if MessageText.plain(email) == nil { try? await account.sync.fetchBody(email) }
            }
            // The rest of the conversation is read now too.
            let unread = messages.filter(\.isUnread)
            await act { try await account.sync.setUnread(unread, false) }
        }
        // Watched from the start, not after the bodies are fetched: labels,
        // stars and replies change meanwhile.
        .task(id: email.id) {
            open = [email.id]
            let anchor = email
            do {
                for try await (fresh, list) in ValueObservation.tracking({ db in
                    (try Email.fetchOne(db, key: anchor.id), try Store.conversationWithDrafts(db, of: anchor))
                }).values(in: account.store.db) {
                    // The newest message and unread ones open as they come.
                    let known = Set(thread.map(\.id))
                    for m in list where !known.contains(m.id) && (m.isUnread || m.id == list.last(where: { !$0.isDraft })?.id) {
                        open.insert(m.id)
                    }
                    current = fresh
                    // Moved away or deleted: keep showing what was opened.
                    thread = list
                }
            } catch {}
        }
    }

    private func role(of e: Email) -> String? {
        (try? account.store.mailboxes(account: e.accountId))?.first { e.mailboxIds.contains($0.id) }?.role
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

    private func toggle(_ id: String) {
        if open.remove(id) == nil { open.insert(id) }
    }

    /// One of the floating buttons under a message: reply, reply all, forward.
    private func replyButton(_ title: LocalizedStringKey, systemImage: String, id: String, action: @escaping () -> Void) -> some View {
        Button(action: action) {
            Label {
                Text(title).lineLimit(1).minimumScaleFactor(0.75)
            } icon: {
                Image(systemName: systemImage)
            }
            .font(.body.weight(.semibold))
            .foregroundStyle(GmailPalette.onAccent)
            .frame(maxWidth: .infinity)
            .frame(minHeight: 50)
            .floatingAccent(in: Capsule())
            .contentShape(Capsule())
        }
        .buttonStyle(.plain)
        .accessibilityIdentifier(id)
    }

    /// The round reply button beside Reply all.
    private func replyCircle(_ title: LocalizedStringKey, systemImage: String, id: String, action: @escaping () -> Void) -> some View {
        Button(action: action) {
            Image(systemName: systemImage)
                .font(.body.weight(.semibold))
                .foregroundStyle(GmailPalette.onAccent)
                .frame(width: 50, height: 50)
                .floatingAccent(in: Circle())
                .contentShape(Circle())
        }
        .buttonStyle(.plain)
        .accessibilityLabel(Text(title))
        .accessibilityIdentifier(id)
    }

    /// The account's Archive mailbox, unless the message is already there.
    private func archiveMailbox(for e: Email) -> String? {
        guard let id = (try? account.store.mailboxes(account: e.accountId))?.first(where: { $0.role == "archive" })?.id,
              !e.mailboxIds.contains(id) else { return nil }
        return id
    }

    func act(_ f: () async throws -> Void) async {
        do { try await f() } catch { model.handle(error) }
    }
}

/// A mailto: link from a message, opened in the app's compose.
// MARK: - Gmail Clean Compose View

struct ComposeView: View {
    let account: Account
    let accountId: String
    var replyTo: Email?
    /// With `replyTo`: copy everyone else the message went to.
    var replyAll = false
    /// The message forwarded: its files go with the new one.
    var forwarding: Email? = nil
    /// A draft to go on writing.
    var draft: OutboxDraft? = nil
    @Environment(AccountModel.self) var model
    @Environment(\.dismiss) var dismiss
    @State var inReplyTo: String?
    @State var to = ""
    @State var cc = ""
    @State var bcc = ""
    @State var showCc = false
    @State var subject = ""
    /// The text to start with.
    var text = ""
    @State var error: String?
    @State var sending = false
    @State var editor = ComposeEditor()
    /// The message answered or forwarded, when it has formatting to keep.
    @State var original: ComposeOriginal?
    /// Fetching what the message quotes and forwards; sending waits for it.
    @State var loading: Task<Void, Never>?
    @State var started = false
    /// Names the draft: the same one is saved again and again.
    @State var draftId = UUID().uuidString.lowercased()
    /// The message as it was when nothing had been written.
    @State var baseline: Snapshot?
    /// Sent or discarded: nothing is left to keep.
    @State var finished = false
    @State var scheduling = false
    /// Picking a template to insert.
    @State private var choosing = false
    /// The signature it started with.
    @State var signature = ""
    /// Asking about a forgotten attachment, and when to send without it.
    @State private var askingForFile = false
    @State private var askedTime: Date?
    @Environment(\.scenePhase) var scenePhase
    @State var attachments: [OutboxAttachment] = []
    @State var pickingPhotos = false
    @State var pickingFiles = false
    @State private var takingPhoto = false
    @State private var scanning = false
    /// The mailbox's identity was read from the server since compose opened.
    @State private var senderKnown = false
    @FocusState var focusTo: Bool
    @ScaledMetric(relativeTo: .body) var labelWidth: CGFloat = 64
    @Environment(\.dynamicTypeSize) var typeSize

    /// Label beside its field, or above it at accessibility text sizes so neither gets cut off.
    private var fieldLayout: AnyLayout {
        typeSize.isAccessibilitySize
            ? AnyLayout(VStackLayout(alignment: .leading, spacing: 2))
            : AnyLayout(HStackLayout(spacing: 12))
    }

    private var fieldLabelWidth: CGFloat? { typeSize.isAccessibilitySize ? nil : labelWidth }

    private var toField: some View {
        TextField("", text: $to, axis: typeSize.isAccessibilitySize ? .vertical : .horizontal)
            .keyboardType(.emailAddress)
            .textInputAutocapitalization(.never)
            .autocorrectionDisabled()
            .focused($focusTo)
            .accessibilityIdentifier("to")
    }

    private var ccToggle: some View {
        Button {
            withAnimation(.easeInOut(duration: 0.15)) { showCc.toggle() }
        } label: {
            Image(systemName: showCc ? "chevron.up" : "chevron.down")
                .font(.caption.weight(.semibold))
                .foregroundStyle(.secondary)
                .frame(width: 44, height: 44)
                .contentShape(Rectangle())
        }
        .buttonStyle(.plain)
        .padding(.trailing, -12)
        .padding(.vertical, -10)
        .accessibilityLabel("Cc and Bcc")
    }

    /// An address that wraps after "@" and "." instead of being hyphenated
    /// mid-word (a hyphen would read as part of the address).
    static func breakable(_ address: String) -> String { AddressText.breakable(address) }

    /// Who the message goes out as: the identity of the mailbox it is
    /// written in (a shared one has its own), as sending uses it.
    private var sender: String {
        _ = senderKnown
        return account.store.senderAddress(account: accountId, mailboxName: nil, fallback: account.user.email)
    }

    private var canSend: Bool { !sending && !(MessageText.addresses(to) + MessageText.addresses(cc) + MessageText.addresses(bcc)).isEmpty }

    @ViewBuilder private var fields: some View {
        fieldLayout {
            Text("From").foregroundStyle(.secondary).frame(width: fieldLabelWidth, alignment: .leading)
            Text(verbatim: typeSize.isAccessibilitySize ? Self.breakable(sender) : sender)
                .foregroundStyle(.primary).lineLimit(typeSize.isAccessibilitySize ? nil : 1)
                .accessibilityIdentifier("composeFrom")
        }
        .composeField()
        .task(id: accountId) {
            // Not read yet for this mailbox (it was opened to the user lately): ask the server.
            guard ((try? account.store.state("identityEmail:\(accountId)")) ?? nil) == nil else { return }
            try? await account.sync.refreshIdentities()
            senderKnown = true
        }

        if typeSize.isAccessibilitySize {
            // Label on its own line; the addresses wrap below it.
            VStack(alignment: .leading, spacing: 2) {
                HStack {
                    Text("To").foregroundStyle(.secondary)
                    Spacer(minLength: 0)
                    ccToggle
                }
                toField
            }
            .composeField()
        } else {
            HStack(spacing: 12) {
                Text("To").foregroundStyle(.secondary).frame(width: labelWidth, alignment: .leading)
                toField
                ccToggle
            }
            .composeField()
        }

        RecipientSuggestions(account: account, field: $to)

        if showCc {
            fieldLayout {
                Text("Cc").foregroundStyle(.secondary).frame(width: fieldLabelWidth, alignment: .leading)
                TextField("", text: $cc, axis: typeSize.isAccessibilitySize ? .vertical : .horizontal)
                    .keyboardType(.emailAddress)
                    .textInputAutocapitalization(.never)
                    .autocorrectionDisabled()
            }
            .composeField()
            RecipientSuggestions(account: account, field: $cc)

            fieldLayout {
                Text("Bcc").foregroundStyle(.secondary).frame(width: fieldLabelWidth, alignment: .leading)
                TextField("", text: $bcc, axis: typeSize.isAccessibilitySize ? .vertical : .horizontal)
                    .keyboardType(.emailAddress)
                    .textInputAutocapitalization(.never)
                    .autocorrectionDisabled()
                    .accessibilityIdentifier("bcc")
            }
            .composeField()
            RecipientSuggestions(account: account, field: $bcc)
        }

        TextField("Subject", text: $subject)
            .accessibilityIdentifier("subjectField")
            .composeField()
    }

    /// What is written, then the message quoted, then the attachments.
    @ViewBuilder private var message: some View {
        if let error {
            Text(error)
                .font(.footnote)
                .foregroundStyle(.red)
                .frame(maxWidth: .infinity, alignment: .leading)
                .padding(.horizontal, 16)
                .padding(.top, 10)
        }

        ZStack(alignment: .topLeading) {
            if editor.text.isEmpty, editor.format.list == nil {
                Text("Compose email")
                    .font(.body)
                    .foregroundStyle(.tertiary)
                    .padding(.horizontal, 16)
                    .padding(.top, 12)
                    .allowsHitTesting(false)
            }
            ComposeTextView(editor: editor, content: editor.content, minHeight: original == nil && attachments.isEmpty ? 280 : 120)
        }
        .frame(maxWidth: .infinity)

        if let original {
            QuotedMessage(account: account, original: original) {
                editor.append(original.quote.text)
                self.original = nil
            } remove: {
                self.original = nil
            }
        }

        if !attachments.isEmpty {
            AttachmentCards(attachments: $attachments)
        }
    }

    @ToolbarContentBuilder private var tools: some ToolbarContent {
        ToolbarItem(placement: .cancellationAction) {
            Button { dismiss() } label: { Image(systemName: "xmark") }
                .accessibilityLabel("Close")
        }
        ToolbarItem(placement: .primaryAction) {
            Menu {
                Button { pickingPhotos = true } label: { Label("Photo Library", systemImage: "photo.on.rectangle") }
                    .accessibilityIdentifier("attachPhoto")
                if CameraPicker.isAvailable {
                    Button { takingPhoto = true } label: { Label("Take Photo", systemImage: "camera") }
                        .accessibilityIdentifier("takePhoto")
                }
                if DocumentScanner.isAvailable {
                    Button { scanning = true } label: { Label("Scan Document", systemImage: "doc.viewfinder") }
                        .accessibilityIdentifier("scanDocument")
                }
                Button { pickingFiles = true } label: { Label("Choose File", systemImage: "folder") }
                    .accessibilityIdentifier("attachFile")
            } label: {
                Image(systemName: "paperclip")
            }
            .accessibilityLabel("Attach")
            .accessibilityIdentifier("attach")
        }
        ToolbarItem(placement: .primaryAction) {
            Menu {
                if canSchedule {
                    Button { scheduling = true } label: { Label("Schedule Send", systemImage: "calendar.badge.clock") }
                        .disabled(!canSend)
                        .accessibilityIdentifier("scheduleSend")
                }
                Button { choosing = true } label: { Label("Insert a template", systemImage: "doc.text") }
                    .accessibilityIdentifier("insertTemplate")
                Button(role: .destructive, action: discard) { Label("Discard Draft", systemImage: "trash") }
                    .accessibilityIdentifier("discardDraft")
            } label: {
                Image(systemName: "ellipsis")
            }
            .accessibilityLabel("More")
            .accessibilityIdentifier("composeMore")
        }
        ToolbarItem(placement: .confirmationAction) {
            Button {
                Task { await send() }
            } label: {
                if sending {
                    ProgressView()
                } else {
                    Image(systemName: "paperplane.fill")
                        .font(.system(size: 15, weight: .semibold))
                        .foregroundStyle(canSend ? GmailPalette.onAccent : Color.secondary)
                        .frame(width: 34, height: 34)
                        .background(canSend ? GmailPalette.accent : Color.clear, in: Circle())
                        .contentShape(Circle())
                }
            }
            .buttonStyle(.plain)
            .disabled(!canSend)
            .accessibilityLabel("Send")
            .accessibilityIdentifier("send")
        }
    }

    var body: some View {
        NavigationStack {
            ScrollView {
                VStack(spacing: 0) {
                    fields
                    message
                }
            }
            .scrollDismissesKeyboard(.interactively)
            .safeAreaInset(edge: .bottom, spacing: 0) {
                if editor.isFocused || editor.isLinking {
                    FormatBar(editor: editor)
                        .background(GmailPalette.canvas)
                        .overlay(alignment: .top) { Divider() }
                }
            }
            .background(GmailPalette.canvas)
            .navigationTitle(replyTo == nil && draft?.item.replyEmailId == nil ? String(localized: "Compose") : String(localized: "Reply"))
            .navigationBarTitleDisplayMode(.inline)
            .toolbar { tools }
            .attachmentPickers($attachments, editor: editor, photos: $pickingPhotos, files: $pickingFiles, camera: $takingPhoto, scanner: $scanning, error: $error)
            // Wrapping address fields would take Return as a line break; addresses are separated by spaces instead.
            .onChange(of: to) { _, new in if new.contains("\n") { to = new.replacingOccurrences(of: "\n", with: " ") } }
            .onChange(of: cc) { _, new in if new.contains("\n") { cc = new.replacingOccurrences(of: "\n", with: " ") } }
            .confirmationDialog("Image", isPresented: Binding(get: { editor.tapped != nil }, set: { if !$0 { editor.tapped = nil } }),
                                titleVisibility: .hidden, presenting: editor.tapped) { id in
                Button("Send as Attachment") {
                    if let file = editor.remove(id) { attachments.append(file) }
                }
                Button("Remove", role: .destructive) { editor.remove(id) }
            }
            .asksForAttachment($askingForFile) { Task { await send(at: askedTime, asked: true) } }
            .sheet(isPresented: $scheduling) {
                ScheduleSheet(title: "Schedule Send") { date in Task { await send(at: date) } }
            }
            .sheet(isPresented: $choosing) { TemplatePicker(account: account, pick: use) }
            .onAppear(perform: start)
            // Kept a moment after writing stops, when the app is left, and
            // when compose is closed in any way.
            .task(id: snapshot) {
                guard changed else { return }
                try? await Task.sleep(for: .seconds(2))
                if !Task.isCancelled { save() }
            }
            .onChange(of: scenePhase) { _, phase in if phase != .active { save() } }
            .onDisappear { save() }
        }
    }

    /// Puts a template's text at the cursor, and its subject where there is
    /// none.
    private func use(_ t: MailTemplate) {
        if subject.trimmingCharacters(in: .whitespaces).isEmpty { subject = t.subject }
        if !t.body.isEmpty { editor.insert(RichText(plain: t.body)) }
    }

    private func start() {
        guard !started else { return }
        started = true
        if let draft {
            resume(draft)
            baseline = snapshot
            return
        }
        let sign = account.store.richSignature(account: accountId)
        signature = sign.text
        editor.restore(RichText(plain: text) + sign, images: [])
        if let r = replyTo {
            // The stored copy has the body and Reply-To even if this
            // one was passed in before they were fetched.
            let stored = (try? account.store.email(r.id)) ?? r
            let who = Reply.recipients(stored, mine: (try? account.store.myAddresses()) ?? [], all: replyAll)
            to = who.to.map(\.email).joined(separator: ", ")
            cc = who.cc.map(\.email).joined(separator: ", ")
            showCc = !who.cc.isEmpty
            subject = MessageText.replySubject(r.subject)
            let sync = account.sync
            Task { inReplyTo = try? await sync.messageIdHeader(of: r) }
        } else {
            focusTo = true
        }
        baseline = snapshot
        if let source = replyTo ?? forwarding {
            loading = Task { await quote(source) }
        }
    }

    /// Quotes the message answered or forwarded: below the text and as it
    /// came when it is formatted, else as text to write around. A forward
    /// also takes its files along; they stay on the server and are not
    /// downloaded.
    private func quote(_ source: Email) async {
        let forward = forwarding != nil
        var e = (try? account.store.email(source.id)) ?? source
        // Mail older than what is kept offline has no body yet.
        if MessageText.plain(e) == nil {
            try? await account.sync.fetchBody(e)
            e = (try? account.store.email(source.id)) ?? e
        }
        let html = MessageHTML.source(e)
        var doc: EmailHTML.Result?
        if let html { doc = await Task.detached(priority: .userInitiated) { EmailHTML.sanitize(html) }.value }

        let text = forward ? MessageText.forwardBody(e) : MessageText.replyBody(e)
        let header = forward ? MessageText.forwardHeader(e) : [MessageText.replyHeader(e)]
        untouched {
            if let html, let doc {
                original = ComposeOriginal(email: e, html: html, quote: ComposeBody.Quote(doc, parts: [], header: header, barred: !forward, text: text))
            } else {
                editor.append(text)
            }
        }

        guard forward || !(doc?.cids.isEmpty ?? true) else { return }
        do {
            let parts = try await account.sync.attachments(of: e)
            // Unless it was removed meanwhile: its images go with it.
            if let doc, original != nil {
                original?.quote = ComposeBody.Quote(doc, parts: parts, header: header, barred: !forward, text: text)
            }
            if forward {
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
    struct Snapshot: Equatable {
        var to, cc, bcc, subject: String
        var content: RichText
        var images, attachments: [String]
        var quoted: Bool
    }

    private var snapshot: Snapshot {
        Snapshot(to: to, cc: cc, bcc: bcc, subject: subject, content: editor.content, images: editor.images.map(\.id),
                 attachments: attachments.map(\.id), quoted: original != nil)
    }

    private var changed: Bool { baseline != nil && snapshot != baseline }

    /// Makes a change of the app's own, which is not writing.
    private func untouched(_ change: () -> Void) {
        let before = changed
        change()
        if !before { baseline = snapshot }
    }

    private func resume(_ d: OutboxDraft) {
        draftId = d.item.id
        subject = d.item.subject
        inReplyTo = d.item.inReplyTo
        to = d.item.compose?.to ?? d.item.to.map(\.email).joined(separator: ", ")
        cc = d.item.compose?.cc ?? d.item.cc.map(\.email).joined(separator: ", ")
        bcc = d.item.compose?.bcc ?? d.item.bcc.map(\.email).joined(separator: ", ")
        showCc = !cc.isEmpty || !bcc.isEmpty
        original = d.item.compose?.original
        let placed = d.item.compose?.images ?? []
        let images = placed.compactMap { p in
            d.attachments.first { $0.id == p.id }.map { ComposeBody.InlineImage(file: $0, width: p.width) }
        }
        editor.restore(d.item.compose?.content(images) ?? RichText(plain: d.item.body), images: images)
        let elsewhere = Set(placed.map(\.id) + (original?.quote.files.map(\.id) ?? []))
        attachments = d.attachments.filter { !elsewhere.contains($0.id) }.map { a in
            var file = a
            file.cid = nil
            return file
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
        let item = OutboxItem(id: draftId, account: accountId, to: MessageText.addresses(to), cc: MessageText.addresses(cc), bcc: MessageText.addresses(bcc),
                              subject: subject, body: ComposeBody.text(editor.content, quote: quote),
                              bodyHTML: ComposeBody.html(editor.content, quote: quote), inReplyTo: inReplyTo,
                              replyEmailId: replyTo?.id ?? draft?.item.replyEmailId, draftEmailId: draft?.item.draftEmailId, compose: state)
        return (item, attachments + inline)
    }

    /// Keeps what is written as a draft, unless nothing changed.
    private func save() {
        guard !finished, !sending, changed else { return }
        baseline = snapshot
        let (item, files) = composed()
        let model = model, account = account
        // Everything was taken out again: there is nothing to keep.
        let empty = [to, cc, bcc, subject, editor.text == signature ? "" : editor.text]
            .allSatisfy { $0.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty }
            && editor.images.isEmpty && attachments.isEmpty && original == nil
        Task {
            if empty {
                await model.discardDraft(item, in: account)
            } else {
                await model.saveDraft(item, attachments: files, in: account)
            }
        }
    }

    private func discard() {
        finished = true
        let (item, _) = composed()
        let model = model, account = account
        Task { await model.discardDraft(item, in: account) }
        dismiss()
    }

    private var canSchedule: Bool {
        ((try? account.store.mailboxes(account: accountId)) ?? []).contains { $0.role == "scheduled" }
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
            let model = model, account = account, ready = item
            // Sending goes on after compose is closed.
            try model.queue(ready, attachments: files, from: account)
            dismiss()
        } catch {
            finished = false
            self.error = error.localizedDescription
        }
    }
}

private extension View {
    /// One compose header row: body text, at least 48pt tall, a divider inset to the text.
    func composeField() -> some View {
        self
            .font(.body)
            .padding(.horizontal, 16)
            .padding(.vertical, 8)
            .frame(maxWidth: .infinity, minHeight: 48, alignment: .leading)
            // Header rows keep their full height (wrapped addresses at large text); the body editor gives way.
            .fixedSize(horizontal: false, vertical: true)
            .overlay(alignment: .bottom) {
                Divider().padding(.leading, 16)
            }
    }
}
