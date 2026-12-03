package events

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/gerege-systems/open-gerege-nexus/backend/pkg/nexus"
	"github.com/google/uuid"
)

// sharedFixture is three branches on top of eventFixture: host and away share
// their events (membership branches), sandbox is opted out (migration 00011),
// and each person belongs to exactly one of them.
type sharedFixture struct {
	*eventFixture
	host, away, sandbox                     string
	organiser, member, guest, suspended, sb string
}

func newSharedFixture(t *testing.T) *sharedFixture {
	t.Helper()
	f := &sharedFixture{eventFixture: newEventFixture(t)}
	ctx := context.Background()
	f.host, f.away, f.sandbox = uuid.NewString(), uuid.NewString(), uuid.NewString()
	people := map[*string]string{&f.organiser: f.host, &f.member: f.host, &f.guest: f.away, &f.suspended: f.away, &f.sb: f.sandbox}
	t.Cleanup(func() {
		_, _ = f.pool.Exec(context.Background(), `DELETE FROM registry.tenants WHERE id = ANY($1::uuid[])`, []string{f.host, f.away, f.sandbox})
	})
	for i, id := range []string{f.host, f.away, f.sandbox} {
		name := []string{"Хост салбар", "Зочны салбар", "Sandbox"}[i]
		if _, err := f.pool.Exec(ctx, `INSERT INTO registry.tenants (id, slug, name, membership_branch) VALUES ($1::uuid, $1::text, $2, true)`, id, name); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := f.pool.Exec(ctx, `INSERT INTO events_sharing_optout (tenant_id, reason) VALUES ($1, 'test sandbox')`, f.sandbox); err != nil {
		t.Fatal(err)
	}
	for person, tenant := range people {
		*person = uuid.NewString()
		f.users = append(f.users, *person)
		if _, err := f.pool.Exec(ctx, `INSERT INTO registry.users (id, email, name, password_hash) VALUES ($1, $2, 'Shared member', 'x')`, *person, *person+"@example.test"); err != nil {
			t.Fatal(err)
		}
		if _, err := f.pool.Exec(ctx, `INSERT INTO workspace.memberships (tenant_id, user_id, is_primary, member_status) VALUES ($1, $2, true, 'active')`, tenant, *person); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := f.pool.Exec(ctx, `UPDATE workspace.memberships SET member_status = 'suspended' WHERE user_id = $1`, f.suspended); err != nil {
		t.Fatal(err)
	}
	return f
}

func (f *sharedFixture) hostEvent(t *testing.T, capacity int, points int) Event {
	t.Helper()
	body, _ := json.Marshal(map[string]any{"title": "Нээлттэй уулзалт", "starts_at": startsSoon(), "capacity": capacity, "status": "planned", "points_value": points})
	w := f.request("POST", "/", string(body), f.host, f.organiser, true)
	status(t, w, http.StatusCreated)
	var e Event
	if err := json.Unmarshal(w.Body.Bytes(), &e); err != nil {
		t.Fatal(err)
	}
	return e
}

func listed(t *testing.T, w interface{ Bytes() []byte }, id string) (Event, bool) {
	t.Helper()
	var out struct {
		Events []Event `json:"events"`
	}
	if err := json.Unmarshal(w.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	for _, e := range out.Events {
		if e.ID == id {
			return e, true
		}
	}
	return Event{}, false
}

func TestSharedEventsAreListedWithTheirBranch(t *testing.T) {
	f := newSharedFixture(t)
	e := f.hostEvent(t, 5, 0)

	// The default is the caller's own branch, for the apps already installed.
	if _, ok := listed(t, f.request("GET", "/", "", f.away, f.guest, false).Body, e.ID); ok {
		t.Fatal("the default list showed another branch's event")
	}
	w := f.request("GET", "/?scope=all", "", f.away, f.guest, false)
	status(t, w, 200)
	got, ok := listed(t, w.Body, e.ID)
	if !ok || !got.Guest || got.BranchID != f.host || got.BranchName != "Хост салбар" {
		t.Fatalf("guest list: ok=%v %+v", ok, got)
	}
	w = f.request("GET", "/?scope=all", "", f.host, f.member, false)
	if got, ok := listed(t, w.Body, e.ID); !ok || got.Guest || got.BranchName != "Хост салбар" {
		t.Fatalf("own list: ok=%v %+v", ok, got)
	}
	// The organiser's own view, and the opted-out sandbox, see only their own.
	if _, ok := listed(t, f.request("GET", "/?scope=branch", "", f.away, f.guest, false).Body, e.ID); ok {
		t.Fatal("scope=branch listed another branch's event")
	}
	if _, ok := listed(t, f.request("GET", "/?scope=all", "", f.sandbox, f.sb, false).Body, e.ID); ok {
		t.Fatal("the sandbox saw a shared event")
	}
	status(t, f.request("GET", "/"+e.ID+"/", "", f.sandbox, f.sb, false), 404)
	status(t, f.request("GET", "/?scope=everything", "", f.away, f.guest, false), 400)

	// The sandbox's own events stay its own.
	body, _ := json.Marshal(map[string]any{"title": "Туршилт", "starts_at": startsSoon(), "status": "planned"})
	sw := f.request("POST", "/", string(body), f.sandbox, f.sb, true)
	status(t, sw, http.StatusCreated)
	var sandboxEvent Event
	_ = json.Unmarshal(sw.Body.Bytes(), &sandboxEvent)
	if _, ok := listed(t, f.request("GET", "/?scope=all", "", f.away, f.guest, false).Body, sandboxEvent.ID); ok {
		t.Fatal("a member saw the sandbox's event")
	}
	status(t, f.request("POST", "/"+sandboxEvent.ID+"/register", "", f.away, f.guest, false), 404)
}

func TestGuestRegistersAndWithdrawsButSeesNothingElse(t *testing.T) {
	f := newSharedFixture(t)
	e := f.hostEvent(t, 1, 0)

	w := f.request("GET", "/"+e.ID+"/", "", f.away, f.guest, false)
	status(t, w, 200)
	var got Event
	_ = json.Unmarshal(w.Body.Bytes(), &got)
	if !got.Guest || got.MyStatus != "" {
		t.Fatalf("%+v", got)
	}
	// The branch's own business stays the branch's.
	for _, path := range []string{"/" + e.ID + "/attendance", "/" + e.ID + "/motions", "/" + e.ID + "/tasks"} {
		status(t, f.request("GET", path, "", f.away, f.guest, false), 404)
	}
	status(t, f.request("PUT", "/"+e.ID+"/", `{"title":"x","starts_at":"`+startsSoon()+`"}`, f.away, f.guest, true), 404)

	reg := f.request("POST", "/"+e.ID+"/register", "", f.away, f.guest, false)
	status(t, reg, 200)
	if !strings.Contains(reg.Body.String(), `"changed":true`) {
		t.Fatal(reg.Body.String())
	}
	again := f.request("POST", "/"+e.ID+"/register", "", f.away, f.guest, false)
	status(t, again, 200)
	if b := again.Body.String(); !strings.Contains(b, `"status":"registered"`) || !strings.Contains(b, `"changed":false`) {
		t.Fatal(again.Body.String())
	}
	// One seat, taken by the guest: the host's member finds it full.
	status(t, f.request("POST", "/"+e.ID+"/register", "", f.host, f.member, false), 409)
	if r := f.read2(t, f.host, f.organiser, e.ID); r.Registered != 1 {
		t.Fatalf("host counts %d registered", r.Registered)
	}

	// The organiser sees the guest, with the branch they came from.
	att := f.request("GET", "/"+e.ID+"/attendance", "", f.host, f.organiser, true)
	status(t, att, 200)
	if b := att.Body.String(); !strings.Contains(b, `"guest_branch":"Зочны салбар"`) || !strings.Contains(b, `"name":"Shared member"`) ||
		!strings.Contains(b, f.guest+"@example.test") {
		t.Fatal(b)
	}
	// The guest's own branch sees no names of the host's people through it.
	if w := f.request("GET", "/"+e.ID+"/attendance", "", f.away, f.guest, false); w.Code != 404 {
		t.Fatalf("away branch read the host's list: %d", w.Code)
	}

	status(t, f.request("DELETE", "/"+e.ID+"/register", "", f.away, f.guest, false), 200)
	if r := f.read2(t, f.host, f.organiser, e.ID); r.Registered != 0 {
		t.Fatalf("withdrawal left %d registered", r.Registered)
	}
	gone := f.request("DELETE", "/"+e.ID+"/register", "", f.away, f.guest, false)
	status(t, gone, 200)
	if !strings.Contains(gone.Body.String(), `"changed":false`) {
		t.Fatal(gone.Body.String())
	}

	// A suspended member is no guest anywhere.
	status(t, f.request("POST", "/"+e.ID+"/register", "", f.away, f.suspended, false), 404)
	// Closed events take no guests.
	status(t, f.request("PUT", "/"+e.ID+"/", `{"title":"x","starts_at":"`+startsSoon()+`","status":"cancelled"}`, f.host, f.organiser, true), 200)
	status(t, f.request("POST", "/"+e.ID+"/register", "", f.away, f.guest, false), 409)
}

func (f *sharedFixture) read2(t *testing.T, tenant, user, id string) Event {
	t.Helper()
	w := f.request("GET", "/"+id+"/", "", tenant, user, false)
	status(t, w, 200)
	var e Event
	if err := json.Unmarshal(w.Body.Bytes(), &e); err != nil {
		t.Fatal(err)
	}
	return e
}

func TestGuestCheckinPointsCountInTheirOwnBranch(t *testing.T) {
	f := newSharedFixture(t)
	e := f.hostEvent(t, 10, 15)
	status(t, f.request("POST", "/"+e.ID+"/register", "", f.away, f.guest, false), 200)
	status(t, f.request("POST", "/"+e.ID+"/register", "", f.host, f.member, false), 200)
	issued := f.request("POST", "/"+e.ID+"/check-in-code", "", f.host, f.organiser, true)
	status(t, issued, 200)
	var code struct {
		Token string `json:"token"`
	}
	_ = json.Unmarshal(issued.Body.Bytes(), &code)

	status(t, f.request("POST", "/"+e.ID+"/check-in", `{"token":"`+strings.Repeat("0", 48)+`"}`, f.away, f.guest, false), 409)
	in := f.request("POST", "/"+e.ID+"/check-in", `{"token":"`+code.Token+`"}`, f.away, f.guest, false)
	status(t, in, 200)
	if !strings.Contains(in.Body.String(), `"changed":true`) || !strings.Contains(in.Body.String(), `"points":15`) {
		t.Fatal(in.Body.String())
	}
	twice := f.request("POST", "/"+e.ID+"/check-in", `{"token":"`+code.Token+`"}`, f.away, f.guest, false)
	status(t, twice, 200)
	if !strings.Contains(twice.Body.String(), `"changed":false`) {
		t.Fatal(twice.Body.String())
	}
	status(t, f.request("POST", "/"+e.ID+"/check-in", `{"token":"`+code.Token+`"}`, f.host, f.member, false), 200)

	// Points: the guest's in the away branch, the member's in the host.
	var guestPoints struct {
		Total int `json:"total"`
	}
	pw := f.request("GET", "/points", "", f.away, f.guest, false)
	status(t, pw, 200)
	_ = json.Unmarshal(pw.Body.Bytes(), &guestPoints)
	if guestPoints.Total != 15 || !strings.Contains(pw.Body.String(), "Нээлттэй уулзалт") {
		t.Fatalf("guest points: %s", pw.Body.String())
	}
	if mine := f.request("GET", "/mine", "", f.away, f.guest, false); !strings.Contains(mine.Body.String(), e.ID) {
		t.Fatalf("guest participation: %s", mine.Body.String())
	}
	board := func(tenant, user string) string {
		w := f.request("GET", "/leaderboard?period=all", "", tenant, user, false)
		status(t, w, 200)
		return w.Body.String()
	}
	if b := board(f.away, f.guest); !strings.Contains(b, f.guest) {
		t.Fatalf("away board lacks the guest: %s", b)
	}
	if b := board(f.host, f.member); strings.Contains(b, f.guest) || !strings.Contains(b, f.member) {
		t.Fatalf("host board: %s", b)
	}

	// The event counts both, but only the host's member may vote.
	hostCtx := nexus.WithUser(nexus.WithWorkspaceID(context.Background(), f.host), nexus.UserClaims{UserID: f.organiser, WorkspaceID: f.host})
	r, err := f.module.loadEvent(hostCtx, f.host, f.organiser, e.ID)
	if err != nil {
		t.Fatal(err)
	}
	if r.Attended != 2 || r.MembersAttended != 1 {
		t.Fatalf("attended=%d members=%d", r.Attended, r.MembersAttended)
	}

	// The organiser's correction moves the guest's points in the guest's branch.
	status(t, f.request("PUT", "/"+e.ID+"/attendance/"+f.guest, `{"status":"absent","note":"Буруу бүртгэл"}`, f.host, f.organiser, true), 200)
	pw = f.request("GET", "/points", "", f.away, f.guest, false)
	_ = json.Unmarshal(pw.Body.Bytes(), &guestPoints)
	if guestPoints.Total != 0 {
		t.Fatalf("after correction: %s", pw.Body.String())
	}
	var entries int
	if err := f.pool.QueryRow(context.Background(), `SELECT count(*) FROM events_point_entries WHERE user_id=$1 AND member_tenant_id=$2 AND tenant_id=$3`,
		f.guest, f.away, f.host).Scan(&entries); err != nil {
		t.Fatal(err)
	}
	if entries != 2 {
		t.Fatalf("guest entries = %d", entries)
	}
}

func TestGuestRowsStayBehindTheTenantPolicy(t *testing.T) {
	f := newSharedFixture(t)
	e := f.hostEvent(t, 10, 0)
	status(t, f.request("POST", "/"+e.ID+"/register", "", f.away, f.guest, false), 200)
	status(t, f.request("POST", "/"+e.ID+"/register", "", f.host, f.member, false), 200)
	count := func(tenant, user string) int {
		t.Helper()
		ctx := nexus.WithUser(nexus.WithWorkspaceID(context.Background(), tenant), nexus.UserClaims{UserID: user, WorkspaceID: tenant})
		var n int
		// No tenant_id on purpose: only the policies decide.
		if err := f.pool.QueryRow(ctx, `SELECT count(*) FROM events_attendance WHERE event_id = $1`, e.ID).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	if n := count(f.away, f.guest); n != 1 {
		t.Fatalf("the away branch reads %d rows of the host's event, want its own member's 1", n)
	}
	if n := count(f.sandbox, f.sb); n != 0 {
		t.Fatalf("the sandbox reads %d rows", n)
	}
	if n := count(f.host, f.organiser); n != 2 {
		t.Fatalf("the host reads %d rows", n)
	}
	// A guest cannot write into the host's tables directly.
	ctx := nexus.WithUser(nexus.WithWorkspaceID(context.Background(), f.away), nexus.UserClaims{UserID: f.guest, WorkspaceID: f.away})
	if _, err := f.pool.Exec(ctx, `UPDATE events_attendance SET status='attended' WHERE event_id=$1`, e.ID); err != nil {
		t.Fatal(err)
	}
	if got := f.read2(t, f.away, f.guest, e.ID).MyStatus; got != "registered" {
		t.Fatalf("a direct update changed the guest's row to %q", got)
	}
	if _, err := f.pool.Exec(ctx, `INSERT INTO events_attendance (tenant_id, event_id, user_id) VALUES ($1, $2, $3)`, f.host, e.ID, f.sb); err == nil {
		t.Fatal("a guest session inserted into the host's attendance")
	}
	// The member tenant cannot be rewritten.
	if _, err := f.pool.Exec(context.Background(), `UPDATE events_attendance SET member_tenant_id=$1 WHERE event_id=$2 AND user_id=$3`, f.host, e.ID, f.guest); err != nil {
		t.Fatal(err)
	}
	var home string
	if err := f.pool.QueryRow(context.Background(), `SELECT member_tenant_id::text FROM events_attendance WHERE event_id=$1 AND user_id=$2`, e.ID, f.guest).Scan(&home); err != nil {
		t.Fatal(err)
	}
	if home != f.away {
		t.Fatalf("member_tenant_id rewritten to %s", home)
	}
}

func TestPointsWithoutAttendanceStayInTheBranchThatGaveThem(t *testing.T) {
	f := newSharedFixture(t)
	e := f.hostEvent(t, 10, 0)
	ctx := context.Background()
	// The member moves to the away branch; the host's membership goes inactive.
	if _, err := f.pool.Exec(ctx, `UPDATE workspace.memberships SET active=false, is_primary=false, member_status='none' WHERE user_id=$1 AND tenant_id=$2`, f.member, f.host); err != nil {
		t.Fatal(err)
	}
	if _, err := f.pool.Exec(ctx, `INSERT INTO workspace.memberships (tenant_id, user_id, is_primary, member_status) VALUES ($1, $2, true, 'active')`, f.away, f.member); err != nil {
		t.Fatal(err)
	}
	// A task's points for work done in the host, written after the move.
	hostCtx := nexus.WithUser(nexus.WithWorkspaceID(ctx, f.host), nexus.UserClaims{UserID: f.organiser, WorkspaceID: f.host})
	if _, err := f.pool.Exec(hostCtx, `INSERT INTO events_point_entries (tenant_id,event_id,user_id,delta,reason,actor_id) VALUES ($1,$2,$3,-5,'task.undo',$4)`,
		f.host, e.ID, f.member, f.organiser); err != nil {
		t.Fatal(err)
	}
	var home string
	if err := f.pool.QueryRow(ctx, `SELECT member_tenant_id::text FROM events_point_entries WHERE event_id=$1 AND user_id=$2`, e.ID, f.member).Scan(&home); err != nil {
		t.Fatal(err)
	}
	if home != f.host {
		t.Fatalf("a task correction after a transfer landed in %s, want the host", home)
	}
}

func TestMemberOfBothBranchesRegistersWhereTheyAct(t *testing.T) {
	f := newSharedFixture(t)
	e := f.hostEvent(t, 10, 0)
	// The guest also belongs to the host, but acts from the away branch.
	if _, err := f.pool.Exec(context.Background(), `INSERT INTO workspace.memberships (tenant_id, user_id) VALUES ($1, $2)`, f.host, f.guest); err != nil {
		t.Fatal(err)
	}
	status(t, f.request("POST", "/"+e.ID+"/register", "", f.away, f.guest, false), 200)
	if got := f.read2(t, f.away, f.guest, e.ID).MyStatus; got != "registered" {
		t.Fatalf("the away session sees %q", got)
	}
}
