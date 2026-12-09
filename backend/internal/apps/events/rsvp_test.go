package events

import (
	"encoding/json"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestRSVPInputValidation(t *testing.T) {
	cases := []struct {
		in         rsvpInput
		ok         bool
		phone      string
		wantGuests int
	}{
		{rsvpInput{Name: "  Бат  Эрдэнэ ", Phone: "+976 9911-2233", Response: "yes"}, true, "+97699112233", 1},
		{rsvpInput{Name: "Сараа", Phone: "99112233", Response: "plus1", Guests: 1}, true, "99112233", 2},
		{rsvpInput{Name: "Сараа", Phone: "99112233", Response: "plus1", Guests: 4}, true, "99112233", 4},
		{rsvpInput{Name: "Дорж", Phone: "99112233", Response: "no", Guests: 5}, true, "99112233", 0},
		{rsvpInput{Name: "", Phone: "99112233", Response: "yes"}, false, "", 0},
		{rsvpInput{Name: "Дорж", Phone: "12", Response: "yes"}, false, "", 0},
		{rsvpInput{Name: "Дорж", Phone: "9911a2233", Response: "yes"}, false, "", 0},
		{rsvpInput{Name: "Дорж", Phone: "99+112233", Response: "yes"}, false, "", 0},
		{rsvpInput{Name: "Дорж", Phone: "99112233", Response: "maybe"}, false, "", 0},
		{rsvpInput{Name: "Дорж", Phone: "99112233", Response: "yes", Guests: 11}, false, "", 0},
		{rsvpInput{Name: strings.Repeat("ө", 121), Phone: "99112233", Response: "yes"}, false, "", 0},
	}
	for i, c := range cases {
		in := c.in
		err := in.validate()
		if (err == nil) != c.ok {
			t.Fatalf("case %d: ok=%v, err=%v", i, c.ok, err)
		}
		if c.ok && (in.Phone != c.phone || in.Guests != c.wantGuests) {
			t.Fatalf("case %d: got phone %q guests %d", i, in.Phone, in.Guests)
		}
	}
}

// anonymous calls the router with no tenant and no user, as a guest would.
func (f *eventFixture) anonymous(method, path, body string) *httptest.ResponseRecorder {
	r := httptest.NewRequest(method, path, strings.NewReader(body))
	w := httptest.NewRecorder()
	f.router.ServeHTTP(w, r)
	return w
}

func TestPublicRSVPRoundTrip(t *testing.T) {
	f := newEventFixture(t)
	e := f.create(t, 50)
	organiser, member := f.users[0], f.users[1]

	// Only an organiser opens the link or reads the answers.
	status(t, f.request("POST", "/"+e.ID+"/rsvp/link", "", f.tenant, member, false), 403)
	status(t, f.request("GET", "/"+e.ID+"/rsvp", "", f.tenant, member, false), 403)
	status(t, f.request("POST", "/"+e.ID+"/rsvp/link", `{"slug":"Bad Slug!"}`, f.tenant, organiser, true), 400)
	slug := "silver-rose-" + e.ID[:8]
	opened := f.request("POST", "/"+e.ID+"/rsvp/link", `{"slug":"`+slug+`"}`, f.tenant, organiser, true)
	status(t, opened, 200)
	var link rsvpLink
	if err := json.Unmarshal(opened.Body.Bytes(), &link); err != nil || link.Token != slug || !link.Open {
		t.Fatalf("link = %+v, err %v", link, err)
	}
	// Another event cannot take the same address.
	second := f.create(t, 50)
	status(t, f.request("POST", "/"+second.ID+"/rsvp/link", `{"slug":"`+slug+`"}`, f.tenant, organiser, true), 409)
	// Without a slug an event gets a random address.
	random := f.request("POST", "/"+second.ID+"/rsvp/link", "", f.tenant, organiser, true)
	status(t, random, 200)
	var r rsvpLink
	_ = json.Unmarshal(random.Body.Bytes(), &r)
	if !rsvpSlug.MatchString(r.Token) || !strings.HasPrefix(r.Token, "rsvp-") {
		t.Fatalf("random address = %q", r.Token)
	}
	// Reopening keeps the token: it is already printed in invitations.
	again := f.request("POST", "/"+e.ID+"/rsvp/link", "", f.tenant, organiser, true)
	var same rsvpLink
	_ = json.Unmarshal(again.Body.Bytes(), &same)
	if same.Token != link.Token {
		t.Fatalf("token changed on reopen: %s → %s", link.Token, same.Token)
	}

	public := "/api/v1/rsvp/" + link.Token
	status(t, f.anonymous("GET", public, ""), 200)
	status(t, f.anonymous("GET", "/api/v1/rsvp/no-such-invitation", ""), 404)
	status(t, f.anonymous("GET", "/api/v1/rsvp/x", ""), 404)
	status(t, f.anonymous("POST", public, `{"name":"Зочин","phone":"9911 2233","response":"yes"}`), 200)
	// The same phone again updates rather than adds.
	status(t, f.anonymous("POST", public, `{"name":"Зочин","phone":"99112233","response":"plus1"}`), 200)
	status(t, f.anonymous("POST", public, `{"name":"Өөр","phone":"88112233","response":"no"}`), 200)
	status(t, f.anonymous("POST", public, `{"name":"","phone":"88112233","response":"no"}`), 400)

	list := f.request("GET", "/"+e.ID+"/rsvp", "", f.tenant, organiser, true)
	status(t, list, 200)
	var got struct {
		Answers []rsvpRow      `json:"answers"`
		Totals  map[string]int `json:"totals"`
	}
	if err := json.Unmarshal(list.Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	if len(got.Answers) != 2 || got.Totals["plus1"] != 1 || got.Totals["no"] != 1 || got.Totals["guests"] != 2 {
		t.Fatalf("answers = %+v totals = %v", got.Answers, got.Totals)
	}
	// Another organisation sees nothing of it.
	status(t, f.request("GET", "/"+e.ID+"/rsvp", "", f.other, organiser, true), 404)

	// Closed: no new answers.
	status(t, f.request("DELETE", "/"+e.ID+"/rsvp/link", "", f.tenant, organiser, true), 200)
	status(t, f.anonymous("POST", public, `{"name":"Хожуу","phone":"77112233","response":"yes"}`), 410)

	status(t, f.request("DELETE", "/"+e.ID+"/rsvp/"+got.Answers[0].ID, "", f.tenant, organiser, true), 200)
}
