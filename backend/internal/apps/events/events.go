/*
 * Социал Демократ Монголын Залуучуудын Холбоо — дотоод систем
 * Distributed under the Apache 2.0 License.
 *
 * Package events is the union's events and attendance app (mn.sdy.events):
 * an organisation — the union itself or a provincial branch — announces an
 * event, members register for it, and whoever runs it marks who came.
 *
 * It is the first module this distribution carries, and it is written the way
 * docs/MODULES.md says a module is: it registers itself with nexus, brings its
 * own schema, and asks the platform for the two things it needs — the
 * tenant-bound database and the permission store. Nothing in here imports
 * internal/, so the same code would compile in a separate repository the day
 * that becomes the right place for it.
 *
 * Permissions are checked per route rather than by the platform's prefix rule
 * (RoutePermissionPrefix is blank), because the rule is finer than a verb: a
 * member REGISTERS for an event with the read permission — that is their own
 * row — while creating the event or marking attendance is the organiser's.
 */

package events

import (
	"context"
	"embed"
	"encoding/json"
	"errors"
	"io/fs"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/gerege-systems/open-gerege-nexus/backend/pkg/nexus"
	"github.com/go-chi/chi/v5"
	"github.com/jackc/pgx/v5"
)

//go:embed migrations/*.sql
var schema embed.FS

const ID = "mn.sdy.events"

const (
	PermRead       = "events.read"
	PermManage     = "events.manage"
	PermDiscipline = "events.discipline"
	// The signed archive (archive.go): members read it and sign what they are
	// asked to; Тэргүүн and Нарийн бичиг prepare documents and pick signers.
	PermArchiveRead   = "archive.read"
	PermArchiveManage = "archive.manage"
)

// Module is the app.
type Module struct {
	db          nexus.DB
	permissions nexus.PermissionStore
	// signTests are the eID signature tests in flight (signtest.go).
	signTests signTestStore
	// background is the work started after a request answered — fetching a
	// stamped ballot (archive_votes.go) — so a test can wait for it.
	background sync.WaitGroup
	// wire takes ticket payments over QPay (payments.go, wire.go);
	// unconfigured, it refuses.
	wire *wireClient
}

// New constructs and registers the module. Called once, from apps.Bootstrap.
func New(p nexus.Platform) *Module {
	m := &Module{db: p.DB(), permissions: p.Permissions(), wire: newWire(wireConfigFromEnv())}
	nexus.Register(m)
	migrations, err := fs.Sub(schema, "migrations")
	if err != nil {
		panic("events: embedded migrations: " + err.Error())
	}
	nexus.Migrations(m.ID(), migrations)
	return m
}

func (m *Module) ID() string      { return ID }
func (m *Module) Name() string    { return "Events" }
func (m *Module) Version() string { return "1.10.0" }

func (m *Module) Dependencies() []nexus.Dependency { return nil }

func (m *Module) Permissions() []nexus.PermissionDefinition {
	return []nexus.PermissionDefinition{
		{
			Code: PermRead, Name: "See events",
			Description:  "See the organisation's events, register for one and see who is coming",
			DefaultRoles: []string{nexus.DefaultRoleManager, nexus.DefaultRoleUser},
		},
		// In a union branch these two come from the member's position
		// (platform migration 00119): Тэргүүн, Дэд тэргүүн and Нарийн бичиг run
		// events and confirm their points; Хяналтын хороо deducts points and
		// issues warnings. No default role is given either.
		{
			Code: PermManage, Name: "Run events",
			Description: "Create and edit events, add participants, mark attendance and confirm its points",
			AdminOnly:   true,
		},
		{
			Code: PermDiscipline, Name: "Deduct points and warn",
			Description: "Deduct a member's points with a reason and record a warning",
			AdminOnly:   true,
		},
		{
			Code: PermArchiveRead, Name: "See the signed archive",
			Description:  "See the branch's minutes, decisions and vote protocols, and sign the ones addressed to you",
			DefaultRoles: []string{nexus.DefaultRoleManager, nexus.DefaultRoleUser},
		},
		// Тэргүүн and Нарийн бичиг, from their position (platform migration 00125).
		{
			Code: PermArchiveManage, Name: "Prepare archive documents",
			Description: "Draft minutes and decisions, choose who signs them, send them for signature and cancel them",
			AdminOnly:   true,
		},
	}
}

func (m *Module) Menus() []nexus.MenuDefinition {
	return []nexus.MenuDefinition{{
		ID: "events", Label: "Events", Path: "/module/events", Icon: "calendar-days", Order: 10,
		Labels: map[string]string{
			"mn": "Арга хэмжээ", "ar": "الفعاليات", "zh": "活动", "fr": "Événements", "ru": "Мероприятия", "es": "Eventos",
		},
	}, {
		// The signed archive lives in the member area beside the dues.
		ID: "archive", Label: "Archive", Path: "/member/archive", Icon: "archive", Order: 12,
		Labels: map[string]string{
			"mn": "Архив", "en": "Archive", "ar": "الأرشيف", "zh": "档案", "fr": "Archives", "ru": "Архив", "es": "Archivo",
		},
	}}
}

// MenuPermission gates the menu entry; RoutePermissionPrefix is deliberately
// blank — see the package comment — and every route below names its own.
func (m *Module) MenuPermission() string        { return PermRead }
func (m *Module) RoutePermissionPrefix() string { return "" }

func (m *Module) RegisterRoutes(r chi.Router, gate func(http.Handler) http.Handler) {
	// Each gate also canonicalises the route's ids (ids.go).
	read := gated(m.permissions, PermRead)
	manage := gated(m.permissions, PermManage)
	r.Route("/api/v1/events", func(er chi.Router) {
		er.Use(gate)
		er.With(read).Get("/", m.list)
		er.With(manage).Post("/", m.create)
		discipline := gated(m.permissions, PermDiscipline)
		// The organiser picks a participant, the committee a member to decide about.
		er.With(read).Get("/members", m.members)
		er.With(discipline).Get("/sanctions", m.sanctions)
		er.With(discipline, nexus.RateLimit(20, 5)).Post("/sanctions", m.sanction)
		er.With(read).Get("/sanctions/mine", m.mySanctions)
		er.With(read).Get("/mine", m.myParticipation)
		er.With(read).Get("/points", m.myPoints)
		er.With(manage).Get("/summary", m.summary)
		// Moderation: issues members reported, for an organiser to review.
		er.With(manage).Get("/reported", m.reported)
		er.With(read).Get("/leaderboard", m.leaderboard)
		// A member's own eID (PIN2) signature test, with the reason it stopped.
		er.With(read, nexus.RateLimit(10, 2)).Post("/sign-test", m.signTest)
		er.With(read).Post("/sign-test/poll", m.pollSignTest)
		// Blocking: a member stops seeing the issues one person raises.
		er.With(read).Get("/blocks", m.blocks)
		er.With(read).Post("/blocks/{userID}", m.block)
		er.With(read).Delete("/blocks/{userID}", m.unblock)
		er.Route("/{id}", func(one chi.Router) {
			one.With(read).Get("/", m.get)
			one.With(manage).Put("/", m.update)
			one.With(read).Post("/register", m.register)
			one.With(read).Delete("/register", m.withdraw)
			one.With(manage).Post("/check-in-code", m.issueCheckin)
			one.With(read, perPerson(10, 3)).Post("/check-in", m.checkIn)
			one.With(read).Get("/attendance", m.attendance)
			one.With(manage).Post("/attendance", m.addParticipant)
			one.With(manage).Put("/attendance/{userID}", m.mark)

			// Public RSVP (rsvp.go): the organiser opens a link for guests who
			// are not members, closes it, and reads or prunes their answers.
			one.With(manage).Get("/rsvp", m.rsvpList)
			one.With(manage).Post("/rsvp/link", m.rsvpOpen)
			one.With(manage).Delete("/rsvp/link", m.rsvpClose)
			one.With(manage).Delete("/rsvp/{rsvpID}", m.rsvpDelete)

			// Extras (1.9.0): programme, photos, tickets, seats, raffle, nominations.
			one.With(manage).Put("/extras", m.updateExtras)
			one.With(manage).Put("/banner", m.putBanner)
			one.With(manage).Delete("/banner", m.deleteBanner)
			one.With(read).Get("/banner", m.banner)
			one.With(manage).Put("/attendance/{userID}/seat", m.setSeat)
			one.With(manage).Put("/attendance/{userID}/paid", m.markPaid)
			one.With(read, perPerson(20, 6)).Post("/pay", m.pay)
			// The app asks every four seconds while the invoice is open.
			one.With(read, perPerson(30, 10)).Post("/pay/check", m.checkPayment)
			one.With(manage).Get("/payments", m.payments)
			one.With(manage, perPerson(10, 3)).Post("/payments/check", m.checkPayments)
			one.With(read).Get("/raffle", m.raffle)
			one.With(manage).Post("/raffle/draw", m.drawRaffle)
			one.With(read).Get("/nominations", m.nominations)
			one.With(manage).Post("/nominations", m.createNomination)
			one.With(manage).Put("/nominations/{nominationID}", m.updateNomination)
			one.With(manage).Delete("/nominations/{nominationID}", m.deleteNomination)
			one.With(read, perPerson(30, 10)).Post("/nominations/{nominationID}/vote", m.voteNomination)

			// Discussion: anyone in the branch proposes; managers open and
			// close the vote; members whose attendance was confirmed vote,
			// each vote signed with their own eID.
			one.With(read).Get("/motions", m.motions)
			one.With(read).Post("/motions", m.propose)
			one.With(read).Put("/motions/{motionID}", m.editMotion)
			one.With(manage).Post("/motions/{motionID}/open", m.openVote)
			one.With(manage).Post("/motions/{motionID}/close", m.closeVote)
			one.With(read).Post("/motions/{motionID}/withdraw", m.withdrawMotion)
			one.With(read, nexus.RateLimit(10, 2)).Post("/motions/{motionID}/vote", m.vote)
			one.With(read).Post("/motions/{motionID}/vote/poll", m.pollVote)
			one.With(read).Get("/motions/{motionID}/votes", m.votes)
			// Ballots as signed PDF: one's own, or anyone's where the roll is visible.
			one.With(read).Get("/motions/{motionID}/ballot", m.myBallot)
			one.With(read).Get("/motions/{motionID}/votes/{userID}/ballot", m.ballot)
			// The vote protocol, made again if closing could not make it.
			one.With(manage).Post("/motions/{motionID}/protocol", m.ensureProtocol)
			one.With(read, nexus.RateLimit(10, 2)).Post("/motions/{motionID}/report", m.report)
			one.With(manage).Post("/motions/{motionID}/reports/dismiss", m.dismissReports)

			// Tasks: managers create and assign; members accept, decline or
			// volunteer; a manager confirms the work, which awards its points.
			one.With(read).Get("/tasks", m.tasks)
			one.With(manage).Post("/tasks", m.createTask)
			one.With(manage).Put("/tasks/{taskID}", m.updateTask)
			one.With(manage).Delete("/tasks/{taskID}", m.deleteTask)
			one.With(manage).Post("/tasks/{taskID}/assign", m.assignTask)
			one.With(read).Post("/tasks/{taskID}/volunteer", m.volunteer)
			one.With(read).Post("/tasks/{taskID}/respond", m.respondTask)
			one.With(manage).Post("/tasks/{taskID}/assignments/{userID}/done", m.completeTask)
			one.With(manage).Post("/tasks/{taskID}/assignments/{userID}/undo", m.undoTask)
			one.With(manage).Delete("/tasks/{taskID}/assignments/{userID}", m.removeAssignment)
		})
	})
	m.registerArchiveRoutes(r, gate)
	m.registerRSVPRoutes(r)
}

// ─── Shapes ──────────────────────────────────────────────────────────────────

type Event struct {
	ID          string  `json:"id"`
	Title       string  `json:"title"`
	Description string  `json:"description"`
	Location    string  `json:"location"`
	StartsAt    string  `json:"starts_at"`
	EndsAt      *string `json:"ends_at"`
	Capacity    *int    `json:"capacity"`
	Status      string  `json:"status"`
	CreatedBy   string  `json:"created_by"`
	CreatedAt   string  `json:"created_at"`
	// Counts, so the list can say "12 бүртгүүлсэн · 9 ирсэн" without a
	// second request per row.
	Registered int `json:"registered"`
	Attended   int `json:"attended"`
	// MyStatus is the caller's own row, or "" when they have none.
	MyStatus    string `json:"my_status"`
	PointsValue int    `json:"points_value"`
	// VotePoints is what each signed vote in this event's discussion earns.
	VotePoints int `json:"vote_points"`
	// The organising branch (1.8.0). Guest is true when that is not the
	// caller's own branch: they may register and check in, nothing more —
	// the discussion, tasks and attendance list stay the branch's own.
	BranchID   string `json:"branch_id"`
	BranchName string `json:"branch_name"`
	Guest      bool   `json:"guest"`
	// MembersAttended counts only the branch's own members among Attended:
	// they are who may vote in its discussion.
	MembersAttended int `json:"-"`
	// Extras (1.9.0, extras.go): what the organiser switched on for this
	// event, and the caller's own seat, raffle number and payment.
	Agenda         []AgendaItem `json:"agenda"`
	PhotosURL      string       `json:"photos_url"`
	TicketPrice    int          `json:"ticket_price"`
	RaffleFrom     *int         `json:"raffle_from"`
	RaffleTo       *int         `json:"raffle_to"`
	MySeat         string       `json:"my_seat"`
	MyRaffleNumber *int         `json:"my_raffle_number"`
	MyPaid         bool         `json:"my_paid"`
	// BannerVersion names the event's picture (banner.go): 0 when there is
	// none; clients fetch /events/{id}/banner?v=<it>.
	BannerVersion int64 `json:"banner_version"`
}

type Participant struct {
	UserID       string  `json:"user_id"`
	Name         string  `json:"name"`
	Email        string  `json:"email"`
	Status       string  `json:"status"`
	Note         string  `json:"note"`
	RegisteredAt string  `json:"registered_at"`
	CheckedAt    *string `json:"checked_at"`
	// GuestBranch names the participant's own branch when they came from
	// another one (1.8.0); empty for the branch's own members.
	GuestBranch string `json:"guest_branch"`
	// 1.9.0: where they sit, their raffle number and whether the ticket is paid.
	Seat         string `json:"seat"`
	RaffleNumber *int   `json:"raffle_number"`
	Paid         bool   `json:"paid"`
}

type eventInput struct {
	Title       string  `json:"title"`
	Description string  `json:"description"`
	Location    string  `json:"location"`
	StartsAt    string  `json:"starts_at"`
	EndsAt      *string `json:"ends_at"`
	Capacity    *int    `json:"capacity"`
	Status      string  `json:"status"`
	PointsValue *int    `json:"points_value,omitempty"`
	VotePoints  *int    `json:"vote_points,omitempty"`
}

func (in *eventInput) validate() (start time.Time, end *time.Time, err error) {
	if in.PointsValue != nil && (*in.PointsValue < 0 || *in.PointsValue > 100000) {
		return start, nil, errors.New("points must be between 0 and 100000")
	}
	if in.VotePoints != nil && (*in.VotePoints < 0 || *in.VotePoints > 100000) {
		return start, nil, errors.New("vote points must be between 0 and 100000")
	}
	in.Title = strings.TrimSpace(in.Title)
	if in.Title == "" {
		return start, nil, errors.New("title is required")
	}
	if len([]rune(in.Title)) > 200 {
		return start, nil, errors.New("title is too long")
	}
	if len([]rune(strings.TrimSpace(in.Description))) > 10000 {
		return start, nil, errors.New("description is too long")
	}
	if len([]rune(strings.TrimSpace(in.Location))) > 500 {
		return start, nil, errors.New("location is too long")
	}
	start, err = time.Parse(time.RFC3339, strings.TrimSpace(in.StartsAt))
	if err != nil {
		return start, nil, errors.New("starts_at must be an RFC 3339 timestamp")
	}
	if in.EndsAt != nil && strings.TrimSpace(*in.EndsAt) != "" {
		t, err := time.Parse(time.RFC3339, strings.TrimSpace(*in.EndsAt))
		if err != nil {
			return start, nil, errors.New("ends_at must be an RFC 3339 timestamp")
		}
		if t.Before(start) {
			return start, nil, errors.New("ends_at is before starts_at")
		}
		end = &t
	}
	if in.Capacity != nil && *in.Capacity <= 0 {
		return start, nil, errors.New("capacity must be a positive number")
	}
	switch in.Status {
	case "", "planned", "done", "cancelled":
	default:
		return start, nil, errors.New("status must be planned, done or cancelled")
	}
	return start, end, nil
}

func decode(r *http.Request, into any) error {
	return json.NewDecoder(http.MaxBytesReader(nil, r.Body, 64<<10)).Decode(into)
}

func stamp(t time.Time) string { return t.UTC().Format(time.RFC3339) }

func stampPtr(t *time.Time) *string {
	if t == nil {
		return nil
	}
	s := stamp(*t)
	return &s
}

// ─── Queries ─────────────────────────────────────────────────────────────────

// eventSelect is the one SELECT every reader of an event uses; $1 is the
// caller's branch and $2 the caller. Counts come from events_counts (migration
// 00011), which answers only for an event the caller may see, so a guest
// learns how many are coming but never who.
const eventSelect = `
	SELECT e.id::text, e.title, e.description, e.location, e.starts_at, e.ends_at, e.capacity,
	       e.status, e.created_by::text, e.created_at,
	       c.registered, c.attended,
	       COALESCE((SELECT a.status FROM events_attendance a WHERE a.event_id = e.id AND a.tenant_id = e.tenant_id AND a.user_id = $2::uuid), ''), e.points_value,
	       e.vote_points, e.tenant_id::text, COALESCE(workspace.events_branch_name(e.tenant_id), ''),
	       e.tenant_id <> $1::uuid, c.members_attended,
	       e.agenda, e.photos_url, e.ticket_price, e.raffle_from, e.raffle_to,
	       COALESCE(mine.seat, ''), mine.raffle_number, mine.paid_at IS NOT NULL,
	       COALESCE((SELECT floor(extract(epoch FROM b.updated_at) * 1000)::bigint FROM events_banners b WHERE b.event_id = e.id), 0)
	  FROM events_events e
	 CROSS JOIN LATERAL workspace.events_counts(e.id) c
	  LEFT JOIN LATERAL (SELECT a.seat, a.raffle_number, a.paid_at FROM events_attendance a
	                      WHERE a.event_id = e.id AND a.tenant_id = e.tenant_id AND a.user_id = $2::uuid) mine ON true`

// eventColumns is eventSelect for the caller's own branch. tenant_id in the
// WHERE clause is the primary control; the policy underneath is the second.
const eventColumns = eventSelect + `
	 WHERE e.tenant_id = $1::uuid`

// sharedEventColumns is eventSelect for an event another branch organises,
// readable when both branches share their events (migration 00011).
const sharedEventColumns = eventSelect + `
	 WHERE e.tenant_id <> $1::uuid AND workspace.events_shared(e.tenant_id) AND workspace.events_shared($1::uuid)`

func scanEvent(row pgx.Row) (Event, error) {
	var e Event
	var starts, created time.Time
	var ends *time.Time
	if err := row.Scan(&e.ID, &e.Title, &e.Description, &e.Location, &starts, &ends, &e.Capacity,
		&e.Status, &e.CreatedBy, &created, &e.Registered, &e.Attended, &e.MyStatus, &e.PointsValue,
		&e.VotePoints, &e.BranchID, &e.BranchName, &e.Guest, &e.MembersAttended,
		&e.Agenda, &e.PhotosURL, &e.TicketPrice, &e.RaffleFrom, &e.RaffleTo,
		&e.MySeat, &e.MyRaffleNumber, &e.MyPaid, &e.BannerVersion); err != nil {
		return e, err
	}
	if e.Agenda == nil {
		e.Agenda = []AgendaItem{}
	}
	e.StartsAt, e.EndsAt, e.CreatedAt = stamp(starts), stampPtr(ends), stamp(created)
	return e, nil
}

func (m *Module) loadEvent(ctx context.Context, tenantID, userID, id string) (Event, error) {
	return scanEvent(m.db.QueryRow(ctx, eventColumns+` AND e.id = $3::uuid`, tenantID, userID, id))
}

// loadSharedEvent reads an event another branch organises, as a guest sees it.
func (m *Module) loadSharedEvent(ctx context.Context, tenantID, userID, id string) (Event, error) {
	return scanEvent(m.db.QueryRow(ctx, sharedEventColumns+` AND e.id = $3::uuid`, tenantID, userID, id))
}

// lockEvent serializes every change to an event and its attendance on the
// parent row. Read the counts in a separate READ COMMITTED statement AFTER
// acquiring the lock: a SELECT containing both the lock and the counts could
// retain a snapshot from before another registration committed.
func (m *Module) lockEvent(ctx context.Context, tenantID, userID, id string) (pgx.Tx, Event, error) {
	tx, err := m.db.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.ReadCommitted})
	if err != nil {
		return nil, Event{}, err
	}
	var locked string
	err = tx.QueryRow(ctx, `SELECT id::text FROM events_events
		WHERE tenant_id = $1::uuid AND id = $2::uuid FOR UPDATE`, tenantID, id).Scan(&locked)
	if err != nil {
		_ = tx.Rollback(ctx)
		return nil, Event{}, err
	}
	e, err := scanEvent(tx.QueryRow(ctx, eventColumns+` AND e.id = $3::uuid`, tenantID, userID, id))
	if err != nil {
		_ = tx.Rollback(ctx)
		return nil, Event{}, err
	}
	return tx, e, nil
}

func eventError(w http.ResponseWriter, err error) {
	if errors.Is(err, pgx.ErrNoRows) {
		nexus.Error(w, http.StatusNotFound, "no such event")
		return
	}
	nexus.Error(w, http.StatusInternalServerError, "could not read the event")
}

// An absent participant occupies no seat. Keeping or releasing an existing
// seat is allowed even when the event is full.
func needsUnavailableSeat(e Event, status string) bool {
	return status != "absent" && (e.MyStatus == "" || e.MyStatus == "absent") &&
		e.Capacity != nil && e.Registered >= *e.Capacity
}

// ─── Handlers ────────────────────────────────────────────────────────────────

func who(w http.ResponseWriter, r *http.Request) (nexus.UserClaims, bool) {
	claims, err := nexus.UserFromContext(r.Context())
	if err != nil || claims.WorkspaceID == "" {
		nexus.Error(w, http.StatusUnauthorized, "unauthorized")
		return claims, false
	}
	return claims, true
}

// list answers the caller's own branch's events, or with `scope=all` (1.8.0)
// every sharing branch's too, each with its branch. The default stays the
// branch because the apps already in people's hands do not know a guest event:
// they would open its discussion and tasks and meet a 404. Clients that do
// ask for `all`. `status=planned|done|cancelled` narrows it; the default is
// everything, upcoming first.
func (m *Module) list(w http.ResponseWriter, r *http.Request) {
	claims, ok := who(w, r)
	if !ok {
		return
	}
	status := r.URL.Query().Get("status")
	sql := eventColumns
	switch r.URL.Query().Get("scope") {
	case "all":
		sql = eventSelect + `
	 WHERE (e.tenant_id = $1::uuid OR (workspace.events_shared(e.tenant_id) AND workspace.events_shared($1::uuid)))`
	case "", "branch":
	default:
		nexus.Error(w, http.StatusBadRequest, "scope must be all or branch")
		return
	}
	args := []any{claims.WorkspaceID, claims.UserID}
	switch status {
	case "planned", "done", "cancelled":
		sql += ` AND e.status = $3`
		args = append(args, status)
	case "":
	default:
		nexus.Error(w, http.StatusBadRequest, "status must be planned, done or cancelled")
		return
	}
	// Coming ones first, nearest at the top; then the past, most recent first.
	sql += ` ORDER BY (e.starts_at >= NOW()) DESC,
	                  CASE WHEN e.starts_at >= NOW() THEN e.starts_at END ASC,
	                  e.starts_at DESC
	          LIMIT 500`
	rows, err := m.db.Query(r.Context(), sql, args...)
	if err != nil {
		nexus.Error(w, http.StatusInternalServerError, "could not list events")
		return
	}
	defer rows.Close()
	events := make([]Event, 0, 16)
	for rows.Next() {
		e, err := scanEvent(rows)
		if err != nil {
			nexus.Error(w, http.StatusInternalServerError, "could not read an event")
			return
		}
		events = append(events, e)
	}
	if rows.Err() != nil {
		nexus.Error(w, http.StatusInternalServerError, "could not list events")
		return
	}
	nexus.JSON(w, http.StatusOK, map[string]any{"events": events})
}

func (m *Module) get(w http.ResponseWriter, r *http.Request) {
	claims, ok := who(w, r)
	if !ok {
		return
	}
	e, err := m.loadEvent(r.Context(), claims.WorkspaceID, claims.UserID, chi.URLParam(r, "id"))
	if errors.Is(err, pgx.ErrNoRows) {
		e, err = m.loadSharedEvent(r.Context(), claims.WorkspaceID, claims.UserID, chi.URLParam(r, "id"))
	}
	if errors.Is(err, pgx.ErrNoRows) {
		nexus.Error(w, http.StatusNotFound, "no such event")
		return
	}
	if err != nil {
		nexus.Error(w, http.StatusInternalServerError, "could not read the event")
		return
	}
	nexus.JSON(w, http.StatusOK, e)
}

func (m *Module) create(w http.ResponseWriter, r *http.Request) {
	claims, ok := who(w, r)
	if !ok {
		return
	}
	var in eventInput
	if err := decode(r, &in); err != nil {
		nexus.Error(w, http.StatusBadRequest, "the request could not be read")
		return
	}
	start, end, err := in.validate()
	if err != nil {
		nexus.Error(w, http.StatusBadRequest, err.Error())
		return
	}
	if in.Status == "" {
		in.Status = "planned"
	}
	var id string
	if err := m.db.QueryRow(r.Context(), `
		INSERT INTO events_events (tenant_id, title, description, location, starts_at, ends_at, capacity, status, created_by, points_value, vote_points)
		VALUES ($1::uuid, $2, $3, $4, $5, $6, $7, $8, $9::uuid, COALESCE($10,0), COALESCE($11,0))
		RETURNING id::text`,
		claims.WorkspaceID, in.Title, strings.TrimSpace(in.Description), strings.TrimSpace(in.Location),
		start, end, in.Capacity, in.Status, claims.UserID, in.PointsValue, in.VotePoints).Scan(&id); err != nil {
		nexus.Error(w, http.StatusInternalServerError, "could not create the event")
		return
	}
	nexus.Audit(r.Context(), claims.WorkspaceID, claims.UserID, "events.create", id,
		map[string]any{"title": in.Title, "starts_at": stamp(start)})
	e, err := m.loadEvent(r.Context(), claims.WorkspaceID, claims.UserID, id)
	if err != nil {
		nexus.Error(w, http.StatusInternalServerError, "could not read the event back")
		return
	}
	nexus.JSON(w, http.StatusCreated, e)
}

func (m *Module) update(w http.ResponseWriter, r *http.Request) {
	claims, ok := who(w, r)
	if !ok {
		return
	}
	id := chi.URLParam(r, "id")
	var in eventInput
	if err := decode(r, &in); err != nil {
		nexus.Error(w, http.StatusBadRequest, "the request could not be read")
		return
	}
	start, end, err := in.validate()
	if err != nil {
		nexus.Error(w, http.StatusBadRequest, err.Error())
		return
	}
	tx, current, err := m.lockEvent(r.Context(), claims.WorkspaceID, claims.UserID, id)
	if err != nil {
		eventError(w, err)
		return
	}
	defer func() { _ = tx.Rollback(r.Context()) }()
	// A PUT that leaves the status out is an edit of the details, not a
	// decision to reopen the event: a done or cancelled event stays so.
	if in.Status == "" {
		in.Status = current.Status
	}
	if in.Capacity != nil && *in.Capacity < current.Registered {
		nexus.Error(w, http.StatusConflict, "capacity is below the number of participants")
		return
	}
	if in.PointsValue != nil && *in.PointsValue != current.PointsValue && current.Attended > 0 {
		nexus.Error(w, http.StatusConflict, "points cannot change after attendance has been recorded")
		return
	}
	tag, err := tx.Exec(r.Context(), `
		UPDATE events_events
		   SET title = $3, description = $4, location = $5, starts_at = $6, ends_at = $7,
		       capacity = $8, status = $9, points_value = COALESCE($10, points_value),
		       vote_points = COALESCE($11, vote_points), updated_at = NOW()
		 WHERE tenant_id = $1::uuid AND id = $2::uuid`,
		claims.WorkspaceID, id, in.Title, strings.TrimSpace(in.Description), strings.TrimSpace(in.Location),
		start, end, in.Capacity, in.Status, in.PointsValue, in.VotePoints)
	if err != nil {
		nexus.Error(w, http.StatusInternalServerError, "could not update the event")
		return
	}
	if tag.RowsAffected() == 0 {
		nexus.Error(w, http.StatusNotFound, "no such event")
		return
	}
	if err := tx.Commit(r.Context()); err != nil {
		nexus.Error(w, http.StatusInternalServerError, "could not update the event")
		return
	}
	nexus.Audit(r.Context(), claims.WorkspaceID, claims.UserID, "events.update", id,
		map[string]any{"title": in.Title, "status": in.Status})
	e, err := m.loadEvent(r.Context(), claims.WorkspaceID, claims.UserID, id)
	if err != nil {
		nexus.Error(w, http.StatusInternalServerError, "could not read the event back")
		return
	}
	nexus.JSON(w, http.StatusOK, e)
}

// register is a member putting their own name down. Refused for an event that
// is over or cancelled, and for a full one — capacity counts everybody who is
// not marked absent.
func (m *Module) register(w http.ResponseWriter, r *http.Request) {
	claims, ok := who(w, r)
	if !ok {
		return
	}
	id := chi.URLParam(r, "id")
	tx, e, err := m.lockEvent(r.Context(), claims.WorkspaceID, claims.UserID, id)
	if errors.Is(err, pgx.ErrNoRows) {
		m.guestRegister(w, r, claims, id)
		return
	}
	if err != nil {
		eventError(w, err)
		return
	}
	defer func() { _ = tx.Rollback(r.Context()) }()
	if e.Status != "planned" {
		nexus.Error(w, http.StatusConflict, "this event is not taking registrations")
		return
	}
	if e.MyStatus != "" {
		nexus.JSON(w, http.StatusOK, map[string]any{"status": e.MyStatus, "changed": false})
		return
	}
	if needsUnavailableSeat(e, "registered") {
		nexus.Error(w, http.StatusConflict, "this event is full")
		return
	}
	if _, err := tx.Exec(r.Context(), `
		INSERT INTO events_attendance (tenant_id, event_id, user_id)
		VALUES ($1::uuid, $2::uuid, $3::uuid)
		ON CONFLICT (event_id, user_id) DO NOTHING`,
		claims.WorkspaceID, id, claims.UserID); err != nil {
		nexus.Error(w, http.StatusInternalServerError, "could not register")
		return
	}
	if err := tx.Commit(r.Context()); err != nil {
		nexus.Error(w, http.StatusInternalServerError, "could not register")
		return
	}
	nexus.Audit(r.Context(), claims.WorkspaceID, claims.UserID, "events.register", id, nil)
	nexus.JSON(w, http.StatusOK, map[string]any{"status": "registered", "changed": true})
}

// withdraw takes the member's own name off again — only while it is still a
// registration and the event is planned. A row marked attended or absent is
// the organiser's record of what happened, not the member's to erase.
func (m *Module) withdraw(w http.ResponseWriter, r *http.Request) {
	claims, ok := who(w, r)
	if !ok {
		return
	}
	id := chi.URLParam(r, "id")
	tx, e, err := m.lockEvent(r.Context(), claims.WorkspaceID, claims.UserID, id)
	if errors.Is(err, pgx.ErrNoRows) {
		m.guestWithdraw(w, r, claims, id)
		return
	}
	if err != nil {
		eventError(w, err)
		return
	}
	defer func() { _ = tx.Rollback(r.Context()) }()
	if e.Status != "planned" {
		nexus.Error(w, http.StatusConflict, "this event is not taking registration changes")
		return
	}
	if e.MyStatus != "" && e.MyStatus != "registered" {
		nexus.Error(w, http.StatusConflict, "recorded attendance cannot be withdrawn")
		return
	}
	if e.MyPaid {
		nexus.Error(w, http.StatusConflict, ErrPaidWithdraw)
		return
	}
	tag, err := tx.Exec(r.Context(), `
		DELETE FROM events_attendance
		 WHERE tenant_id = $1::uuid AND event_id = $2::uuid AND user_id = $3::uuid AND status = 'registered' AND paid_at IS NULL`,
		claims.WorkspaceID, id, claims.UserID)
	if err != nil {
		nexus.Error(w, http.StatusInternalServerError, "could not withdraw")
		return
	}
	if err := tx.Commit(r.Context()); err != nil {
		nexus.Error(w, http.StatusInternalServerError, "could not withdraw")
		return
	}
	if tag.RowsAffected() > 0 {
		nexus.Audit(r.Context(), claims.WorkspaceID, claims.UserID, "events.withdraw", id, nil)
		// An unpaid ticket invoice is withdrawn with the registration.
		m.cancelOpenInvoices(r.Context(), claims.WorkspaceID, id, claims.UserID)
	}
	nexus.JSON(w, http.StatusOK, map[string]any{"status": "", "changed": tag.RowsAffected() > 0})
}

// attendance lists who registered and who came. registry.users is under
// person isolation, which admits colleagues, so a member's name resolves
// through the join. A guest from another branch (1.8.0) is no colleague:
// events_guest_contact answers their name for this branch's own event only.
func (m *Module) attendance(w http.ResponseWriter, r *http.Request) {
	claims, ok := who(w, r)
	if !ok {
		return
	}
	permissions, err := m.permissions.GetUserPermissions(r.Context(), claims.WorkspaceID, claims.UserID)
	if err != nil {
		nexus.Error(w, http.StatusInternalServerError, "could not check participant visibility")
		return
	}
	canManage := claims.IsAdmin || permissions[PermManage]
	id := chi.URLParam(r, "id")
	var exists bool
	if err := m.db.QueryRow(r.Context(),
		`SELECT EXISTS (SELECT 1 FROM events_events WHERE tenant_id = $1::uuid AND id = $2::uuid)`,
		claims.WorkspaceID, id).Scan(&exists); err != nil {
		nexus.Error(w, http.StatusInternalServerError, "could not read the event")
		return
	}
	if !exists {
		nexus.Error(w, http.StatusNotFound, "no such event")
		return
	}
	rows, err := m.db.Query(r.Context(), `
		SELECT a.user_id::text, COALESCE(u.name, g.name, ''), COALESCE(u.email, g.email, ''), a.status, a.note, a.registered_at, a.checked_at,
		       CASE WHEN a.member_tenant_id <> a.tenant_id THEN COALESCE(workspace.events_branch_name(a.member_tenant_id), '') ELSE '' END,
		       a.seat, a.raffle_number, a.paid_at IS NOT NULL
		  FROM events_attendance a
		  LEFT JOIN registry.users u ON u.id = a.user_id
		  LEFT JOIN LATERAL workspace.events_guest_contact(a.event_id, a.user_id) g ON a.member_tenant_id <> a.tenant_id
		 WHERE a.tenant_id = $1::uuid AND a.event_id = $2::uuid
		 ORDER BY CASE a.status WHEN 'attended' THEN 0 WHEN 'registered' THEN 1 ELSE 2 END, COALESCE(u.name, g.name), a.registered_at`,
		claims.WorkspaceID, id)
	if err != nil {
		nexus.Error(w, http.StatusInternalServerError, "could not list the participants")
		return
	}
	defer rows.Close()
	people := make([]Participant, 0, 32)
	for rows.Next() {
		var p Participant
		var registered time.Time
		var checked *time.Time
		if err := rows.Scan(&p.UserID, &p.Name, &p.Email, &p.Status, &p.Note, &registered, &checked, &p.GuestBranch, &p.Seat, &p.RaffleNumber, &p.Paid); err != nil {
			nexus.Error(w, http.StatusInternalServerError, "could not read a participant")
			return
		}
		p.RegisteredAt, p.CheckedAt = stamp(registered), stampPtr(checked)
		if !canManage {
			p.Email, p.Note = "", ""
		}
		people = append(people, p)
	}
	if rows.Err() != nil {
		nexus.Error(w, http.StatusInternalServerError, "could not list the participants")
		return
	}
	nexus.JSON(w, http.StatusOK, map[string]any{"participants": people})
}

// addParticipant is the organiser putting a member's name down for them —
// somebody who signed the paper list at the door, say.
func (m *Module) addParticipant(w http.ResponseWriter, r *http.Request) {
	claims, ok := who(w, r)
	if !ok {
		return
	}
	id := chi.URLParam(r, "id")
	var in struct {
		UserID string `json:"user_id"`
		Status string `json:"status"`
		Note   string `json:"note"`
	}
	if err := decode(r, &in); err != nil || strings.TrimSpace(in.UserID) == "" {
		nexus.Error(w, http.StatusBadRequest, "user_id is required")
		return
	}
	var valid bool
	if in.UserID, valid = canonicalID(in.UserID); !valid {
		nexus.Error(w, http.StatusBadRequest, "user_id is required")
		return
	}
	if in.Status == "" {
		in.Status = "registered"
	}
	if !validAttendance(in.Status) {
		nexus.Error(w, http.StatusBadRequest, "status must be registered, attended or absent")
		return
	}
	in.Note = strings.TrimSpace(in.Note)
	if len([]rune(in.Note)) > 500 {
		nexus.Error(w, http.StatusBadRequest, "note is too long")
		return
	}
	if !m.isMember(r.Context(), claims.WorkspaceID, in.UserID) {
		nexus.Error(w, http.StatusBadRequest, "that person is not a member of this organisation")
		return
	}
	var checked *time.Time
	var checkedBy *string
	if in.Status != "registered" {
		now := time.Now()
		checked, checkedBy = &now, &claims.UserID
	}
	tx, e, err := m.lockEvent(r.Context(), claims.WorkspaceID, in.UserID, id)
	if err != nil {
		eventError(w, err)
		return
	}
	defer func() { _ = tx.Rollback(r.Context()) }()
	if e.Status == "cancelled" {
		nexus.Error(w, http.StatusConflict, ErrEventCancelled)
		return
	}
	// Putting one's own name down is what /register is for; recording that
	// one came, or changing one's recorded attendance, is another
	// organiser's call — it moves points.
	if in.UserID == claims.UserID && (in.Status != "registered" || e.MyStatus != "") {
		nexus.Error(w, http.StatusForbidden, ErrSelfAttendance)
		return
	}
	if needsUnavailableSeat(e, in.Status) {
		nexus.Error(w, http.StatusConflict, "this event is full")
		return
	}
	// This is an upsert: on someone already marked it is the same
	// correction /attendance/{userID} makes, and needs the same reason.
	if needsCorrectionReason(e.MyStatus, in.Status, in.Note) {
		nexus.Error(w, http.StatusBadRequest, errCorrectionReason)
		return
	}
	tag, err := tx.Exec(r.Context(), `
		INSERT INTO events_attendance (tenant_id, event_id, user_id, status, checked_at, checked_by, note)
		SELECT $1::uuid, $2::uuid, $3::uuid, $4, $5, $6::uuid, $7
		 WHERE EXISTS (SELECT 1 FROM events_events WHERE tenant_id = $1::uuid AND id = $2::uuid)
		ON CONFLICT (event_id, user_id) DO UPDATE
		   SET status = EXCLUDED.status, checked_at = EXCLUDED.checked_at, checked_by = EXCLUDED.checked_by,
		       note = CASE WHEN EXCLUDED.note = '' THEN events_attendance.note ELSE EXCLUDED.note END`,
		claims.WorkspaceID, id, in.UserID, in.Status, checked, checkedBy, in.Note)
	if err != nil {
		nexus.Error(w, http.StatusInternalServerError, "could not add the participant")
		return
	}
	if tag.RowsAffected() == 0 {
		nexus.Error(w, http.StatusNotFound, "no such event")
		return
	}
	if err := syncPoints(r.Context(), tx, e, claims.WorkspaceID, in.UserID, claims.UserID, in.Status, "attendance.add"); err != nil {
		nexus.Error(w, http.StatusInternalServerError, "could not record participation points")
		return
	}
	if err := tx.Commit(r.Context()); err != nil {
		nexus.Error(w, http.StatusInternalServerError, "could not add the participant")
		return
	}
	nexus.Audit(r.Context(), claims.WorkspaceID, claims.UserID, "events.attendance.add", id,
		map[string]any{"user_id": in.UserID, "previous_status": e.MyStatus, "status": in.Status, "reason": in.Note})
	nexus.JSON(w, http.StatusOK, map[string]any{"status": in.Status})
}

// mark records what happened to one participant: came, did not, or back to
// merely registered (a mistake undone).
func (m *Module) mark(w http.ResponseWriter, r *http.Request) {
	claims, ok := who(w, r)
	if !ok {
		return
	}
	id, userID := chi.URLParam(r, "id"), chi.URLParam(r, "userID")
	var in struct {
		Status string `json:"status"`
		Note   string `json:"note"`
	}
	if err := decode(r, &in); err != nil || !validAttendance(in.Status) {
		nexus.Error(w, http.StatusBadRequest, "status must be registered, attended or absent")
		return
	}
	if len([]rune(in.Note)) > 500 {
		nexus.Error(w, http.StatusBadRequest, "note is too long")
		return
	}
	var checked *time.Time
	var checkedBy *string
	if in.Status != "registered" {
		now := time.Now()
		checked, checkedBy = &now, &claims.UserID
	}
	tx, e, err := m.lockEvent(r.Context(), claims.WorkspaceID, userID, id)
	if err != nil {
		eventError(w, err)
		return
	}
	defer func() { _ = tx.Rollback(r.Context()) }()
	if e.MyStatus == "" {
		nexus.Error(w, http.StatusNotFound, "that person is not on this event's list")
		return
	}
	if e.Status == "cancelled" {
		nexus.Error(w, http.StatusConflict, ErrEventCancelled)
		return
	}
	if userID == claims.UserID {
		nexus.Error(w, http.StatusForbidden, ErrSelfAttendance)
		return
	}
	if needsCorrectionReason(e.MyStatus, in.Status, in.Note) {
		nexus.Error(w, http.StatusBadRequest, errCorrectionReason)
		return
	}
	if needsUnavailableSeat(e, in.Status) {
		nexus.Error(w, http.StatusConflict, "this event is full")
		return
	}
	tag, err := tx.Exec(r.Context(), `
		UPDATE events_attendance
		   SET status = $4, note = $5, checked_at = $6, checked_by = $7::uuid
		 WHERE tenant_id = $1::uuid AND event_id = $2::uuid AND user_id = $3::uuid`,
		claims.WorkspaceID, id, userID, in.Status, strings.TrimSpace(in.Note), checked, checkedBy)
	if err != nil {
		nexus.Error(w, http.StatusInternalServerError, "could not record attendance")
		return
	}
	if tag.RowsAffected() == 0 {
		nexus.Error(w, http.StatusNotFound, "that person is not on this event's list")
		return
	}
	if err := syncPoints(r.Context(), tx, e, claims.WorkspaceID, userID, claims.UserID, in.Status, "attendance.mark"); err != nil {
		nexus.Error(w, http.StatusInternalServerError, "could not record participation points")
		return
	}
	if err := tx.Commit(r.Context()); err != nil {
		nexus.Error(w, http.StatusInternalServerError, "could not record attendance")
		return
	}
	nexus.Audit(r.Context(), claims.WorkspaceID, claims.UserID, "events.attendance.mark", id,
		map[string]any{"user_id": userID, "previous_status": e.MyStatus, "status": in.Status, "reason": strings.TrimSpace(in.Note)})
	nexus.JSON(w, http.StatusOK, map[string]any{"status": in.Status})
}

// members lists the organisation's people, for the organiser picking a name.
// Through the platform's directory rail rather than a query of its own, so the
// answer is the same one Access control gives.
func (m *Module) members(w http.ResponseWriter, r *http.Request) {
	claims, ok := who(w, r)
	if !ok {
		return
	}
	if !m.has(r.Context(), claims, PermManage) && !m.has(r.Context(), claims, PermDiscipline) {
		nexus.Error(w, http.StatusForbidden, "forbidden")
		return
	}
	directory, err := nexus.People()
	if err != nil {
		nexus.Error(w, http.StatusServiceUnavailable, "the directory is not available")
		return
	}
	people, err := directory.People(r.Context(), []string{claims.WorkspaceID})
	if err != nil {
		nexus.Error(w, http.StatusInternalServerError, "could not list the members")
		return
	}
	out := make([]map[string]any, 0, len(people))
	for _, p := range people {
		if !p.Active {
			continue
		}
		out = append(out, map[string]any{"user_id": p.UserID, "name": p.Name, "email": p.Email})
	}
	nexus.JSON(w, http.StatusOK, map[string]any{"members": out})
}

// isMember is whether an organiser may put this person on an event's list:
// they still have access to the branch (memberships.active — the same test
// the people picker and discussions use) and their union membership here is
// not suspended or ended. A person with access but no union membership in
// this branch ('none' — staff, or a member of another branch working here)
// may take part.
func (m *Module) isMember(ctx context.Context, tenantID, userID string) bool {
	var ok bool
	err := m.db.QueryRow(ctx,
		`SELECT EXISTS (SELECT 1 FROM workspace.memberships WHERE tenant_id = $1::uuid AND user_id = $2::uuid
			AND active AND member_status NOT IN ('suspended','left','alumni'))`,
		tenantID, userID).Scan(&ok)
	return err == nil && ok
}

// Stable error strings the apps map to their own wording.
const (
	ErrSelfAttendance   = "you cannot record your own attendance"
	ErrSelfTask         = "you cannot confirm your own task"
	ErrSelfCheckin      = "you cannot check in with a check-in code you issued"
	ErrEventCancelled   = "this event is cancelled"
	errCorrectionReason = "provide a reason for the attendance correction"
)

// needsCorrectionReason: changing attendance that was already recorded —
// attended or absent — to something else moves points or takes them away,
// so it carries a reason. Recording the first outcome of a registration
// does not.
func needsCorrectionReason(previous, next, note string) bool {
	return previous != "" && previous != "registered" && previous != next && strings.TrimSpace(note) == ""
}

func validAttendance(status string) bool {
	switch status {
	case "registered", "attended", "absent":
		return true
	}
	return false
}
