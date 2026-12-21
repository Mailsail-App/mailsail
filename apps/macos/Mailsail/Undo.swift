import MailsailKit
import SwiftUI

/// What was just done, with a button to take it back, for a few seconds.
struct UndoBar: View {
    @Environment(AccountModel.self) private var model

    var body: some View {
        ZStack {
            if let offer = model.undoOffer {
                HStack(spacing: 14) {
                    Text(offer.kind.title).foregroundStyle(GmailPalette.surface)
                    Button("Undo") { Task { await model.undo() } }
                        .buttonStyle(.plain)
                        .fontWeight(.semibold)
                        .foregroundStyle(GmailPalette.surface)
                        .accessibilityIdentifier("undo")
                }
                .font(.system(size: 13))
                .padding(.horizontal, 16)
                .frame(height: 40)
                .background(GmailPalette.ink, in: RoundedRectangle(cornerRadius: 10, style: .continuous))
                .shadow(color: .black.opacity(0.2), radius: 8, y: 2)
                .padding(18)
                .transition(.move(edge: .bottom).combined(with: .opacity))
                .id(offer.id)
            }
        }
        .animation(.snappy(duration: 0.25), value: model.undoOffer)
    }
}
