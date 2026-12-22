import SwiftUI

/// The bar in place of search while messages are selected.
struct SelectionBar: View {
    let count: Int
    let unread: Bool
    let inJunk: Bool
    let canArchive: Bool
    let cancel: () -> Void
    let archive: () -> Void
    let trash: () -> Void
    let toggleRead: () -> Void
    /// nil when the messages have no mailboxes in common to go to.
    let move: (() -> Void)?
    let snooze: () -> Void
    let junk: () -> Void
    let selectAll: () -> Void

    var body: some View {
        HStack(spacing: 0) {
            icon("xmark", "Cancel", id: "selectionCancel", action: cancel)
            Text(count, format: .number)
                .font(.headline)
                .contentTransition(.numericText())
                .padding(.leading, 4)
                .accessibilityIdentifier("selectionCount")
            Spacer(minLength: 0)
            if canArchive { icon("archivebox", "Move to Archive", id: "selectionArchive", action: archive) }
            icon("trash", "Move to Trash", id: "selectionTrash", action: trash)
            icon(unread ? "envelope.open" : "envelope.badge", unread ? "Mark as read" : "Mark as unread", id: "selectionRead", action: toggleRead)
            Menu {
                if let move {
                    Button(action: move) { Label("Move to", systemImage: "folder") }
                        .accessibilityIdentifier("selectionMove")
                }
                Button(action: snooze) { Label("Snooze", systemImage: "alarm") }
                Button(action: junk) { Label(inJunk ? "Not junk" : "Mark as junk", systemImage: inJunk ? "tray" : "xmark.bin") }
                Button(action: selectAll) { Label("Select all", systemImage: "checkmark.circle") }
            } label: {
                Image(systemName: "ellipsis").font(.system(size: 18)).frame(width: 44, height: 48).contentShape(Rectangle())
            }
            .accessibilityLabel("More")
        }
        .foregroundStyle(GmailPalette.drawerActiveInk)
        .padding(.horizontal, 6)
        .frame(minHeight: 48)
        .background(GmailPalette.drawerActive, in: Capsule())
        .disabled(count == 0)
    }

    private func icon(_ image: String, _ title: LocalizedStringKey, id: String, action: @escaping () -> Void) -> some View {
        Button(action: action) {
            Image(systemName: image).font(.system(size: 18)).frame(width: 44, height: 48).contentShape(Rectangle())
        }
        .buttonStyle(.plain)
        .accessibilityLabel(Text(title))
        .accessibilityIdentifier(id)
    }
}
