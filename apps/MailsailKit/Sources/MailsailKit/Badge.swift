import Foundation
import GRDB

/// The app icon's unread count: the unread mail in the inboxes of every
/// signed-in account. The app keeps it exact while it runs; between runs the
/// notification extension adds one for each new mail it shows.
public enum UnreadBadge {
    /// The count last shown, kept where the notification extension can read it.
    public static func last(in secrets: any SecretStore) -> Int {
        secrets.string(Keys.badgeCount).flatMap(Int.init) ?? 0
    }

    public static func remember(_ count: Int, in secrets: any SecretStore) {
        try? secrets.set(Data(String(max(0, count)).utf8), for: Keys.badgeCount)
    }

    /// For the notification extension: one more than last shown.
    public static func next(in secrets: any SecretStore) -> Int {
        let n = last(in: secrets) + 1
        remember(n, in: secrets)
        return n
    }
}

@MainActor
private final class Counts {
    var byAccount: [String: Int] = [:]
    var total: Int { byAccount.values.reduce(0, +) }
}

extension AccountModel {
    /// Watches the unread mail in every account's inboxes and reports the
    /// total each time it changes (0 at once with no account), remembering
    /// it for the notification extension. Runs until cancelled; restart it
    /// when the accounts change.
    public func watchUnreadTotal(_ report: @escaping @MainActor (Int) -> Void) async {
        let targets = accounts.map { (id: $0.id, db: $0.store.db) }
        let counts = Counts()
        let secrets = keychain
        func publish() {
            UnreadBadge.remember(counts.total, in: secrets)
            report(counts.total)
        }
        if targets.isEmpty {
            publish()
            return
        }
        await withTaskGroup(of: Void.self) { group in
            for target in targets {
                let id = target.id
                let db = target.db
                group.addTask {
                    do {
                        for try await n in ValueObservation.tracking({ try Store.inboxUnreadCountRequest().fetchOne($0) ?? 0 }).values(in: db) {
                            await MainActor.run {
                                counts.byAccount[id] = n
                                publish()
                            }
                        }
                    } catch {}
                }
            }
        }
    }
}

extension AccountModel {
    /// Keeps the icon's unread count current for as long as the app runs,
    /// starting over whenever an account is added, renewed or removed.
    public func keepUnreadBadge(_ show: @escaping @MainActor (Int) -> Void) {
        showBadge = show
        Task { @MainActor in
            while true {
                let watcher = Task {
                    await self.watchUnreadTotal { n in
                        self.unreadTotal = n
                        show(n)
                    }
                }
                await withCheckedContinuation { (done: CheckedContinuation<Void, Never>) in
                    withObservationTracking { _ = self.accounts } onChange: { done.resume() }
                }
                watcher.cancel()
            }
        }
    }
}

extension AccountModel {
    /// Shows the exact count again, over the guesses the notification
    /// extension made while the app was away (call when it comes back).
    public func reshowUnreadBadge() {
        UnreadBadge.remember(unreadTotal, in: keychain)
        showBadge?(unreadTotal)
    }
}
