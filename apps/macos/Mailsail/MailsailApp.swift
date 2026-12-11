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
                .frame(minWidth: 900, minHeight: 560)
        }
        .defaultSize(width: 1200, height: 760)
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

        Settings {
            SettingsView()
                .environment(delegate.model)
                .environment(delegate.lock)
        }
    }
}

/// A message to write: new, or a reply to a stored email.
struct Draft: Codable, Hashable {
    var id = UUID()
    var accountId: String
    var replyTo: String?
}

@MainActor
final class AppDelegate: NSObject, NSApplicationDelegate, ObservableObject, @preconcurrency UNUserNotificationCenterDelegate {
    let model: AccountModel
    let lock: AppLock
    /// A sign-in link opened from the web app, waiting for the user to
    /// confirm it.
    @Published var pendingPairing: PairingLink?
    /// An email to open, from a clicked notification.
    @Published var openEmail: String?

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
    }

    func applicationDidHide(_: Notification) { lock.lock() }

    func applicationDidBecomeActive(_: Notification) {
        if model.account != nil { Task { await model.refresh() } }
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
    func userNotificationCenter(_: UNUserNotificationCenter, willPresent _: UNNotification) async -> UNNotificationPresentationOptions {
        Task { await model.refresh() }
        return [.banner, .sound, .list]
    }

    func userNotificationCenter(_: UNUserNotificationCenter, didReceive response: UNNotificationResponse) async {
        if let id = response.notification.request.content.userInfo["emailId"] as? String {
            openEmail = id
        }
        NSApp.activate()
        await model.refresh()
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
        CommandGroup(replacing: .newItem) {
            Button("New Message") {
                if let id = focus?.accountId { openWindow(id: "compose", value: Draft(accountId: id)) }
            }
            .keyboardShortcut("n")
            .disabled(focus?.accountId == nil)
        }
        CommandMenu("Message") {
            Button("Get New Mail") { Task { await delegate.model.refresh() } }
                .keyboardShortcut("n", modifiers: [.command, .shift])
                .disabled(focus == nil)
            Divider()
            Button("Reply") {
                if let e = focus?.email { openWindow(id: "compose", value: Draft(accountId: e.accountId, replyTo: e.id)) }
            }
            .keyboardShortcut("r")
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
                act { a, e in try await a.sync.trash(e) }
            }
            .keyboardShortcut(.delete, modifiers: .command)
            .disabled(focus?.email == nil)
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
