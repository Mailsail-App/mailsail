import AppKit
import MailsailKit
import SwiftUI
import UserNotifications

@main
struct MailsailApp: App {
    @NSApplicationDelegateAdaptor(AppDelegate.self) var delegate

    var body: some Scene {
        Window("Mailsail", id: "main") {
            RootView()
                .environment(delegate.model)
                .environment(delegate.lock)
                .environmentObject(delegate)
                .frame(minWidth: 960, minHeight: 580)
        }
        .defaultSize(width: 1240, height: 780)
        .windowStyle(.hiddenTitleBar)
        .commands { MailCommands(delegate: delegate) }

        // One window per message being written.
        WindowGroup("New Message", id: "compose", for: Draft.self) { $draft in
            if let draft {
                ComposeWindow(draft: draft)
                    .environment(delegate.model)
                    .environment(delegate.lock)
            }
        }
        .defaultSize(width: 640, height: 520)
        // Sign-in links go to the main window, never to a new compose window.
        .handlesExternalEvents(matching: [])

        Window("Calendar", id: "calendar") {
            CalendarWindow()
                .environmentObject(delegate)
                .environment(delegate.model)
                .environment(delegate.lock)
                .frame(minWidth: 620, minHeight: 520)
        }
        .defaultSize(width: 960, height: 720)
        // Opened from the main window only, not at launch or by links.
        .defaultLaunchBehavior(.suppressed)
        .handlesExternalEvents(matching: [])
        .commandsRemoved()

        Settings {
            SettingsView()
                .environment(delegate.model)
                .environment(delegate.lock)
                .environmentObject(delegate)
                .environmentObject(delegate.updates)
        }
    }
}

/// The active account's calendar.
private struct CalendarWindow: View {
    @Environment(AccountModel.self) private var model
    @Environment(AppLock.self) private var lock
    @EnvironmentObject private var delegate: AppDelegate

    var body: some View {
        if let account = model.account {
            if lock.locked {
                LockView()
            } else {
                // Another account starts over with its own calendars.
                CalendarView(account: account, link: $delegate.calendarLink)
                    .id(ObjectIdentifier(account))
                    .tint(GmailPalette.accent)
                    .background(GmailPalette.surface)
            }
        } else {
            ContentUnavailableView("Calendar", systemImage: "calendar")
        }
    }
}

/// A message to write: new, or a reply to a stored email.
struct Draft: Codable, Hashable {
    var id = UUID()
    var accountId: String
    var loginAccountId: String?
    var replyTo: String?
    /// With `replyTo`: copy everyone else the message went to. Optional so
    /// drafts saved by an earlier version still open.
    var replyAll: Bool?
    /// A stored email to forward.
    var forward: String?
    /// A mailto: link clicked in a message.
    var mailto: URL?
    /// A draft to go on writing: the id of its row in Drafts.
    var draftEmail: String?

    /// Equal each time for the same draft, so its window comes forward
    /// instead of opening twice.
    static func editing(_ row: String, accountId: String, loginAccountId: String) -> Draft {
        Draft(id: UUID(uuidString: "00000000-0000-0000-0000-000000000000")!, accountId: accountId, loginAccountId: loginAccountId, draftEmail: row)
    }
}

@MainActor
final class AppDelegate: NSObject, NSApplicationDelegate, ObservableObject, @preconcurrency UNUserNotificationCenterDelegate {
    let model: AccountModel
    let lock: AppLock
    let updates = Updates()
    let reminders: EventReminders
    /// An event to open, from a clicked reminder.
    @Published var calendarLink: CalendarLink?
    /// A sign-in link opened from the web app, waiting for the user to
    /// confirm it.
    @Published var pendingPairing: PairingLink?
    /// An email to open, from a clicked notification.
    @Published var openEmail: String?
    /// The same mail while it is downloaded.
    @Published var opening: OpeningMail?
    /// Presents the "Add another account" sheet in the main window.
    @Published var addingAccount = false

    static let keychainGroup = Bundle.main.object(forInfoDictionaryKey: "MailsailKeychainGroup") as? String

    /// The Keychain, shared with the notification extension. Builds signed
    /// ad hoc (no team, as in local tests) cannot use it, so in debug builds
    /// their secrets live in memory for the run.
    static func secrets() -> any SecretStore {
        let keychain = Keychain(accessGroup: keychainGroup)
        #if DEBUG
        if ProcessInfo.processInfo.arguments.contains("-inMemorySecrets") { return MemorySecrets() }
        do {
            try keychain.set(Data([1]), for: "probe")
            keychain.remove("probe")
        } catch {
            NSLog("Mailsail: the Keychain is not available to this build; secrets are kept in memory")
            return MemorySecrets()
        }
        #endif
        return keychain
    }

    override init() {
        let args = ProcessInfo.processInfo.arguments
        let dir = URL.applicationSupportDirectory.appending(path: "Mailsail")
        let secrets = Self.secrets()
        // UI tests start from nothing.
        if args.contains("-resetForUITests") {
            secrets.wipe()
            try? FileManager.default.removeItem(at: dir)
            UserDefaults.standard.removePersistentDomain(forName: Bundle.main.bundleIdentifier!)
        }
        try? FileManager.default.createDirectory(at: dir, withIntermediateDirectories: true)
        let name = ProcessInfo.processInfo.environment["MAILSAIL_DEVICE_NAME"] ?? Host.current().localizedName ?? "Mac"
        model = AccountModel(device: DeviceInput(name: name, platform: "macos", model: Self.modelName(),
                                                 appVersion: Bundle.main.object(forInfoDictionaryKey: "CFBundleShortVersionString") as? String ?? "?"),
                             keychain: secrets, directory: dir)
        lock = AppLock()
        reminders = EventReminders(model: model)
        super.init()
    }

    static func modelName() -> String {
        var size = 0
        sysctlbyname("hw.model", nil, &size, nil, 0)
        var bytes = [CChar](repeating: 0, count: max(size, 1))
        sysctlbyname("hw.model", &bytes, &size, nil, 0)
        return String(decoding: bytes.prefix { $0 != 0 }.map { UInt8(bitPattern: $0) }, as: UTF8.self)
    }

    func applicationDidFinishLaunching(_: Notification) {
        UNUserNotificationCenter.current().delegate = self
        MailNotifications.register()
        // Attachments opened in the last run.
        OpenedFiles.clear()
        // The Dock icon's count: unread mail in every account's inbox.
        model.keepUnreadBadge { n in
            NSApp.dockTile.badgeLabel = n > 0 ? String(n) : nil
        }
        NotificationCenter.default.addObserver(forName: NSApplication.didBecomeActiveNotification, object: nil, queue: .main) { [weak self] _ in
            MainActor.assumeIsolated { self?.model.reshowUnreadBadge() }
        }
        // Lock when the Mac sleeps, locks its screen or switches users, and
        // when the app is hidden.
        let ws = NSWorkspace.shared.notificationCenter
        for name in [NSWorkspace.screensDidSleepNotification, NSWorkspace.sessionDidResignActiveNotification] {
            ws.addObserver(forName: name, object: nil, queue: .main) { [weak self] _ in
                MainActor.assumeIsolated { self?.lock.lock() }
            }
        }
        DistributedNotificationCenter.default().addObserver(forName: .init("com.apple.screenIsLocked"), object: nil, queue: .main) { [weak self] _ in
            MainActor.assumeIsolated { self?.lock.lock() }
        }
        if model.account != nil { Task { await enablePush() } }
        reminders.start()
        // The app can stay open for days.
        Task { [reminders] in
            while !Task.isCancelled {
                try? await Task.sleep(for: .seconds(1800))
                await reminders.refresh()
            }
        }
    }

    func applicationDidHide(_: Notification) { lock.lock() }

    func applicationDidBecomeActive(_: Notification) {
        if model.account != nil {
            Task { await model.refreshAll() }
            Task { await reminders.refresh() }
        }
    }

    func applicationShouldTerminateAfterLastWindowClosed(_: NSApplication) -> Bool { false }

    /// mailsail://pair links from the web app.
    func application(_: NSApplication, open urls: [URL]) {
        for url in urls {
            if let link = PairingLink(url) { pendingPairing = link }
        }
        NSApp.activate()
    }

    /// Asks for notifications once signed in, then registers with APNs.
    func enablePush() async {
        let granted = (try? await UNUserNotificationCenter.current().requestAuthorization(options: [.alert, .sound, .badge])) ?? false
        if granted { NSApplication.shared.registerForRemoteNotifications() }
    }

    func application(_: NSApplication, didRegisterForRemoteNotificationsWithDeviceToken token: Data) {
        #if DEBUG
        let environment = "sandbox"
        #else
        let environment = "production"
        #endif
        Task { await model.registerPush(app: "macos", token: token, environment: environment) }
    }

    func application(_: NSApplication, didFailToRegisterForRemoteNotificationsWithError _: Error) {}

    // New mail while the app is open: show it and sync.
    func userNotificationCenter(_: UNUserNotificationCenter, willPresent notification: UNNotification) async -> UNNotificationPresentationOptions {
        if EventReminders.isReminder(notification.request.content.userInfo) { return [.banner, .sound, .list] }
        Task {
            await model.refresh()
            model.reshowUnreadBadge()
        }
        return [.banner, .sound, .list]
    }

    func userNotificationCenter(_: UNUserNotificationCenter, didReceive response: UNNotificationResponse) async {
        if MailNotifications.isAction(response) { return await MailNotifications.perform(response, model: model) }
        NSApp.activate()
        let info = response.notification.request.content.userInfo
        if EventReminders.isReminder(info) {
            opening = nil
            calendarLink = reminders.link(for: info)
            return
        }
        guard let id = info["emailId"] as? String else {
            await model.refresh()
            return
        }
        open(OpeningMail(emailId: id, mailbox: info["accountId"] as? String))
    }

    /// Shows the mail of a tapped notification: its screen at once, loading,
    /// then the mail when it is here.
    func open(_ mail: OpeningMail) {
        openEmail = nil
        // Mail already on this device opens without a loading screen.
        opening = model.owner(ofEmail: mail.emailId, mailbox: nil) == nil ? mail : nil
        let waits = opening != nil
        Task {
            let result = await model.prepareToOpen(email: mail.emailId, mailbox: mail.mailbox)
            // Closed, or another notification was tapped meanwhile.
            if waits && opening?.id != mail.id { return }
            if result == .ready {
                openEmail = mail.emailId
            } else {
                opening?.failure = result
            }
            await model.refreshAll()
        }
    }
}

// MARK: Menus

/// What the menus act on: the main window's account, mailbox and message.
struct MailFocus {
    var account: Account
    var accountId: String?
    var email: Email?
}

extension FocusedValues {
    @Entry var mail: MailFocus?
}

struct MailCommands: Commands {
    let delegate: AppDelegate
    @FocusedValue(\.mail) var focus
    @Environment(\.openWindow) var openWindow

    var body: some Commands {
        CommandGroup(after: .appInfo) {
            CheckForUpdatesButton(updates: delegate.updates)
        }
        CommandGroup(replacing: .newItem) {
            Button("New Message") {
                if let focus, let id = focus.accountId {
                    openWindow(id: "compose", value: Draft(accountId: id, loginAccountId: focus.account.id))
                }
            }
            .keyboardShortcut("n")
            .disabled(focus?.accountId == nil)

            Divider()

            Button("Add Account…") {
                delegate.addingAccount = true
            }
            .keyboardShortcut("a", modifiers: [.command, .shift])
            .disabled(delegate.model.accounts.isEmpty)
        }
        CommandGroup(before: .windowList) {
            Button("Calendar") { openWindow(id: "calendar") }
                .keyboardShortcut("k", modifiers: [.command, .shift])
                .disabled(delegate.model.accounts.isEmpty)
        }
        CommandMenu("Message") {
            Button("Get New Mail") { Task { await delegate.model.refreshAll() } }
                .keyboardShortcut("n", modifiers: [.command, .shift])
                .disabled(focus == nil)
            Divider()
            Button("Reply") {
                if let focus, let e = focus.email {
                    openWindow(id: "compose", value: Draft(accountId: e.accountId, loginAccountId: focus.account.id, replyTo: e.id))
                }
            }
            .keyboardShortcut("r")
            .disabled(focus?.email == nil)
            Button("Reply All") {
                if let focus, let e = focus.email {
                    openWindow(id: "compose", value: Draft(accountId: e.accountId, loginAccountId: focus.account.id, replyTo: e.id, replyAll: true))
                }
            }
            .keyboardShortcut("r", modifiers: [.command, .shift])
            .disabled(focus?.email == nil)
            Button("Forward") {
                if let focus, let e = focus.email {
                    openWindow(id: "compose", value: Draft(accountId: e.accountId, loginAccountId: focus.account.id, forward: e.id))
                }
            }
            .keyboardShortcut("f", modifiers: [.command, .shift])
            .disabled(focus?.email == nil)
            Button(focus?.email?.isUnread == true ? "Mark as Read" : "Mark as Unread") {
                act { a, e in try await a.sync.setUnread(e, !e.isUnread) }
            }
            .keyboardShortcut("u", modifiers: [.command, .shift])
            .disabled(focus?.email == nil)
            Button(focus?.email?.isFlagged == true ? "Unflag" : "Flag") {
                act { a, e in try await a.sync.setFlagged(e, !e.isFlagged) }
            }
            .keyboardShortcut("l", modifiers: [.command, .shift])
            .disabled(focus?.email == nil)
            Button("Move to Trash") {
                act { a, e in try await delegate.model.trash(e, in: a) }
            }
            .keyboardShortcut(.delete, modifiers: .command)
            .disabled(focus?.email == nil)
        }
        if delegate.model.accounts.count > 1 {
            CommandMenu("Account") {
                ForEach(delegate.model.accounts) { acct in
                    Button {
                        delegate.model.selectAccount(acct.id)
                    } label: {
                        if acct.id == delegate.model.account?.id {
                            Label(acct.user.email, systemImage: "checkmark")
                        } else {
                            Text(acct.user.email)
                        }
                    }
                }
                Divider()
                Button("Add Account…") {
                    delegate.addingAccount = true
                }
            }
        }
    }

    func act(_ f: @escaping @MainActor (Account, Email) async throws -> Void) {
        guard let focus, let e = focus.email else { return }
        let model = delegate.model
        Task { @MainActor in
            do { try await f(focus.account, e) } catch { model.handle(error) }
        }
    }
}
