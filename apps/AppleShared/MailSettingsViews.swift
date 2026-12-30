import MailsailKit
import SwiftUI

/// What went wrong, in words. A server without what was asked for is an
/// older one.
func settingsProblem(_ error: Error) -> String {
    if (error as? APIError)?.status == 404 { return String(localized: "This needs a newer Mailsail server.") }
    return error.localizedDescription
}

extension View {
    /// A settings page: pushed on iOS, the right column of Settings on the Mac.
    func settingsPage(_ title: LocalizedStringKey) -> some View {
        modifier(SettingsPage(title: title))
    }

    /// A sheet of `height` on the Mac, laid out as a settings page.
    @ViewBuilder func settingsSheet(_ title: LocalizedStringKey, height: CGFloat) -> some View {
        #if os(macOS)
        settingsPage(title).navigationTitle(title).frame(width: 480, height: height)
        #else
        settingsPage(title)
        #endif
    }

    /// The button that saves a settings page: in the navigation bar on iOS,
    /// where saving goes back; below the page on the Mac, where it stays and
    /// `saved` says it is done.
    func settingsSave(_ saved: Bool, disabled: Bool, id: String, action: @escaping @MainActor () async -> Void) -> some View {
        #if os(macOS)
        settingsBar {
            if saved {
                Label("Saved", systemImage: "checkmark").foregroundStyle(.secondary).accessibilityIdentifier("settingsSaved")
            }
            Button("Save") { Task { await action() } }
                .buttonStyle(.borderedProminent)
                .disabled(disabled)
                .accessibilityIdentifier(id)
        }
        #else
        toolbar {
            ToolbarItem(placement: .confirmationAction) {
                Button("Save") { Task { await action() } }
                    .disabled(disabled)
                    .accessibilityIdentifier(id)
            }
        }
        #endif
    }

    #if os(macOS)
    /// Buttons that stay below a settings page as it scrolls.
    func settingsBar(@ViewBuilder _ buttons: () -> some View) -> some View {
        let buttons = buttons()
        return VStack(spacing: 0) {
            self
            Divider()
            HStack(spacing: 12) {
                Spacer()
                buttons
            }
            .padding(.horizontal, 20)
            .padding(.vertical, 12)
        }
    }
    #endif
}

private struct SettingsPage: ViewModifier {
    let title: LocalizedStringKey

    func body(content: Content) -> some View {
        #if os(macOS)
        // The window says Settings, and the left column which page it is.
        content.formStyle(.grouped)
        #else
        content
            .navigationTitle(title)
            .navigationBarTitleDisplayMode(.inline)
        #endif
    }
}

/// The mail accounts the user sends from, and which one a page is about.
private struct AddressPicker: View {
    let boxes: [MailboxGroup]
    @Binding var chosen: String?

    var body: some View {
        if boxes.count > 1 {
            Picker("Account", selection: $chosen) {
                ForEach(boxes, id: \.accountId) { Text($0.name).tag(Optional($0.accountId)) }
            }
            .accessibilityIdentifier("pickAddress")
        }
    }

    /// Only addresses the user sends from can be set up.
    @MainActor static func load(_ account: Account) async -> [MailboxGroup] {
        do {
            for try await list in MailboxGroup.observe(account) {
                return list.filter { ((try? account.store.state("identity:\($0.accountId)")) ?? nil) != nil }
            }
        } catch {}
        return []
    }
}

// MARK: - Templates

private struct TemplateRow: View {
    let template: MailTemplate

    var body: some View {
        VStack(alignment: .leading, spacing: 2) {
            Text(template.name).foregroundStyle(Color.primary).lineLimit(1)
            let about = template.subject.isEmpty ? template.body.replacingOccurrences(of: "\n", with: " ") : template.subject
            if !about.isEmpty { Text(about).font(.footnote).foregroundStyle(.secondary).lineLimit(1) }
        }
        .frame(maxWidth: .infinity, alignment: .leading)
        .contentShape(Rectangle())
    }
}

/// Settings › Templates: the user's own, and the workspace's, which admins
/// change.
struct TemplatesView: View {
    let account: Account
    @State private var list: [MailTemplate]?
    @State private var editing: Edited?
    @State private var failure: String?

    struct Edited: Identifiable {
        let id = UUID()
        var template: MailTemplate
    }

    private var isAdmin: Bool { ["owner", "admin"].contains(account.user.role ?? "") }

    var body: some View {
        Form {
            if let failure { Text(failure).font(.footnote).foregroundStyle(.red) }
            if let list {
                Section {
                    let mine = list.filter { !$0.shared }
                    if mine.isEmpty { Text("You have no templates yet.").foregroundStyle(.secondary) }
                    ForEach(mine) { row($0) }
                } header: {
                    Text("Your templates")
                } footer: {
                    Text("Saved messages to start from: insert one from the composer. Workspace templates are shared with everyone; admins keep them.")
                }
                let shared = list.filter(\.shared)
                if !shared.isEmpty {
                    Section("Workspace templates") {
                        ForEach(shared) { t in
                            if isAdmin { row(t) } else { TemplateRow(template: t) }
                        }
                    }
                }
            } else if failure == nil {
                ProgressView().frame(maxWidth: .infinity)
            }
        }
        .settingsPage("Templates")
        #if os(macOS)
        .settingsBar { newButton }
        #else
        .toolbar { ToolbarItem(placement: .primaryAction) { newButton } }
        #endif
        .task { await load() }
        .sheet(item: $editing) { e in
            TemplateEditor(account: account, template: e.template, canShare: isAdmin) { Task { await load() } }
        }
    }

    private var newButton: some View {
        Button { editing = Edited(template: MailTemplate()) } label: { Label("New template", systemImage: "plus") }
            .disabled(list == nil)
            .accessibilityIdentifier("newTemplate")
    }

    private func row(_ t: MailTemplate) -> some View {
        Button { editing = Edited(template: t) } label: { TemplateRow(template: t) }
            .buttonStyle(.plain)
            .accessibilityIdentifier("template")
    }

    private func load() async {
        do {
            list = try await account.api.templates()
            failure = nil
        } catch {
            failure = settingsProblem(error)
        }
    }
}

private struct TemplateEditor: View {
    let account: Account
    @State var template: MailTemplate
    let canShare: Bool
    let saved: @MainActor () -> Void
    @State private var busy = false
    @State private var deleting = false
    @State private var failure: String?
    @Environment(\.dismiss) private var dismiss

    private var isNew: Bool { template.id.isEmpty }

    var body: some View {
        NavigationStack {
            Form {
                Section {
                    TextField("Name", text: $template.name).accessibilityIdentifier("templateName")
                    TextField("Subject", text: $template.subject).accessibilityIdentifier("templateSubject")
                } footer: {
                    Text("Used when the message has no subject yet.")
                }
                Section {
                    TextField("Message", text: $template.body, axis: .vertical)
                        .lineLimit(6...14)
                        .accessibilityIdentifier("templateBody")
                }
                if isNew, canShare {
                    Toggle("Share with everyone in the workspace", isOn: $template.shared).accessibilityIdentifier("templateShared")
                }
                if let failure { Text(failure).font(.footnote).foregroundStyle(.red) }
                if !isNew {
                    Button("Delete", role: .destructive) { deleting = true }
                        .accessibilityIdentifier("deleteTemplate")
                }
            }
            .settingsSheet(isNew ? "New template" : "Edit template", height: 420)
            .toolbar {
                ToolbarItem(placement: .cancellationAction) { Button("Cancel") { dismiss() } }
                ToolbarItem(placement: .confirmationAction) {
                    Button("Save") { run { try await account.api.save(template) } }
                        .disabled(template.name.trimmingCharacters(in: .whitespaces).isEmpty)
                        .accessibilityIdentifier("saveTemplate")
                }
            }
            .disabled(busy)
            .confirmationDialog("Delete the template “\(template.name)”?", isPresented: $deleting, titleVisibility: .visible) {
                Button("Delete", role: .destructive) { run { try await account.api.deleteTemplate(template.id) } }
            }
        }
        .interactiveDismissDisabled()
    }

    private func run(_ action: @escaping @MainActor () async throws -> Void) {
        busy = true
        Task {
            defer { busy = false }
            do {
                try await action()
                saved()
                dismiss()
            } catch {
                failure = settingsProblem(error)
            }
        }
    }
}

/// The templates to put into the message being written.
struct TemplatePicker: View {
    let account: Account
    let pick: @MainActor (MailTemplate) -> Void
    @State private var list: [MailTemplate]?
    @State private var failure: String?
    @Environment(\.dismiss) private var dismiss

    var body: some View {
        NavigationStack {
            Form {
                if let failure { Text(failure).foregroundStyle(.red) }
                if let list {
                    if list.isEmpty { Text("No templates yet. Add some under Settings → Templates.").foregroundStyle(.secondary) }
                    ForEach(list) { t in
                        Button {
                            dismiss()
                            pick(t)
                        } label: { TemplateRow(template: t) }
                            .buttonStyle(.plain)
                            .accessibilityIdentifier("template")
                    }
                } else if failure == nil {
                    ProgressView().frame(maxWidth: .infinity)
                }
            }
            .settingsSheet("Insert a template", height: 380)
            .toolbar { ToolbarItem(placement: .cancellationAction) { Button("Cancel") { dismiss() } } }
        }
        #if os(iOS)
        .presentationDetents([.medium, .large])
        #endif
        .task {
            do { list = try await account.api.templates() } catch { failure = settingsProblem(error) }
        }
    }
}

// MARK: - Blocked senders

/// Settings › Blocked senders, for each address.
struct BlockedSendersView: View {
    let account: Account
    @State private var boxes: [MailboxGroup] = []
    @State private var mailbox: String?
    @State private var list: [BlockedSender]?
    @State private var address = ""
    @State private var busy = false
    @State private var failure: String?

    var body: some View {
        Form {
            Section {
                AddressPicker(boxes: boxes, chosen: $mailbox)
                HStack {
                    TextField("Address or domain", text: $address)
                        .autocorrectionDisabled()
                        #if os(iOS)
                        .keyboardType(.emailAddress)
                        .textInputAutocapitalization(.never)
                        #endif
                        .onSubmit { block() }
                        .accessibilityIdentifier("blockAddress")
                    Button("Block", action: block)
                        .disabled(typed.isEmpty || busy || mailbox == nil)
                        .accessibilityIdentifier("block")
                }
                if let failure { Text(failure).font(.footnote).foregroundStyle(.red) }
            } footer: {
                Text("Mail from these addresses or domains goes straight to Junk, without rules or auto-replies.")
            }
            if let list {
                Section {
                    if list.isEmpty { Text("You have not blocked anyone.").foregroundStyle(.secondary) }
                    ForEach(list) { b in
                        HStack {
                            Text(b.address.hasPrefix("@") ? String(localized: "Everyone at \(String(b.address.dropFirst()))") : b.address)
                                .lineLimit(1)
                                .truncationMode(.middle)
                            Spacer()
                            Button("Unblock") { change { try await account.api.unblock(mailbox: $0, b.id) } }
                                .buttonStyle(.borderless)
                                .disabled(busy)
                                .accessibilityIdentifier("unblock")
                        }
                    }
                }
            } else if failure == nil {
                ProgressView().frame(maxWidth: .infinity)
            }
        }
        .settingsPage("Blocked senders")
        .task {
            boxes = await AddressPicker.load(account)
            mailbox = boxes.first?.accountId
        }
        .task(id: mailbox) {
            guard let mailbox else { return }
            list = nil
            failure = nil
            await load(mailbox)
        }
    }

    private var typed: String { address.trimmingCharacters(in: .whitespacesAndNewlines) }

    private func block() {
        let who = typed
        guard !who.isEmpty else { return }
        change {
            try await account.api.block(mailbox: $0, who)
            address = ""
        }
    }

    private func change(_ action: @escaping @MainActor (String) async throws -> Void) {
        guard let mailbox, !busy else { return }
        busy = true
        failure = nil
        Task {
            defer { busy = false }
            do {
                try await action(mailbox)
                await load(mailbox)
            } catch {
                failure = settingsProblem(error)
            }
        }
    }

    private func load(_ id: String) async {
        do {
            let found = try await account.api.blocked(mailbox: id)
            if id == mailbox { list = found }
        } catch {
            if id == mailbox, !Task.isCancelled { failure = settingsProblem(error) }
        }
    }
}

/// A sender about to be blocked, and the messages that go to Junk with it.
struct BlockTarget: Identifiable {
    var account: Account
    /// The mail account the sender is blocked in.
    var mailbox: String
    var address: String
    var emails: [Email]
    var id: String { mailbox + address }

    /// The last to write in these messages; nil when that is the user.
    @MainActor init?(account: Account, emails: [Email]) {
        guard let last = emails.last(where: { !$0.isDraft }), let address = last.fromEmail, !address.isEmpty else { return nil }
        let mine = ((try? account.store.myAddresses()) ?? []).map { $0.lowercased() }
        if mine.contains(address.lowercased()) { return nil }
        self.account = account
        mailbox = last.accountId
        self.address = address
        self.emails = emails
    }
}

extension View {
    /// Asks before a sender is blocked. `done` runs when it is, before the
    /// messages move.
    func confirmsBlocking(_ target: Binding<BlockTarget?>, done: @escaping @MainActor (BlockTarget) -> Void = { _ in }) -> some View {
        modifier(ConfirmBlocking(target: target, done: done))
    }
}

private struct ConfirmBlocking: ViewModifier {
    @Binding var target: BlockTarget?
    let done: @MainActor (BlockTarget) -> Void
    @Environment(AccountModel.self) private var model

    func body(content: Content) -> some View {
        // An alert: as a popover the question was narrow, and had no Cancel.
        content.alert("Block sender", isPresented: Binding(get: { target != nil }, set: { if !$0 { target = nil } }),
                      presenting: target) { t in
            Button("Cancel", role: .cancel) {}
            Button("Block", role: .destructive) {
                let model = self.model
                done(t)
                Task {
                    do {
                        try await model.block(t.address, mailbox: t.mailbox, t.emails, in: t.account)
                    } catch let e as APIError where e.status == 404 {
                        model.handle(APIError(status: e.status, code: e.code, message: settingsProblem(e)), for: t.account)
                    } catch {
                        model.handle(error, for: t.account)
                    }
                }
            }
            .accessibilityIdentifier("confirmBlock")
        } message: { t in
            // Wraps after "@" or ".", never at a hyphen of the address.
            Text("Block \(AddressText.breakable(t.address))? Their mail will go to Junk from now on.")
        }
    }
}

// MARK: - Auto-reply

/// Settings › Auto-reply, for each address.
struct AutoReplyView: View {
    let account: Account
    @State private var boxes: [MailboxGroup] = []
    @State private var mailbox: String?
    /// As the server has it; nil until it is read.
    @State private var before: AutoReply?
    @State private var reply = AutoReply()
    @State private var saving = false
    @State private var saved = false
    @State private var failure: String?
    @State private var tries = 0
    @Environment(\.dismiss) private var dismiss

    private struct Read: Equatable {
        var mailbox: String?
        var tries: Int
    }

    private var canSave: Bool {
        before != nil && !saving && !reply.endsBeforeItStarts() &&
            (!reply.enabled || !reply.text.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty)
    }

    var body: some View {
        Form {
            Section {
                AddressPicker(boxes: boxes, chosen: $mailbox)
                if before != nil {
                    Toggle("Send auto-replies", isOn: $reply.enabled).accessibilityIdentifier("autoReplyEnabled")
                }
                if let failure { Text(failure).font(.footnote).foregroundStyle(.red) }
            } footer: {
                Text("Answers incoming mail while you are away. Each sender gets it at most once every four days.")
            }
            if before != nil {
                Section {
                    day("First day", $reply.first, id: "autoReplyFirst")
                    day("Last day (optional)", $reply.last, id: "autoReplyLast")
                    if reply.endsBeforeItStarts() {
                        Text("The last day is before the first.").font(.footnote).foregroundStyle(.red)
                    }
                }
                Section {
                    TextField("Subject", text: $reply.subject, prompt: Text("Auto: (the original subject)")).accessibilityIdentifier("autoReplySubject")
                    TextField("Message", text: $reply.text, axis: .vertical)
                        .lineLimit(5...12)
                        .accessibilityIdentifier("autoReplyText")
                } footer: {
                    Text("Mailing lists, automatic mail and bounces never get an auto-reply.")
                }
            } else if failure == nil {
                ProgressView().frame(maxWidth: .infinity)
            } else {
                Button("Try again") { tries += 1 }
            }
        }
        .settingsPage("Auto-reply")
        .settingsSave(saved, disabled: !canSave, id: "saveAutoReply") { await save() }
        .onChange(of: reply) { saved = false }
        .task {
            boxes = await AddressPicker.load(account)
            mailbox = boxes.first?.accountId
        }
        .task(id: Read(mailbox: mailbox, tries: tries)) {
            guard let mailbox else { return }
            before = nil
            failure = nil
            do {
                let found = try await account.sync.autoReply(account: mailbox)
                guard !Task.isCancelled else { return }
                reply = found
                before = found
            } catch {
                if !Task.isCancelled { failure = error.localizedDescription }
            }
        }
    }

    /// A day that need not be set.
    @ViewBuilder private func day(_ title: LocalizedStringKey, _ date: Binding<Date?>, id: String) -> some View {
        Toggle(title, isOn: Binding(get: { date.wrappedValue != nil }, set: { date.wrappedValue = $0 ? Date() : nil }))
            .accessibilityIdentifier(id)
        if date.wrappedValue != nil {
            DatePicker(title, selection: Binding(get: { date.wrappedValue ?? Date() }, set: { date.wrappedValue = $0 }), displayedComponents: .date)
                .labelsHidden()
                .frame(maxWidth: .infinity, alignment: .trailing)
        }
    }

    private func save() async {
        guard let mailbox, let before else { return }
        saving = true
        defer { saving = false }
        do {
            let sent = reply
            try await account.sync.setAutoReply(sent, from: before, account: mailbox)
            #if os(macOS)
            guard self.mailbox == mailbox else { return }
            self.before = sent
            failure = nil
            saved = reply == sent
            #else
            dismiss()
            #endif
        } catch {
            failure = error.localizedDescription
        }
    }
}
