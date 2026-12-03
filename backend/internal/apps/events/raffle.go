package events

// The raffle (1.9.0): numbers come from the event's range as attendance is
// confirmed (migration 00012's trigger); the organiser draws winners one at a
// time. A draw takes a uniformly random number among the attendees' that have
// not won yet, using the operating system's randomness, and is recorded for
// good — a draw cannot be edited or taken back.

import (
	"crypto/rand"
	"math/big"
	"net/http"
	"strings"
	"time"

	"github.com/gerege-systems/open-gerege-nexus/backend/pkg/nexus"
	"github.com/go-chi/chi/v5"
)

type RaffleDraw struct {
	Number  int       `json:"number"`
	Prize   string    `json:"prize"`
	DrawnAt time.Time `json:"drawn_at"`
	// Name is the winner's, for the organiser's screen; empty for others.
	Name string `json:"name,omitempty"`
}

// raffle is GET /api/v1/events/{id}/raffle: the range, the caller's number,
// how many numbers are in play and the draws so far, newest first.
func (m *Module) raffle(w http.ResponseWriter, r *http.Request) {
	claims, ok := who(w, r)
	if !ok {
		return
	}
	id := chi.URLParam(r, "id")
	e, err := m.loadEvent(r.Context(), claims.WorkspaceID, claims.UserID, id)
	if noRows(err) {
		e, err = m.loadSharedEvent(r.Context(), claims.WorkspaceID, claims.UserID, id)
	}
	if err != nil {
		eventError(w, err)
		return
	}
	manage := false
	if !e.Guest {
		permissions, err := m.permissions.GetUserPermissions(r.Context(), claims.WorkspaceID, claims.UserID)
		if err != nil {
			nexus.Error(w, http.StatusInternalServerError, "could not read the raffle")
			return
		}
		manage = claims.IsAdmin || permissions[PermManage]
	}
	draws := make([]RaffleDraw, 0, 8)
	rows, err := m.db.Query(r.Context(), `SELECT d.number, d.prize, d.drawn_at FROM events_raffle_draws d
		WHERE d.event_id=$1 AND d.tenant_id=$2 ORDER BY d.drawn_at DESC, d.number`, id, e.BranchID)
	if err != nil {
		nexus.Error(w, http.StatusInternalServerError, "could not read the raffle")
		return
	}
	for rows.Next() {
		var d RaffleDraw
		if err := rows.Scan(&d.Number, &d.Prize, &d.DrawnAt); err != nil {
			rows.Close()
			nexus.Error(w, http.StatusInternalServerError, "could not read the raffle")
			return
		}
		draws = append(draws, d)
	}
	rows.Close()
	if rows.Err() != nil {
		nexus.Error(w, http.StatusInternalServerError, "could not read the raffle")
		return
	}
	inPlay := 0
	if manage {
		// The organiser sees who won and how many numbers are in the drum.
		names := map[int]string{}
		nrows, err := m.db.Query(r.Context(), `SELECT a.raffle_number, COALESCE(u.name, g.name, '')
			FROM events_attendance a
			LEFT JOIN registry.users u ON u.id = a.user_id
			LEFT JOIN LATERAL workspace.events_guest_contact(a.event_id, a.user_id) g ON a.member_tenant_id <> a.tenant_id
			WHERE a.tenant_id=$1 AND a.event_id=$2 AND a.raffle_number IS NOT NULL`, claims.WorkspaceID, id)
		if err != nil {
			nexus.Error(w, http.StatusInternalServerError, "could not read the raffle")
			return
		}
		for nrows.Next() {
			var n int
			var name string
			if err := nrows.Scan(&n, &name); err != nil {
				nrows.Close()
				nexus.Error(w, http.StatusInternalServerError, "could not read the raffle")
				return
			}
			names[n] = name
		}
		nrows.Close()
		for i := range draws {
			draws[i].Name = names[draws[i].Number]
		}
		if err := m.db.QueryRow(r.Context(), `SELECT count(*) FROM events_attendance a
			WHERE a.tenant_id=$1 AND a.event_id=$2 AND a.status='attended' AND a.raffle_number IS NOT NULL
			  AND NOT EXISTS (SELECT 1 FROM events_raffle_draws d WHERE d.event_id=a.event_id AND d.number=a.raffle_number)`,
			claims.WorkspaceID, id).Scan(&inPlay); err != nil {
			nexus.Error(w, http.StatusInternalServerError, "could not read the raffle")
			return
		}
	}
	nexus.JSON(w, http.StatusOK, map[string]any{
		"enabled": e.RaffleFrom != nil, "from": e.RaffleFrom, "to": e.RaffleTo,
		"my_number": e.MyRaffleNumber, "draws": draws, "can_draw": manage, "in_play": inPlay,
	})
}

// drawRaffle is POST /api/v1/events/{id}/raffle/draw (events.manage), body
// {prize?}: one winner among the attendees' numbers that have not won.
func (m *Module) drawRaffle(w http.ResponseWriter, r *http.Request) {
	claims, ok := who(w, r)
	if !ok {
		return
	}
	id := chi.URLParam(r, "id")
	var in struct {
		Prize string `json:"prize"`
	}
	if r.ContentLength != 0 {
		if err := decode(r, &in); err != nil {
			nexus.Error(w, http.StatusBadRequest, "the request could not be read")
			return
		}
	}
	in.Prize = strings.TrimSpace(in.Prize)
	if len([]rune(in.Prize)) > 200 {
		nexus.Error(w, http.StatusBadRequest, "prize is too long")
		return
	}
	tx, e, err := m.lockEvent(r.Context(), claims.WorkspaceID, claims.UserID, id)
	if err != nil {
		eventError(w, err)
		return
	}
	defer func() { _ = tx.Rollback(r.Context()) }()
	if e.RaffleFrom == nil {
		nexus.Error(w, http.StatusConflict, "this event has no raffle")
		return
	}
	rows, err := tx.Query(r.Context(), `SELECT a.raffle_number FROM events_attendance a
		WHERE a.tenant_id=$1 AND a.event_id=$2 AND a.status='attended' AND a.raffle_number IS NOT NULL
		  AND NOT EXISTS (SELECT 1 FROM events_raffle_draws d WHERE d.event_id=a.event_id AND d.number=a.raffle_number)
		ORDER BY a.raffle_number`, claims.WorkspaceID, id)
	if err != nil {
		nexus.Error(w, http.StatusInternalServerError, "could not draw")
		return
	}
	pool := make([]int, 0, 64)
	for rows.Next() {
		var n int
		if err := rows.Scan(&n); err != nil {
			rows.Close()
			nexus.Error(w, http.StatusInternalServerError, "could not draw")
			return
		}
		pool = append(pool, n)
	}
	rows.Close()
	if rows.Err() != nil {
		nexus.Error(w, http.StatusInternalServerError, "could not draw")
		return
	}
	if len(pool) == 0 {
		nexus.Error(w, http.StatusConflict, "no numbers left to draw")
		return
	}
	pick, err := rand.Int(rand.Reader, big.NewInt(int64(len(pool))))
	if err != nil {
		nexus.Error(w, http.StatusInternalServerError, "could not draw")
		return
	}
	number := pool[pick.Int64()]
	var drawn RaffleDraw
	if err := tx.QueryRow(r.Context(), `INSERT INTO events_raffle_draws (tenant_id,event_id,number,prize,drawn_by)
		VALUES ($1,$2,$3,$4,$5) RETURNING number, prize, drawn_at`,
		claims.WorkspaceID, id, number, in.Prize, claims.UserID).Scan(&drawn.Number, &drawn.Prize, &drawn.DrawnAt); err != nil {
		nexus.Error(w, http.StatusInternalServerError, "could not draw")
		return
	}
	if err := tx.Commit(r.Context()); err != nil {
		nexus.Error(w, http.StatusInternalServerError, "could not draw")
		return
	}
	nexus.Audit(r.Context(), claims.WorkspaceID, claims.UserID, "events.raffle.draw", id,
		map[string]any{"number": number, "prize": in.Prize, "pool": len(pool)})
	nexus.JSON(w, http.StatusOK, drawn)
}
