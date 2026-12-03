package events

// Nominations (1.9.0): the organiser lists categories and their nominees,
// opens them for voting and closes them. Everyone whose attendance at the
// event is confirmed — a guest from another branch too — gives one vote per
// nomination, through events_nomination_vote (migration 00012), which checks
// all of that under one lock. Nobody reads who voted for whom; counts are the
// organiser's while voting is open and everybody's once it is closed.

import (
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/gerege-systems/open-gerege-nexus/backend/pkg/nexus"
	"github.com/go-chi/chi/v5"
)

type Nominee struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	Description string `json:"description"`
	PhotoURL    string `json:"photo_url"`
	// Votes is present once the caller may see the tally.
	Votes *int `json:"votes,omitempty"`
}

type Nomination struct {
	ID          string    `json:"id"`
	Title       string    `json:"title"`
	Description string    `json:"description"`
	Status      string    `json:"status"`
	Position    int       `json:"position"`
	CreatedAt   time.Time `json:"created_at"`
	Nominees    []Nominee `json:"nominees"`
	// MyVote is the nominee the caller chose, or "".
	MyVote string `json:"my_vote"`
}

type nominationInput struct {
	Title       string `json:"title"`
	Description string `json:"description"`
	Position    int    `json:"position"`
	Status      string `json:"status"`
	Nominees    []struct {
		Name        string `json:"name"`
		Description string `json:"description"`
		PhotoURL    string `json:"photo_url"`
	} `json:"nominees"`
}

func (in *nominationInput) validate() string {
	in.Title, in.Description = strings.TrimSpace(in.Title), strings.TrimSpace(in.Description)
	if in.Title == "" || len([]rune(in.Title)) > 200 {
		return "title is required, at most 200 characters"
	}
	if len([]rune(in.Description)) > 2000 {
		return "description is too long"
	}
	switch in.Status {
	case "":
		in.Status = "draft"
	case "draft", "open", "closed":
	default:
		return "status must be draft, open or closed"
	}
	if len(in.Nominees) > 50 {
		return "at most 50 nominees"
	}
	for i := range in.Nominees {
		n := &in.Nominees[i]
		n.Name, n.Description, n.PhotoURL = strings.TrimSpace(n.Name), strings.TrimSpace(n.Description), strings.TrimSpace(n.PhotoURL)
		if n.Name == "" || len([]rune(n.Name)) > 200 || len([]rune(n.Description)) > 2000 {
			return "every nominee needs a name (at most 200 characters)"
		}
		if n.PhotoURL != "" {
			u, err := url.Parse(n.PhotoURL)
			if err != nil || u.Scheme != "https" || u.Host == "" || len(n.PhotoURL) > 500 {
				return "photo_url must be an https link"
			}
		}
	}
	if in.Status != "draft" && len(in.Nominees) < 2 {
		return "a nomination needs at least two nominees before it opens"
	}
	return ""
}

// nominations is GET /api/v1/events/{id}/nominations.
func (m *Module) nominations(w http.ResponseWriter, r *http.Request) {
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
			nexus.Error(w, http.StatusInternalServerError, "could not read the nominations")
			return
		}
		manage = claims.IsAdmin || permissions[PermManage]
	}
	// A guest's session reads the host's open and closed nominations through
	// the shared_read policy; drafts are the organiser's.
	rows, err := m.db.Query(r.Context(), `SELECT n.id::text, n.title, n.description, n.status, n.position, n.created_at
		FROM events_nominations n WHERE n.event_id=$1 AND n.tenant_id=$2 AND (n.status <> 'draft' OR $3)
		ORDER BY n.position, n.created_at`, id, e.BranchID, manage)
	if err != nil {
		nexus.Error(w, http.StatusInternalServerError, "could not read the nominations")
		return
	}
	list := make([]Nomination, 0, 8)
	index := map[string]int{}
	for rows.Next() {
		var n Nomination
		if err := rows.Scan(&n.ID, &n.Title, &n.Description, &n.Status, &n.Position, &n.CreatedAt); err != nil {
			rows.Close()
			nexus.Error(w, http.StatusInternalServerError, "could not read the nominations")
			return
		}
		n.Nominees = []Nominee{}
		index[n.ID] = len(list)
		list = append(list, n)
	}
	rows.Close()
	if rows.Err() != nil {
		nexus.Error(w, http.StatusInternalServerError, "could not read the nominations")
		return
	}
	if len(list) > 0 {
		ids := make([]string, 0, len(list))
		for _, n := range list {
			ids = append(ids, n.ID)
		}
		nrows, err := m.db.Query(r.Context(), `SELECT x.nomination_id::text, x.id::text, x.name, x.description, x.photo_url
			FROM events_nominees x WHERE x.nomination_id = ANY($1::uuid[]) AND x.tenant_id=$2
			ORDER BY x.position, x.name`, ids, e.BranchID)
		if err != nil {
			nexus.Error(w, http.StatusInternalServerError, "could not read the nominations")
			return
		}
		for nrows.Next() {
			var nom string
			var x Nominee
			if err := nrows.Scan(&nom, &x.ID, &x.Name, &x.Description, &x.PhotoURL); err != nil {
				nrows.Close()
				nexus.Error(w, http.StatusInternalServerError, "could not read the nominations")
				return
			}
			if i, ok := index[nom]; ok {
				list[i].Nominees = append(list[i].Nominees, x)
			}
		}
		nrows.Close()
		if nrows.Err() != nil {
			nexus.Error(w, http.StatusInternalServerError, "could not read the nominations")
			return
		}
		mine, err := m.db.Query(r.Context(), `SELECT nomination_id::text, nominee_id::text FROM workspace.events_my_nomination_votes($1)`, id)
		if err != nil {
			nexus.Error(w, http.StatusInternalServerError, "could not read the nominations")
			return
		}
		for mine.Next() {
			var nom, nominee string
			if err := mine.Scan(&nom, &nominee); err != nil {
				mine.Close()
				nexus.Error(w, http.StatusInternalServerError, "could not read the nominations")
				return
			}
			if i, ok := index[nom]; ok {
				list[i].MyVote = nominee
			}
		}
		mine.Close()
		for i := range list {
			if list[i].Status != "closed" && !manage {
				continue
			}
			counts := map[string]int{}
			trows, err := m.db.Query(r.Context(), `SELECT nominee_id::text, votes FROM workspace.events_nomination_tally($1)`, list[i].ID)
			if err != nil {
				nexus.Error(w, http.StatusInternalServerError, "could not read the nominations")
				return
			}
			for trows.Next() {
				var nominee string
				var votes int
				if err := trows.Scan(&nominee, &votes); err != nil {
					trows.Close()
					nexus.Error(w, http.StatusInternalServerError, "could not read the nominations")
					return
				}
				counts[nominee] = votes
			}
			trows.Close()
			for j := range list[i].Nominees {
				v := counts[list[i].Nominees[j].ID]
				list[i].Nominees[j].Votes = &v
			}
		}
	}
	nexus.JSON(w, http.StatusOK, map[string]any{
		"nominations": list, "can_manage": manage, "can_vote": e.MyStatus == "attended",
	})
}

// createNomination is POST /api/v1/events/{id}/nominations (events.manage).
func (m *Module) createNomination(w http.ResponseWriter, r *http.Request) {
	m.saveNomination(w, r, "")
}

// updateNomination is PUT /api/v1/events/{id}/nominations/{nominationID}
// (events.manage). Nominees are replaced only while nobody has voted.
func (m *Module) updateNomination(w http.ResponseWriter, r *http.Request) {
	m.saveNomination(w, r, chi.URLParam(r, "nominationID"))
}

func (m *Module) saveNomination(w http.ResponseWriter, r *http.Request, nominationID string) {
	claims, ok := who(w, r)
	if !ok {
		return
	}
	id := chi.URLParam(r, "id")
	var in nominationInput
	if err := decode(r, &in); err != nil {
		nexus.Error(w, http.StatusBadRequest, "the request could not be read")
		return
	}
	if msg := in.validate(); msg != "" {
		nexus.Error(w, http.StatusBadRequest, msg)
		return
	}
	tx, _, err := m.lockEvent(r.Context(), claims.WorkspaceID, claims.UserID, id)
	if err != nil {
		eventError(w, err)
		return
	}
	defer func() { _ = tx.Rollback(r.Context()) }()
	replaceNominees := true
	if nominationID == "" {
		if err := tx.QueryRow(r.Context(), `INSERT INTO events_nominations (tenant_id,event_id,title,description,position,status,created_by)
			VALUES ($1,$2,$3,$4,$5,$6,$7) RETURNING id::text`,
			claims.WorkspaceID, id, in.Title, in.Description, in.Position, in.Status, claims.UserID).Scan(&nominationID); err != nil {
			nexus.Error(w, http.StatusInternalServerError, "could not save the nomination")
			return
		}
	} else {
		// The row lock first: a vote takes it FOR SHARE, so none can land
		// between this check and the nominee replacement below.
		if err := tx.QueryRow(r.Context(), `SELECT id::text FROM events_nominations
			WHERE tenant_id=$1 AND event_id=$2 AND id=$3 FOR UPDATE`, claims.WorkspaceID, id, nominationID).Scan(new(string)); err != nil {
			if noRows(err) {
				nexus.Error(w, http.StatusNotFound, "no such nomination")
				return
			}
			nexus.Error(w, http.StatusInternalServerError, "could not save the nomination")
			return
		}
		var voted bool
		if err := tx.QueryRow(r.Context(), `SELECT workspace.events_nomination_has_votes($1)`, nominationID).Scan(&voted); err != nil {
			nexus.Error(w, http.StatusInternalServerError, "could not save the nomination")
			return
		}
		tag, err := tx.Exec(r.Context(), `UPDATE events_nominations SET title=$4, description=$5, position=$6, status=$7, updated_at=now()
			WHERE tenant_id=$1 AND event_id=$2 AND id=$3`,
			claims.WorkspaceID, id, nominationID, in.Title, in.Description, in.Position, in.Status)
		if err != nil {
			nexus.Error(w, http.StatusInternalServerError, "could not save the nomination")
			return
		}
		if tag.RowsAffected() == 0 {
			nexus.Error(w, http.StatusNotFound, "no such nomination")
			return
		}
		// Once anybody voted the nominees are fixed: a replaced list would
		// silently drop those votes.
		replaceNominees = !voted
	}
	if replaceNominees {
		if _, err := tx.Exec(r.Context(), `DELETE FROM events_nominees WHERE tenant_id=$1 AND nomination_id=$2`, claims.WorkspaceID, nominationID); err != nil {
			nexus.Error(w, http.StatusInternalServerError, "could not save the nomination")
			return
		}
		for i, n := range in.Nominees {
			if _, err := tx.Exec(r.Context(), `INSERT INTO events_nominees (tenant_id,nomination_id,name,description,photo_url,position)
				VALUES ($1,$2,$3,$4,$5,$6)`, claims.WorkspaceID, nominationID, n.Name, n.Description, n.PhotoURL, i); err != nil {
				nexus.Error(w, http.StatusInternalServerError, "could not save the nomination")
				return
			}
		}
	}
	if err := tx.Commit(r.Context()); err != nil {
		nexus.Error(w, http.StatusInternalServerError, "could not save the nomination")
		return
	}
	nexus.Audit(r.Context(), claims.WorkspaceID, claims.UserID, "events.nomination.save", id,
		map[string]any{"nomination_id": nominationID, "status": in.Status, "nominees_replaced": replaceNominees})
	nexus.JSON(w, http.StatusOK, map[string]any{"id": nominationID, "nominees_replaced": replaceNominees})
}

// deleteNomination is DELETE /api/v1/events/{id}/nominations/{nominationID}
// (events.manage); refused once anybody has voted.
func (m *Module) deleteNomination(w http.ResponseWriter, r *http.Request) {
	claims, ok := who(w, r)
	if !ok {
		return
	}
	id, nominationID := chi.URLParam(r, "id"), chi.URLParam(r, "nominationID")
	tx, err := m.db.Begin(r.Context())
	if err != nil {
		nexus.Error(w, http.StatusInternalServerError, "could not delete the nomination")
		return
	}
	defer func() { _ = tx.Rollback(r.Context()) }()
	if err := tx.QueryRow(r.Context(), `SELECT id::text FROM events_nominations
		WHERE tenant_id=$1 AND event_id=$2 AND id=$3 FOR UPDATE`, claims.WorkspaceID, id, nominationID).Scan(new(string)); err != nil {
		if noRows(err) {
			nexus.Error(w, http.StatusNotFound, "no such nomination")
			return
		}
		nexus.Error(w, http.StatusInternalServerError, "could not delete the nomination")
		return
	}
	var voted bool
	if err := tx.QueryRow(r.Context(), `SELECT workspace.events_nomination_has_votes($1)`, nominationID).Scan(&voted); err != nil {
		nexus.Error(w, http.StatusInternalServerError, "could not delete the nomination")
		return
	}
	if voted {
		nexus.Error(w, http.StatusConflict, "votes have been cast; close the nomination instead")
		return
	}
	if _, err := tx.Exec(r.Context(), `DELETE FROM events_nominations WHERE tenant_id=$1 AND event_id=$2 AND id=$3`,
		claims.WorkspaceID, id, nominationID); err != nil {
		nexus.Error(w, http.StatusInternalServerError, "could not delete the nomination")
		return
	}
	if err := tx.Commit(r.Context()); err != nil {
		nexus.Error(w, http.StatusInternalServerError, "could not delete the nomination")
		return
	}
	nexus.Audit(r.Context(), claims.WorkspaceID, claims.UserID, "events.nomination.delete", id, map[string]any{"nomination_id": nominationID})
	nexus.JSON(w, http.StatusOK, map[string]any{"deleted": true})
}

// voteNomination is POST /api/v1/events/{id}/nominations/{nominationID}/vote
// {nominee_id}: one vote, once; asking again answers the first choice.
func (m *Module) voteNomination(w http.ResponseWriter, r *http.Request) {
	claims, ok := who(w, r)
	if !ok {
		return
	}
	nominationID := chi.URLParam(r, "nominationID")
	var in struct {
		NomineeID string `json:"nominee_id"`
	}
	err := decode(r, &in)
	nominee, valid := canonicalID(in.NomineeID)
	if err != nil || !valid {
		nexus.Error(w, http.StatusBadRequest, "nominee_id is required")
		return
	}
	in.NomineeID = nominee
	var result string
	if err := m.db.QueryRow(r.Context(), `SELECT workspace.events_nomination_vote($1::uuid, $2::uuid, $3::uuid)`, chi.URLParam(r, "id"), nominationID, in.NomineeID).Scan(&result); err != nil {
		nexus.Error(w, http.StatusInternalServerError, "could not record the vote")
		return
	}
	switch result {
	case "voted":
		nexus.Audit(r.Context(), claims.WorkspaceID, claims.UserID, "events.nomination.vote", chi.URLParam(r, "id"),
			map[string]any{"nomination_id": nominationID})
		nexus.JSON(w, http.StatusOK, map[string]any{"nominee_id": in.NomineeID, "changed": true})
	case "already":
		nexus.Error(w, http.StatusConflict, "you have already voted in this nomination")
	case "closed":
		nexus.Error(w, http.StatusConflict, "this nomination is not open for voting")
	case "not_attended":
		nexus.Error(w, http.StatusForbidden, "only those whose attendance is confirmed may vote")
	case "no_nominee":
		nexus.Error(w, http.StatusBadRequest, "no such nominee in this nomination")
	default:
		nexus.Error(w, http.StatusNotFound, "no such nomination")
	}
}
