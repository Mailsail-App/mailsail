import MailsailKit
import SwiftUI

/// New-mail notifications of one account on this device.
struct NoticesView: View {
    let account: Account
    @Environment(AccountModel.self) private var model
    @Environment(\.dismiss) private var dismiss
    @State private var notices = Notices()
    @State private var saving = false
    @State private var saved = false
    @State private var failure: String?

    var body: some View {
        Form {
            Section {
                Toggle("Notify about new mail", isOn: $notices.on).accessibilityIdentifier("noticesOn")
                if let failure { Text(failure).font(.footnote).foregroundStyle(.red) }
            } header: {
                Text(verbatim: account.user.email).textCase(nil)
            } footer: {
                Text("For this account on this device only.")
            }
            if notices.on {
                Section {
                    Toggle("Quiet hours", isOn: $notices.hours).accessibilityIdentifier("quietHours")
                    if notices.hours {
                        DatePicker("Starts", selection: time($notices.from), displayedComponents: .hourAndMinute)
                        DatePicker("Ends", selection: time($notices.to), displayedComponents: .hourAndMinute)
                    }
                    Toggle("Quiet on weekends", isOn: $notices.weekends).accessibilityIdentifier("quietWeekends")
                } footer: {
                    Text("Mail that arrives in a quiet time does not notify you, then or later. It is in your inbox as usual.")
                }
            }
        }
        .settingsPage("Notifications")
        .settingsSave(saved, disabled: saving || (notices.on && notices.hours && notices.from == notices.to), id: "saveNotices") {
            await save()
        }
        .onChange(of: notices) { saved = false }
        .onAppear { notices = account.store.notices() }
    }

    /// Minutes after midnight, as a time today.
    private func time(_ minutes: Binding<Int>) -> Binding<Date> {
        Binding {
            Calendar.current.date(bySettingHour: minutes.wrappedValue / 60, minute: minutes.wrappedValue % 60, second: 0, of: Date()) ?? Date()
        } set: {
            let c = Calendar.current.dateComponents([.hour, .minute], from: $0)
            minutes.wrappedValue = (c.hour ?? 0) * 60 + (c.minute ?? 0)
        }
    }

    private func save() async {
        saving = true
        defer { saving = false }
        do {
            let sent = notices
            try await model.setNotices(sent, for: account)
            #if os(macOS)
            failure = nil
            saved = notices == sent
            #else
            dismiss()
            #endif
        } catch let e as APIError where e.code == "invalid_json" {
            // A server from before quiet hours does not know the field.
            failure = String(localized: "This needs a newer Mailsail server.")
        } catch {
            failure = error.localizedDescription
        }
    }
}
