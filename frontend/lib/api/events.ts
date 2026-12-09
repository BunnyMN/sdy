/**
 * The events app's API (mn.sdy.events). Thin: every call is one route of
 * backend/internal/apps/events, and the shapes are that file's.
 */
import { apiBase, request } from "./client";

export type EventStatus = "planned" | "done" | "cancelled";
export type AttendanceStatus = "registered" | "attended" | "absent";

export type EventRecord = {
  id: string;
  title: string;
  description: string;
  location: string;
  starts_at: string;
  ends_at: string | null;
  capacity: number | null;
  status: EventStatus;
  created_by: string;
  created_at: string;
  registered: number;
  attended: number;
  my_status: AttendanceStatus | "";
  points_value?: number;
  /** Points each signed vote in this event's discussion earns. */
  vote_points?: number;
  /** events 1.8.0: the organising branch; guest — it is not the caller's own, so they may only register and check in. */
  branch_id?: string;
  branch_name?: string;
  guest?: boolean;
  /** events 1.10.0: names the event's picture; 0 when there is none. */
  banner_version?: number;
  /** events 1.9.0 extras: the programme, photo album, ticket and raffle. */
  agenda?: AgendaItem[];
  photos_url?: string;
  /** MNT; 0 — no ticket to pay. */
  ticket_price?: number;
  /** The raffle's number range; null — no raffle. */
  raffle_from?: number | null;
  raffle_to?: number | null;
  my_seat?: string;
  my_raffle_number?: number | null;
  my_paid?: boolean;
};

export type AgendaItem = { time: string; title: string; note: string };
export type ExtrasInput = {
  agenda: AgendaItem[];
  photos_url: string;
  ticket_price: number;
  raffle_from: number | null;
  raffle_to: number | null;
};

export type EventInput = {
  title: string;
  description: string;
  location: string;
  starts_at: string;
  ends_at: string | null;
  capacity: number | null;
  status: EventStatus;
  points_value?: number;
  vote_points?: number;
};

export type Participant = {
  user_id: string;
  name: string;
  email: string;
  status: AttendanceStatus;
  note: string;
  registered_at: string;
  checked_at: string | null;
  /** events 1.8.0: the participant's own branch when they came from another one. */
  guest_branch?: string;
  /** events 1.9.0 extras. */
  seat?: string;
  raffle_number?: number | null;
  paid?: boolean;
};

/** A QPay invoice for the caller's ticket (events 1.9.0). The same pending one is answered for 30 minutes. */
export type TicketPayment = {
  id: string;
  amount: number;
  status: "pending" | "paid";
  qr_text: string;
  short_url: string;
  urls: { name: string; description: string; logo: string; link: string }[];
  created_at: string;
  paid_at: string | null;
};

export type RaffleDraw = { number: number; prize: string; drawn_at: string; /** Organisers only. */ name?: string };
export type Raffle = {
  enabled: boolean;
  from: number | null;
  to: number | null;
  my_number: number | null;
  draws: RaffleDraw[];
  can_draw: boolean;
  /** Numbers still in the drum. */
  in_play: number;
};

export type NominationStatus = "draft" | "open" | "closed";
export type Nominee = { id: string; name: string; description: string; photo_url: string; votes?: number };
export type Nomination = {
  id: string; title: string; description: string; status: NominationStatus; position: number; created_at: string;
  nominees: Nominee[];
  /** The nominee the caller voted for, or "". */
  my_vote: string;
};
export type NominationInput = {
  title: string; description: string; position: number; status: NominationStatus;
  nominees: { name: string; description: string; photo_url: string }[];
};

export type MotionStatus = "proposed" | "voting" | "decided" | "withdrawn";
export type VoteChoice = "yes" | "no" | "abstain";
export type Motion = {
  id: string; event_id: string; title: string; body: string;
  proposer_id: string; proposer_name: string; status: MotionStatus; content_hash: string;
  opened_at: string | null; closed_at: string | null; result: "" | "approved" | "rejected";
  yes: number; no: number; abstain: number; note: string; created_at: string;
  my_vote: {
    choice: VoteChoice; status: "signing" | "signed" | "failed";
    /** events 1.7.0: a ballot PDF is stored for the signed vote; ballot_signed — it carries eID's PAdES signature. */
    ballot?: boolean; ballot_signed?: boolean;
  } | null;
  /** events 1.4.0: the caller reported it; open reports (managers only). */
  reported_by_me?: boolean; report_count?: number;
  /** events 1.7.0: the signed archive's protocol of the decided vote, once it is out for signature. */
  protocol_id?: string | null;
};
export type MotionList = {
  motions: Motion[]; eligible: number; can_vote: boolean; signing_ready: boolean;
  vote_points: number; can_manage: boolean; event_status: EventStatus; me: string;
};
export type SignedVote = { user_id: string; name: string; choice: VoteChoice; signed_at: string; digest: string };
export type AssignmentStatus = "offered" | "accepted" | "declined" | "done";
export type Task = {
  id: string; event_id: string; title: string; description: string; points: number; slots: number; taken: number; created_at: string;
  assignments: { user_id: string; name: string; status: AssignmentStatus; volunteered: boolean; points_awarded: number; completed_at: string | null }[];
};
export type TaskInput = { title: string; description: string; points: number; slots: number };
export type Standing = { rank: number; user_id: string; name: string; points: number; attended: number; tasks: number; votes: number };
export type LeaderboardPeriod = "month" | "year" | "all";

const one = (id: string) => `/events/${encodeURIComponent(id)}`;
const post = (body?: unknown) => ({ method: "POST", ...(body === undefined ? {} : { body: JSON.stringify(body) }) });

/** Discussion, signed votes, tasks and the leaderboard (events 1.3.0). */
export const participationApi = {
  motions: (eventID: string) => request<MotionList>(`${one(eventID)}/motions`),
  propose: (eventID: string, input: { title: string; body: string }) => request<Motion>(`${one(eventID)}/motions`, post(input)),
  editMotion: (eventID: string, motionID: string, input: { title: string; body: string }) =>
    request<Motion>(`${one(eventID)}/motions/${encodeURIComponent(motionID)}`, { method: "PUT", body: JSON.stringify(input) }),
  report: (eventID: string, motionID: string, reason: string) =>
    request(`${one(eventID)}/motions/${encodeURIComponent(motionID)}/report`, post({ reason })),
  block: (userID: string) => request(`/events/blocks/${encodeURIComponent(userID)}`, post()),
  unblock: (userID: string) => request(`/events/blocks/${encodeURIComponent(userID)}`, { method: "DELETE" }),
  blocks: () => request<{ blocked: Array<{ user_id: string; name: string; blocked_at: string }> }>("/events/blocks"),
  motionAction: (eventID: string, motionID: string, action: "open" | "close" | "withdraw", note?: string) =>
    request<Motion>(`${one(eventID)}/motions/${encodeURIComponent(motionID)}/${action}`, post(note === undefined ? undefined : { note })),
  /** callbackUrl, from a phone: the answer's app_link opens the eID app, which returns there. */
  vote: (eventID: string, motionID: string, choice: VoteChoice, callbackUrl = "") =>
    request<{ session_id: string; verification_code: string; app_link?: string; state: string }>(`${one(eventID)}/motions/${encodeURIComponent(motionID)}/vote`, post({ choice, callback_url: callbackUrl })),
  /** An empty sessionID asks about the caller's own vote on the motion, whatever its session. */
  pollVote: (eventID: string, motionID: string, sessionID = "") =>
    request<{ state: "signing" | "signed" | "failed"; reason?: string; points?: number }>(`${one(eventID)}/motions/${encodeURIComponent(motionID)}/vote/poll`, post({ session_id: sessionID })),
  votes: (eventID: string, motionID: string) => request<{ votes: SignedVote[] }>(`${one(eventID)}/motions/${encodeURIComponent(motionID)}/votes`),

  tasks: (eventID: string) => request<{ tasks: Task[]; can_manage: boolean; me: string }>(`${one(eventID)}/tasks`),
  createTask: (eventID: string, input: TaskInput) => request<Task>(`${one(eventID)}/tasks`, post(input)),
  updateTask: (eventID: string, taskID: string, input: TaskInput) =>
    request<Task>(`${one(eventID)}/tasks/${encodeURIComponent(taskID)}`, { method: "PUT", body: JSON.stringify(input) }),
  deleteTask: (eventID: string, taskID: string) => request<void>(`${one(eventID)}/tasks/${encodeURIComponent(taskID)}`, { method: "DELETE" }),
  assign: (eventID: string, taskID: string, userID: string) => request<Task>(`${one(eventID)}/tasks/${encodeURIComponent(taskID)}/assign`, post({ user_id: userID })),
  volunteer: (eventID: string, taskID: string) => request<Task>(`${one(eventID)}/tasks/${encodeURIComponent(taskID)}/volunteer`, post()),
  respond: (eventID: string, taskID: string, accept: boolean) => request<Task>(`${one(eventID)}/tasks/${encodeURIComponent(taskID)}/respond`, post({ accept })),
  assignment: (eventID: string, taskID: string, userID: string, action: "done" | "undo") =>
    request<Task>(`${one(eventID)}/tasks/${encodeURIComponent(taskID)}/assignments/${encodeURIComponent(userID)}/${action}`, post()),
  unassign: (eventID: string, taskID: string, userID: string) =>
    request<Task>(`${one(eventID)}/tasks/${encodeURIComponent(taskID)}/assignments/${encodeURIComponent(userID)}`, { method: "DELETE" }),

  leaderboard: (period: LeaderboardPeriod) =>
    request<{ period: LeaderboardPeriod; standings: Standing[]; me: Standing | null; from?: string; to?: string }>(`/events/leaderboard?period=${period}`),
};

/** A control committee decision (events 1.5.0): a warning, perhaps with points deducted. */
export type Sanction = {
  id: string; user_id: string; user_name: string; actor_id: string; actor_name: string;
  event_id: string | null; event_title: string; points: number; reason: string; created_at: string;
};

/** An issue members reported, for an organiser to review (events 1.6.0). Reporters are not named. */
export type ReportedIssue = {
  motion_id: string; event_id: string; event_title: string; title: string; body: string;
  proposer_id: string; proposer_name: string; status: MotionStatus; report_count: number;
  /** Hidden from members while it stays reported (hide_after open reports, not yet under vote). */
  hidden: boolean; reports: { reason: string; created_at: string }[];
};

export const moderationApi = {
  reported: () => request<{ issues: ReportedIssue[]; hide_after: number }>("/events/reported"),
  /** Resolves every open report on the issue; a hidden issue shows to members again. */
  dismiss: (eventID: string, motionID: string, reason: string) =>
    request<{ dismissed: number }>(`${one(eventID)}/motions/${encodeURIComponent(motionID)}/reports/dismiss`, post({ reason })),
};

export const sanctionsApi = {
  list: (offset = 0) => request<{ sanctions: Sanction[]; has_more: boolean; next_offset: number }>(`/events/sanctions?offset=${offset}`),
  mine: () => request<{ sanctions: Sanction[] }>("/events/sanctions/mine"),
  create: (input: { user_id: string; points: number; reason: string; event_id?: string | null }) =>
    request<Sanction>("/events/sanctions", { method: "POST", body: JSON.stringify(input) }),
  members: () => request<{ members: Array<{ user_id: string; name: string; email: string }> }>("/events/members"),
};

export const eventsApi = {
  issueCheckin: (id: string) => request<{ event_id: string; token: string; expires_at: string }>(`/events/${encodeURIComponent(id)}/check-in-code`, { method: "POST" }),
  checkIn: (id: string, token: string) => request<{ status: string; changed: boolean; points?: number }>(`/events/${encodeURIComponent(id)}/check-in`, { method: "POST", body: JSON.stringify({ token }) }),
  mine: (offset = 0) => request<{ items: Array<{ event_id: string; title: string; starts_at: string; status: AttendanceStatus; points: number }>; has_more: boolean; next_offset: number }>(`/events/mine?offset=${offset}`),
  points: (offset = 0) => request<{ total: number; entries: Array<{ id: string; event_id: string; title: string; delta: number; reason: string; created_at: string }>; has_more: boolean; next_offset: number }>(`/events/points?offset=${offset}`),
  summary: (period = "") => request<{ events: number; registrations: number; attended: number; active_members: number; points: number }>(`/events/summary?period=${encodeURIComponent(period)}`),
  /** scope "all" adds every sharing branch's events (events 1.8.0); "branch" is the caller's own. */
  list: (status?: EventStatus, scope: "all" | "branch" = "all") => {
    const query = new URLSearchParams();
    if (status) query.set("status", status);
    query.set("scope", scope);
    const qs = query.toString();
    return request<{ events: EventRecord[] }>(`/events${qs ? `?${qs}` : ""}`);
  },
  get: (id: string) => request<EventRecord>(`/events/${encodeURIComponent(id)}`),
  create: (input: EventInput) =>
    request<EventRecord>("/events", { method: "POST", body: JSON.stringify(input) }),
  update: (id: string, input: EventInput) =>
    request<EventRecord>(`/events/${encodeURIComponent(id)}`, { method: "PUT", body: JSON.stringify(input) }),
  register: (id: string) =>
    request<{ status: string; changed: boolean }>(`/events/${encodeURIComponent(id)}/register`, { method: "POST" }),
  withdraw: (id: string) =>
    request<{ status: string; changed: boolean }>(`/events/${encodeURIComponent(id)}/register`, { method: "DELETE" }),
  participants: (id: string) =>
    request<{ participants: Participant[] }>(`/events/${encodeURIComponent(id)}/attendance`),
  /** note is required by the server when it changes attendance already recorded (events 1.6.0). */
  addParticipant: (id: string, userID: string, status: AttendanceStatus = "registered", note = "") =>
    request<{ status: string }>(`/events/${encodeURIComponent(id)}/attendance`, {
      method: "POST", body: JSON.stringify({ user_id: userID, status, note }),
    }),
  mark: (id: string, userID: string, status: AttendanceStatus, note = "") =>
    request<{ status: string }>(`/events/${encodeURIComponent(id)}/attendance/${encodeURIComponent(userID)}`, {
      method: "PUT", body: JSON.stringify({ status, note }),
    }),
  members: () => request<{ members: { user_id: string; name: string; email: string }[] }>("/events/members"),
};

/** Programme, tickets, seats, raffle and nominations (events 1.9.0). */
/** One invoice in the organiser's payment list (events 1.9.0). refund_note — paid but to be refunded. */
export type TicketPaymentRow = {
  id: string; user_id: string; name: string; amount: number;
  status: "pending" | "paid" | "cancelled"; refund_note: string;
  created_at: string; paid_at: string | null; guest_branch: string;
};

/** The event's picture; the version keeps cached copies apart (events 1.10.0). */
export function bannerUrl(eventID: string, version: number): string {
  return `${apiBase()}/events/${encodeURIComponent(eventID)}/banner?v=${version}`;
}

export const extrasApi = {
  uploadBanner: (eventID: string, picture: Blob) =>
    request<{ banner_version: number }>(`${one(eventID)}/banner`, { method: "PUT", body: picture, headers: { "Content-Type": picture.type || "image/jpeg" } }),
  removeBanner: (eventID: string) =>
    request<{ banner_version: number }>(`${one(eventID)}/banner`, { method: "DELETE" }),
  payments: (eventID: string) =>
    request<{ payments: TicketPaymentRow[]; total_paid: number }>(`${one(eventID)}/payments`),
  /** Asks QPay about every open invoice of the event. */
  checkPayments: (eventID: string) =>
    request<{ checked: number; settled: number }>(`${one(eventID)}/payments/check`, { method: "POST" }),
  save: (eventID: string, input: ExtrasInput) =>
    request<EventRecord>(`${one(eventID)}/extras`, { method: "PUT", body: JSON.stringify(input) }),
  /** "" clears the seat. */
  seat: (eventID: string, userID: string, seat: string) =>
    request<{ seat: string }>(`${one(eventID)}/attendance/${encodeURIComponent(userID)}/seat`, { method: "PUT", body: JSON.stringify({ seat }) }),
  /** note — the reason, required. */
  paid: (eventID: string, userID: string, paid: boolean, note: string) =>
    request<{ paid: boolean }>(`${one(eventID)}/attendance/${encodeURIComponent(userID)}/paid`, { method: "PUT", body: JSON.stringify({ paid, note }) }),
  pay: (eventID: string) => request<TicketPayment>(`${one(eventID)}/pay`, post()),
  checkPayment: (eventID: string) => request<{ paid: boolean }>(`${one(eventID)}/pay/check`, post()),

  raffle: (eventID: string) => request<Raffle>(`${one(eventID)}/raffle`),
  draw: (eventID: string, prize: string) => request<RaffleDraw>(`${one(eventID)}/raffle/draw`, post(prize ? { prize } : {})),

  nominations: (eventID: string) =>
    request<{ nominations: Nomination[]; can_manage: boolean; can_vote: boolean }>(`${one(eventID)}/nominations`),
  createNomination: (eventID: string, input: NominationInput) =>
    request<{ id: string; nominees_replaced: boolean }>(`${one(eventID)}/nominations`, post(input)),
  /** Once anyone voted the nominees stay as they were: nominees_replaced is then false. */
  updateNomination: (eventID: string, nominationID: string, input: NominationInput) =>
    request<{ id: string; nominees_replaced: boolean }>(`${one(eventID)}/nominations/${encodeURIComponent(nominationID)}`, { method: "PUT", body: JSON.stringify(input) }),
  deleteNomination: (eventID: string, nominationID: string) =>
    request<void>(`${one(eventID)}/nominations/${encodeURIComponent(nominationID)}`, { method: "DELETE" }),
  vote: (eventID: string, nominationID: string, nomineeID: string) =>
    request<{ nominee_id: string; changed: boolean }>(`${one(eventID)}/nominations/${encodeURIComponent(nominationID)}/vote`, post({ nominee_id: nomineeID })),
};

/** Where an eID signature test stopped (events 1.6.1). */
export type SignTestStage =
  | "signer_disabled" | "identity_missing" | "start_failed" | "waiting" | "poll_failed"
  | "refused" | "digest_unavailable" | "digest_mismatch" | "session_missing" | "ok";
export type SignTestAnswer = {
  session_id?: string;
  verification_code?: string;
  app_link?: string;
  expires_at?: string;
  state: "signing" | "signed" | "failed";
  diagnostic: { state: "signing" | "signed" | "failed"; stage: SignTestStage; detail: string; eid_state?: string };
  mode?: { signer_enabled: boolean; flow: "device" | "push"; reg_number: string };
};

/**
 * A member's own eID (PIN2) signature test: the same ceremony a vote uses,
 * over a harmless document, answered with the stage it reached and the rail's
 * own error text.
 */
export const signTestApi = {
  start: (callbackUrl = "") => request<SignTestAnswer>("/events/sign-test", post({ callback_url: callbackUrl })),
  /** An empty sessionID asks about the caller's latest test. */
  poll: (sessionID = "") => request<SignTestAnswer>("/events/sign-test/poll", post({ session_id: sessionID })),
};

/** A guest's answer to a public invitation (rsvp.go). */
export type RSVPResponse = "yes" | "plus1" | "no";
export type RSVPAnswer = { id: string; name: string; phone: string; response: RSVPResponse; guests: number; updated_at: string };
export type RSVPLink = { token: string; open: boolean };

/** Public RSVP for guests who are not members: the organiser's side. */
export const rsvpApi = {
  list: (eventID: string) =>
    request<{ link: RSVPLink | null; answers: RSVPAnswer[]; totals: Record<RSVPResponse | "guests", number> }>(`/events/${encodeURIComponent(eventID)}/rsvp`),
  /** slug is the invitation's address, e.g. "silver-rose" → e-sdy.mn/urilga/silver-rose. */
  open: (eventID: string, slug = "") =>
    request<RSVPLink>(`/events/${encodeURIComponent(eventID)}/rsvp/link`, { method: "POST", body: JSON.stringify({ slug }) }),
  close: (eventID: string) => request<{ open: false }>(`/events/${encodeURIComponent(eventID)}/rsvp/link`, { method: "DELETE" }),
  remove: (eventID: string, rsvpID: string) =>
    request<{ deleted: true }>(`/events/${encodeURIComponent(eventID)}/rsvp/${encodeURIComponent(rsvpID)}`, { method: "DELETE" }),
};
