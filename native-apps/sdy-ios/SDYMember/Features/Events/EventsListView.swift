import SwiftUI

struct EventsListView: View {
    enum Filter: String, CaseIterable, Identifiable {
        case upcoming, past
        var id: String { rawValue }
        var title: String { self == .upcoming ? "Удахгүй" : "Өнгөрсөн" }
    }

    /// Every branch's events (events 1.8.0), or only one's own.
    enum Scope: String, CaseIterable, Identifiable {
        case all, branch
        var id: String { rawValue }
        var title: String { self == .all ? "Бүх салбар" : "Миний салбар" }
    }

    @EnvironmentObject var app: AppModel
    @StateObject private var loader = Loader<[EventRecord]> { try await APIClient.shared.events().events }
    @State private var filter: Filter = .upcoming
    @State private var scope: Scope = .all
    @State private var creating = false

    var body: some View {
        NavigationStack(path: $app.eventsPath) {
            HeroScaffold(heroHeight: 230, onRefresh: { await loader.load() },
                         compact: AnyView(Text("Арга хэмжээ").font(.headline).foregroundStyle(.white)),
                         pinned: app.can(Permission.manageEvents) ? AnyView(HStack {
                             Spacer()
                             GlassCircleButton(systemImage: "plus", label: "Арга хэмжээ нэмэх") { creating = true }
                         }) : nil) {
                HeroTitle(title: "Арга хэмжээ", subtitle: app.me?.tenantName)
            } content: {
                if let events = loader.value {
                    list(events)
                } else if let error = loader.error {
                    ErrorStateView(error: error) { Task { await loader.load() } }
                } else {
                    SkeletonCards(count: 4)
                }
            }
            .toolbar(.hidden, for: .navigationBar)
            .navigationDestination(for: String.self) { id in EventDetailView(eventID: id) }
            .offlineBanner()
            .sheet(isPresented: $creating) {
                EventEditorView { saved in
                    Task { await loader.load() }
                    app.eventsPath.append(saved.id)
                }
                .environmentObject(app)
            }
        }
        .task { await loader.loadIfNeeded() }
    }

    @ViewBuilder
    private func list(_ events: [EventRecord]) -> some View {
        let shown = filtered(events)
        FilterBar(selection: $filter)
            .rise(0)
        if events.contains(where: \.guest) {
            ScopeBar(selection: $scope)
                .rise(0)
        }
        if shown.isEmpty {
            DarkCard {
                VStack(spacing: 10) {
                    Image(systemName: "calendar").font(.system(size: 34)).foregroundStyle(Theme.secondaryText)
                    Text(filter == .upcoming ? "Удахгүй болох арга хэмжээ алга" : "Өнгөрсөн арга хэмжээ алга")
                        .font(.headline).foregroundStyle(.white)
                    Text(filter == .upcoming ? "Салбарууд шинэ арга хэмжээ зарлахад энд гарна. Доош татаж шинэчилнэ үү." : "Болж өнгөрсөн арга хэмжээ энд харагдана.")
                        .font(.subheadline).foregroundStyle(Theme.secondaryText).multilineTextAlignment(.center)
                }
                .frame(maxWidth: .infinity)
                .padding(.vertical, 18)
            }
            .rise(1)
        } else {
            ForEach(Array(shown.enumerated()), id: \.element.id) { index, event in
                NavigationLink(value: event.id) { EventRow(event: event) }
                    .buttonStyle(PressableStyle(scale: 0.98))
                    .rise(index + 1)
            }
        }
    }

    private func filtered(_ events: [EventRecord]) -> [EventRecord] {
        Self.filter(scope == .branch ? events.filter { !$0.guest } : events, filter)
    }

    /// Upcoming until an event has ended (EventRecord.isPast), soonest first;
    /// past ones latest first.
    static func filter(_ events: [EventRecord], _ filter: Filter, now: Date = Date()) -> [EventRecord] {
        switch filter {
        case .upcoming:
            return events.filter { !$0.isPast(now: now) }
                .sorted { ($0.startDate ?? .distantFuture) < ($1.startDate ?? .distantFuture) }
        case .past:
            return events.filter { $0.isPast(now: now) }
                .sorted { ($0.startDate ?? .distantPast) > ($1.startDate ?? .distantPast) }
        }
    }
}

/// All branches / my branch, a quieter switch under FilterBar.
struct ScopeBar: View {
    @Binding var selection: EventsListView.Scope

    var body: some View {
        HStack(spacing: 8) {
            ForEach(EventsListView.Scope.allCases) { item in
                Button {
                    withAnimation(.easeOut(duration: 0.2)) { selection = item }
                    Haptics.tap()
                } label: {
                    Text(item.title)
                        .font(.footnote.weight(.semibold))
                        .foregroundStyle(selection == item ? .white : Theme.secondaryText)
                        .padding(.horizontal, 14)
                        .frame(minHeight: 34)
                        .background(selection == item ? Theme.accent.opacity(0.9) : Theme.card, in: Capsule())
                        .overlay(Capsule().strokeBorder(.white.opacity(0.06), lineWidth: 1))
                        .contentShape(Capsule())
                }
                .buttonStyle(.plain)
                .accessibilityAddTraits(selection == item ? .isSelected : [])
            }
            Spacer()
        }
    }
}

/// Upcoming / past, as a capsule switch whose knob slides between the two.
struct FilterBar: View {
    @Binding var selection: EventsListView.Filter
    @Namespace private var knob

    var body: some View {
        HStack(spacing: 4) {
            ForEach(EventsListView.Filter.allCases) { item in
                Button {
                    withAnimation(.spring(response: 0.35, dampingFraction: 0.8)) { selection = item }
                    Haptics.tap()
                } label: {
                    Text(item.title)
                        .font(.subheadline.weight(.semibold))
                        .foregroundStyle(selection == item ? .black : .white)
                        .frame(maxWidth: .infinity, minHeight: 40)
                        .background {
                            if selection == item {
                                Capsule().fill(.white).matchedGeometryEffect(id: "knob", in: knob)
                            }
                        }
                        .contentShape(Capsule())
                }
                .buttonStyle(.plain)
                .accessibilityAddTraits(selection == item ? .isSelected : [])
            }
        }
        .padding(4)
        .background(Theme.card, in: Capsule())
        .overlay(Capsule().strokeBorder(.white.opacity(0.06), lineWidth: 1))
    }
}

struct EventRow: View {
    let event: EventRecord

    var body: some View {
        VStack(spacing: 0) {
            if event.hasBanner {
                EventBanner(eventID: event.id, version: event.bannerVersion, height: 150)
            }
            row
        }
        .background(Theme.card, in: RoundedRectangle(cornerRadius: 24, style: .continuous))
        .clipShape(RoundedRectangle(cornerRadius: 24, style: .continuous))
        .overlay(RoundedRectangle(cornerRadius: 24, style: .continuous).strokeBorder(.white.opacity(0.06), lineWidth: 1))
        .accessibilityElement(children: .combine)
    }

    private var row: some View {
        HStack(alignment: .top, spacing: 14) {
            VStack(spacing: 2) {
                Text(day).font(.system(size: 22, weight: .bold, design: .rounded)).foregroundStyle(.black)
                Text(month).font(.caption2.weight(.semibold)).foregroundStyle(.black.opacity(0.55))
                    .lineLimit(1).minimumScaleFactor(0.7)
            }
            .frame(width: 52, height: 58)
            .background(.white, in: RoundedRectangle(cornerRadius: 15, style: .continuous))
            .accessibilityHidden(true)

            VStack(alignment: .leading, spacing: 6) {
                if !event.branchName.isEmpty {
                    Text(event.branchName)
                        .font(.caption.weight(.semibold))
                        .foregroundStyle(event.guest ? Theme.accent : Theme.secondaryText)
                        .lineLimit(1)
                }
                Text(event.title).font(.headline).foregroundStyle(event.status == "cancelled" ? Theme.secondaryText : .white)
                    .strikethrough(event.status == "cancelled")
                    .multilineTextAlignment(.leading)
                Label(Formatters.relative(event.startsAt), systemImage: "clock")
                    .font(.subheadline).foregroundStyle(Theme.secondaryText)
                if !event.location.isEmpty {
                    Label(event.location, systemImage: "mappin.and.ellipse")
                        .font(.subheadline).foregroundStyle(Theme.secondaryText).lineLimit(1)
                }
                // One line for the count; the chips get a line of their own.
                Label(event.capacityShort, systemImage: "person.2").font(.caption).foregroundStyle(Theme.secondaryText)
                    .lineLimit(1).minimumScaleFactor(0.85)
                let chips = event.status != "planned" || StatusChip.attendance(event.myStatus) != nil || (event.isFull && event.isOpen)
                if chips {
                    HStack(spacing: 6) {
                        if event.status != "planned" { StatusChip.eventStatus(event.status) }
                        if let chip = StatusChip.attendance(event.myStatus) { chip }
                        else if event.isFull && event.isOpen { StatusChip(text: "Дүүрсэн", systemImage: "person.fill.xmark", tone: .danger) }
                    }
                }
            }
            Image(systemName: "chevron.right").font(.footnote.weight(.semibold)).foregroundStyle(Theme.tertiaryText)
                .padding(.top, 4)
        }
        .padding(16)
        .frame(maxWidth: .infinity, alignment: .leading)
    }

    private var date: Date? { event.startDate }
    // Ulaanbaatar's day, as in the time below it, wherever the phone is set.
    private var day: String { date.map { String(Formatters.dayMonth($0).day) } ?? "—" }
    private var month: String {
        guard let date else { return "" }
        return "\(Formatters.dayMonth(date).month) сар"
    }
}
