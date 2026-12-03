package events

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gerege-systems/open-gerege-nexus/backend/pkg/nexus"
)

// Many people behind one address each keep their own budget.
func TestPerPersonLimitIgnoresTheSharedAddress(t *testing.T) {
	personLimitsOff.Store(false)
	t.Cleanup(func() { personLimitsOff.Store(true) })
	h := perPerson(10, 3)(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(200) }))
	hit := func(user string) int {
		r := httptest.NewRequest("POST", "/", nil)
		r.RemoteAddr = "203.0.113.7:4000" // the venue's one public address
		r = r.WithContext(nexus.WithUser(r.Context(), nexus.UserClaims{UserID: user, WorkspaceID: "t"}))
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		return w.Code
	}
	for i := range 300 {
		if code := hit(string(rune('a'+i%26)) + string(rune('A'+i/26))); code != 200 {
			t.Fatalf("person %d refused with %d", i, code)
		}
	}
	for range 3 {
		if code := hit("same"); code != 200 {
			t.Fatalf("burst refused: %d", code)
		}
	}
	if code := hit("same"); code != http.StatusTooManyRequests {
		t.Fatalf("one person past the burst got %d", code)
	}
}
