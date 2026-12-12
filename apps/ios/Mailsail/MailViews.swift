import MailsailKit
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
    static let sailBlue = Color(red: 0.145, green: 0.388, blue: 0.922)

    static let avatarTints: [(bg: Color, fg: Color)] = [
        (Color(red: 0.761, green: 0.906, blue: 1.0), Color(red: 0.0, green: 0.114, blue: 0.208)),
        (Color(red: 0.769, green: 0.933, blue: 0.816), Color(red: 0.027, green: 0.153, blue: 0.067)),
        (Color(red: 1.0, green: 0.867, blue: 0.702), Color(red: 0.169, green: 0.090, blue: 0.0)),
        (Color(red: 0.910, green: 0.871, blue: 0.973), Color(red: 0.114, green: 0.098, blue: 0.169)),
        (Color(red: 0.992, green: 0.847, blue: 0.878), Color(red: 0.310, green: 0.055, blue: 0.125)),
        (Color(red: 0.827, green: 0.890, blue: 0.992), Color(red: 0.016, green: 0.118, blue: 0.286)),
    ]

    static func tint(for seed: String) -> (bg: Color, fg: Color) {
        var hash: UInt64 = 5381
        for scalar in seed.lowercased().unicodeScalars {
            hash = ((hash << 5) &+ hash) &+ UInt64(scalar.value)
        }
        return avatarTints[Int(hash % UInt64(avatarTints.count))]
    }
}

struct SenderAvatar: View {
    let name: String
    let email: String
    var size: CGFloat = 40

    private var initial: String {
        let trimmed = (name.isEmpty ? email : name).trimmingCharacters(in: .whitespacesAndNewlines)
        return trimmed.first.map { String($0).uppercased() } ?? "?"
    }

    var body: some View {
        let pair = GmailPalette.tint(for: email.isEmpty ? name : email)
        Text(initial)
            .font(.system(size: size * 0.43, weight: .semibold, design: .rounded))
            .foregroundStyle(pair.fg)
            .frame(width: size, height: size)
            .background(pair.bg, in: Circle())
            .accessibilityHidden(true)
    }
}

// MARK: - Root & Lock

struct RootView: View {
    @Environment(AccountModel.self) var model
    @Environment(AppLock.self) var lock
    @EnvironmentObject var delegate: AppDelegate
    @State var pairingError: String?

    var body: some View {
        Group {
            if let account = model.account {
                if lock.locked {
                    LockView()
                } else {
                    MailView(account: account)
                }
            } else {
                OnboardingView()
            }
        }
        .animation(.default, value: model.account == nil)
        .alert("Sign in to this server?", isPresented: Binding(get: { delegate.pendingPairing != nil },
                                                                 set: { if !$0 { delegate.pendingPairing = nil } }),
               presenting: delegate.pendingPairing) { link in
            Button("Sign in") { Task { await pair(link) } }
            Button("Cancel", role: .cancel) {}
        } message: { link in
            if let account = model.account {
                Text("\(link.server.host() ?? "") — this signs \(account.user.email) out of this device.")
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
        do {
            if model.account != nil { await model.signOut() }
            try await model.pair(link)
            await delegate.enablePush()
        } catch {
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
            Text("Mailsail is locked").font(.title2.bold())
            Button("Unlock") { Task { await unlock() } }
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

struct MailView: View {
    let account: Account
    @Environment(AccountModel.self) var model
    @EnvironmentObject var delegate: AppDelegate
    @Environment(\.horizontalSizeClass) var sizeClass
    @State var groups: [MailboxGroup] = []
    @State var mailbox: Mailbox?
    @State var email: Email?
    @State var path: [Email] = []
    @State var drawerOpen = false
    @State var accountSheet = false
    @State var settings = false
    @State var searchText = ""

    var body: some View {
        Group {
            if sizeClass == .regular {
                iPadShell
            } else {
                iPhoneGmailShell
            }
        }
        .sheet(isPresented: $settings) { SettingsView(account: account) }
        .sheet(isPresented: $accountSheet) {
            AccountSwitcherSheet(
                account: account,
                groups: groups,
                activeAccountId: mailbox?.accountId,
                onSelectAccount: { group in
                    if let inbox = group.mailboxes.first(where: { $0.role == "inbox" }) ?? group.mailboxes.first {
                        mailbox = inbox
                        path = []
                    }
                    accountSheet = false
                },
                onOpenSettings: {
                    accountSheet = false
                    DispatchQueue.main.asyncAfter(deadline: .now() + 0.15) { settings = true }
                }
            )
            .presentationDetents([.medium, .large])
            .presentationDragIndicator(.visible)
        }
        .task {
            do {
                for try await all in MailboxGroup.observe(account) {
                    groups = all
                    if mailbox == nil,
                       let inbox = all.first?.mailboxes.first(where: { $0.role == "inbox" }) ?? all.first?.mailboxes.first {
                        mailbox = inbox
                    } else if let current = mailbox,
                              let updated = all.flatMap(\.mailboxes).first(where: { $0.id == current.id }) {
                        mailbox = updated
                    }
                }
            } catch {}
        }
        .onReceive(delegate.$openEmail) { id in
            guard let id, let e = try? account.store.email(id) else { return }
            if let mb = try? account.store.db.read({ db in
                try Mailbox.filter(Column("id") == e.mailboxIds.first ?? "").fetchOne(db)
            }) { mailbox = mb }
            if sizeClass == .regular {
                email = e
            } else {
                path = [e]
            }
            delegate.openEmail = nil
        }
    }

    private var iPhoneGmailShell: some View {
        ZStack(alignment: .leading) {
            NavigationStack(path: $path) {
                Group {
                    if let mailbox {
                        GmailMessageList(
                            account: account,
                            mailbox: mailbox,
                            groups: groups,
                            searchText: $searchText,
                            onOpenDrawer: { withAnimation(.spring(response: 0.28, dampingFraction: 0.88)) { drawerOpen = true } },
                            onOpenAccount: { accountSheet = true },
                            onOpenMessage: { path.append($0) }
                        )
                    } else {
                        VStack(spacing: 12) {
                            if model.syncing {
                                ProgressView("Getting your mail…")
                            } else {
                                ContentUnavailableView("Choose a mailbox", systemImage: "tray")
                            }
                        }
                        .frame(maxWidth: .infinity, maxHeight: .infinity)
                        .background(GmailPalette.canvas)
                    }
                }
                .navigationDestination(for: Email.self) { e in
                    MessageView(account: account, email: e, folderName: mailbox.map(MailboxStyle.name))
                }
            }

            if drawerOpen {
                Color.black.opacity(0.38)
                    .ignoresSafeArea()
                    .onTapGesture {
                        withAnimation(.spring(response: 0.25, dampingFraction: 0.9)) { drawerOpen = false }
                    }
                    .transition(.opacity)
                    .zIndex(1)

                GmailDrawer(
                    account: account,
                    groups: groups,
                    selection: mailbox,
                    onSelect: { mb in
                        mailbox = mb
                        path = []
                        searchText = ""
                        withAnimation(.spring(response: 0.25, dampingFraction: 0.9)) { drawerOpen = false }
                    },
                    onOpenSettings: {
                        withAnimation(.spring(response: 0.25, dampingFraction: 0.9)) { drawerOpen = false }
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
                        withAnimation(.spring(response: 0.28, dampingFraction: 0.88)) { drawerOpen = true }
                    } else if drawerOpen && value.translation.width < -50 {
                        withAnimation(.spring(response: 0.25, dampingFraction: 0.9)) { drawerOpen = false }
                    }
                }
        )
    }

    private var iPadShell: some View {
        NavigationSplitView {
            GmailDrawer(
                account: account,
                groups: groups,
                selection: mailbox,
                onSelect: { mb in
                    mailbox = mb
                    email = nil
                },
                onOpenSettings: { settings = true }
            )
            .navigationBarHidden(true)
        } content: {
            if let mailbox {
                GmailMessageList(
                    account: account,
                    mailbox: mailbox,
                    groups: groups,
                    searchText: $searchText,
                    showMenuButton: false,
                    onOpenDrawer: {},
                    onOpenAccount: { accountSheet = true },
                    onOpenMessage: { email = $0 }
                )
            } else {
                ContentUnavailableView("Choose a mailbox", systemImage: "tray")
            }
        } detail: {
            if let email {
                MessageView(account: account, email: email, folderName: mailbox.map(MailboxStyle.name))
            } else {
                ContentUnavailableView("No message selected", systemImage: "envelope")
            }
        }
    }
}

// MARK: - Gmail Navigation Drawer

struct GmailDrawer: View {
    let account: Account
    let groups: [MailboxGroup]
    let selection: Mailbox?
    let onSelect: (Mailbox) -> Void
    let onOpenSettings: () -> Void

    var body: some View {
        VStack(alignment: .leading, spacing: 0) {
            HStack(spacing: 10) {
                Image(systemName: "sailboat.fill")
                    .font(.system(size: 16, weight: .semibold))
                    .foregroundStyle(.white)
                    .frame(width: 30, height: 30)
                    .background(GmailPalette.sailBlue, in: RoundedRectangle(cornerRadius: 8, style: .continuous))
                Text("Mailsail")
                    .font(.title3.weight(.bold))
                    .foregroundStyle(.primary)
                Spacer()
            }
            .padding(.horizontal, 20)
            .padding(.top, 14)
            .padding(.bottom, 14)

            Divider()

            ScrollView {
                LazyVStack(alignment: .leading, spacing: 2) {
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
                            let active = selection?.id == m.id
                            Button {
                                onSelect(m)
                            } label: {
                                HStack(spacing: 14) {
                                    Image(systemName: active ? Self.filledIcon(m.role) : MailboxStyle.icon(m.role))
                                        .font(.system(size: 16, weight: active ? .semibold : .regular))
                                        .frame(width: 22)
                                    Text(MailboxStyle.name(m))
                                        .font(.subheadline.weight(active ? .semibold : .medium))
                                        .lineLimit(1)
                                    Spacer()
                                    if m.unreadEmails > 0 {
                                        Text(m.unreadEmails, format: .number)
                                            .font(.caption.weight(active ? .bold : .medium))
                                            .monospacedDigit()
                                    }
                                }
                                .foregroundStyle(active ? GmailPalette.drawerActiveInk : Color.primary)
                                .padding(.horizontal, 18)
                                .padding(.vertical, 11)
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
                        }
                    }

                    Divider().padding(.vertical, 10)

                    Button {
                        onOpenSettings()
                    } label: {
                        HStack(spacing: 14) {
                            Image(systemName: "gearshape")
                                .font(.system(size: 16))
                                .frame(width: 22)
                            Text("Settings")
                                .font(.subheadline.weight(.medium))
                            Spacer()
                        }
                        .foregroundStyle(.primary)
                        .padding(.horizontal, 18)
                        .padding(.vertical, 11)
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
        .background(GmailPalette.drawerBg.ignoresSafeArea())
        .shadow(color: .black.opacity(0.16), radius: 18, x: 4, y: 0)
    }

    private static func filledIcon(_ role: String?) -> String {
        switch role {
        case "inbox": "tray.fill"
        case "drafts": "doc.fill"
        case "sent": "paperplane.fill"
        case "archive": "archivebox.fill"
        case "junk": "xmark.bin.fill"
        case "trash": "trash.fill"
        default: "folder.fill"
        }
    }
}

// MARK: - Gmail Account Switcher Sheet

struct AccountSwitcherSheet: View {
    let account: Account
    let groups: [MailboxGroup]
    let activeAccountId: String?
    let onSelectAccount: (MailboxGroup) -> Void
    let onOpenSettings: () -> Void

    var body: some View {
        let activeGroup = groups.first(where: { $0.accountId == activeAccountId }) ?? groups.first
        let otherGroups = groups.filter { $0.accountId != activeGroup?.accountId }
        let activeEmail = activeGroup?.name.isEmpty == false ? activeGroup!.name : account.user.email
        let activeName = (account.user.displayName?.isEmpty == false ? account.user.displayName! : activeEmail)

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
                            .foregroundStyle(GmailPalette.sailBlue)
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
                                        Text(group.name)
                                            .font(.subheadline.weight(.medium))
                                            .foregroundStyle(.primary)
                                            .lineLimit(1)
                                        Spacer()
                                        if unread > 0 {
                                            Text(unread, format: .number)
                                                .font(.caption.weight(.semibold))
                                                .padding(.horizontal, 8)
                                                .padding(.vertical, 2)
                                                .background(GmailPalette.drawerActive, in: Capsule())
                                                .foregroundStyle(GmailPalette.drawerActiveInk)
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
                .background(GmailPalette.subtleCard, in: RoundedRectangle(cornerRadius: 22, style: .continuous))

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
                    .background(GmailPalette.subtleCard, in: RoundedRectangle(cornerRadius: 18, style: .continuous))
                    .contentShape(Rectangle())
                }
                .buttonStyle(.plain)

                Text(account.server.host() ?? account.server.absoluteString)
                    .font(.caption)
                    .foregroundStyle(.secondary)
                    .padding(.top, 4)
            }
            .padding(20)
        }
        .background(GmailPalette.canvas.ignoresSafeArea())
    }
}

// MARK: - Gmail Message List

struct GmailMessageList: View {
    let account: Account
    let mailbox: Mailbox
    let groups: [MailboxGroup]
    @Binding var searchText: String
    var showMenuButton: Bool = true
    let onOpenDrawer: () -> Void
    let onOpenAccount: () -> Void
    let onOpenMessage: (Email) -> Void

    @Environment(AccountModel.self) var model
    @State var emails: [Email] = []
    @State var limit = 200
    @State var composing = false

    private var filteredEmails: [Email] {
        let q = searchText.trimmingCharacters(in: .whitespacesAndNewlines).lowercased()
        guard !q.isEmpty else { return emails }
        return emails.filter { e in
            (e.fromName?.lowercased().contains(q) ?? false)
                || (e.fromEmail?.lowercased().contains(q) ?? false)
                || e.subject.lowercased().contains(q)
                || e.preview.lowercased().contains(q)
        }
    }

    private var activeGroupName: String {
        groups.first(where: { $0.accountId == mailbox.accountId })?.name ?? account.user.email
    }

    var body: some View {
        ZStack(alignment: .bottomTrailing) {
            VStack(spacing: 0) {
                searchBar
                    .padding(.horizontal, 14)
                    .padding(.top, 8)
                    .padding(.bottom, 8)

                List {
                    Section {
                        ForEach(filteredEmails) { e in
                            row(e)
                                .listRowInsets(EdgeInsets(top: 0, leading: 16, bottom: 0, trailing: 16))
                                .listRowSeparator(.hidden)
                                .listRowBackground(GmailPalette.canvas)
                        }
                    } header: {
                        HStack {
                            Text(MailboxStyle.name(mailbox).uppercased())
                                .font(.caption.weight(.semibold))
                                .tracking(0.6)
                                .foregroundStyle(.secondary)
                            if mailbox.unreadEmails > 0 {
                                Text("\(mailbox.unreadEmails)")
                                    .font(.caption2.weight(.semibold))
                                    .foregroundStyle(GmailPalette.drawerActiveInk)
                                    .padding(.horizontal, 7)
                                    .padding(.vertical, 2)
                                    .background(GmailPalette.drawerActive, in: Capsule())
                            }
                            Spacer()
                        }
                        .textCase(nil)
                        .padding(.top, 2)
                        .padding(.bottom, 4)
                    }
                }
                .listStyle(.plain)
                .scrollContentBackground(.hidden)
                .background(GmailPalette.canvas)
                .refreshable { await model.refresh() }
                .overlay {
                    if filteredEmails.isEmpty {
                        if model.syncing && emails.isEmpty {
                            ProgressView()
                        } else {
                            ContentUnavailableView(
                                searchText.isEmpty ? "No mail" : "No matches",
                                systemImage: searchText.isEmpty ? "tray" : "magnifyingglass"
                            )
                        }
                    }
                }
                .safeAreaInset(edge: .bottom) {
                    VStack(spacing: 0) {
                        Spacer().frame(height: 68)
                        StatusBar()
                    }
                }
            }
            .background(GmailPalette.canvas.ignoresSafeArea())

            // Gmail-style floating Compose pill FAB
            Button {
                UIImpactFeedbackGenerator(style: .light).impactOccurred()
                composing = true
            } label: {
                HStack(spacing: 10) {
                    Image(systemName: "pencil")
                        .font(.system(size: 16, weight: .semibold))
                    Text("Compose")
                        .font(.subheadline.weight(.semibold))
                }
                .foregroundStyle(GmailPalette.fabInk)
                .padding(.horizontal, 20)
                .padding(.vertical, 15)
                .background(GmailPalette.fabBg, in: RoundedRectangle(cornerRadius: 18, style: .continuous))
                .shadow(color: .black.opacity(0.18), radius: 10, x: 0, y: 4)
            }
            .padding(.trailing, 18)
            .padding(.bottom, 22)
            .accessibilityIdentifier("compose")
        }
        .toolbar(.hidden, for: .navigationBar)
        .sheet(isPresented: $composing) {
            ComposeView(account: account, accountId: mailbox.accountId)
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

    private var searchBar: some View {
        HStack(spacing: 10) {
            if showMenuButton {
                Button(action: onOpenDrawer) {
                    Image(systemName: "line.3.horizontal")
                        .font(.system(size: 18, weight: .medium))
                        .foregroundStyle(.primary)
                        .frame(width: 34, height: 34)
                }
                .accessibilityLabel("Mailboxes")
                .accessibilityIdentifier("menu")
            }

            TextField("Search in mail", text: $searchText)
                .font(.subheadline)
                .textInputAutocapitalization(.never)
                .autocorrectionDisabled()
                .submitLabel(.search)

            if !searchText.isEmpty {
                Button {
                    searchText = ""
                } label: {
                    Image(systemName: "xmark.circle.fill")
                        .foregroundStyle(.secondary)
                }
            }

            Button(action: onOpenAccount) {
                SenderAvatar(
                    name: account.user.displayName ?? activeGroupName,
                    email: activeGroupName,
                    size: 32
                )
            }
            .accessibilityLabel("Account")
            .accessibilityIdentifier("accountAvatar")
        }
        .padding(.horizontal, 12)
        .frame(height: 48)
        .background(GmailPalette.searchPill, in: Capsule())
    }

    private func row(_ e: Email) -> some View {
        Button {
            onOpenMessage(e)
        } label: {
            GmailMessageRow(email: e) {
                UIImpactFeedbackGenerator(style: .light).impactOccurred()
                Task { await act { try await account.sync.setFlagged(e, !e.isFlagged) } }
            }
        }
        .buttonStyle(.plain)
        .accessibilityIdentifier("message")
        .swipeActions(edge: .leading, allowsFullSwipe: true) {
            Button {
                Task { await act { try await account.sync.setUnread(e, !e.isUnread) } }
            } label: {
                Label(e.isUnread ? "Read" : "Unread", systemImage: e.isUnread ? "envelope.open" : "envelope.badge")
            }
            .tint(GmailPalette.sailBlue)
        }
        .swipeActions(edge: .trailing, allowsFullSwipe: true) {
            Button(role: .destructive) {
                Task { await act { try await account.sync.trash(e) } }
            } label: {
                Label("Trash", systemImage: "trash")
            }
            Button {
                Task { await act { try await account.sync.setFlagged(e, !e.isFlagged) } }
            } label: {
                Label(e.isFlagged ? "Unflag" : "Flag", systemImage: e.isFlagged ? "star.slash" : "star.fill")
            }
            .tint(.orange)
        }
        .onAppear {
            if e.id == emails.last?.id, emails.count >= limit { limit += 200 }
        }
    }

    func act(_ f: () async throws -> Void) async {
        do { try await f() } catch { model.handle(error) }
    }
}

struct GmailMessageRow: View {
    let email: Email
    let onToggleStar: () -> Void

    var body: some View {
        HStack(alignment: .top, spacing: 14) {
            SenderAvatar(
                name: email.fromName ?? "",
                email: email.fromEmail ?? email.from?.display ?? "",
                size: 40
            )
            .padding(.top, 2)

            VStack(alignment: .leading, spacing: 3) {
                HStack(alignment: .firstTextBaseline, spacing: 6) {
                    Text(email.from?.display ?? String(localized: "(no sender)"))
                        .font(.system(size: 15.5, weight: email.isUnread ? .bold : .regular))
                        .foregroundStyle(.primary)
                        .lineLimit(1)
                    Spacer(minLength: 4)
                    if email.hasAttachment {
                        Image(systemName: "paperclip")
                            .font(.caption)
                            .foregroundStyle(.secondary)
                    }
                    Text(email.receivedAt, format: MessageRow.dateStyle(email.receivedAt))
                        .font(.caption.weight(email.isUnread ? .bold : .regular))
                        .foregroundStyle(email.isUnread ? .primary : .secondary)
                }

                HStack(alignment: .bottom, spacing: 8) {
                    VStack(alignment: .leading, spacing: 2) {
                        Text(email.subject.isEmpty ? String(localized: "(no subject)") : email.subject)
                            .font(.system(size: 14, weight: email.isUnread ? .semibold : .regular))
                            .foregroundStyle(email.isUnread ? .primary : .secondary)
                            .lineLimit(1)
                        Text(email.preview)
                            .font(.system(size: 13.5))
                            .foregroundStyle(.secondary)
                            .lineLimit(1)
                    }
                    Spacer(minLength: 0)
                    Button(action: onToggleStar) {
                        Image(systemName: email.isFlagged ? "star.fill" : "star")
                            .font(.system(size: 16))
                            .foregroundStyle(email.isFlagged ? GmailPalette.starGold : Color.secondary.opacity(0.6))
                            .frame(width: 28, height: 28, alignment: .trailing)
                    }
                    .buttonStyle(.plain)
                    .accessibilityLabel(email.isFlagged ? "Unflag" : "Flag")
                }
            }
        }
        .padding(.vertical, 11)
        .contentShape(Rectangle())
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
    @State var replying = false
    @State var showDetails = false

    var body: some View {
        let e = current ?? email
        ScrollView {
            VStack(alignment: .leading, spacing: 18) {
                // Subject + folder pill + star
                HStack(alignment: .top, spacing: 10) {
                    VStack(alignment: .leading, spacing: 8) {
                        Text(e.subject.isEmpty ? String(localized: "(no subject)") : e.subject)
                            .font(.title2.weight(.semibold))
                            .textSelection(.enabled)
                            .accessibilityIdentifier("subject")
                        if let folderName, !folderName.isEmpty {
                            Text(folderName)
                                .font(.caption2.weight(.semibold))
                                .foregroundStyle(.secondary)
                                .padding(.horizontal, 8)
                                .padding(.vertical, 3)
                                .background(GmailPalette.subtleCard, in: RoundedRectangle(cornerRadius: 6, style: .continuous))
                        }
                    }
                    Spacer(minLength: 8)
                    Button {
                        UIImpactFeedbackGenerator(style: .light).impactOccurred()
                        Task { await act { try await account.sync.setFlagged(e, !e.isFlagged) } }
                    } label: {
                        Image(systemName: e.isFlagged ? "star.fill" : "star")
                            .font(.system(size: 20))
                            .foregroundStyle(e.isFlagged ? GmailPalette.starGold : .secondary)
                            .padding(.top, 4)
                    }
                    .buttonStyle(.plain)
                }

                // Sender header row (Gmail layout)
                HStack(alignment: .center, spacing: 12) {
                    SenderAvatar(name: e.fromName ?? "", email: e.fromEmail ?? "", size: 42)
                    VStack(alignment: .leading, spacing: 2) {
                        HStack(alignment: .firstTextBaseline, spacing: 6) {
                            Text(e.from?.display ?? String(localized: "(no sender)"))
                                .font(.subheadline.weight(.semibold))
                                .lineLimit(1)
                            Text(e.receivedAt, format: MessageRow.dateStyle(e.receivedAt))
                                .font(.caption)
                                .foregroundStyle(.secondary)
                        }
                        Button {
                            withAnimation(.easeInOut(duration: 0.16)) { showDetails.toggle() }
                        } label: {
                            HStack(spacing: 4) {
                                Text(e.to.isEmpty ? String(localized: "to me") : String(localized: "To \(e.to.map(\.display).formatted(.list(type: .and)))"))
                                    .font(.caption)
                                    .foregroundStyle(.secondary)
                                    .lineLimit(1)
                                Image(systemName: showDetails ? "chevron.up" : "chevron.down")
                                    .font(.caption2)
                                    .foregroundStyle(.secondary)
                            }
                        }
                        .buttonStyle(.plain)
                    }
                    Spacer()
                    Button {
                        replying = true
                    } label: {
                        Image(systemName: "arrowshape.turn.up.left")
                            .font(.system(size: 16))
                            .foregroundStyle(.secondary)
                            .frame(width: 34, height: 34)
                    }
                    .buttonStyle(.plain)
                }

                if showDetails {
                    VStack(alignment: .leading, spacing: 6) {
                        if let addr = e.fromEmail {
                            detailRow("From", addr)
                        }
                        if !e.to.isEmpty {
                            detailRow("To", e.to.map(\.email).joined(separator: ", "))
                        }
                        if !e.cc.isEmpty {
                            detailRow("Cc", e.cc.map(\.email).joined(separator: ", "))
                        }
                        detailRow("Date", e.receivedAt.formatted(date: .abbreviated, time: .shortened))
                    }
                    .font(.caption)
                    .padding(12)
                    .frame(maxWidth: .infinity, alignment: .leading)
                    .background(GmailPalette.subtleCard, in: RoundedRectangle(cornerRadius: 12, style: .continuous))
                }

                Divider()

                if let body = MessageText.plain(e) {
                    Text(body)
                        .font(.system(size: 15.5))
                        .lineSpacing(5)
                        .textSelection(.enabled)
                        .accessibilityIdentifier("body")
                } else if model.online {
                    ProgressView().frame(maxWidth: .infinity).padding(.vertical, 28)
                } else {
                    Text(e.preview).foregroundStyle(.secondary)
                    Text("The full message is not stored on this device.")
                        .font(.footnote)
                        .foregroundStyle(.secondary)
                }
            }
            .padding(18)
            .frame(maxWidth: .infinity, alignment: .leading)
        }
        .background(GmailPalette.canvas)
        .navigationBarTitleDisplayMode(.inline)
        .toolbar {
            ToolbarItemGroup(placement: .topBarTrailing) {
                Button {
                    Task {
                        await act { try await account.sync.setUnread(e, true) }
                        dismiss()
                    }
                } label: {
                    Image(systemName: "envelope.badge")
                }
                .accessibilityLabel("Unread")

                Button {
                    Task {
                        await act { try await account.sync.trash(e) }
                        dismiss()
                    }
                } label: {
                    Image(systemName: "trash")
                }
                .accessibilityLabel("Trash")
            }
        }
        .safeAreaInset(edge: .bottom) {
            HStack(spacing: 12) {
                Button {
                    replying = true
                } label: {
                    Label("Reply", systemImage: "arrowshape.turn.up.left")
                        .font(.subheadline.weight(.semibold))
                        .frame(maxWidth: .infinity)
                        .frame(height: 44)
                        .foregroundStyle(.primary)
                        .background(GmailPalette.subtleCard, in: Capsule())
                        .overlay(Capsule().stroke(Color.secondary.opacity(0.25), lineWidth: 1))
                }
                .buttonStyle(.plain)
                .accessibilityIdentifier("reply")
            }
            .padding(.horizontal, 16)
            .padding(.vertical, 10)
            .background(GmailPalette.canvas.shadow(color: .black.opacity(0.06), radius: 6, y: -2))
        }
        .sheet(isPresented: $replying) {
            ComposeView(account: account, accountId: e.accountId, replyTo: e)
        }
        .task(id: email.id) {
            if email.isUnread { await act { try await account.sync.setUnread(email, false) } }
            if MessageText.plain(email) == nil { try? await account.sync.fetchBodies(account: email.accountId) }
            do {
                for try await fresh in ValueObservation.tracking({ try Email.fetchOne($0, key: email.id) }).values(in: account.store.db) {
                    current = fresh
                }
            } catch {}
        }
    }

    private func detailRow(_ label: String, _ value: String) -> some View {
        HStack(alignment: .top, spacing: 8) {
            Text(label).foregroundStyle(.secondary).frame(width: 44, alignment: .leading)
            Text(value).foregroundStyle(.primary).textSelection(.enabled)
        }
    }

    func act(_ f: () async throws -> Void) async {
        do { try await f() } catch { model.handle(error) }
    }
}

// MARK: - Gmail Clean Compose View

struct ComposeView: View {
    let account: Account
    let accountId: String
    var replyTo: Email?
    @Environment(AccountModel.self) var model
    @Environment(\.dismiss) var dismiss
    @State var to = ""
    @State var cc = ""
    @State var showCc = false
    @State var subject = ""
    @State var text = ""
    @State var error: String?
    @State var sending = false
    @FocusState var focusTo: Bool

    var body: some View {
        NavigationStack {
            VStack(spacing: 0) {
                HStack(spacing: 12) {
                    Text("From").font(.subheadline).foregroundStyle(.secondary).frame(width: 58, alignment: .leading)
                    Text(account.user.email).font(.subheadline).foregroundStyle(.primary).lineLimit(1)
                    Spacer()
                }
                .padding(.horizontal, 16)
                .padding(.vertical, 12)
                Divider()

                HStack(spacing: 12) {
                    Text("To").font(.subheadline).foregroundStyle(.secondary).frame(width: 58, alignment: .leading)
                    TextField("", text: $to)
                        .font(.subheadline)
                        .keyboardType(.emailAddress)
                        .textInputAutocapitalization(.never)
                        .autocorrectionDisabled()
                        .focused($focusTo)
                        .accessibilityIdentifier("to")
                    Button {
                        withAnimation(.easeInOut(duration: 0.15)) { showCc.toggle() }
                    } label: {
                        Image(systemName: showCc ? "chevron.up" : "chevron.down")
                            .font(.caption.weight(.semibold))
                            .foregroundStyle(.secondary)
                            .frame(width: 28, height: 28)
                    }
                    .buttonStyle(.plain)
                }
                .padding(.horizontal, 16)
                .padding(.vertical, 10)
                Divider()

                if showCc {
                    HStack(spacing: 12) {
                        Text("Cc").font(.subheadline).foregroundStyle(.secondary).frame(width: 58, alignment: .leading)
                        TextField("", text: $cc)
                            .font(.subheadline)
                            .keyboardType(.emailAddress)
                            .textInputAutocapitalization(.never)
                            .autocorrectionDisabled()
                    }
                    .padding(.horizontal, 16)
                    .padding(.vertical, 10)
                    Divider()
                }

                TextField("Subject", text: $subject)
                    .font(.subheadline)
                    .padding(.horizontal, 16)
                    .padding(.vertical, 12)
                    .accessibilityIdentifier("subjectField")
                Divider()

                if let error {
                    Text(error)
                        .font(.footnote)
                        .foregroundStyle(.red)
                        .frame(maxWidth: .infinity, alignment: .leading)
                        .padding(.horizontal, 16)
                        .padding(.top, 10)
                }

                ZStack(alignment: .topLeading) {
                    if text.isEmpty {
                        Text("Compose email")
                            .font(.body)
                            .foregroundStyle(.tertiary)
                            .padding(.horizontal, 16)
                            .padding(.top, 14)
                            .allowsHitTesting(false)
                    }
                    TextEditor(text: $text)
                        .font(.body)
                        .scrollContentBackground(.hidden)
                        .padding(.horizontal, 12)
                        .padding(.top, 6)
                        .accessibilityIdentifier("bodyField")
                }
                .frame(maxWidth: .infinity, maxHeight: .infinity)
            }
            .background(GmailPalette.canvas)
            .navigationTitle(replyTo == nil ? String(localized: "Compose") : String(localized: "Reply"))
            .navigationBarTitleDisplayMode(.inline)
            .toolbar {
                ToolbarItem(placement: .cancellationAction) {
                    Button { dismiss() } label: { Image(systemName: "xmark") }
                        .accessibilityLabel("Cancel")
                }
                ToolbarItem(placement: .confirmationAction) {
                    Button {
                        Task { await send() }
                    } label: {
                        if sending {
                            ProgressView()
                        } else {
                            Image(systemName: "paperplane.fill")
                        }
                    }
                    .disabled(sending || MessageText.addresses(to).isEmpty)
                    .accessibilityLabel("Send")
                    .accessibilityIdentifier("send")
                }
            }
            .onAppear {
                guard let r = replyTo, to.isEmpty else {
                    focusTo = true
                    return
                }
                to = r.fromEmail ?? ""
                subject = MessageText.replySubject(r.subject)
            }
        }
    }

    func send() async {
        sending = true
        defer { sending = false }
        do {
            try await model.send(account: accountId, to: MessageText.addresses(to), cc: MessageText.addresses(cc), subject: subject, body: text,
                                 inReplyTo: nil)
            dismiss()
        } catch {
            self.error = error.localizedDescription
        }
    }
}
