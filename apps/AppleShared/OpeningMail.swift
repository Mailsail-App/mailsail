import MailsailKit
import SwiftUI

/// The mail of a tapped notification, while it is downloaded.
struct OpeningMail: Equatable {
    let id = UUID()
    let emailId: String
    let mailbox: String?
    /// Why it could not be shown; nil while it loads.
    var failure: AccountModel.OpenResult?
}

/// The message screen before there is a message: a tapped notification
/// shows this at once.
struct OpeningMailView: View {
    let opening: OpeningMail
    let retry: () -> Void
    let close: () -> Void

    var body: some View {
        ZStack {
            GmailPalette.readerBackground.ignoresSafeArea()
            if let failure = opening.failure {
                VStack(spacing: 16) {
                    Text(failure == .notFound ? "This message is no longer in your mailbox." : "The message could not be loaded. Check your connection.")
                        .foregroundStyle(.secondary)
                        .multilineTextAlignment(.center)
                    if failure != .notFound {
                        Button("Try again", action: retry)
                            .buttonStyle(.borderedProminent)
                            .accessibilityIdentifier("retryOpening")
                    }
                }
                .padding(.horizontal, 32)
            } else {
                ProgressView()
                    .controlSize(.large)
                    .accessibilityLabel("Loading message…")
            }
        }
        .overlay(alignment: .topLeading) {
            Button(action: close) {
                Image(systemName: "chevron.backward")
                    .font(.system(size: 18, weight: .semibold))
                    .foregroundStyle(.primary)
                    .frame(width: 44, height: 44)
                    .background(.regularMaterial, in: Circle())
                    .contentShape(Circle())
            }
            .buttonStyle(.plain)
            .padding(.leading, 16)
            .padding(.top, 4)
            .accessibilityLabel("Close")
            .accessibilityIdentifier("closeOpening")
        }
        .accessibilityIdentifier("openingMail")
    }
}
