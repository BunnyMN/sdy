package events

// Extras (1.9.0, migration 00012): what a large event — «Болор сарнай» — needs
// beyond registration and attendance. The organiser switches each on per event:
//
//   - agenda: the programme, a list of times and titles;
//   - photos_url: an album link (Google Drive and the like) shown after it;
//   - ticket_price: registering is confirmed once the ticket is paid (payments.go);
//   - raffle_from/raffle_to: each attendee gets the next free number in the
//     range when their attendance is confirmed (a trigger), and the organiser
//     draws winners (raffle.go);
//   - a seat per participant, set by the organiser;
//   - nominations with one vote per attendee (nominations.go).
//
// An empty agenda, an empty link, a zero price and no raffle range mean off.

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"strings"

	"github.com/gerege-systems/open-gerege-nexus/backend/pkg/nexus"
	"github.com/go-chi/chi/v5"
	"github.com/jackc/pgx/v5"
)

// AgendaItem is one line of the programme.
type AgendaItem struct {
	Time  string `json:"time"`
	Title string `json:"title"`
	Note  string `json:"note"`
}

type extrasInput struct {
	Agenda      []AgendaItem `json:"agenda"`
	PhotosURL   string       `json:"photos_url"`
	TicketPrice int          `json:"ticket_price"`
	RaffleFrom  *int         `json:"raffle_from"`
	RaffleTo    *int         `json:"raffle_to"`
}

func (in *extrasInput) validate() error {
	if in.Agenda == nil {
		in.Agenda = []AgendaItem{}
	}
	if len(in.Agenda) > 100 {
		return errors.New("the agenda has at most 100 items")
	}
	for i := range in.Agenda {
		item := &in.Agenda[i]
		item.Time, item.Title, item.Note = strings.TrimSpace(item.Time), strings.TrimSpace(item.Title), strings.TrimSpace(item.Note)
		if item.Title == "" {
			return errors.New("every agenda item needs a title")
		}
		if len([]rune(item.Time)) > 32 || len([]rune(item.Title)) > 200 || len([]rune(item.Note)) > 500 {
			return errors.New("an agenda item is too long")
		}
	}
	in.PhotosURL = strings.TrimSpace(in.PhotosURL)
	if in.PhotosURL != "" {
		u, err := url.Parse(in.PhotosURL)
		if err != nil || u.Scheme != "https" || u.Host == "" || len(in.PhotosURL) > 500 {
			return errors.New("photos_url must be an https link")
		}
	}
	if in.TicketPrice < 0 || in.TicketPrice > 100000000 {
		return errors.New("ticket_price must be between 0 and 100000000")
	}
	if (in.RaffleFrom == nil) != (in.RaffleTo == nil) {
		return errors.New("give both ends of the raffle range, or neither")
	}
	if in.RaffleFrom != nil {
		from, to := *in.RaffleFrom, *in.RaffleTo
		if from < 0 || to > 999999 || to < from || to-from >= 10000 {
			return errors.New("the raffle range must be 0–999999, ascending, at most 10000 numbers")
		}
	}
	return nil
}

// updateExtras is PUT /api/v1/events/{id}/extras (events.manage).
func (m *Module) updateExtras(w http.ResponseWriter, r *http.Request) {
	claims, ok := who(w, r)
	if !ok {
		return
	}
	id := chi.URLParam(r, "id")
	var in extrasInput
	if err := decode(r, &in); err != nil {
		nexus.Error(w, http.StatusBadRequest, "the request could not be read")
		return
	}
	if err := in.validate(); err != nil {
		nexus.Error(w, http.StatusBadRequest, err.Error())
		return
	}
	tx, current, err := m.lockEvent(r.Context(), claims.WorkspaceID, claims.UserID, id)
	if err != nil {
		eventError(w, err)
		return
	}
	defer func() { _ = tx.Rollback(r.Context()) }()
	// Numbers already handed out stay valid: the range may grow, not move.
	sameRange := intEq(current.RaffleFrom, in.RaffleFrom) && intEq(current.RaffleTo, in.RaffleTo)
	if !sameRange {
		var given int
		if err := tx.QueryRow(r.Context(), `SELECT count(*) FROM events_attendance
			WHERE tenant_id=$1 AND event_id=$2 AND raffle_number IS NOT NULL`, claims.WorkspaceID, id).Scan(&given); err != nil {
			nexus.Error(w, http.StatusInternalServerError, "could not update the event")
			return
		}
		if given > 0 {
			var outside int
			if in.RaffleFrom == nil {
				outside = given
			} else if err := tx.QueryRow(r.Context(), `SELECT count(*) FROM events_attendance
				WHERE tenant_id=$1 AND event_id=$2 AND raffle_number IS NOT NULL AND raffle_number NOT BETWEEN $3 AND $4`,
				claims.WorkspaceID, id, *in.RaffleFrom, *in.RaffleTo).Scan(&outside); err != nil {
				nexus.Error(w, http.StatusInternalServerError, "could not update the event")
				return
			}
			if outside > 0 {
				nexus.Error(w, http.StatusConflict, ErrRaffleNumbersGiven)
				return
			}
		}
	}
	agenda, _ := json.Marshal(in.Agenda)
	if _, err := tx.Exec(r.Context(), `UPDATE events_events
		   SET agenda=$3, photos_url=$4, ticket_price=$5, raffle_from=$6, raffle_to=$7, updated_at=now()
		 WHERE tenant_id=$1 AND id=$2`,
		claims.WorkspaceID, id, agenda, in.PhotosURL, in.TicketPrice, in.RaffleFrom, in.RaffleTo); err != nil {
		nexus.Error(w, http.StatusInternalServerError, "could not update the event")
		return
	}
	// Those already confirmed get their numbers now, in the order they came.
	given := 0
	if in.RaffleFrom != nil {
		if given, err = assignMissingRaffleNumbers(r.Context(), tx, claims.WorkspaceID, id, *in.RaffleFrom, *in.RaffleTo); err != nil {
			nexus.Error(w, http.StatusInternalServerError, "could not update the event")
			return
		}
	}
	if err := tx.Commit(r.Context()); err != nil {
		nexus.Error(w, http.StatusInternalServerError, "could not update the event")
		return
	}
	nexus.Audit(r.Context(), claims.WorkspaceID, claims.UserID, "events.extras", id, map[string]any{
		"raffle_numbers_given": given,
		"agenda_items":         len(in.Agenda), "photos": in.PhotosURL != "", "ticket_price": in.TicketPrice,
		"raffle_from": in.RaffleFrom, "raffle_to": in.RaffleTo,
	})
	e, err := m.loadEvent(r.Context(), claims.WorkspaceID, claims.UserID, id)
	if err != nil {
		nexus.Error(w, http.StatusInternalServerError, "could not read the event back")
		return
	}
	nexus.JSON(w, http.StatusOK, e)
}

// assignMissingRaffleNumbers gives the next free numbers of the range to the
// attendees confirmed before the raffle was switched on, by when they came.
// The caller holds the event lock.
func assignMissingRaffleNumbers(ctx context.Context, tx pgx.Tx, tenantID, eventID string, from, to int) (int, error) {
	tag, err := tx.Exec(ctx, `
		WITH waiting AS (
		    SELECT id, row_number() OVER (ORDER BY checked_at NULLS LAST, registered_at, id) AS rn
		      FROM events_attendance
		     WHERE tenant_id=$1 AND event_id=$2 AND status='attended' AND raffle_number IS NULL
		), free AS (
		    SELECT n, row_number() OVER (ORDER BY n) AS rn
		      FROM generate_series($3::int, $4::int) n
		     WHERE NOT EXISTS (SELECT 1 FROM events_attendance a WHERE a.event_id=$2 AND a.raffle_number=n)
		)
		UPDATE events_attendance a SET raffle_number = free.n
		  FROM waiting JOIN free ON free.rn = waiting.rn
		 WHERE a.id = waiting.id`, tenantID, eventID, from, to)
	if err != nil {
		return 0, err
	}
	return int(tag.RowsAffected()), nil
}

// ErrRaffleNumbersGiven: the new range would orphan numbers already handed out.
const ErrRaffleNumbersGiven = "raffle numbers have been given out; the range can only grow around them"

func intEq(a, b *int) bool {
	if a == nil || b == nil {
		return a == nil && b == nil
	}
	return *a == *b
}

// setSeat is PUT /api/v1/events/{id}/attendance/{userID}/seat (events.manage):
// the organiser writes where a participant sits, e.g. "7" or "VIP-2"; empty
// clears it. Guests' rows are the branch's own, so they are seated alike.
func (m *Module) setSeat(w http.ResponseWriter, r *http.Request) {
	claims, ok := who(w, r)
	if !ok {
		return
	}
	id, userID := chi.URLParam(r, "id"), chi.URLParam(r, "userID")
	var in struct {
		Seat string `json:"seat"`
	}
	if err := decode(r, &in); err != nil {
		nexus.Error(w, http.StatusBadRequest, "the request could not be read")
		return
	}
	in.Seat = strings.TrimSpace(in.Seat)
	if len([]rune(in.Seat)) > 32 {
		nexus.Error(w, http.StatusBadRequest, "seat is too long")
		return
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
	if _, err := tx.Exec(r.Context(), `UPDATE events_attendance SET seat=$4
		WHERE tenant_id=$1 AND event_id=$2 AND user_id=$3`, claims.WorkspaceID, id, userID, in.Seat); err != nil {
		nexus.Error(w, http.StatusInternalServerError, "could not save the seat")
		return
	}
	if err := tx.Commit(r.Context()); err != nil {
		nexus.Error(w, http.StatusInternalServerError, "could not save the seat")
		return
	}
	nexus.Audit(r.Context(), claims.WorkspaceID, claims.UserID, "events.seat", id, map[string]any{"user_id": userID, "seat": in.Seat})
	nexus.JSON(w, http.StatusOK, map[string]any{"seat": in.Seat})
}

// noRows reports pgx's not-found.
func noRows(err error) bool { return errors.Is(err, pgx.ErrNoRows) }
