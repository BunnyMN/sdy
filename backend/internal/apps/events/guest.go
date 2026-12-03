package events

// A guest is a member taking part in an event another branch organises
// (1.8.0, migration 00011). They may register, withdraw and check in with the
// organiser's code, and the points count in their own branch; everything else
// about the event — discussion, tasks, the attendance list — stays the
// organising branch's.
//
// The writes go through the migration's SECURITY DEFINER functions rather than
// through this module acting as the other branch: each function checks that
// both branches share their events and that the caller is a usable member of
// their own, locks the event row, and moves only the caller's own attendance.
// The answers here are word for word the ones a member of the branch gets.

import (
	"crypto/sha256"
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/gerege-systems/open-gerege-nexus/backend/pkg/nexus"
	"github.com/jackc/pgx/v5"
)

// ErrPaidWithdraw: a paid ticket is refunded by the organiser, not withdrawn.
const ErrPaidWithdraw = "a paid registration cannot be withdrawn; ask the organiser"

func (m *Module) guestRegister(w http.ResponseWriter, r *http.Request, claims nexus.UserClaims, id string) {
	var result string
	if err := m.db.QueryRow(r.Context(), `SELECT workspace.events_guest_register($1::uuid)`, id).Scan(&result); err != nil {
		nexus.Error(w, http.StatusInternalServerError, "could not register")
		return
	}
	switch {
	case result == "registered":
		nexus.Audit(r.Context(), claims.WorkspaceID, claims.UserID, "events.register", id, map[string]any{"guest": true})
		nexus.JSON(w, http.StatusOK, map[string]any{"status": "registered", "changed": true})
	case strings.HasPrefix(result, "already:"):
		nexus.JSON(w, http.StatusOK, map[string]any{"status": strings.TrimPrefix(result, "already:"), "changed": false})
	case result == "closed":
		nexus.Error(w, http.StatusConflict, "this event is not taking registrations")
	case result == "full":
		nexus.Error(w, http.StatusConflict, "this event is full")
	default:
		nexus.Error(w, http.StatusNotFound, "no such event")
	}
}

func (m *Module) guestWithdraw(w http.ResponseWriter, r *http.Request, claims nexus.UserClaims, id string) {
	var result string
	if err := m.db.QueryRow(r.Context(), `SELECT workspace.events_guest_withdraw($1::uuid)`, id).Scan(&result); err != nil {
		nexus.Error(w, http.StatusInternalServerError, "could not withdraw")
		return
	}
	switch result {
	case "withdrawn":
		nexus.Audit(r.Context(), claims.WorkspaceID, claims.UserID, "events.withdraw", id, map[string]any{"guest": true})
		if e, err := m.loadSharedEvent(r.Context(), claims.WorkspaceID, claims.UserID, id); err == nil {
			m.cancelOpenInvoices(r.Context(), e.BranchID, id, claims.UserID)
		}
		nexus.JSON(w, http.StatusOK, map[string]any{"status": "", "changed": true})
	case "none":
		nexus.JSON(w, http.StatusOK, map[string]any{"status": "", "changed": false})
	case "closed":
		nexus.Error(w, http.StatusConflict, "this event is not taking registration changes")
	case "recorded":
		nexus.Error(w, http.StatusConflict, "recorded attendance cannot be withdrawn")
	case "paid":
		nexus.Error(w, http.StatusConflict, ErrPaidWithdraw)
	default:
		nexus.Error(w, http.StatusNotFound, "no such event")
	}
}

func (m *Module) guestCheckIn(w http.ResponseWriter, r *http.Request, claims nexus.UserClaims, id, token string) {
	// Read first for the answers that do not need the code, in the order a
	// member of the branch gets them; the function re-checks under its lock.
	event, err := m.loadSharedEvent(r.Context(), claims.WorkspaceID, claims.UserID, id)
	if err != nil {
		eventError(w, err)
		return
	}
	if event.MyStatus == "attended" {
		nexus.JSON(w, http.StatusOK, map[string]any{"status": "attended", "changed": false})
		return
	}
	if event.Status != "planned" || event.MyStatus != "registered" {
		nexus.Error(w, http.StatusConflict, "register for an open event before checking in")
		return
	}
	if _, open := checkinOpen(event, time.Now()); !open {
		nexus.Error(w, http.StatusConflict, ErrCheckinWindow)
		return
	}
	hash := sha256.Sum256([]byte(token))
	var result string
	var issuer *string
	var points int
	err = m.db.QueryRow(r.Context(), `SELECT result, issuer::text, points FROM workspace.events_guest_checkin($1::uuid, $2)`,
		id, hash[:]).Scan(&result, &issuer, &points)
	if errors.Is(err, pgx.ErrNoRows) || (err == nil && result == "not_found") {
		nexus.Error(w, http.StatusNotFound, "no such event")
		return
	}
	if err != nil {
		nexus.Error(w, http.StatusInternalServerError, "could not record attendance")
		return
	}
	switch result {
	case "attended":
		details := map[string]any{"guest": true, "branch_id": event.BranchID}
		if issuer != nil {
			details["issued_by"] = *issuer
		}
		nexus.Audit(r.Context(), claims.WorkspaceID, claims.UserID, "events.checkin", id, details)
		nexus.JSON(w, http.StatusOK, map[string]any{"status": "attended", "changed": true, "points": points})
	case "already":
		nexus.JSON(w, http.StatusOK, map[string]any{"status": "attended", "changed": false})
	case "not_registered":
		nexus.Error(w, http.StatusConflict, "register for an open event before checking in")
	case "invalid_code":
		nexus.Error(w, http.StatusConflict, "the check-in code is invalid or expired")
	case "self":
		nexus.Error(w, http.StatusForbidden, ErrSelfCheckin)
	default:
		nexus.Error(w, http.StatusNotFound, "no such event")
	}
}
