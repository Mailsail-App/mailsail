import MailsailKit
import SwiftUI

/// Over a message that says it is from a domain that disowns it.
struct SenderWarning: View {
    let check: SenderCheck?
    let email: Email

    var body: some View {
        if let check, check.isSuspicious {
            HStack(alignment: .top, spacing: 10) {
                Image(systemName: "exclamationmark.shield.fill").foregroundStyle(.red)
                VStack(alignment: .leading, spacing: 3) {
                    Text("This message may not be from \(email.senderDomain)").fontWeight(.semibold)
                    Text("Do not open its links or files, or reply with private details, unless you are sure who sent it.")
                        .foregroundStyle(.secondary)
                }
                .font(.footnote)
                .fixedSize(horizontal: false, vertical: true)
            }
            .padding(12)
            .frame(maxWidth: .infinity, alignment: .leading)
            .background(Color.red.opacity(0.1), in: RoundedRectangle(cornerRadius: 12, style: .continuous))
            .accessibilityElement(children: .combine)
            .accessibilityIdentifier("senderWarning")
        }
    }
}

/// What the server found about the sender, among a message's details.
struct SenderCheckLine: View {
    let check: SenderCheck?
    let email: Email

    var body: some View {
        if let check {
            HStack(alignment: .firstTextBaseline, spacing: 6) {
                switch check.verdict {
                case .verified: Image(systemName: "checkmark.shield.fill").foregroundStyle(.green)
                case .unproven: Image(systemName: "questionmark.circle").foregroundStyle(.secondary)
                case .failed: Image(systemName: "exclamationmark.shield.fill").foregroundStyle(.red)
                }
                VStack(alignment: .leading, spacing: 2) {
                    switch check.verdict {
                    case .verified: Text("Verified: really sent by \(email.senderDomain)")
                    case .unproven: Text("Not verified: nothing proves it was sent by \(email.senderDomain)")
                    case .failed: Text("Check failed: it may not have been sent by \(email.senderDomain)")
                    }
                    Text(verbatim: check.details).foregroundStyle(.secondary)
                }
                .fixedSize(horizontal: false, vertical: true)
            }
            .font(.caption)
            .padding(.top, 4)
            .accessibilityElement(children: .combine)
            .accessibilityIdentifier("senderCheck")
        }
    }
}

private extension Email {
    var senderDomain: String { fromEmail?.split(separator: "@").last.map(String.init) ?? fromEmail ?? "" }
}
