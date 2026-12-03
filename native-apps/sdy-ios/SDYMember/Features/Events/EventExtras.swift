import SwiftUI

// events 1.9.0 extras, as a participant sees them: the ticket (QPay), seat and
// raffle number, the programme, nominations, raffle draws and the photo album.
// The organiser configures all of it on the web; nothing here is shown unless
// the organiser switched it on for the event.

// MARK: - Ticket, seat, raffle number

struct TicketSection: View {
    let event: EventRecord
    /// Shared with «Тасалбар авах» in the registration section, which opens
    /// the payment right after registering.
    @Binding var paying: Bool
    var onPaid: () async -> Void
    @EnvironmentObject var app: AppModel

    var body: some View {
        Section {
            if event.hasTicket {
                LabeledContent {
                    Text(Formatters.money(event.ticketPrice)).monospacedDigit()
                } label: { Label("Тасалбарын үнэ", systemImage: "ticket") }
                if event.myPaid {
                    Label("Тасалбар төлөгдсөн", systemImage: "checkmark.seal.fill").foregroundStyle(.green)
                } else if event.myStatus == "registered" || event.myStatus == "attended" {
                    Button {
                        paying = true
                    } label: {
                        HStack { Spacer(); Label("QPay-ээр төлөх", systemImage: "qrcode").bold(); Spacer() }
                            .frame(minHeight: 48)
                    }
                    .buttonStyle(.borderedProminent)
                    .listRowInsets(EdgeInsets(top: 8, leading: 16, bottom: 8, trailing: 16))
                    .disabled(app.isOffline || event.status == "cancelled")
                } else {
                    Text("Дээрх «Тасалбар авах» товчоор бүртгүүлж, QPay-ээр төлнө.").font(.footnote).foregroundStyle(.secondary)
                }
            }
            if !event.mySeat.isEmpty {
                LabeledContent {
                    Text(event.mySeat).font(.title3.bold())
                } label: { Label("Таны ширээ", systemImage: "chair.lounge") }
            }
            if let number = event.myRaffleNumber {
                LabeledContent {
                    Text("\(number)").font(.title3.bold()).monospacedDigit()
                } label: { Label("Сугалааны дугаар", systemImage: "ticket.fill") }
            } else if event.hasRaffle && event.myStatus == "registered" {
                Text("Сугалааны дугаар ирцээ QR-ээр бүртгүүлэхэд олгогдоно.").font(.footnote).foregroundStyle(.secondary)
            }
        } header: {
            Text("Миний тасалбар")
        }
        .sheet(isPresented: $paying) {
            QPayPaymentSheet(event: event) {
                paying = false
                await onPaid()
            }
            .environmentObject(app)
        }
    }

    static func shows(_ event: EventRecord) -> Bool {
        event.hasTicket || !event.mySeat.isEmpty || event.myRaffleNumber != nil
            || (event.hasRaffle && event.myStatus == "registered")
    }
}

/// The QPay invoice: the QR to scan from another phone, the bank apps on this
/// one, and a check every few seconds until QPay says it is paid.
struct QPayPaymentSheet: View {
    let event: EventRecord
    var onPaid: () async -> Void
    @EnvironmentObject var app: AppModel
    @Environment(\.dismiss) private var dismiss
    @Environment(\.openURL) private var openURL
    @State private var payment: TicketPayment?
    @State private var error: String?
    @State private var checking = false
    @State private var paid = false

    var body: some View {
        NavigationStack {
            List {
                if let error {
                    Section { NoticeView(text: error, kind: .error) }
                }
                if paid {
                    Section {
                        Label("Төлбөр баталгаажлаа. Баярлалаа!", systemImage: "checkmark.seal.fill")
                            .foregroundStyle(.green).font(.headline)
                    }
                } else if let payment {
                    Section {
                        VStack(spacing: 12) {
                            Text(Formatters.money(payment.amount)).font(.title.bold()).monospacedDigit()
                            if let image = CheckinQRView.qr(payment.qrText) {
                                Image(uiImage: image).interpolation(.none).resizable().scaledToFit()
                                    .frame(maxWidth: 240)
                                    .padding(12).background(.white, in: RoundedRectangle(cornerRadius: 16))
                                    .accessibilityLabel("QPay QR код")
                            }
                            Text("Банкны аппаараа QR-ийг уншуулах эсвэл доороос банкаа сонгоно уу.")
                                .font(.footnote).foregroundStyle(.secondary).multilineTextAlignment(.center)
                        }
                        .frame(maxWidth: .infinity)
                        .padding(.vertical, 8)
                    }
                    if !payment.urls.isEmpty {
                        Section("Банкны апп") {
                            ForEach(payment.urls) { bank in
                                Button {
                                    if let url = URL(string: bank.link) { openURL(url) }
                                } label: {
                                    Label(bank.description.isEmpty ? bank.name : bank.description, systemImage: "building.columns")
                                }
                            }
                        }
                    }
                    Section {
                        Button {
                            Task { await check(manual: true) }
                        } label: {
                            HStack { Spacer(); if checking { ProgressView() } else { Text("Төлсөн эсэхийг шалгах").bold() }; Spacer() }
                        }
                        .disabled(checking)
                    } footer: {
                        Text("Төлбөр хийгдмэгц энэ цонх өөрөө шинэчлэгдэнэ.")
                    }
                } else if error == nil {
                    Section { HStack { Spacer(); ProgressView(); Spacer() } }
                }
            }
            .navigationTitle("Тасалбар төлөх")
            .navigationBarTitleDisplayMode(.inline)
            .toolbar {
                ToolbarItem(placement: .cancellationAction) {
                    Button(paid ? "Болсон" : "Хаах") { dismiss() }
                }
            }
            .task { await start() }
            // QPay is asked every four seconds while the invoice is on screen.
            .task(id: payment?.id) {
                guard payment != nil else { return }
                while !Task.isCancelled && !paid {
                    try? await Task.sleep(for: .seconds(4))
                    if Task.isCancelled { break }
                    await check(manual: false)
                }
            }
        }
    }

    private func start() async {
        do {
            payment = try await app.api.payTicket(event.id)
        } catch {
            self.error = APIError.wrap(error).message
        }
    }

    private func check(manual: Bool) async {
        if checking { return }
        checking = true
        defer { checking = false }
        do {
            if try await app.api.checkTicket(event.id).paid {
                paid = true
                Haptics.success()
                await onPaid()
            } else if manual {
                error = "Төлбөр хараахан ирээгүй байна. Хэдэн секундын дараа дахин шалгана уу."
            }
        } catch {
            if manual { self.error = APIError.wrap(error).message }
        }
    }
}

// MARK: - Programme

struct AgendaSection: View {
    let items: [AgendaItem]

    var body: some View {
        Section("Хөтөлбөр") {
            ForEach(Array(items.enumerated()), id: \.offset) { _, item in
                HStack(alignment: .firstTextBaseline, spacing: 12) {
                    Text(item.time.isEmpty ? "—" : item.time)
                        .font(.subheadline.monospacedDigit().weight(.semibold))
                        .foregroundStyle(Theme.accent)
                        .frame(minWidth: 52, alignment: .leading)
                    VStack(alignment: .leading, spacing: 2) {
                        Text(item.title)
                        if !item.note.isEmpty {
                            Text(item.note).font(.footnote).foregroundStyle(.secondary)
                        }
                    }
                }
                .accessibilityElement(children: .combine)
            }
        }
    }
}

// MARK: - Nominations

@MainActor
final class NominationsModel: ObservableObject {
    let eventID: String
    @Published var data: NominationsResponse?
    @Published var error: String?
    @Published var voting: String?

    init(eventID: String) { self.eventID = eventID }

    func load() async {
        do {
            data = try await APIClient.shared.nominations(eventID)
            error = nil
        } catch {
            if data == nil { self.error = APIError.wrap(error).message }
        }
    }

    func vote(nomination: String, nominee: String) async {
        voting = nominee
        defer { voting = nil }
        do {
            _ = try await APIClient.shared.voteNomination(eventID, nomination: nomination, nominee: nominee)
            Haptics.success()
            error = nil
        } catch let failure {
            error = Self.message(APIError.wrap(failure))
            Haptics.error()
        }
        await load()
    }

    static func message(_ e: APIError) -> String {
        switch e.serverMessage {
        case "only those whose attendance is confirmed may vote": return "Ирцээ QR-ээр бүртгүүлсний дараа санал өгнө."
        case "you have already voted in this nomination": return "Та энэ номинацид санал өгсөн байна."
        case "this nomination is not open for voting": return "Энэ номинацийн санал хураалт нээлттэй биш байна."
        default: return e.message
        }
    }
}

struct NominationsSection: View {
    @ObservedObject var model: NominationsModel
    @State private var pending: (nomination: NominationsResponse.Nomination, nominee: NominationsResponse.Nominee)?

    var body: some View {
        if let data = model.data, !data.nominations.isEmpty {
            Section {
                if let error = model.error { NoticeView(text: error, kind: .error) }
                if !data.canVote && data.nominations.contains(where: { $0.status == "open" }) {
                    Label("Ирцээ QR-ээр бүртгүүлсний дараа санал өгнө.", systemImage: "qrcode.viewfinder")
                        .font(.footnote).foregroundStyle(.secondary)
                }
                ForEach(data.nominations) { nomination in
                    VStack(alignment: .leading, spacing: 10) {
                        HStack {
                            Text(nomination.title).font(.headline)
                            Spacer()
                            Text(nomination.status == "open" ? "Санал өгч байна" : "Дууссан")
                                .font(.caption.weight(.semibold))
                                .foregroundStyle(nomination.status == "open" ? .green : .secondary)
                        }
                        if !nomination.description.isEmpty {
                            Text(nomination.description).font(.footnote).foregroundStyle(.secondary)
                        }
                        ForEach(nomination.nominees) { nominee in
                            nomineeRow(nomination, nominee, canVote: data.canVote)
                        }
                    }
                    .padding(.vertical, 6)
                }
            } header: {
                Text("Номинаци")
            }
            .confirmationDialog("\(pending?.nominee.name ?? "")-д санал өгөх үү?",
                                isPresented: Binding(get: { pending != nil }, set: { if !$0 { pending = nil } }),
                                titleVisibility: .visible) {
                Button("Санал өгөх") {
                    if let pending { Task { await model.vote(nomination: pending.nomination.id, nominee: pending.nominee.id) } }
                }
                Button("Буцах", role: .cancel) {}
            } message: {
                Text("Санал өгсний дараа өөрчлөх боломжгүй.")
            }
        }
    }

    @ViewBuilder
    private func nomineeRow(_ nomination: NominationsResponse.Nomination, _ nominee: NominationsResponse.Nominee, canVote: Bool) -> some View {
        let mine = nomination.myVote == nominee.id
        let open = nomination.status == "open" && nomination.myVote.isEmpty && canVote
        Button {
            if open { pending = (nomination, nominee) }
        } label: {
            HStack(spacing: 12) {
                AsyncImage(url: URL(string: nominee.photoUrl)) { image in
                    image.resizable().scaledToFill()
                } placeholder: {
                    Image(systemName: "person.crop.circle.fill").resizable().foregroundStyle(.secondary)
                }
                .frame(width: 44, height: 44).clipShape(Circle())
                .accessibilityHidden(true)
                VStack(alignment: .leading, spacing: 2) {
                    Text(nominee.name).foregroundStyle(.primary)
                    if !nominee.description.isEmpty {
                        Text(nominee.description).font(.caption).foregroundStyle(.secondary).lineLimit(2)
                    }
                }
                Spacer()
                if model.voting == nominee.id {
                    ProgressView()
                } else if let votes = nominee.votes {
                    Text("\(votes)").font(.headline.monospacedDigit())
                }
                if mine {
                    Image(systemName: "checkmark.circle.fill").foregroundStyle(.green).accessibilityLabel("Таны санал")
                }
            }
            .frame(minHeight: Theme.minTap)
            .contentShape(Rectangle())
        }
        .buttonStyle(.plain)
        .disabled(!open || model.voting != nil)
    }
}

// MARK: - Raffle

struct RaffleSection: View {
    let eventID: String
    @State private var state: RaffleState?

    var body: some View {
        Section {
            if let state, state.enabled {
                    if let mine = state.myNumber {
                        LabeledContent {
                            Text("\(mine)").font(.title2.bold()).monospacedDigit()
                        } label: { Label("Таны дугаар", systemImage: "ticket.fill") }
                        if state.draws.contains(where: { $0.number == mine }) {
                            Label("Баяр хүргэе! Таны дугаар таарлаа.", systemImage: "gift.fill")
                                .foregroundStyle(.green).font(.headline)
                        }
                    }
                    if state.draws.isEmpty {
                        Text("Сугалаа хараахан явагдаагүй байна.").font(.footnote).foregroundStyle(.secondary)
                    }
                    ForEach(state.draws) { draw in
                        HStack {
                            Text("\(draw.number)").font(.headline.monospacedDigit())
                                .foregroundStyle(draw.number == state.myNumber ? .green : .primary)
                            Spacer()
                            Text(draw.prize.isEmpty ? "Шагнал" : draw.prize).foregroundStyle(.secondary)
                        }
                    }
            } else {
                HStack { Spacer(); ProgressView(); Spacer() }
            }
        } header: {
            Text("Сугалаа")
        }
        // Refreshed every ten seconds while on screen: the draw happens live.
        .task {
            while !Task.isCancelled {
                if let next = try? await APIClient.shared.raffle(eventID) { state = next }
                try? await Task.sleep(for: .seconds(10))
            }
        }
    }
}

// MARK: - Photos

struct PhotosSection: View {
    let url: String
    @Environment(\.openURL) private var openURL

    var body: some View {
        Section {
            Button {
                if let link = URL(string: url) { openURL(link) }
            } label: {
                Label("Зургийн цомог үзэх, татах", systemImage: "photo.on.rectangle.angled")
            }
        }
    }
}
