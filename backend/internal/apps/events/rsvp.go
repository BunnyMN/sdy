/*
 * Социал Демократ Монголын Залуучуудын Холбоо — дотоод систем
 * Distributed under the Apache 2.0 License.
 *
 * Public RSVP: guests who are not members answer an event's invitation page.
 *
 * An organiser opens an RSVP link for an event under an address of their
 * choosing — "silver-rose" — which is also the folder of the static invitation
 * page (/urilga/silver-rose/). The page reads it from its own URL, so nothing
 * has to be written into the page after the link is opened. The page posts
 * the guest's name, phone and answer to /api/v1/rsvp/{token} — the one
 * route in this module that is NOT behind the gate, so the guest needs no
 * account.
 *
 * An anonymous request carries no tenant, so dbguard runs the token lookup as
 * the login role (see internal/kernel/dbguard). That lookup reads one row by
 * its unique token and nothing else. Every write after it runs with the
 * event's own tenant put into the context, so the tenant role and its policy
 * apply exactly as for a signed-in organiser.
 */

package events

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"net/http"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/gerege-systems/open-gerege-nexus/backend/pkg/nexus"
	"github.com/go-chi/chi/v5"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

const (
	errRSVPClosed  = "this invitation no longer accepts answers"
	errRSVPUnknown = "no such invitation"
	errRSVPSlug    = "the address must be 3 to 64 lowercase letters, digits or dashes"
	errRSVPTaken   = "this address is already used by another invitation"
)

// rsvpSlug is the shape of an invitation address; the table's CHECK is the same.
var rsvpSlug = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{2,63}$`)

type rsvpLink struct {
	Token string `json:"token"`
	Open  bool   `json:"open"`
}

type rsvpRow struct {
	ID        string `json:"id"`
	Name      string `json:"name"`
	Phone     string `json:"phone"`
	Response  string `json:"response"`
	Guests    int    `json:"guests"`
	UpdatedAt string `json:"updated_at"`
}

type rsvpInput struct {
	Name     string `json:"name"`
	Phone    string `json:"phone"`
	Response string `json:"response"`
	Guests   int    `json:"guests"`
}

// normalisePhone keeps the digits and one leading plus: "+976 9911-2233" and
// "+97699112233" are the same guest.
func normalisePhone(raw string) (string, bool) {
	raw = strings.TrimSpace(raw)
	var b strings.Builder
	for i, r := range raw {
		switch {
		case r >= '0' && r <= '9':
			b.WriteRune(r)
		case r == '+' && i == 0:
			b.WriteRune(r)
		case r == ' ' || r == '-' || r == '(' || r == ')' || r == '.':
		default:
			return "", false
		}
	}
	phone := b.String()
	digits := len(strings.TrimPrefix(phone, "+"))
	return phone, digits >= 6 && digits <= 15
}

// validate trims the input and settles the guest count: nobody for "no", at
// least two for "plus1", at least one for "yes".
func (in *rsvpInput) validate() error {
	in.Name = strings.Join(strings.Fields(in.Name), " ")
	if in.Name == "" || utf8.RuneCountInString(in.Name) > 120 {
		return errors.New("name is required (at most 120 characters)")
	}
	phone, ok := normalisePhone(in.Phone)
	if !ok {
		return errors.New("phone must be 6 to 15 digits")
	}
	in.Phone = phone
	switch in.Response {
	case "no":
		in.Guests = 0
	case "yes", "plus1":
		minimum := 1
		if in.Response == "plus1" {
			minimum = 2
		}
		if in.Guests < minimum {
			in.Guests = minimum
		}
		if in.Guests > 10 {
			return errors.New("guests must be at most 10")
		}
	default:
		return errors.New("response must be yes, plus1 or no")
	}
	return nil
}

// isUniqueViolation is the database refusing a second row with the same address.
func isUniqueViolation(err error) bool {
	var pg *pgconn.PgError
	return errors.As(err, &pg) && pg.Code == "23505"
}

// registerRSVPRoutes mounts the public route. The organiser's routes live in
// the /{id} block of RegisterRoutes, behind the gate.
func (m *Module) registerRSVPRoutes(r chi.Router) {
	r.Route("/api/v1/rsvp/{token}", func(pr chi.Router) {
		pr.With(nexus.RateLimit(60, 10)).Get("/", m.rsvpPublicGet)
		pr.With(nexus.RateLimit(10, 3)).Post("/", m.rsvpSubmit)
	})
}

// publicEvent is what an anonymous visitor may learn from a token.
type publicEvent struct {
	eventID, tenantID string
	Title             string `json:"title"`
	StartsAt          string `json:"starts_at"`
	Location          string `json:"location"`
	Open              bool   `json:"open"`
}

func (m *Module) lookupToken(r *http.Request) (publicEvent, error) {
	token := strings.ToLower(strings.TrimSpace(chi.URLParam(r, "token")))
	if !rsvpSlug.MatchString(token) {
		return publicEvent{}, pgx.ErrNoRows
	}
	var p publicEvent
	var starts time.Time
	var status string
	err := m.db.QueryRow(r.Context(), `
		SELECT e.id::text, e.tenant_id::text, e.title, e.starts_at, e.location, e.status, l.open
		  FROM events_rsvp_links l
		  JOIN events_events e ON e.id = l.event_id AND e.tenant_id = l.tenant_id
		 WHERE l.token = $1`, token).
		Scan(&p.eventID, &p.tenantID, &p.Title, &starts, &p.Location, &status, &p.Open)
	if err != nil {
		return p, err
	}
	p.StartsAt = stamp(starts)
	p.Open = p.Open && status == "planned"
	return p, nil
}

func (m *Module) rsvpPublicGet(w http.ResponseWriter, r *http.Request) {
	p, err := m.lookupToken(r)
	if errors.Is(err, pgx.ErrNoRows) {
		nexus.Error(w, http.StatusNotFound, errRSVPUnknown)
		return
	}
	if err != nil {
		nexus.Error(w, http.StatusInternalServerError, "could not read the invitation")
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	nexus.JSON(w, http.StatusOK, p)
}

func (m *Module) rsvpSubmit(w http.ResponseWriter, r *http.Request) {
	p, err := m.lookupToken(r)
	if errors.Is(err, pgx.ErrNoRows) {
		nexus.Error(w, http.StatusNotFound, errRSVPUnknown)
		return
	}
	if err != nil {
		nexus.Error(w, http.StatusInternalServerError, "could not read the invitation")
		return
	}
	if !p.Open {
		nexus.Error(w, http.StatusGone, errRSVPClosed)
		return
	}
	var in rsvpInput
	if err := decode(r, &in); err != nil {
		nexus.Error(w, http.StatusBadRequest, "invalid body")
		return
	}
	if err := in.validate(); err != nil {
		nexus.Error(w, http.StatusBadRequest, err.Error())
		return
	}
	// From here on the connection is bound to the event's organisation.
	ctx := nexus.WithWorkspaceID(r.Context(), p.tenantID)
	var updated bool
	err = m.db.QueryRow(ctx, `
		INSERT INTO events_rsvps (tenant_id, event_id, name, phone, response, guests)
		VALUES ($1, $2, $3, $4, $5, $6)
		ON CONFLICT (event_id, phone) DO UPDATE
		   SET name = EXCLUDED.name, response = EXCLUDED.response,
		       guests = EXCLUDED.guests, updated_at = now()
		RETURNING (xmax <> 0)`,
		p.tenantID, p.eventID, in.Name, in.Phone, in.Response, in.Guests).Scan(&updated)
	if err != nil {
		nexus.Error(w, http.StatusInternalServerError, "could not save the answer")
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	nexus.JSON(w, http.StatusOK, map[string]any{"saved": true, "updated": updated})
}

// ─── Organiser ───────────────────────────────────────────────────────────────

// rsvpList is the organiser's view: the link, if any, and every answer.
func (m *Module) rsvpList(w http.ResponseWriter, r *http.Request) {
	claims, ok := who(w, r)
	if !ok {
		return
	}
	id := chi.URLParam(r, "id")
	if _, err := m.loadEvent(r.Context(), claims.WorkspaceID, claims.UserID, id); err != nil {
		eventError(w, err)
		return
	}
	var link *rsvpLink
	var l rsvpLink
	err := m.db.QueryRow(r.Context(), `SELECT token, open FROM events_rsvp_links
		WHERE tenant_id = $1::uuid AND event_id = $2::uuid`, claims.WorkspaceID, id).Scan(&l.Token, &l.Open)
	switch {
	case err == nil:
		link = &l
	case !errors.Is(err, pgx.ErrNoRows):
		nexus.Error(w, http.StatusInternalServerError, "could not read the RSVP link")
		return
	}
	rows, err := m.db.Query(r.Context(), `SELECT id::text, name, phone, response, guests, updated_at
		  FROM events_rsvps WHERE tenant_id = $1::uuid AND event_id = $2::uuid
		 ORDER BY updated_at DESC LIMIT 2000`, claims.WorkspaceID, id)
	if err != nil {
		nexus.Error(w, http.StatusInternalServerError, "could not list the answers")
		return
	}
	defer rows.Close()
	answers := make([]rsvpRow, 0, 32)
	totals := map[string]int{"yes": 0, "plus1": 0, "no": 0, "guests": 0}
	for rows.Next() {
		var a rsvpRow
		var at time.Time
		if err := rows.Scan(&a.ID, &a.Name, &a.Phone, &a.Response, &a.Guests, &at); err != nil {
			nexus.Error(w, http.StatusInternalServerError, "could not read an answer")
			return
		}
		a.UpdatedAt = stamp(at)
		totals[a.Response]++
		totals["guests"] += a.Guests
		answers = append(answers, a)
	}
	if rows.Err() != nil {
		nexus.Error(w, http.StatusInternalServerError, "could not list the answers")
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	nexus.JSON(w, http.StatusOK, map[string]any{"link": link, "answers": answers, "totals": totals})
}

// rsvpOpen creates the event's link, or reopens the one it has. The body may
// name the address ({"slug":"silver-rose"}); without one a new link gets a
// random address and an existing link keeps its own.
func (m *Module) rsvpOpen(w http.ResponseWriter, r *http.Request) {
	claims, ok := who(w, r)
	if !ok {
		return
	}
	id := chi.URLParam(r, "id")
	var in struct {
		Slug string `json:"slug"`
	}
	if r.ContentLength != 0 {
		if err := decode(r, &in); err != nil {
			nexus.Error(w, http.StatusBadRequest, "invalid body")
			return
		}
	}
	slug := strings.ToLower(strings.TrimSpace(in.Slug))
	if slug != "" && !rsvpSlug.MatchString(slug) {
		nexus.Error(w, http.StatusBadRequest, errRSVPSlug)
		return
	}
	if _, err := m.loadEvent(r.Context(), claims.WorkspaceID, claims.UserID, id); err != nil {
		eventError(w, err)
		return
	}
	token := slug
	if token == "" {
		raw := make([]byte, 8)
		if _, err := rand.Read(raw); err != nil {
			nexus.Error(w, http.StatusInternalServerError, "could not create the RSVP link")
			return
		}
		token = "rsvp-" + hex.EncodeToString(raw)
	}
	var l rsvpLink
	err := m.db.QueryRow(r.Context(), `
		INSERT INTO events_rsvp_links (event_id, tenant_id, token, created_by)
		VALUES ($1, $2, $3, $4)
		ON CONFLICT (event_id) DO UPDATE
		   SET open = true, updated_at = now(),
		       token = CASE WHEN $5 THEN EXCLUDED.token ELSE events_rsvp_links.token END
		RETURNING token, open`, id, claims.WorkspaceID, token, claims.UserID, slug != "").Scan(&l.Token, &l.Open)
	if isUniqueViolation(err) {
		nexus.Error(w, http.StatusConflict, errRSVPTaken)
		return
	}
	if err != nil {
		nexus.Error(w, http.StatusInternalServerError, "could not create the RSVP link")
		return
	}
	nexus.Audit(r.Context(), claims.WorkspaceID, claims.UserID, "events.rsvp.open", id, map[string]any{"slug": l.Token})
	nexus.JSON(w, http.StatusOK, l)
}

// rsvpClose stops new answers. The answers already given stay.
func (m *Module) rsvpClose(w http.ResponseWriter, r *http.Request) {
	claims, ok := who(w, r)
	if !ok {
		return
	}
	id := chi.URLParam(r, "id")
	tag, err := m.db.Exec(r.Context(), `UPDATE events_rsvp_links SET open = false, updated_at = now()
		WHERE tenant_id = $1::uuid AND event_id = $2::uuid`, claims.WorkspaceID, id)
	if err != nil {
		nexus.Error(w, http.StatusInternalServerError, "could not close the RSVP link")
		return
	}
	if tag.RowsAffected() == 0 {
		nexus.Error(w, http.StatusNotFound, errRSVPUnknown)
		return
	}
	nexus.Audit(r.Context(), claims.WorkspaceID, claims.UserID, "events.rsvp.close", id, nil)
	nexus.JSON(w, http.StatusOK, map[string]any{"open": false})
}

// rsvpDelete removes one answer — a duplicate, or a guest who asked.
func (m *Module) rsvpDelete(w http.ResponseWriter, r *http.Request) {
	claims, ok := who(w, r)
	if !ok {
		return
	}
	tag, err := m.db.Exec(r.Context(), `DELETE FROM events_rsvps
		WHERE tenant_id = $1::uuid AND event_id = $2::uuid AND id = $3::uuid`,
		claims.WorkspaceID, chi.URLParam(r, "id"), chi.URLParam(r, "rsvpID"))
	if err != nil {
		nexus.Error(w, http.StatusInternalServerError, "could not delete the answer")
		return
	}
	if tag.RowsAffected() == 0 {
		nexus.Error(w, http.StatusNotFound, "no such answer")
		return
	}
	nexus.Audit(r.Context(), claims.WorkspaceID, claims.UserID, "events.rsvp.delete", chi.URLParam(r, "id"), nil)
	nexus.JSON(w, http.StatusOK, map[string]any{"deleted": true})
}
