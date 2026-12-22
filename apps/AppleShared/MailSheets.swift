import MailsailKit
import SwiftUI

/// Ticks the labels of conversations, and makes new ones.
struct LabelPickerSheet: View {
    let account: Account
    /// A message of each conversation, all of one mail account.
    let emails: [Email]
    @Environment(\.dismiss) var dismiss
    @State private var labels: [MailLabel] = []
    @State private var messages: [Email] = []
    @State private var newName = ""
    @State private var busy = false
    @State private var error: String?

    private var accountId: String { emails.first?.accountId ?? "" }

    private func has(_ l: MailLabel) -> Bool { messages.contains { $0.labels.contains(l.keyword) } }

    var body: some View {
        NavigationStack {
            List {
                Section {
                    HStack {
                        TextField("New label", text: $newName)
                            .accessibilityIdentifier("newLabel")
                            .submitLabel(.done)
                            .onSubmit { Task { await create() } }
                        if !newName.trimmingCharacters(in: .whitespaces).isEmpty {
                            Button("Create") { Task { await create() } }
                                .disabled(busy)
                                .accessibilityIdentifier("createLabel")
                        }
                    }
                }
                Section {
                    ForEach(labels) { l in
                        Button {
                            Task { await toggle(l, !has(l)) }
                        } label: {
                            HStack(spacing: 12) {
                                Circle().fill(LabelColor.color(l.color)).frame(width: 10, height: 10)
                                Text(l.name).foregroundStyle(.primary)
                                Spacer()
                                if has(l) {
                                    Image(systemName: "checkmark").foregroundStyle(GmailPalette.accent).fontWeight(.semibold)
                                }
                            }
                            .contentShape(Rectangle())
                        }
                        .buttonStyle(.plain)
                        .accessibilityAddTraits(has(l) ? .isSelected : [])
                    }
                } footer: {
                    if let error { Text(error).foregroundStyle(.red) }
                }
            }
            .navigationTitle("Labels")
            #if os(iOS)
            .navigationBarTitleDisplayMode(.inline)
            #endif
            .toolbar {
                ToolbarItem(placement: .confirmationAction) {
                    Button("Done") { dismiss() }
                }
            }
            .task { reload() }
            .task {
                let accountId = accountId
                do {
                    for try await list in ValueObservation.tracking({ db in
                        try MailLabel.filter(Column("accountId") == accountId).order(Column("name")).fetchAll(db)
                    }).values(in: account.store.db) {
                        labels = list
                    }
                } catch {}
            }
        }
        #if os(macOS)
        .frame(width: 340, height: 400)
        #endif
    }

    private func reload() {
        var seen = Set<String>()
        messages = emails.flatMap { e -> [Email] in
            let thread = (try? account.store.thread(account: e.accountId, threadId: e.threadId)) ?? []
            return thread.isEmpty ? [e] : thread
        }.filter { seen.insert($0.id).inserted }
    }

    private func toggle(_ l: MailLabel, _ on: Bool) async {
        busy = true
        defer { busy = false }
        do {
            try await account.sync.setLabel(messages, keyword: l.keyword, on: on)
            error = nil
        } catch {
            self.error = error.localizedDescription
        }
        reload()
    }

    private func create() async {
        let name = newName.trimmingCharacters(in: .whitespaces)
        guard !name.isEmpty, !busy else { return }
        busy = true
        do {
            let made = try await account.api.createLabel(mailbox: accountId, name: name)
            newName = ""
            try? await account.sync.refreshLabels(api: account.api)
            busy = false
            await toggle(MailLabel(id: made.id, accountId: accountId, name: made.name, keyword: made.keyword, color: made.color, unread: 0), true)
        } catch {
            busy = false
            self.error = error.localizedDescription
        }
    }
}
