import MailsailKit
import SwiftUI
import UserNotifications

@main
struct MailsailApp: App {
    @UIApplicationDelegateAdaptor(AppDelegate.self) var delegate
    @Environment(\.scenePhase) var phase

    var body: some Scene {
        WindowGroup {
            RootView()
                .environment(delegate.model)
                .environment(delegate.lock)
                .environment(delegate.splash)
                .environmentObject(delegate)
                .onOpenURL { url in
                    guard let link = PairingLink(url) else { return }
                    delegate.addingAccount = false
                    delegate.pendingPairing = link
                }
        }
        .onChange(of: phase) { _, now in
            switch now {
            case .background: delegate.lock.lock()
            case .active:
                delegate.model.reshowUnreadBadge()
                if delegate.model.account != nil { Task { await delegate.model.refreshAll() } }
            default: break
            }
        }
    }
}

@MainActor
final class AppDelegate: NSObject, UIApplicationDelegate, @preconcurrency UNUserNotificationCenterDelegate {
    let model: AccountModel
    let lock: AppLock
    /// The brand screen over the first sync of a fresh install or sign-in.
    let splash = FirstOpenSplash()
    /// A sign-in link opened from the web app's QR code, waiting for the
    /// user to confirm it.
    @Published var pendingPairing: PairingLink?
    /// Presents the "Add another account" sign-in sheet over the mail.
    @Published var addingAccount = false

    static var keychain: Keychain {
        Keychain(accessGroup: Bundle.main.object(forInfoDictionaryKey: "MailsailKeychainGroup") as? String)
    }

    override init() {
        let args = ProcessInfo.processInfo.arguments
        let dir = URL.applicationSupportDirectory.appending(path: "Mailsail")
        // UI tests start from nothing.
        if args.contains("-resetForUITests") {
            Self.keychain.wipe()
            try? FileManager.default.removeItem(at: dir)
            UserDefaults.standard.removePersistentDomain(forName: Bundle.main.bundleIdentifier!)
        }
        #if DEBUG
        // Push tests seal payloads to a key they know.
        if let raw = ProcessInfo.processInfo.environment["MAILSAIL_TEST_PUSH_KEY"].flatMap({ Data(base64Encoded: $0) }) {
            try? Self.keychain.set(raw, for: Keys.pushKey)
        }
        #endif
        let name = ProcessInfo.processInfo.environment["MAILSAIL_DEVICE_NAME"] ?? UIDevice.current.name
        model = AccountModel(device: DeviceInput(name: name, platform: "ios", model: Self.modelName(),
                                                 appVersion: Bundle.main.object(forInfoDictionaryKey: "CFBundleShortVersionString") as? String ?? "?"),
                             keychain: Self.keychain, directory: dir)
        lock = AppLock()
        super.init()
        // A signed-in account with nothing stored yet (first launch after installing).
        splash.armIfEmpty(model.account)
        try? FileManager.default.createDirectory(at: dir, withIntermediateDirectories: true)
        // Mail stays encrypted on disk until the phone is first unlocked.
        try? (dir as NSURL).setResourceValue(URLFileProtection.completeUntilFirstUserAuthentication, forKey: .fileProtectionKey)
    }

    static func modelName() -> String {
        var info = utsname()
        uname(&info)
        let id = withUnsafeBytes(of: &info.machine) { String(decoding: $0.prefix(while: { $0 != 0 }), as: UTF8.self) }
        return ProcessInfo.processInfo.environment["SIMULATOR_MODEL_IDENTIFIER"] ?? id
    }

    func application(_ application: UIApplication, didFinishLaunchingWithOptions _: [UIApplication.LaunchOptionsKey: Any]? = nil) -> Bool {
        UNUserNotificationCenter.current().delegate = self
        #if DEBUG
        if ProcessInfo.processInfo.environment["MAILSAIL_TEST_PUSH_KEY"] != nil { Task { await enablePush() } }
        #endif
        // Registers again on every launch, without asking: a registration that
        // failed at sign-in (say, the server had no push relay yet) is retried,
        // and a changed device token reaches the server.
        Task { await renewPush() }
        // The icon's count: unread mail in every account's inbox.
        model.keepUnreadBadge { n in
            Task { try? await UNUserNotificationCenter.current().setBadgeCount(n) }
        }
        return true
    }

    /// Re-registers for pushes when someone is signed in and notifications are allowed.
    func renewPush() async {
        guard model.account != nil else { return }
        let status = await UNUserNotificationCenter.current().notificationSettings().authorizationStatus
        guard status == .authorized || status == .provisional || status == .ephemeral else { return }
        UIApplication.shared.registerForRemoteNotifications()
    }

    /// Asks for notifications after sign-in, then registers with APNs.
    func enablePush() async {
        let granted = (try? await UNUserNotificationCenter.current().requestAuthorization(options: [.alert, .sound, .badge])) ?? false
        if granted { UIApplication.shared.registerForRemoteNotifications() }
    }

    func application(_: UIApplication, didRegisterForRemoteNotificationsWithDeviceToken token: Data) {
        #if DEBUG
        let environment = "sandbox"
        #else
        let environment = "production"
        #endif
        Task { await model.registerPush(app: "ios", token: token, environment: environment) }
    }

    func application(_: UIApplication, didFailToRegisterForRemoteNotificationsWithError error: Error) {}

    // New mail while the app is open: show it and sync.
    func userNotificationCenter(_: UNUserNotificationCenter, willPresent _: UNNotification) async -> UNNotificationPresentationOptions {
        // The push does not say which account it is for.
        Task {
            await model.refreshAll()
            model.reshowUnreadBadge()
        }
        return [.banner, .sound, .list]
    }

    func userNotificationCenter(_: UNUserNotificationCenter, didReceive response: UNNotificationResponse) async {
        let info = response.notification.request.content.userInfo
        guard let id = info["emailId"] as? String else {
            await model.refreshAll()
            return
        }
        // Switch to the account the mail is for (syncing it first when the
        // mail is not here yet); that account's view then opens it.
        Task {
            await model.prepareToOpen(email: id, mailbox: info["accountId"] as? String)
            openEmail = id
            await model.refreshAll()
        }
    }

    /// An email to open, from a tapped notification.
    @Published var openEmail: String?
}

extension AppDelegate: ObservableObject {}
