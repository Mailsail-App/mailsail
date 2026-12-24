import MailsailKit
import SwiftUI

/// Writes a new event, or changes one.
struct EventEditor: View {
    let model: CalendarModel
    @State var draft: EventDraft
    let saved: @MainActor () -> Void
    /// For an occurrence: change only this one.
    @State private var only = true
    @State private var typed = ""
    @State private var rooms: [MeetingRoom] = []
    @State private var saving = false
    @State private var failure: String?
    @Environment(\.dismiss) private var dismiss

    private static let reminders = [0, 5, 10, 30, 60, 1440]

    private var occurrence: Bool { draft.event?.isOccurrence == true }

    var body: some View {
        NavigationStack {
            Form {
                if let failure { Text(failure).font(.footnote).foregroundStyle(.red) }
                Section {
                    TextField("Title", text: $draft.summary).font(.title3).accessibilityIdentifier("eventTitle")
                    if draft.event == nil, model.writable.count > 1 {
                        Picker("Calendar", selection: $draft.calendarId) { ForEach(model.writable) { Text($0.name).tag($0.id) } }
                    }
                }
                if occurrence {
                    Picker("Apply to", selection: $only) {
                        Text("This event only").tag(true)
                        Text("All events in the series").tag(false)
                    }
                    .accessibilityIdentifier("eventScope")
                }
                time
                Section {
                    TextField("Location", text: $draft.location).accessibilityIdentifier("eventLocation")
                }
                guests
                if !draft.allDay, !draft.endsBeforeItStarts, !draft.guests.isEmpty {
                    AvailabilitySection(model: model, draft: $draft, organizer: organizer)
                }
                Section {
                    Picker("Reminder", selection: $draft.reminder) {
                        Text("No reminder").tag(Int?.none)
                        ForEach(reminders, id: \.self) { Text(Self.reminderName($0)).tag(Int?.some($0)) }
                    }
                }
                Section {
                    TextField("Description", text: $draft.notes, axis: .vertical).lineLimit(3...10).accessibilityIdentifier("eventNotes")
                }
            }
            .disabled(saving)
            .calendarSheet(draft.event == nil ? "New event" : "Edit event", height: 620)
            .toolbar {
                ToolbarItem(placement: .cancellationAction) { Button("Cancel") { dismiss() } }
                ToolbarItem(placement: .confirmationAction) {
                    Button("Save") { save() }
                        .disabled(saving || draft.endsBeforeItStarts)
                        .accessibilityIdentifier("saveEvent")
                }
            }
        }
        .interactiveDismissDisabled()
        .task { rooms = (try? await model.account.api.rooms()) ?? [] }
    }

    // MARK: When

    private var time: some View {
        Section {
            Toggle("All day", isOn: Binding(get: { draft.allDay }, set: { draft.setAllDay($0) })).accessibilityIdentifier("eventAllDay")
            Group {
                DatePicker("Starts", selection: Binding(get: { draft.start }, set: { draft.move(to: $0) }), displayedComponents: parts)
                DatePicker("Ends", selection: $draft.end, displayedComponents: parts)
            }
            .environment(\.timeZone, draft.editingZone)
            .environment(\.calendar, .events(in: draft.editingZone))
            if draft.endsBeforeItStarts { Text("The event ends before it starts.").font(.footnote).foregroundStyle(.red) }
            if !draft.allDay {
                NavigationLink {
                    ZonePicker(zone: draft.zone) { draft.setZone($0) }
                } label: {
                    LabeledContent("Time zone") { Text(ZonePicker.name(draft.zone)) }
                }
            }
            if !(occurrence && only) {
                // A rule made elsewhere that means one of these is kept as it is
                // unless another is picked; any other stays to be chosen.
                let stored = draft.event?.rrule ?? ""
                let storedKind = draft.event?.repeatKind
                Picker("Repeat", selection: $draft.rule) {
                    ForEach(EventDraft.Repeat.allCases, id: \.self) { kind in
                        Text(Self.repeatName(kind)).tag(kind == storedKind && !stored.isEmpty ? stored : kind.rawValue)
                    }
                    if !stored.isEmpty, storedKind == nil { Text("Custom rule").tag(stored) }
                }
                .accessibilityIdentifier("eventRepeat")
            }
        }
    }

    private var parts: DatePickerComponents { draft.allDay ? .date : [.date, .hourAndMinute] }

    private var reminders: [Int] {
        guard let m = draft.event?.alarms.first, !Self.reminders.contains(m) else { return Self.reminders }
        return (Self.reminders + [m]).sorted()
    }

    static func repeatName(_ kind: EventDraft.Repeat?) -> String {
        switch kind {
        case .never: String(localized: "Does not repeat")
        case .daily: String(localized: "Every day")
        case .weekdays: String(localized: "Every weekday")
        case .weekly: String(localized: "Every week")
        case .monthly: String(localized: "Every month")
        case .yearly: String(localized: "Every year")
        case nil: String(localized: "Custom rule")
        }
    }

    static func reminderName(_ m: Int) -> String {
        if m == 0 { return String(localized: "When it starts") }
        if m % 1440 == 0 { return String(localized: "\(m / 1440) days before") }
        if m % 60 == 0 { return String(localized: "\(m / 60) hours before") }
        return String(localized: "\(m) minutes before")
    }

    // MARK: Who and where

    private var organizer: String {
        draft.event?.organizer?.email ?? model.calendars.first { $0.id == draft.calendarId }?.ownerEmail ?? model.account.user.email
    }

    private var guests: some View {
        Section {
            ForEach(draft.guests, id: \.self) { g in
                HStack(spacing: 10) {
                    if let r = room(g) {
                        Image(systemName: "door.left.hand.open").frame(width: 28).foregroundStyle(.secondary)
                        Text(Self.describe(r)).lineLimit(1)
                    } else {
                        SenderAvatar(name: "", email: g, size: 28)
                        Text(g).lineLimit(1).truncationMode(.middle)
                    }
                    Spacer()
                    Button { draft.guests.removeAll { $0 == g } } label: { Image(systemName: "xmark.circle.fill").foregroundStyle(.tertiary) }
                        .buttonStyle(.borderless)
                        .accessibilityLabel("Remove")
                }
            }
            TextField("Add guests", text: $typed)
                .autocorrectionDisabled()
                #if os(iOS)
                .keyboardType(.emailAddress)
                .textInputAutocapitalization(.never)
                #endif
                .onSubmit { addTyped() }
                .onChange(of: typed) { _, t in
                    // A separator ends an address, as does picking a suggestion.
                    if let last = t.last, ", ;".contains(last) { addTyped() }
                }
                .accessibilityIdentifier("eventGuests")
            RecipientSuggestions(account: model.account, field: $typed)
            let free = rooms.filter { r in !draft.guests.contains { $0.lowercased() == r.address.lowercased() } }
            if !free.isEmpty {
                Menu {
                    ForEach(free) { r in Button(Self.describe(r)) { draft.addGuest(r.address) } }
                } label: {
                    Label("Add a room", systemImage: "door.left.hand.open")
                }
                .accessibilityIdentifier("eventRoom")
            }
        } header: {
            Text("Guests")
        } footer: {
            Text("Guests get an invitation by email. Rooms answer when you save.")
        }
    }

    private func room(_ email: String) -> MeetingRoom? { rooms.first { $0.address.lowercased() == email.lowercased() } }

    private static func describe(_ r: MeetingRoom) -> String {
        [r.name, r.capacity > 0 ? String(localized: "\(r.capacity) seats") : "", r.location].filter { !$0.isEmpty }.joined(separator: " · ")
    }

    private func addTyped() {
        let found = MessageText.addresses(typed)
        guard !found.isEmpty else { return }
        for a in found { draft.addGuest(a.email) }
        typed = ""
    }

    private func save() {
        addTyped()
        guard typed.trimmingCharacters(in: .whitespaces).isEmpty else {
            failure = String(localized: "\(typed) is not an email address.")
            return
        }
        saving = true
        failure = nil
        Task {
            defer { saving = false }
            do {
                try await model.save(draft, only: occurrence && only)
                dismiss()
                saved()
            } catch {
                failure = settingsProblem(error)
            }
        }
    }
}

// MARK: - Time zones

private struct ZonePicker: View {
    let zone: TimeZone
    let pick: @MainActor (TimeZone) -> Void
    @State private var search = ""
    @Environment(\.dismiss) private var dismiss

    static func name(_ z: TimeZone) -> String {
        let city = z.identifier.split(separator: "/").last.map { $0.replacingOccurrences(of: "_", with: " ") } ?? z.identifier
        return "\(city) (\(z.localizedName(for: .shortGeneric, locale: .current) ?? z.identifier))"
    }

    private var found: [String] {
        let all = TimeZone.knownTimeZoneIdentifiers
        let text = search.trimmingCharacters(in: .whitespaces)
        guard !text.isEmpty else { return all }
        return all.filter { id in
            id.replacingOccurrences(of: "_", with: " ").localizedCaseInsensitiveContains(text)
                || (TimeZone(identifier: id)?.localizedName(for: .generic, locale: .current)?.localizedCaseInsensitiveContains(text) ?? false)
        }
    }

    var body: some View {
        List(found, id: \.self) { id in
            Button {
                if let z = TimeZone(identifier: id) { pick(z) }
                dismiss()
            } label: {
                HStack {
                    Text(id.replacingOccurrences(of: "_", with: " ")).foregroundStyle(Color.primary)
                    Spacer()
                    if id == zone.identifier { Image(systemName: "checkmark").foregroundStyle(GmailPalette.accent) }
                }
                .contentShape(Rectangle())
            }
            .buttonStyle(.plain)
        }
        .searchable(text: $search)
        .navigationTitle("Time zone")
    }
}

// MARK: - Who is free

/// When each guest and room is busy on the event's day, and the next time
/// that suits everyone. Only times are shown, never what the events are.
private struct AvailabilitySection: View {
    let model: CalendarModel
    @Binding var draft: EventDraft
    let organizer: String
    @State private var rows: [Availability]?
    @State private var searching = false
    @State private var nothingFound = false
    @State private var failure: String?

    private static let firstHour = 7, lastHour = 21, searchDays = 14

    private struct Question: Equatable {
        var people: [String]
        var day: Day
        var zone: TimeZone
    }

    private var calendar: Calendar { .events(in: draft.zone) }

    private var question: Question {
        var seen: Set<String> = []
        let people = ([organizer] + draft.guests).map { $0.lowercased() }.filter { !$0.isEmpty && seen.insert($0).inserted }
        return Question(people: people, day: Day(draft.start, in: calendar), zone: draft.zone)
    }

    var body: some View {
        let clashing = (rows ?? []).filter { $0.isKnown && $0.isBusy(from: draft.start, to: draft.end) }
        Section {
            if let failure { Text(failure).font(.footnote).foregroundStyle(.red) }
            if let rows {
                if rows.contains(where: \.isKnown) {
                    Label { clashing.isEmpty ? Text("Everyone is free") : Text("\(clashing.count) busy") } icon: {
                        Image(systemName: clashing.isEmpty ? "checkmark.circle.fill" : "exclamationmark.circle.fill")
                    }
                    .foregroundStyle(clashing.isEmpty ? .green : .red)
                    .accessibilityIdentifier("availability")
                }
                ForEach(rows, id: \.email) { row($0) }
                Button { Task { await find(clashing: !clashing.isEmpty) } } label: {
                    HStack {
                        Label("Find a time", systemImage: "calendar.badge.clock")
                        if searching { Spacer(); ProgressView() }
                    }
                }
                .disabled(searching || !rows.contains(where: \.isKnown))
                .accessibilityIdentifier("findTime")
                if nothingFound { Text("No time suits everyone in the next \(Self.searchDays) days.").font(.footnote).foregroundStyle(.secondary) }
            } else if failure == nil {
                ProgressView().frame(maxWidth: .infinity)
            }
        } header: {
            // On one view only: a section's own would run for every row.
            Text("Availability").task(id: question) { await look() }
        } footer: {
            Text("Only when people are busy is shown, never what their events are.")
        }
    }

    private func look() async {
        let q = question
        // Not for every step of the date wheel.
        try? await Task.sleep(for: .milliseconds(300))
        guard !Task.isCancelled else { return }
        nothingFound = false
        do {
            let found = try await model.account.api.freeBusy(q.people, from: q.day.start(in: calendar), to: q.day.adding(1, in: calendar).start(in: calendar),
                                                             skipping: draft.event?.uid)
            guard !Task.isCancelled else { return }
            rows = found
            failure = nil
        } catch {
            if !Task.isCancelled { failure = settingsProblem(error) }
        }
    }

    /// Moves the event to the next time everyone is free.
    private func find(clashing: Bool) async {
        searching = true
        nothingFound = false
        defer { searching = false }
        let length = draft.end.timeIntervalSince(draft.start)
        let from = max(draft.start, Date())
        let until = from.addingTimeInterval(TimeInterval(Self.searchDays) * 86_400)
        do {
            let found = try await model.account.api.freeBusy(question.people, from: from, to: until, skipping: draft.event?.uid)
            // Where it already suits everyone, the time after that.
            let slot = findMeetingTime(busy: found.filter(\.isKnown).flatMap(\.busy), after: clashing ? from : from.addingTimeInterval(1800),
                                       until: until, length: length, in: calendar)
            if let slot { draft.move(to: slot) } else { nothingFound = true }
            failure = nil
        } catch {
            failure = settingsProblem(error)
        }
    }

    private func row(_ a: Availability) -> some View {
        let name = a.name.flatMap { $0.isEmpty ? nil : $0 } ?? a.email
        let busy = a.isKnown && a.isBusy(from: draft.start, to: draft.end)
        return VStack(alignment: .leading, spacing: 5) {
            HStack(spacing: 6) {
                if a.kind == "room" { Image(systemName: "door.left.hand.open").font(.caption).foregroundStyle(.secondary) }
                Text(name).font(.footnote).foregroundStyle(busy ? AnyShapeStyle(.red) : AnyShapeStyle(.primary)).lineLimit(1)
            }
            if a.isKnown {
                bar(a, busy: busy)
            } else {
                Text("Outside the workspace: not shared").font(.caption).foregroundStyle(.secondary)
            }
        }
        .accessibilityElement(children: .ignore)
        .accessibilityLabel(!a.isKnown ? Text(verbatim: name + ", ") + Text("Outside the workspace: not shared") : busy ? Text("\(name) is busy then") : Text("\(name) is free then"))
    }

    /// The working hours of the day, with what is taken and where the event is.
    private func bar(_ a: Availability, busy: Bool) -> some View {
        let day = question.day.start(in: calendar)
        let first = calendar.date(bySettingHour: Self.firstHour, minute: 0, second: 0, of: day) ?? day
        let last = calendar.date(bySettingHour: Self.lastHour, minute: 0, second: 0, of: day) ?? day
        let span = max(1, last.timeIntervalSince(first))
        func at(_ d: Date) -> CGFloat { CGFloat(min(1, max(0, d.timeIntervalSince(first) / span))) }
        return GeometryReader { g in
            ZStack(alignment: .leading) {
                Rectangle().fill(.quaternary)
                ForEach(Array(a.busy.enumerated()), id: \.offset) { _, b in
                    Rectangle().fill(.secondary).frame(width: g.size.width * (at(b.end) - at(b.start))).offset(x: g.size.width * at(b.start))
                }
                Rectangle()
                    .strokeBorder(busy ? Color.red : GmailPalette.accent, lineWidth: 2)
                    .frame(width: max(4, g.size.width * (at(draft.end) - at(draft.start))))
                    .offset(x: min(g.size.width - 4, g.size.width * at(draft.start)))
            }
            .clipShape(RoundedRectangle(cornerRadius: 4))
        }
        .frame(height: 14)
    }
}
