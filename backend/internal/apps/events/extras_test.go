package events

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/gerege-systems/open-gerege-nexus/backend/pkg/nexus"
)

func (f *sharedFixture) checkinCode(t *testing.T, eventID string) string {
	t.Helper()
	issued := f.request("POST", "/"+eventID+"/check-in-code", "", f.host, f.organiser, true)
	status(t, issued, 200)
	var code struct {
		Token string `json:"token"`
	}
	_ = json.Unmarshal(issued.Body.Bytes(), &code)
	return code.Token
}

func TestExtrasValidateAndShow(t *testing.T) {
	f := newSharedFixture(t)
	e := f.hostEvent(t, 10, 0)
	status(t, f.request("PUT", "/"+e.ID+"/extras", `{"photos_url":"http://x"}`, f.host, f.organiser, true), 400)
	status(t, f.request("PUT", "/"+e.ID+"/extras", `{"raffle_from":5}`, f.host, f.organiser, true), 400)
	status(t, f.request("PUT", "/"+e.ID+"/extras", `{"agenda":[{"time":"18:00"}]}`, f.host, f.organiser, true), 400)
	status(t, f.request("PUT", "/"+e.ID+"/extras", `{}`, f.host, f.member, false), 403)
	body := `{"agenda":[{"time":"18:00","title":"Нээлт"},{"time":"19:00","title":"Шагнал гардуулах","note":"Их танхим"}],
		"photos_url":"https://drive.google.com/x","ticket_price":50000,"raffle_from":200,"raffle_to":250}`
	w := f.request("PUT", "/"+e.ID+"/extras", body, f.host, f.organiser, true)
	status(t, w, 200)
	got := f.read2(t, f.away, f.guest, e.ID)
	if len(got.Agenda) != 2 || got.Agenda[1].Note != "Их танхим" || got.TicketPrice != 50000 ||
		got.PhotosURL != "https://drive.google.com/x" || got.RaffleFrom == nil || *got.RaffleTo != 250 {
		t.Fatalf("guest sees %+v", got)
	}
	// A guest edits nothing of it.
	status(t, f.request("PUT", "/"+e.ID+"/extras", body, f.away, f.guest, true), 404)
}

func TestRaffleNumbersFollowAttendanceAndDrawsAreFair(t *testing.T) {
	f := newSharedFixture(t)
	e := f.hostEvent(t, 10, 0)
	status(t, f.request("PUT", "/"+e.ID+"/extras", `{"raffle_from":200,"raffle_to":201}`, f.host, f.organiser, true), 200)
	status(t, f.request("POST", "/"+e.ID+"/register", "", f.host, f.member, false), 200)
	status(t, f.request("POST", "/"+e.ID+"/register", "", f.away, f.guest, false), 200)
	// Registering gives no number; attendance does, in order.
	if n := f.read2(t, f.host, f.member, e.ID).MyRaffleNumber; n != nil {
		t.Fatalf("a number before attendance: %d", *n)
	}
	token := f.checkinCode(t, e.ID)
	status(t, f.request("POST", "/"+e.ID+"/check-in", `{"token":"`+token+`"}`, f.host, f.member, false), 200)
	status(t, f.request("POST", "/"+e.ID+"/check-in", `{"token":"`+token+`"}`, f.away, f.guest, false), 200)
	m, g := f.read2(t, f.host, f.member, e.ID).MyRaffleNumber, f.read2(t, f.away, f.guest, e.ID).MyRaffleNumber
	if m == nil || g == nil || *m != 200 || *g != 201 {
		t.Fatalf("numbers member=%v guest=%v", m, g)
	}
	// A range that would orphan given numbers is refused; one that grows is fine.
	status(t, f.request("PUT", "/"+e.ID+"/extras", `{"raffle_from":300,"raffle_to":310}`, f.host, f.organiser, true), 409)
	status(t, f.request("PUT", "/"+e.ID+"/extras", `{"raffle_from":200,"raffle_to":250}`, f.host, f.organiser, true), 200)

	status(t, f.request("POST", "/"+e.ID+"/raffle/draw", `{"prize":"Чихэвч"}`, f.host, f.member, false), 403)
	drawn := map[int]bool{}
	for range 2 {
		w := f.request("POST", "/"+e.ID+"/raffle/draw", `{"prize":"Чихэвч"}`, f.host, f.organiser, true)
		status(t, w, 200)
		var d RaffleDraw
		_ = json.Unmarshal(w.Body.Bytes(), &d)
		if d.Number != 200 && d.Number != 201 || drawn[d.Number] {
			t.Fatalf("drew %d after %v", d.Number, drawn)
		}
		drawn[d.Number] = true
	}
	status(t, f.request("POST", "/"+e.ID+"/raffle/draw", "", f.host, f.organiser, true), 409)
	// The guest sees the draws and their own number, not the winners' names.
	w := f.request("GET", "/"+e.ID+"/raffle", "", f.away, f.guest, false)
	status(t, w, 200)
	if b := w.Body.String(); !strings.Contains(b, `"my_number":201`) || strings.Contains(b, "Shared member") || !strings.Contains(b, "Чихэвч") {
		t.Fatal(b)
	}
	w = f.request("GET", "/"+e.ID+"/raffle", "", f.host, f.organiser, true)
	if b := w.Body.String(); !strings.Contains(b, `"name":"Shared member"`) {
		t.Fatal(b)
	}
}

func TestSeatsAreTheOrganisers(t *testing.T) {
	f := newSharedFixture(t)
	e := f.hostEvent(t, 10, 0)
	status(t, f.request("POST", "/"+e.ID+"/register", "", f.away, f.guest, false), 200)
	status(t, f.request("PUT", "/"+e.ID+"/attendance/"+f.guest+"/seat", `{"seat":"7"}`, f.host, f.member, false), 403)
	status(t, f.request("PUT", "/"+e.ID+"/attendance/"+f.member+"/seat", `{"seat":"7"}`, f.host, f.organiser, true), 404)
	status(t, f.request("PUT", "/"+e.ID+"/attendance/"+f.guest+"/seat", `{"seat":"VIP-7"}`, f.host, f.organiser, true), 200)
	if got := f.read2(t, f.away, f.guest, e.ID).MySeat; got != "VIP-7" {
		t.Fatalf("seat %q", got)
	}
	att := f.request("GET", "/"+e.ID+"/attendance", "", f.host, f.organiser, true)
	if !strings.Contains(att.Body.String(), `"seat":"VIP-7"`) {
		t.Fatal(att.Body.String())
	}
}

func TestNominationsOneVotePerAttendee(t *testing.T) {
	f := newSharedFixture(t)
	e := f.hostEvent(t, 10, 0)
	status(t, f.request("POST", "/"+e.ID+"/nominations", `{"title":"Шилдэг","status":"open","nominees":[{"name":"А"}]}`, f.host, f.organiser, true), 400)
	w := f.request("POST", "/"+e.ID+"/nominations", `{"title":"Шилдэг идэвхтэн","nominees":[{"name":"Бат"},{"name":"Сараа","photo_url":"https://x/y.jpg"}]}`, f.host, f.organiser, true)
	status(t, w, 200)
	var created struct {
		ID string `json:"id"`
	}
	_ = json.Unmarshal(w.Body.Bytes(), &created)
	list := func(tenant, user string, admin bool) struct {
		Nominations []Nomination `json:"nominations"`
		CanVote     bool         `json:"can_vote"`
	} {
		t.Helper()
		w := f.request("GET", "/"+e.ID+"/nominations", "", tenant, user, admin)
		status(t, w, 200)
		var out struct {
			Nominations []Nomination `json:"nominations"`
			CanVote     bool         `json:"can_vote"`
		}
		_ = json.Unmarshal(w.Body.Bytes(), &out)
		return out
	}
	if got := list(f.away, f.guest, false); len(got.Nominations) != 0 {
		t.Fatal("a guest saw a draft")
	}
	status(t, f.request("PUT", "/"+e.ID+"/nominations/"+created.ID, `{"title":"Шилдэг идэвхтэн","status":"open","nominees":[{"name":"Бат"},{"name":"Сараа","photo_url":"https://x/y.jpg"}]}`, f.host, f.organiser, true), 200)
	nom := list(f.away, f.guest, false).Nominations
	if len(nom) != 1 || len(nom[0].Nominees) != 2 || nom[0].Nominees[0].Votes != nil {
		t.Fatalf("guest list %+v", nom)
	}
	bat, saraa := nom[0].Nominees[0].ID, nom[0].Nominees[1].ID
	vote := func(tenant, user, nominee string) int {
		return f.request("POST", "/"+e.ID+"/nominations/"+created.ID+"/vote", `{"nominee_id":"`+nominee+`"}`, tenant, user, false).Code
	}
	// Not attended yet.
	status(t, f.request("POST", "/"+e.ID+"/register", "", f.away, f.guest, false), 200)
	status(t, f.request("POST", "/"+e.ID+"/register", "", f.host, f.member, false), 200)
	if c := vote(f.away, f.guest, bat); c != 403 {
		t.Fatalf("unattended vote %d", c)
	}
	token := f.checkinCode(t, e.ID)
	status(t, f.request("POST", "/"+e.ID+"/check-in", `{"token":"`+token+`"}`, f.away, f.guest, false), 200)
	status(t, f.request("POST", "/"+e.ID+"/check-in", `{"token":"`+token+`"}`, f.host, f.member, false), 200)
	if c := vote(f.away, f.guest, bat); c != 200 {
		t.Fatalf("guest vote %d", c)
	}
	if c := vote(f.away, f.guest, saraa); c != 409 {
		t.Fatalf("second vote %d", c)
	}
	if c := vote(f.host, f.member, saraa); c != 200 {
		t.Fatalf("member vote %d", c)
	}
	if c := vote(f.sandbox, f.sb, saraa); c != 404 {
		t.Fatalf("sandbox vote %d", c)
	}
	if got := list(f.away, f.guest, false).Nominations[0]; got.MyVote != bat || got.Nominees[0].Votes != nil {
		t.Fatalf("open nomination shows %+v", got)
	}
	// Organisers see the count while open; the nominees are now fixed.
	if got := list(f.host, f.organiser, true).Nominations[0]; got.Nominees[0].Votes == nil || *got.Nominees[0].Votes != 1 {
		t.Fatalf("organiser tally %+v", got)
	}
	w = f.request("PUT", "/"+e.ID+"/nominations/"+created.ID, `{"title":"Шилдэг идэвхтэн","status":"closed","nominees":[{"name":"Шинэ"},{"name":"Хүн"}]}`, f.host, f.organiser, true)
	status(t, w, 200)
	if !strings.Contains(w.Body.String(), `"nominees_replaced":false`) {
		t.Fatal(w.Body.String())
	}
	got := list(f.away, f.guest, false).Nominations[0]
	if got.Status != "closed" || got.Nominees[1].Name != "Сараа" || *got.Nominees[1].Votes != 1 {
		t.Fatalf("closed %+v", got)
	}
	status(t, f.request("DELETE", "/"+e.ID+"/nominations/"+created.ID, "", f.host, f.organiser, true), 409)
	// Nobody reads the ballots directly.
	ctx := nexus.WithUser(nexus.WithWorkspaceID(context.Background(), f.host), nexus.UserClaims{UserID: f.organiser, WorkspaceID: f.host})
	if _, err := f.pool.Exec(ctx, `SELECT 1 FROM events_nomination_votes LIMIT 1`); err == nil {
		t.Fatal("the tenant role read the votes table")
	}
}

type fakeQPay struct {
	server   *httptest.Server
	paid     atomic.Bool
	invoices atomic.Int32
}

func newFakeQPay(t *testing.T) *fakeQPay {
	f := &fakeQPay{}
	f.server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/v2/auth/token":
			if u, p, ok := r.BasicAuth(); !ok || u != "client" || p != "secret" {
				w.WriteHeader(401)
				return
			}
			_, _ = w.Write([]byte(`{"access_token":"tok","expires_in":3600}`))
		case "/v2/invoice":
			if r.Header.Get("Authorization") != "Bearer tok" {
				w.WriteHeader(401)
				return
			}
			var in map[string]any
			_ = json.NewDecoder(r.Body).Decode(&in)
			if in["invoice_code"] != "SDY_INVOICE" || in["amount"].(float64) != 50000 {
				w.WriteHeader(400)
				return
			}
			n := f.invoices.Add(1)
			_, _ = fmt.Fprintf(w, `{"invoice_id":"inv-%d","qr_text":"QRDATA","qPay_shortUrl":"https://s.qpay.mn/x","urls":[{"name":"Khan bank","link":"khanbank://q?x"}]}`, n)
		case "/v2/payment/check":
			if f.paid.Load() {
				_, _ = w.Write([]byte(`{"count":1,"paid_amount":50000,"rows":[{"payment_id":"p-1","payment_status":"PAID","payment_amount":"50000.00"}]}`))
			} else {
				_, _ = w.Write([]byte(`{"count":0,"paid_amount":0,"rows":[]}`))
			}
		default:
			w.WriteHeader(404)
		}
	}))
	t.Cleanup(f.server.Close)
	return f
}

func TestTicketPaymentThroughQPay(t *testing.T) {
	f := newSharedFixture(t)
	qp := newFakeQPay(t)
	f.module.qpay = newQPay(qpayConfig{BaseURL: qp.server.URL, ClientID: "client", ClientSecret: "secret", InvoiceCode: "SDY_INVOICE", PublicOrigin: "https://e-sdy.mn"})
	e := f.hostEvent(t, 10, 0)
	status(t, f.request("POST", "/"+e.ID+"/pay", "", f.away, f.guest, false), 409) // no price
	status(t, f.request("PUT", "/"+e.ID+"/extras", `{"ticket_price":50000}`, f.host, f.organiser, true), 200)
	status(t, f.request("POST", "/"+e.ID+"/pay", "", f.away, f.guest, false), 409) // not registered
	status(t, f.request("POST", "/"+e.ID+"/register", "", f.away, f.guest, false), 200)
	w := f.request("POST", "/"+e.ID+"/pay", "", f.away, f.guest, false)
	status(t, w, 200)
	var p Payment
	_ = json.Unmarshal(w.Body.Bytes(), &p)
	if p.QRText != "QRDATA" || p.Amount != 50000 || len(p.URLs) != 1 || p.Status != "pending" {
		t.Fatalf("%+v", p)
	}
	// Asking again hands back the same invoice.
	status(t, f.request("POST", "/"+e.ID+"/pay", "", f.away, f.guest, false), 200)
	if qp.invoices.Load() != 1 {
		t.Fatalf("%d invoices", qp.invoices.Load())
	}
	check := func() string {
		w := f.request("POST", "/"+e.ID+"/pay/check", "", f.away, f.guest, false)
		status(t, w, 200)
		return w.Body.String()
	}
	if b := check(); !strings.Contains(b, `"paid":false`) {
		t.Fatal(b)
	}
	// A guest cannot write a payment themselves.
	ctx := nexus.WithUser(nexus.WithWorkspaceID(context.Background(), f.away), nexus.UserClaims{UserID: f.guest, WorkspaceID: f.away})
	if _, err := f.pool.Exec(ctx, `UPDATE events_payments SET status='paid'`); err == nil {
		t.Fatal("a tenant session updated a payment")
	}
	qp.paid.Store(true)
	if b := check(); !strings.Contains(b, `"paid":true`) {
		t.Fatal(b)
	}
	if !f.read2(t, f.away, f.guest, e.ID).MyPaid {
		t.Fatal("not paid after settling")
	}
	att := f.request("GET", "/"+e.ID+"/attendance", "", f.host, f.organiser, true)
	if !strings.Contains(att.Body.String(), `"paid":true`) {
		t.Fatal(att.Body.String())
	}
	status(t, f.request("POST", "/"+e.ID+"/pay", "", f.away, f.guest, false), 409)
	// Paid: no withdrawing.
	status(t, f.request("DELETE", "/"+e.ID+"/register", "", f.away, f.guest, false), 409)

	// Cash at the door, recorded by the organiser with a reason.
	status(t, f.request("POST", "/"+e.ID+"/register", "", f.host, f.member, false), 200)
	status(t, f.request("PUT", "/"+e.ID+"/attendance/"+f.member+"/paid", `{"paid":true}`, f.host, f.organiser, true), 400)
	status(t, f.request("PUT", "/"+e.ID+"/attendance/"+f.member+"/paid", `{"paid":true,"note":"Бэлнээр"}`, f.host, f.member, false), 403)
	status(t, f.request("PUT", "/"+e.ID+"/attendance/"+f.member+"/paid", `{"paid":true,"note":"Бэлнээр"}`, f.host, f.organiser, true), 200)
	if !f.read2(t, f.host, f.member, e.ID).MyPaid {
		t.Fatal("cash payment not recorded")
	}
	status(t, f.request("DELETE", "/"+e.ID+"/register", "", f.host, f.member, false), 409)
}

func TestTicketPaymentWithoutQPayIsRefused(t *testing.T) {
	f := newSharedFixture(t)
	f.module.qpay = newQPay(qpayConfig{})
	e := f.hostEvent(t, 10, 0)
	status(t, f.request("PUT", "/"+e.ID+"/extras", `{"ticket_price":50000}`, f.host, f.organiser, true), 200)
	status(t, f.request("POST", "/"+e.ID+"/register", "", f.host, f.member, false), 200)
	status(t, f.request("POST", "/"+e.ID+"/pay", "", f.host, f.member, false), 503)
}
