package events

import (
	"bytes"
	"encoding/json"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gerege-systems/open-gerege-nexus/backend/pkg/nexus"
)

func picture(t *testing.T, w, h int, asPNG bool) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for x := 0; x < w; x += 7 {
		for y := 0; y < h; y += 5 {
			img.Set(x, y, color.RGBA{200, 20, 30, 255})
		}
	}
	var buf bytes.Buffer
	var err error
	if asPNG {
		err = png.Encode(&buf, img)
	} else {
		err = jpeg.Encode(&buf, img, nil)
	}
	if err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func (f *sharedFixture) upload(method, eventID string, body []byte, tenant, user string, admin bool) *httptest.ResponseRecorder {
	r := httptest.NewRequest(method, "/api/v1/events/"+eventID+"/banner", bytes.NewReader(body))
	ctx := nexus.WithWorkspaceID(r.Context(), tenant)
	ctx = nexus.WithUser(ctx, nexus.UserClaims{WorkspaceID: tenant, UserID: user, IsAdmin: admin})
	w := httptest.NewRecorder()
	f.router.ServeHTTP(w, r.WithContext(ctx))
	return w
}

func TestEventBanner(t *testing.T) {
	f := newSharedFixture(t)
	e := f.hostEvent(t, 10, 0)
	status(t, f.upload("PUT", e.ID, []byte("not a picture"), f.host, f.organiser, true), 400)
	status(t, f.upload("PUT", e.ID, picture(t, 100, 100, false), f.host, f.organiser, true), 400)
	status(t, f.upload("PUT", e.ID, picture(t, 800, 600, false), f.host, f.member, false), 403)
	status(t, f.upload("PUT", e.ID, picture(t, 800, 600, false), f.away, f.guest, true), 404)

	// A large PNG is stored as a JPEG no larger than 1600 on its long side.
	w := f.upload("PUT", e.ID, picture(t, 3200, 1800, true), f.host, f.organiser, true)
	status(t, w, 200)
	var saved struct {
		Version int64 `json:"banner_version"`
	}
	_ = json.Unmarshal(w.Body.Bytes(), &saved)
	if saved.Version == 0 {
		t.Fatal(w.Body.String())
	}
	if got := f.read2(t, f.away, f.guest, e.ID).BannerVersion; got != saved.Version {
		t.Fatalf("guest sees version %d, want %d", got, saved.Version)
	}
	get := f.upload("GET", e.ID, nil, f.away, f.guest, false)
	status(t, get, 200)
	if get.Header().Get("Content-Type") != "image/jpeg" || !strings.Contains(get.Header().Get("Cache-Control"), "private") {
		t.Fatalf("headers %v", get.Header())
	}
	cfg, format, err := image.DecodeConfig(bytes.NewReader(get.Body.Bytes()))
	if err != nil || format != "jpeg" || cfg.Width != 1600 || cfg.Height != 900 {
		t.Fatalf("stored %s %dx%d %v", format, cfg.Width, cfg.Height, err)
	}
	// The opted-out sandbox sees neither the event nor its picture.
	status(t, f.upload("GET", e.ID, nil, f.sandbox, f.sb, false), 404)

	// Replacing it changes the version; removing it leaves none.
	status(t, f.upload("PUT", e.ID, picture(t, 900, 900, false), f.host, f.organiser, true), 200)
	if f.read2(t, f.host, f.member, e.ID).BannerVersion == saved.Version {
		t.Fatal("version unchanged after a new upload")
	}
	status(t, f.upload("DELETE", e.ID, nil, f.host, f.member, false), 403)
	status(t, f.upload("DELETE", e.ID, nil, f.host, f.organiser, true), 200)
	if f.read2(t, f.host, f.member, e.ID).BannerVersion != 0 {
		t.Fatal("banner still there")
	}
	status(t, f.upload("GET", e.ID, nil, f.host, f.member, false), http.StatusNotFound)
}

// A 16-bit PNG decodes at 8 bytes a pixel: refused from its header.
func TestBanner16BitPNGIsRefused(t *testing.T) {
	img := image.NewNRGBA64(image.Rect(0, 0, 400, 300))
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	if _, err := normaliseBanner(buf.Bytes()); err == nil {
		t.Fatal("a 16-bit PNG was accepted")
	}
	if _, err := normaliseBanner(picture(t, 400, 300, true)); err != nil {
		t.Fatalf("an 8-bit PNG was refused: %v", err)
	}
}
