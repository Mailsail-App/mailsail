import Combine
import Sparkle
import SwiftUI

/// Updates through Sparkle, from https://mailsail.app/appcast.xml, for the
/// Developer ID build downloaded from mailsail.app. Debug builds (and the UI
/// tests that run them) never check.
@MainActor
final class Updates: ObservableObject {
    private let controller: SPUStandardUpdaterController
    @Published private(set) var canCheck = false
    @Published var automatic: Bool {
        didSet { controller.updater.automaticallyChecksForUpdates = automatic }
    }

    init() {
        #if DEBUG
        let start = false
        #else
        let start = true
        #endif
        controller = SPUStandardUpdaterController(startingUpdater: start, updaterDelegate: nil, userDriverDelegate: nil)
        automatic = controller.updater.automaticallyChecksForUpdates
        controller.updater.publisher(for: \.canCheckForUpdates).assign(to: &$canCheck)
    }

    func check() { controller.checkForUpdates(nil) }

    /// "1.2.3 (45)".
    static var version: String {
        let info = Bundle.main.infoDictionary ?? [:]
        let short = info["CFBundleShortVersionString"] as? String ?? "?"
        let build = info["CFBundleVersion"] as? String ?? "?"
        return "\(short) (\(build))"
    }
}

/// Mailsail → Check for Updates…, in MailCommands.
struct CheckForUpdatesButton: View {
    @ObservedObject var updates: Updates

    var body: some View {
        Button("Check for Updates…") { updates.check() }
            .disabled(!updates.canCheck)
    }
}

/// The Updates card in Settings.
struct UpdatesCard<Background: View>: View {
    @EnvironmentObject var updates: Updates
    let background: Background

    var body: some View {
        VStack(alignment: .leading, spacing: 8) {
            Toggle("Check for updates automatically", isOn: $updates.automatic)
                .toggleStyle(.switch)
                .font(.system(size: 13.5, weight: .medium))
                .foregroundStyle(GmailPalette.ink)
            HStack {
                Text("Version \(Updates.version)")
                    .font(.system(size: 12))
                    .foregroundStyle(GmailPalette.secondaryText)
                Spacer()
                Button("Check Now") { updates.check() }
                    .disabled(!updates.canCheck)
            }
        }
        .padding(16)
        .frame(maxWidth: .infinity, alignment: .leading)
        .background(background)
    }
}
