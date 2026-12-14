import MailsailKit
import SwiftUI
import UIKit

// MARK: - First-open splash
//
// The full-screen brand screen (mark + sliding bar, like the web app's) shown only while the
// account on screen has no local mail at all: a cold launch before the first sync, or the first
// sync right after signing in from the sign-in screen. Switching to or adding an account never
// shows it; those keep the in-inbox skeleton.

@Observable
@MainActor
final class FirstOpenSplash {
    /// The splash covers the mail the next time (or while) it is on screen.
    private(set) var active = false
    /// When the first sync of an account started, for the "Still getting your mail" timer.
    private var syncStart: (account: String, at: Date)?

    /// Cold launch: the account shown has nothing stored yet.
    func armIfEmpty(_ account: Account?) {
        if let account, !Self.hasLocalMail(account) { active = true }
    }

    /// Signing in from the sign-in screen (a fresh store, so always empty).
    func armForSignIn() { active = true }

    /// The sign-in failed: nothing to cover.
    func disarm() { active = false }

    func began(_ account: Account) {
        if syncStart?.account != account.id { syncStart = (account.id, .now) }
    }

    func finish() { active = false }

    func syncStarted(for account: Account) -> Date? {
        syncStart?.account == account.id ? syncStart?.at : nil
    }

    /// Mail, or a finished first page (an empty inbox), is in the local store.
    static let storedRequest = SQLRequest<Bool>(sql: """
        SELECT EXISTS(SELECT 1 FROM email) OR EXISTS(SELECT 1 FROM syncState WHERE key LIKE 'email:%')
        """)

    static func hasLocalMail(_ account: Account) -> Bool {
        (try? account.store.db.read { try storedRequest.fetchOne($0) }) ?? true
    }
}

extension EnvironmentValues {
    /// The first-open splash is over the mail: the list skips its skeleton hold and announcement.
    @Entry var splashCovering = false
    /// When this account's first sync started, if the splash saw it start.
    @Entry var firstSyncStart: Date? = nil
}

struct FirstOpenSplashView: View {
    let account: Account

    @Environment(FirstOpenSplash.self) private var splash
    @Environment(AccountModel.self) private var model
    @Environment(\.accessibilityReduceMotion) private var reduceMotion
    @Environment(\.colorScheme) private var scheme
    @Environment(\.scenePhase) private var scenePhase

    @State private var shownAt: Date?
    @State private var entered = false
    @State private var leaving = false
    @State private var storedAt: Date?
    /// Bumped when the app comes back to the foreground, to look at the timers again.
    @State private var wake = 0

    static let fadeIn = 0.25
    static let minimum = 0.8
    static let maximum = 4.0
    static let fadeOut = 0.3

    private struct Gate: Hashable {
        var stored: Bool
        var offline: Bool
        var failed: Bool
        var wake: Int
    }

    private enum Exit { case mail, fallback, problem }

    var body: some View {
        ZStack {
            Color("LaunchBackground")
            VStack(spacing: 24) {
                Image("SplashMark")
                    .resizable()
                    .frame(width: 64, height: 64)
                    .shadow(color: Self.brandBlue.opacity(scheme == .dark ? 0.35 : 0.22),
                            radius: scheme == .dark ? 20 : 16, x: 0, y: scheme == .dark ? 8 : 6)
                    .scaleEffect(leaving && !reduceMotion ? 1.04 : 1)
                SplashProgressBar(still: reduceMotion)
            }
            .opacity(entered ? 1 : 0)
            .scaleEffect(entered || reduceMotion ? 1 : 0.96)
        }
        .frame(maxWidth: .infinity, maxHeight: .infinity)
        .ignoresSafeArea()
        .compositingGroup()
        .opacity(leaving ? 0 : 1)
        .accessibilityElement(children: .ignore)
        .accessibilityLabel(Text("Getting your mail…"))
        .accessibilityAddTraits(.updatesFrequently)
        .onAppear {
            shownAt = .now
            splash.began(account)
            withAnimation(.easeOut(duration: Self.fadeIn)) { entered = true }
        }
        .task {
            do {
                let request = FirstOpenSplash.storedRequest
                for try await stored in ValueObservation.tracking({ try request.fetchOne($0) ?? false }).values(in: account.store.db) {
                    if stored, storedAt == nil { storedAt = .now }
                }
            } catch {}
        }
        .task(id: Gate(stored: storedAt != nil, offline: !model.online, failed: model.lastError != nil, wake: wake)) {
            await decide()
        }
        .onChange(of: scenePhase) { _, now in
            if now == .active { wake += 1 }
        }
    }

    /// Waits for the right moment to leave: mail stored (after the minimum), a network or sync
    /// problem (after the minimum), or the maximum (then the inbox skeleton takes over).
    private func decide() async {
        guard let shownAt, !leaving else { return }
        let earliest = shownAt.addingTimeInterval(Self.fadeIn + Self.minimum)
        let exit: Exit
        let at: Date
        if let storedAt {
            // A moment for the inbox underneath to render the stored page.
            exit = .mail
            at = max(earliest, storedAt.addingTimeInterval(0.15))
        } else if !model.online || model.lastError != nil {
            exit = .problem
            at = earliest
        } else {
            exit = .fallback
            at = shownAt.addingTimeInterval(Self.maximum)
        }
        let wait = at.timeIntervalSinceNow
        if wait > 0 {
            try? await Task.sleep(for: .seconds(wait))
            if Task.isCancelled { return }
        }
        await leave(exit)
    }

    private func leave(_ exit: Exit) async {
        guard !leaving else { return }
        withAnimation(.easeOut(duration: Self.fadeOut)) { leaving = true }
        try? await Task.sleep(for: .seconds(Self.fadeOut))
        splash.finish()
        if exit == .mail {
            AccessibilityNotification.Announcement(String(localized: "Mail loaded")).post()
        }
    }

    static let brandBlue = Color(red: 0x25 / 255, green: 0x63 / 255, blue: 0xEB / 255)
}

/// The web splash's progress track: a 42% bar sliding through a 144×4 track (still and full
/// with Reduce Motion).
struct SplashProgressBar: View {
    var still: Bool

    @State private var start = Date.now

    static let trackWidth: CGFloat = 144
    static let height: CGFloat = 4
    static let barWidth = trackWidth * 0.42
    static let period = 1.15
    static let delay = 0.25

    static let track = GmailPalette.dynamic(0xDBE4F3, 0x3C4043)
    static let bar = GmailPalette.dynamic(0x2563EB, 0x3B82F6)

    var body: some View {
        ZStack(alignment: .leading) {
            RoundedRectangle(cornerRadius: 2).fill(Self.track)
            if still {
                RoundedRectangle(cornerRadius: 2).fill(Self.bar)
            } else {
                TimelineView(.animation) { context in
                    let frame = Self.frame(at: context.date.timeIntervalSince(start))
                    RoundedRectangle(cornerRadius: 2)
                        .fill(Self.bar)
                        .frame(width: Self.barWidth, height: Self.height)
                        .scaleEffect(x: frame.scale, y: 1, anchor: .leading)
                        .offset(x: Self.barWidth * frame.x)
                }
            }
        }
        .frame(width: Self.trackWidth, height: Self.height)
        .clipShape(Capsule())
    }

    /// The `splash-slide` keyframes: x relative to the bar's width, scale anchored at the left.
    /// 0%: −110%, 0.5 · 50%: +95%, 1 · 100%: +260%, 0.5; ease-in-out within each half.
    static func frame(at elapsed: TimeInterval) -> (x: CGFloat, scale: CGFloat) {
        let t = (elapsed + delay).truncatingRemainder(dividingBy: period) / period
        if t < 0.5 {
            let e = easeInOut(t / 0.5)
            return (-1.10 + (0.95 + 1.10) * e, 0.5 + 0.5 * e)
        } else {
            let e = easeInOut((t - 0.5) / 0.5)
            return (0.95 + (2.60 - 0.95) * e, 1.0 - 0.5 * e)
        }
    }

    /// CSS `ease-in-out`: cubic-bezier(0.42, 0, 0.58, 1).
    static func easeInOut(_ x: Double) -> CGFloat {
        let p1 = 0.42, p2 = 0.58
        func bezier(_ t: Double, _ a: Double, _ b: Double) -> Double {
            let u = 1 - t
            return 3 * u * u * t * a + 3 * u * t * t * b + t * t * t
        }
        // x(t) is monotonic: bisection is exact enough for a 4 pt bar.
        var lo = 0.0, hi = 1.0
        for _ in 0..<24 {
            let mid = (lo + hi) / 2
            if bezier(mid, p1, p2) < x { lo = mid } else { hi = mid }
        }
        return CGFloat(bezier((lo + hi) / 2, 0, 1))
    }
}
