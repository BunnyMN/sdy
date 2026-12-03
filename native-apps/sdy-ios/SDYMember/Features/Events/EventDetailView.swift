import SwiftUI

struct EventDetailView: View {
    let eventID: String
    @EnvironmentObject var app: AppModel
    @StateObject private var loader: Loader<EventRecord>
    @StateObject private var discussion: DiscussionModel
    @StateObject private var tasks: TasksModel
    @StateObject private var nominations: NominationsModel
    @State private var busy = false
    @State private var notice: NoticeView?
    @State private var confirmWithdraw = false
    @State private var participants: [Participant]?
    @State private var participantsError: String?
    @State private var showParticipants = false
    @State private var editing = false
    @State private var showingQR = false
    @State private var payingTicket = false

    init(eventID: String) {
        self.eventID = eventID
        _loader = StateObject(wrappedValue: Loader { try await APIClient.shared.event(eventID) })
        _discussion = StateObject(wrappedValue: DiscussionModel(eventID: eventID))
        _tasks = StateObject(wrappedValue: TasksModel(eventID: eventID))
        _nominations = StateObject(wrappedValue: NominationsModel(eventID: eventID))
    }

    var body: some View {
        LoadingView(loader: loader, skeletonRows: 4) { event in content(event) }
            // The title is the card's headline; the bar does not repeat it.
            .navigationTitle("Арга хэмжээ")
            .navigationBarTitleDisplayMode(.inline)
            .offlineBanner()
            .task {
                await loader.loadIfNeeded()
                await nominations.load()
                await loadBranchSections()
            }
            .onChange(of: app.resumeTick) { _, _ in discussion.resume() }
            .confirmationDialog("Бүртгэлээ цуцлах уу?", isPresented: $confirmWithdraw, titleVisibility: .visible) {
                Button("Бүртгэл цуцлах", role: .destructive) { Task { await withdraw() } }
                Button("Буцах", role: .cancel) {}
            } message: {
                Text("Дахин бүртгүүлэхэд суудал үлдсэн байх шаардлагатай.")
            }
            .sheet(item: $discussion.signing, onDismiss: { discussion.signingSheetDismissed() }) { _ in
                VoteSigningSheet(model: discussion)
                    .interactiveDismissDisabled(discussion.signing?.phase == .waiting)
            }
    }

    /// Тэргүүн, Дэд тэргүүн, Нарийн бичиг: edit, confirm attendance (which
    /// awards the points) and show the check-in code.
    @ViewBuilder
    private func organiserSection(_ event: EventRecord) -> some View {
        Section {
            Button { editing = true } label: { Label("Засах", systemImage: "pencil") }
            NavigationLink { AttendanceManageView(event: event) } label: { Label("Ирц ба оноо батлах", systemImage: "checkmark.seal") }
            if event.isOpen {
                Button { showingQR = true } label: { Label("Ирцийн QR код", systemImage: "qrcode") }
            }
        } header: {
            Text("Зохион байгуулагч")
        }
        .disabled(app.isOffline)
        .sheet(isPresented: $editing) {
            EventEditorView(event: event) { _ in Task { await loader.load() } }
                .environmentObject(app)
        }
        .fullScreenCover(isPresented: $showingQR) { CheckinQRView(event: event).environmentObject(app) }
    }

    @ViewBuilder
    private func content(_ event: EventRecord) -> some View {
        List {
            if event.hasBanner {
                Section {
                    EventBanner(eventID: event.id, version: event.bannerVersion, height: 220)
                        .listRowInsets(EdgeInsets())
                }
            }
            Section {
                VStack(alignment: .leading, spacing: 10) {
                    HStack(spacing: 6) {
                        StatusChip.eventStatus(event.status)
                        if let chip = StatusChip.attendance(event.myStatus) { chip }
                        if event.isFull && event.isOpen { StatusChip(text: "Хүний тоо дүүрсэн", systemImage: "person.fill.xmark", tone: .danger) }
                    }
                    Text(event.title).font(.title2.bold())
                    if !event.description.isEmpty {
                        Text(event.description).font(.body)
                    }
                }
                .padding(.vertical, 4)
                LabeledContent {
                    Text(Formatters.range(event.startsAt, event.endsAt))
                        .multilineTextAlignment(.trailing)
                } label: { Label("Хэзээ", systemImage: "clock") }
                if !event.location.isEmpty {
                    LabeledContent { Text(event.location).multilineTextAlignment(.trailing) } label: { Label("Хаана", systemImage: "mappin.and.ellipse") }
                }
                if !event.branchName.isEmpty {
                    LabeledContent {
                        Text(event.branchName).multilineTextAlignment(.trailing)
                            .foregroundStyle(event.guest ? Theme.accent : .secondary)
                    } label: { Label("Салбар", systemImage: "building.2") }
                }
                LabeledContent { Text(event.capacityText).monospacedDigit() } label: { Label("Оролцогч", systemImage: "person.2") }
                if let points = event.pointsValue, points > 0 {
                    LabeledContent { Text(Formatters.points(points)) } label: { Label("Ирцийн оноо", systemImage: "star") }
                }
            }

            if app.can(Permission.manageEvents) && !event.guest { organiserSection(event) }

            registrationSection(event)

            // events 1.9.0 extras, for members and guests alike.
            if TicketSection.shows(event) {
                TicketSection(event: event, paying: $payingTicket) { await loader.load() }
            }
            if !event.agenda.isEmpty { AgendaSection(items: event.agenda) }
            NominationsSection(model: nominations)
            if event.hasRaffle { RaffleSection(eventID: event.id) }
            if !event.photosUrl.isEmpty { PhotosSection(url: event.photosUrl) }

            if event.guest {
                // Another branch's event (1.8.0): its discussion, tasks and
                // participant list are that branch's own.
                Section {
                    Label("Энэ арга хэмжээг \(event.branchName.isEmpty ? "өөр салбар" : event.branchName) зохион байгуулж байна. Та бүртгүүлж, QR кодоор ирцээ бүртгүүлэн оноо авна — оноо таны салбарт тоологдоно.",
                          systemImage: "building.2")
                        .font(.footnote)
                        .foregroundStyle(.secondary)
                }
            } else if !event.myStatus.isEmpty {
                DiscussionSection(model: discussion)
                TasksSection(model: tasks, closed: !event.isOpen)
            } else {
                TasksSection(model: tasks, closed: !event.isOpen)
                DiscussionSection(model: discussion)
            }

            if !event.guest {
            Section {
                DisclosureGroup(isExpanded: $showParticipants) {
                    if let participants {
                        if participants.isEmpty {
                            Text("Одоогоор бүртгүүлсэн хүн алга.").foregroundStyle(.secondary)
                        }
                        ForEach(participants) { p in
                            HStack {
                                Text(p.name.isEmpty ? "—" : p.name)
                                Spacer()
                                Text(Labels.attendance(p.status)).font(.caption).foregroundStyle(.secondary)
                            }
                        }
                    } else if let participantsError {
                        Text(participantsError).font(.footnote).foregroundStyle(.secondary)
                    } else {
                        ProgressView()
                    }
                } label: {
                    Label("Оролцогчид (\(event.registeredCount))", systemImage: "person.3")
                }
                .onChange(of: showParticipants) { _, open in
                    if open && participants == nil { Task { await loadParticipants() } }
                }
            }
            }
        }
        .listStyle(.insetGrouped)
        .silkListBackground()
        .refreshable {
            await loader.load()
            await nominations.load()
            await loadBranchSections()
        }
    }

    /// The discussion and tasks exist only on one's own branch's events.
    private func loadBranchSections() async {
        guard let event = loader.value, !event.guest else { return }
        await discussion.load()
        await tasks.load()
    }

    @ViewBuilder
    private func registrationSection(_ event: EventRecord) -> some View {
        Section {
            if let notice { notice }
            if event.myStatus == "registered" {
                Label("Та бүртгүүлсэн байна. Арга хэмжээн дээр QR уншуулж ирцээ батлаарай.", systemImage: "checkmark.circle.fill")
                    .foregroundStyle(.green)
                if event.isOpen {
                    Button("Бүртгэл цуцлах", role: .destructive) { confirmWithdraw = true }
                        .frame(minHeight: Theme.minTap)
                        .disabled(busy || app.isOffline)
                }
            } else if event.myStatus == "attended" {
                Label("Таны ирц баталгаажсан.", systemImage: "checkmark.seal.fill").foregroundStyle(.green)
            } else if event.myStatus == "absent" {
                Label("Ирээгүй гэж тэмдэглэгдсэн.", systemImage: "xmark.circle").foregroundStyle(.orange)
            } else if event.isOpen && !event.isFull {
                Button {
                    Task { await register() }
                } label: {
                    HStack {
                        Spacer()
                        if busy { ProgressView().tint(.white) }
                        else if event.hasTicket { Label("Тасалбар авах · \(Formatters.money(event.ticketPrice))", systemImage: "ticket.fill").bold() }
                        else { Label("Бүртгүүлэх", systemImage: "plus.circle.fill").bold() }
                        Spacer()
                    }
                        .frame(minHeight: 48)
                }
                .buttonStyle(.borderedProminent)
                .listRowInsets(EdgeInsets(top: 8, leading: 16, bottom: 8, trailing: 16))
                .disabled(busy || app.isOffline)
            } else if event.isFull {
                Label("Хүний тоо дүүрсэн тул бүртгэл хаагдсан.", systemImage: "person.fill.xmark").foregroundStyle(.secondary)
            } else {
                Label("Бүртгэл хаагдсан.", systemImage: "lock").foregroundStyle(.secondary)
            }
        } header: {
            Text("Миний бүртгэл")
        }
    }

    private func register() async {
        busy = true; notice = nil
        defer { busy = false }
        do {
            _ = try await app.api.register(eventID)
            Haptics.success()
            await loader.load()
            // A ticketed event: straight on to paying for it.
            if loader.value?.hasTicket == true && loader.value?.myPaid == false {
                notice = NoticeView(text: "Бүртгэгдлээ. Тасалбараа QPay-ээр төлнө үү.", kind: .success)
                payingTicket = true
            } else {
                notice = NoticeView(text: "Бүртгэл амжилттай.", kind: .success)
            }
        } catch {
            notice = NoticeView(text: APIError.wrap(error).message, kind: .error)
            Haptics.error()
        }
    }

    private func withdraw() async {
        busy = true; notice = nil
        defer { busy = false }
        do {
            _ = try await app.api.withdraw(eventID)
            notice = NoticeView(text: "Бүртгэл цуцлагдлаа.", kind: .info)
            await loader.load()
        } catch {
            notice = NoticeView(text: APIError.wrap(error).message, kind: .error)
        }
    }

    private func loadParticipants() async {
        do {
            participants = try await app.api.participants(eventID).participants
        } catch {
            let e = APIError.wrap(error)
            participantsError = e.status == 403 ? "Оролцогчдын жагсаалтыг зөвхөн зохион байгуулагч харна." : e.message
        }
    }
}
