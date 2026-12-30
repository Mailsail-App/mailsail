import MailsailKit
import SwiftUI

// MARK: - Helpers

extension Color {
    /// A calendar's colour: #RRGGBB, without the alpha some apps add.
    init(calendar hex: String?) {
        let v = UInt32((hex ?? "").dropFirst().prefix(6), radix: 16) ?? 0x2563EB
        self.init(.sRGB, red: Double((v >> 16) & 0xFF) / 255, green: Double((v >> 8) & 0xFF) / 255, blue: Double(v & 0xFF) / 255)
    }
}

extension CalendarEvent {
    var title: String { summary.isEmpty ? String(localized: "(no title)") : summary }

    /// When it is, in full.
    var when: String {
        if allDay {
            // Whole days are the same dates everywhere.
            let last = max(start, end.addingTimeInterval(-86_400))
            var style = Date.FormatStyle(date: .complete, time: .omitted)
            style.timeZone = .gmt
            return last > start ? start.formatted(style) + " – " + last.formatted(style) : start.formatted(style)
        }
        guard end > start else { return start.formatted(date: .complete, time: .shortened) }
        return (start..<end).formatted(.interval.weekday(.wide).year().month().day().hour().minute())
    }

    /// Its hours, for a row under its day.
    var hours: String {
        if allDay { return String(localized: "All day") }
        guard end > start else { return start.formatted(date: .omitted, time: .shortened) }
        if Calendar.current.isDate(start, inSameDayAs: end.addingTimeInterval(-1)) { return (start..<end).formatted(.interval.hour().minute()) }
        return (start..<end).formatted(.interval.month().day().hour().minute())
    }
}

extension View {
    /// A calendar sheet: a small title on iOS, a size of its own on the Mac.
    @ViewBuilder func calendarSheet(_ title: LocalizedStringKey, height: CGFloat = 520) -> some View {
        #if os(macOS)
        navigationTitle(title).formStyle(.grouped).frame(width: 480, height: height)
        #else
        navigationTitle(title).navigationBarTitleDisplayMode(.inline)
        #endif
    }
}

private struct CloseButton: View {
    @Environment(\.dismiss) private var dismiss

    var body: some View {
        Button { dismiss() } label: { Image(systemName: "xmark") }
            .accessibilityLabel("Close")
            .accessibilityIdentifier("close")
    }
}

// MARK: - The calendar

/// An account's calendar: a month, a week, a day, or what comes next.
struct CalendarView: View {
    enum Mode: String, CaseIterable, Identifiable {
        case agenda, day, week, month
        var id: Self { self }

        var title: LocalizedStringKey {
            switch self {
            case .agenda: "Agenda"
            case .day: "Day"
            case .week: "Week"
            case .month: "Month"
            }
        }

        var icon: String {
            switch self {
            case .agenda: "list.bullet"
            case .day: "rectangle.portrait"
            case .week: "rectangle.split.3x1"
            case .month: "calendar"
            }
        }
    }

    @State private var model: CalendarModel
    @State private var day: Day
    /// The agenda's first day in view, which names the month at the top.
    @State private var agendaTop: Day?
    @AppStorage("calendarMode") private var mode = Mode.month
    @State private var opened: CalendarEvent?
    @State private var writing: NewEvent?
    @State private var choosing = false
    /// An event to open, from its reminder.
    @Binding private var link: CalendarLink?
    @Environment(AccountModel.self) private var accounts
    @Environment(\.scenePhase) private var scenePhase

    private struct NewEvent: Identifiable {
        let id = UUID()
        var draft: EventDraft
    }

    init(account: Account, link: Binding<CalendarLink?>) {
        _link = link
        let m = CalendarModel(account: account)
        _model = State(initialValue: m)
        _day = State(initialValue: Day(Date(), in: m.calendar))
    }

    private var today: Day { Day(Date(), in: model.calendar) }

    var body: some View {
        NavigationStack {
            VStack(spacing: 0) {
                period
                if let failure = model.failure { problem(failure) }
                content
            }
            .frame(maxWidth: .infinity, maxHeight: .infinity)
            .overlay(alignment: .bottomTrailing) { addButton }
            .navigationTitle("Calendar")
            #if os(iOS)
            .navigationBarTitleDisplayMode(.inline)
            #endif
            .toolbar {
                #if os(iOS)
                ToolbarItem(placement: .cancellationAction) { CloseButton() }
                #endif
                ToolbarItem(placement: .primaryAction) {
                    Menu {
                        Picker("View", selection: $mode) {
                            ForEach(Mode.allCases) { Label($0.title, systemImage: $0.icon).tag($0) }
                        }
                        .pickerStyle(.inline)
                        Button { choosing = true } label: { Label("Calendars", systemImage: "checklist") }
                    } label: {
                        Label("View", systemImage: mode.icon)
                    }
                    .accessibilityIdentifier("calendarView")
                }
            }
        }
        .task(id: link?.id) { follow() }
        .task(id: day.monthKey) { await read { await model.show(day) } }
        .onChange(of: scenePhase) { _, phase in
            if phase == .active { reload() }
        }
        .sheet(item: $opened) { e in
            EventView(model: model, event: e) { changed() }
        }
        .sheet(item: $writing) { w in
            EventEditor(model: model, draft: w.draft) { changed() }
        }
        .sheet(isPresented: $choosing) { CalendarsSheet(model: model) }
    }

    /// Shows the event of a tapped reminder on its day.
    private func follow() {
        guard let l = link, l.account == model.account.id else { return }
        link = nil
        day = l.event?.days(in: model.calendar).first ?? today
        // Not over an event being written.
        if writing == nil { opened = l.event }
    }

    private func changed() {
        reload()
        Task { await EventReminders.shared?.refresh(now: true) }
    }

    private func reload() {
        Task { await read { await model.reload(day) } }
    }

    private func read(_ f: @MainActor () async -> Void) async {
        await f()
        // Signed out from elsewhere: the app wipes the account.
        if let e = model.failure as? APIError, e.isSignedOut { accounts.handle(e, for: model.account) }
    }

    // MARK: Above the days

    private var period: some View {
        HStack(spacing: 4) {
            Text(title)
                .font(.title3.weight(.semibold))
                .lineLimit(1)
                .minimumScaleFactor(0.7)
                .accessibilityIdentifier("calendarPeriod")
            if model.loading { ProgressView().controlSize(.small).padding(.leading, 6) }
            Spacer(minLength: 8)
            Button("Today") { withAnimation { day = today } }
                .font(.subheadline.weight(.medium))
                .padding(.horizontal, 6)
                .frame(minHeight: 44)
                .accessibilityIdentifier("calendarToday")
            if mode != .agenda {
                stepButton(-1, "chevron.left", "Previous")
                stepButton(1, "chevron.right", "Next")
            }
        }
        .buttonStyle(.borderless)
        .padding(.leading, 16)
        .padding(.trailing, 8)
    }

    private func stepButton(_ n: Int, _ icon: String, _ label: LocalizedStringKey) -> some View {
        Button { step(n) } label: {
            Image(systemName: icon).font(.system(size: 15, weight: .semibold)).frame(width: 40, height: 44).contentShape(Rectangle())
        }
        .accessibilityLabel(label)
    }

    private func step(_ n: Int) {
        withAnimation {
            switch mode {
            case .agenda, .day: day = day.adding(n, in: model.calendar)
            case .week: day = day.adding(7 * n, in: model.calendar)
            case .month:
                let to = day.firstOfMonth.adding(n, .month, in: model.calendar)
                // This month opens on today, another on its first day.
                day = to.monthKey == today.monthKey ? today : to
            }
        }
    }

    private var title: String {
        let date = (mode == .agenda ? agendaTop ?? day : day).start(in: model.calendar)
        return mode == .day ? date.formatted(.dateTime.weekday(.wide).month().day()) : date.formatted(.dateTime.month(.wide).year())
    }

    private func problem(_ e: any Error) -> some View {
        HStack {
            Text(settingsProblem(e)).font(.footnote).foregroundStyle(.secondary)
            Spacer()
            Button("Try again") { reload() }.font(.footnote.weight(.semibold)).buttonStyle(.borderless)
        }
        .padding(.horizontal, 16)
        .padding(.bottom, 8)
    }

    // MARK: The days

    @ViewBuilder private var content: some View {
        switch mode {
        case .agenda:
            AgendaList(model: model, from: day, top: $agendaTop, open: { opened = $0 }, refresh: { await read { await model.reload(day) } })
                // From another day it starts over.
                .id(day)
                .onChange(of: day) { agendaTop = nil }
        case .day:
            TimeGrid(model: model, days: [day], open: { opened = $0 }, create: write)
                .simultaneousGesture(swipe)
        case .week:
            let first = day.startOfWeek(in: model.calendar)
            TimeGrid(model: model, days: (0..<7).map { first.adding($0, in: model.calendar) }, open: { opened = $0 }, create: write) { d in
                day = d
                mode = .day
            }
            .simultaneousGesture(swipe)
            // A week can reach into months that are not read yet.
            .task(id: first) { await read { await model.show(first) } }
        case .month:
            VStack(spacing: 0) {
                MonthGrid(model: model, day: $day).simultaneousGesture(swipe)
                Divider().padding(.top, 6)
                DayList(model: model, day: day, open: { opened = $0 })
                    .refreshable { await read { await model.reload(day) } }
            }
            .frame(maxWidth: 720)
        }
    }

    /// To the next or previous days with a flick to the side.
    private var swipe: some Gesture {
        DragGesture(minimumDistance: 30).onEnded { v in
            let x = v.translation.width
            guard abs(x) > 60, abs(x) > abs(v.translation.height) * 2 else { return }
            step(x < 0 ? 1 : -1)
        }
    }

    // MARK: A new event

    private var addButton: some View {
        Button { write(nil) } label: {
            Image(systemName: "plus")
                .font(.system(size: 22, weight: .semibold))
                .foregroundStyle(GmailPalette.onAccent)
                .frame(width: 56, height: 56)
                .background(GmailPalette.accent, in: RoundedRectangle(cornerRadius: 18, style: .continuous))
                .shadow(color: .black.opacity(0.18), radius: 8, y: 3)
        }
        .buttonStyle(.plain)
        .padding(20)
        .disabled(model.defaultCalendar == nil)
        .opacity(model.defaultCalendar == nil ? 0 : 1)
        .accessibilityLabel("New event")
        .accessibilityIdentifier("newEvent")
    }

    /// Starts an event at a time, or at the next hour of the day shown.
    private func write(_ at: Date?) {
        guard let calendar = model.defaultCalendar else { return }
        let c = model.calendar
        let start = at ?? {
            let next = c.date(byAdding: .hour, value: 1, to: Date()) ?? Date()
            let hour = day == today ? c.component(.hour, from: next) : 9
            let on = day == today ? Day(next, in: c) : day
            return c.date(bySettingHour: hour, minute: 0, second: 0, of: on.start(in: c)) ?? next
        }()
        writing = NewEvent(draft: EventDraft(calendarId: calendar.id, start: start))
    }
}

// MARK: - Rows

/// An event in a list.
private struct EventRow: View {
    let model: CalendarModel
    let event: CalendarEvent
    let open: @MainActor (CalendarEvent) -> Void

    var body: some View {
        Button { open(event) } label: {
            HStack(spacing: 12) {
                RoundedRectangle(cornerRadius: 2).fill(Color(calendar: model.calendar(of: event)?.color)).frame(width: 4)
                VStack(alignment: .leading, spacing: 2) {
                    Text(event.title).foregroundStyle(.primary).lineLimit(2).strikethrough(isDeclined(event, model))
                    Text(event.hours).font(.footnote).foregroundStyle(.secondary)
                    if !event.location.isEmpty { Text(event.location).font(.footnote).foregroundStyle(.secondary).lineLimit(1) }
                }
                Spacer(minLength: 0)
                if event.recurring { Image(systemName: "repeat").font(.caption).foregroundStyle(.tertiary).accessibilityHidden(true) }
            }
            .padding(.vertical, 8)
            .contentShape(Rectangle())
        }
        .buttonStyle(.plain)
        .accessibilityIdentifier("event")
    }
}

/// The user answered no.
@MainActor private func isDeclined(_ e: CalendarEvent, _ model: CalendarModel) -> Bool {
    let me = model.account.user.email.lowercased()
    return e.attendees.contains { $0.email.lowercased() == me && $0.status == "DECLINED" }
}

private struct DayList: View {
    let model: CalendarModel
    let day: Day
    let open: @MainActor (CalendarEvent) -> Void

    var body: some View {
        ScrollView {
            LazyVStack(alignment: .leading, spacing: 0) {
                Text(day.start(in: model.calendar), format: .dateTime.weekday(.wide).month().day())
                    .font(.subheadline.weight(.semibold))
                    .foregroundStyle(.secondary)
                    .padding(.vertical, 10)
                let events = model.events(on: day)
                ForEach(events) { EventRow(model: model, event: $0, open: open) }
                if events.isEmpty, model.knows(day) { Text("Nothing planned").foregroundStyle(.secondary).padding(.vertical, 8) }
            }
            .padding(.horizontal, 16)
            .padding(.bottom, 90)
            .frame(maxWidth: .infinity, alignment: .leading)
        }
    }
}

/// What comes from a day on, up to a year ahead.
private struct AgendaList: View {
    let model: CalendarModel
    let from: Day
    /// The first day in view.
    @Binding var top: Day?
    let open: @MainActor (CalendarEvent) -> Void
    let refresh: @MainActor () async -> Void
    /// Months shown after the first.
    @State private var more = 1

    private var days: [Day] {
        let end = from.firstOfMonth.adding(more + 1, .month, in: model.calendar)
        var out: [Day] = [], d = from
        while d < end {
            if !model.events(on: d).isEmpty { out.append(d) }
            d = d.adding(1, in: model.calendar)
        }
        return out
    }

    var body: some View {
        ScrollView {
            LazyVStack(alignment: .leading, spacing: 0) {
                let days = days
                ForEach(days, id: \.self) { d in
                    // A day as one item, so the scroll position tells the day at the top.
                    VStack(alignment: .leading, spacing: 0) {
                        Text(d.start(in: model.calendar), format: .dateTime.weekday(.wide).month().day())
                            .font(.subheadline.weight(.semibold))
                            .foregroundStyle(d == Day(Date(), in: model.calendar) ? GmailPalette.accent : .secondary)
                            .padding(.top, 14)
                            .padding(.bottom, 4)
                        ForEach(model.events(on: d)) { EventRow(model: model, event: $0, open: open) }
                    }
                }
                if more < 12, model.failure == nil {
                    ProgressView()
                        .frame(maxWidth: .infinity)
                        .padding(20)
                        .task(id: more) {
                            let last = from.firstOfMonth.adding(more, .month, in: model.calendar)
                            await model.show(last)
                            if !Task.isCancelled, model.failure == nil, model.knows(last) { more += 1 }
                        }
                } else if days.isEmpty, model.failure == nil {
                    Text("Nothing planned").foregroundStyle(.secondary).padding(.vertical, 20)
                }
            }
            .scrollTargetLayout()
            .padding(.horizontal, 16)
            .padding(.bottom, 90)
            .frame(maxWidth: 720, alignment: .leading)
            .frame(maxWidth: .infinity)
        }
        .scrollPosition(id: $top, anchor: .top)
        .refreshable { await refresh() }
    }
}

// MARK: - Month

private struct MonthGrid: View {
    let model: CalendarModel
    @Binding var day: Day

    var body: some View {
        let c = model.calendar
        let days = day.monthGrid(in: c)
        let today = Day(Date(), in: c)
        LazyVGrid(columns: Array(repeating: GridItem(.flexible(), spacing: 0), count: 7), spacing: 2) {
            ForEach(0..<7, id: \.self) { i in
                Text(days[i].start(in: c), format: .dateTime.weekday(.narrow))
                    .font(.caption2.weight(.semibold))
                    .foregroundStyle(.secondary)
                    .frame(height: 20)
                    .accessibilityHidden(true)
            }
            ForEach(days, id: \.self) { d in cell(d, today: today) }
        }
        .padding(.horizontal, 8)
    }

    private func cell(_ d: Day, today: Day) -> some View {
        let events = model.events(on: d)
        let chosen = d == day
        return Button { withAnimation { day = d } } label: {
            VStack(spacing: 3) {
                Text(verbatim: "\(d.day)")
                    .font(.callout.weight(d == today || chosen ? .semibold : .regular))
                    .monospacedDigit()
                    .foregroundStyle(ink(d, chosen: chosen, today: today))
                    .frame(width: 32, height: 32)
                    .background(chosen ? GmailPalette.accent : .clear, in: Circle())
                HStack(spacing: 3) {
                    ForEach(colors(events), id: \.self) { Circle().fill(Color(calendar: $0)).frame(width: 5, height: 5) }
                }
                .frame(height: 5)
            }
            .frame(maxWidth: .infinity, minHeight: 44)
            .contentShape(Rectangle())
        }
        .buttonStyle(.plain)
        .accessibilityLabel(Text(d.start(in: model.calendar), format: .dateTime.weekday(.wide).month(.wide).day()))
        .accessibilityValue(events.isEmpty ? Text(verbatim: "") : Text("\(events.count) events"))
        .accessibilityAddTraits(chosen ? .isSelected : [])
    }

    private func ink(_ d: Day, chosen: Bool, today: Day) -> Color {
        if chosen { return GmailPalette.onAccent }
        if d == today { return GmailPalette.accent }
        return d.month == day.month ? .primary : .secondary.opacity(0.6)
    }

    /// Up to three calendars with something on a day.
    private func colors(_ events: [CalendarEvent]) -> [String] {
        var out: [String] = []
        for e in events {
            let c = model.calendar(of: e)?.color ?? ""
            if !out.contains(c) { out.append(c) }
        }
        return Array(out.prefix(3))
    }
}

// MARK: - Hours

/// Days side by side, by the hour.
private struct TimeGrid: View {
    let model: CalendarModel
    let days: [Day]
    let open: @MainActor (CalendarEvent) -> Void
    let create: @MainActor (Date) -> Void
    var show: (@MainActor (Day) -> Void)?

    private let hour: CGFloat = 52
    private let gutter: CGFloat = 48
    private var single: Bool { days.count == 1 }

    var body: some View {
        VStack(spacing: 0) {
            if !single { header }
            allDay
            Divider()
            ScrollViewReader { scroll in
                ScrollView {
                    HStack(alignment: .top, spacing: 0) {
                        hours
                        ForEach(days, id: \.self) { column($0) }
                    }
                    .padding(.top, 8)
                    .padding(.bottom, 90)
                }
                .onAppear {
                    let now = model.calendar.component(.hour, from: Date())
                    scroll.scrollTo(days.contains(Day(Date(), in: model.calendar)) ? max(0, now - 1) : 7, anchor: .top)
                }
            }
        }
    }

    private var header: some View {
        let today = Day(Date(), in: model.calendar)
        return HStack(spacing: 0) {
            Color.clear.frame(width: gutter, height: 1)
            ForEach(days, id: \.self) { d in
                let date = d.start(in: model.calendar)
                Button { show?(d) } label: {
                    VStack(spacing: 2) {
                        Text(date, format: .dateTime.weekday(.narrow)).font(.caption2).foregroundStyle(.secondary)
                        Text(verbatim: "\(d.day)")
                            .font(.subheadline.weight(.semibold))
                            .foregroundStyle(d == today ? GmailPalette.onAccent : Color.primary)
                            .frame(width: 28, height: 28)
                            .background(d == today ? GmailPalette.accent : .clear, in: Circle())
                    }
                    .frame(maxWidth: .infinity)
                    .contentShape(Rectangle())
                }
                .buttonStyle(.plain)
                .accessibilityLabel(Text(date, format: .dateTime.weekday(.wide).month(.wide).day()))
            }
        }
        .padding(.bottom, 4)
    }

    @ViewBuilder private var allDay: some View {
        let long = days.map { d in model.events(on: d).filter { $0.isLong(in: model.calendar) } }
        if long.contains(where: { !$0.isEmpty }) {
            HStack(alignment: .top, spacing: 0) {
                Color.clear.frame(width: gutter, height: 1)
                ForEach(Array(long.enumerated()), id: \.offset) { _, events in
                    VStack(spacing: 2) {
                        ForEach(events.prefix(4)) { block($0).frame(height: single ? 28 : 20) }
                        if events.count > 4 { Text(verbatim: "+\(events.count - 4)").font(.caption2).foregroundStyle(.secondary) }
                    }
                    .frame(maxWidth: .infinity)
                    .padding(.horizontal, 1)
                }
            }
            .padding(.bottom, 6)
        }
    }

    private var hours: some View {
        VStack(spacing: 0) {
            ForEach(0..<24, id: \.self) { h in
                Text(model.calendar.date(bySettingHour: h, minute: 0, second: 0, of: days[0].start(in: model.calendar)) ?? Date(), format: .dateTime.hour())
                    .font(.caption2)
                    .foregroundStyle(.secondary)
                    .lineLimit(1)
                    .minimumScaleFactor(0.7)
                    .opacity(h == 0 ? 0 : 1)
                    .offset(y: -7)
                    .frame(width: gutter - 6, height: hour, alignment: .topTrailing)
                    .padding(.trailing, 6)
                    .id(h)
            }
        }
        .accessibilityHidden(true)
    }

    private func column(_ d: Day) -> some View {
        let placed = PlacedEvent.layout(model.events(on: d).filter { !$0.isLong(in: model.calendar) }, in: model.calendar)
        return GeometryReader { g in
            ZStack(alignment: .topLeading) {
                VStack(spacing: 0) {
                    ForEach(0..<24, id: \.self) { _ in
                        VStack(spacing: 0) {
                            Divider()
                            Spacer(minLength: 0)
                        }
                        .frame(height: hour)
                    }
                }
                .contentShape(Rectangle())
                .onTapGesture { at in
                    let half = min(47, max(0, Int(at.y / hour * 2)))
                    let start = d.start(in: model.calendar)
                    create(model.calendar.date(bySettingHour: half / 2, minute: half % 2 * 30, second: 0, of: start) ?? start)
                }
                ForEach(placed) { p in
                    let width = g.size.width / CGFloat(p.columns)
                    block(p.event)
                        .frame(width: max(0, width - 2), height: CGFloat(p.height) / 60 * hour - 1)
                        .offset(x: width * CGFloat(p.column) + 1, y: CGFloat(p.top) / 60 * hour)
                }
                if d == Day(Date(), in: model.calendar) { now }
            }
        }
        .frame(maxWidth: .infinity)
        .frame(height: 24 * hour)
        .overlay(alignment: .leading) { Divider() }
    }

    private var now: some View {
        TimelineView(.everyMinute) { t in
            let c = model.calendar.dateComponents([.hour, .minute], from: t.date)
            Rectangle()
                .fill(.red)
                .frame(height: 1.5)
                .overlay(alignment: .leading) { Circle().fill(.red).frame(width: 7, height: 7).offset(x: -3) }
                .offset(y: (CGFloat(c.hour ?? 0) + CGFloat(c.minute ?? 0) / 60) * hour)
        }
        .allowsHitTesting(false)
        .accessibilityHidden(true)
    }

    private func block(_ e: CalendarEvent) -> some View {
        let color = Color(calendar: model.calendar(of: e)?.color)
        return Button { open(e) } label: {
            Text(e.title)
                .font(single ? .footnote.weight(.medium) : .caption2.weight(.medium))
                .strikethrough(isDeclined(e, model))
                .foregroundStyle(.primary)
                .padding(.leading, 6)
                .padding(.trailing, 2)
                .padding(.vertical, 2)
                .frame(maxWidth: .infinity, maxHeight: .infinity, alignment: .topLeading)
                .background(color.opacity(0.22))
                .overlay(alignment: .leading) { color.frame(width: 3) }
                .clipShape(RoundedRectangle(cornerRadius: 4, style: .continuous))
                .contentShape(Rectangle())
        }
        .buttonStyle(.plain)
        .accessibilityLabel(Text(verbatim: "\(e.title), \(e.hours)"))
        .accessibilityIdentifier("event")
    }
}

// MARK: - Which calendars

private struct CalendarsSheet: View {
    let model: CalendarModel
    @Environment(\.dismiss) private var dismiss

    var body: some View {
        NavigationStack {
            Form {
                ForEach(model.calendars) { c in
                    Toggle(isOn: Binding(get: { !model.hidden.contains(c.id) }, set: { model.setHidden(c.id, !$0) })) {
                        HStack(spacing: 10) {
                            Circle().fill(Color(calendar: c.color)).frame(width: 12, height: 12)
                            VStack(alignment: .leading, spacing: 1) {
                                Text(c.name)
                                if c.access != "owner" {
                                    Text(c.ownerName.isEmpty ? c.ownerEmail : c.ownerName).font(.footnote).foregroundStyle(.secondary)
                                }
                            }
                        }
                    }
                }
            }
            .calendarSheet("Calendars", height: 380)
            .toolbar { ToolbarItem(placement: .confirmationAction) { Button("Done") { dismiss() } } }
        }
        #if os(iOS)
        .presentationDetents([.medium, .large])
        #endif
    }
}

// MARK: - An event

/// One event, to read, change or delete.
struct EventView: View {
    let model: CalendarModel
    let event: CalendarEvent
    let changed: @MainActor () -> Void
    @State private var editing = false
    @State private var deleting = false
    @State private var busy = false
    @State private var failure: String?
    @Environment(\.dismiss) private var dismiss

    var body: some View {
        NavigationStack {
            Form {
                Section {
                    VStack(alignment: .leading, spacing: 6) {
                        Text(event.title).font(.title3.weight(.semibold)).textSelection(.enabled)
                        Text(event.when).font(.subheadline)
                    }
                    // A row like the ones under it.
                    if let r = event.rrule, !r.isEmpty { Label(EventEditor.repeatName(event.repeatKind), systemImage: "repeat") }
                    if !event.location.isEmpty { Label { linked(event.location) } icon: { Image(systemName: "mappin.and.ellipse") } }
                    if let m = event.alarms.first { Label(EventEditor.reminderName(m), systemImage: "bell") }
                    if let c = model.calendar(of: event) {
                        Label { Text(c.name) } icon: { Circle().fill(Color(calendar: c.color)).frame(width: 12, height: 12) }
                    }
                    if let failure { Text(failure).font(.footnote).foregroundStyle(.red) }
                }
                if !event.attendees.isEmpty {
                    Section("Guests") { ForEach(event.attendees, id: \.email, content: guest) }
                }
                if !event.description.isEmpty { Section("Description") { linked(event.description) } }
                if model.canChange(event) {
                    Button("Delete event", role: .destructive) { deleting = true }
                        .accessibilityIdentifier("deleteEvent")
                        .confirmationDialog("Delete this event?", isPresented: $deleting, titleVisibility: .visible) {
                            if event.isOccurrence {
                                Button("This event only", role: .destructive) { delete(only: true) }
                                Button("All events in the series", role: .destructive) { delete(only: false) }
                            } else {
                                Button("Delete", role: .destructive) { delete(only: false) }
                            }
                        }
                }
            }
            .disabled(busy)
            .calendarSheet("Event")
            .toolbar {
                ToolbarItem(placement: .cancellationAction) { CloseButton() }
                if model.canChange(event) {
                    ToolbarItem(placement: .primaryAction) {
                        Button("Edit") { editing = true }.disabled(busy).accessibilityIdentifier("editEvent")
                    }
                }
            }
        }
        .sheet(isPresented: $editing) {
            EventEditor(model: model, draft: EventDraft(event)) {
                changed()
                dismiss()
            }
        }
    }

    private func guest(_ p: EventPerson) -> some View {
        HStack {
            VStack(alignment: .leading, spacing: 1) {
                Text(p.name.flatMap { $0.isEmpty ? nil : $0 } ?? p.email).lineLimit(1)
                if p.email == event.organizer?.email { Text("Organizer").font(.footnote).foregroundStyle(.secondary) }
            }
            Spacer()
            switch p.status {
            case "ACCEPTED": Label("Going", systemImage: "checkmark.circle.fill").foregroundStyle(.green)
            case "DECLINED": Label("Not going", systemImage: "xmark.circle.fill").foregroundStyle(.red)
            case "TENTATIVE": Label("Maybe", systemImage: "questionmark.circle.fill").foregroundStyle(.orange)
            default: Text("No answer").foregroundStyle(.secondary)
            }
        }
        .font(.subheadline)
    }

    /// Text with its links to tap, such as a meeting's address.
    private func linked(_ s: String) -> some View {
        var text = AttributedString(s)
        if let find = try? NSDataDetector(types: NSTextCheckingResult.CheckingType.link.rawValue) {
            for m in find.matches(in: s, range: NSRange(s.startIndex..., in: s)) {
                guard let url = m.url, ["http", "https", "mailto", "tel"].contains(url.scheme ?? ""), let r = Range(m.range, in: s),
                      let from = AttributedString.Index(r.lowerBound, within: text), let to = AttributedString.Index(r.upperBound, within: text) else { continue }
                text[from..<to].link = url
            }
        }
        return Text(text).textSelection(.enabled)
    }

    private func delete(only: Bool) {
        busy = true
        Task {
            defer { busy = false }
            do {
                try await model.delete(event, only: only)
                changed()
                dismiss()
            } catch {
                failure = settingsProblem(error)
            }
        }
    }
}
