import Foundation

/// Whether a message really came from its From address's domain, as the
/// server found when it arrived.
public struct SenderCheck: Sendable, Equatable {
    public enum Verdict: Sendable { case verified, unproven, failed }

    public var spf: String
    public var dkim: String
    public var dmarc: String
    /// What the domain asks for mail that fails: none, quarantine or reject.
    public var policy: String

    public var verdict: Verdict {
        switch dmarc {
        case "pass": .verified
        case "fail": .failed
        default: .unproven
        }
    }

    /// Worth a warning: the domain says mail that fails is not its own. One
    /// that asks for nothing fails for honest mail too, by way of mailing lists.
    public var isSuspicious: Bool { verdict == .failed && (policy == "quarantine" || policy == "reject") }

    /// The checks by name, for those who know them.
    public var details: String { "SPF: \(spf) · DKIM: \(dkim) · DMARC: \(dmarc)" }
}

extension Sync {
    /// Nil for mail written here, without a network, and from servers that
    /// do not say.
    public func senderCheck(_ email: Email) async -> SenderCheck? {
        let own = (try? store.mailboxes(account: email.accountId))?.filter { ["sent", "scheduled", "drafts"].contains($0.role) }.map(\.id) ?? []
        guard !email.isDraft, Set(own).isDisjoint(with: email.mailboxIds) else { return nil }
        guard let s = try? await currentSession(),
              let answers = try? await client.call(s, [Invocation("Email/get", [
                  "accountId": .string(email.accountId), "ids": [.string(email.id)], "properties": ["id", "authentication"],
              ], id: "a")]),
              let found = try? client.result(answers, "a"),
              let a = found["list"]?.array?.first?["authentication"], let dmarc = a["dmarc"]?.string else { return nil }
        return SenderCheck(spf: a["spf"]?.string ?? "none", dkim: a["dkim"]?.string ?? "none", dmarc: dmarc, policy: a["policy"]?.string ?? "")
    }
}
