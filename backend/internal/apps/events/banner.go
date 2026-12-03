package events

// Event banners (1.10.0, migration 00013): one picture per event, shown at
// the top of its card and page in the apps and on the web.
//
//	PUT    /api/v1/events/{id}/banner   body: the JPEG or PNG itself (events.manage)
//	GET    /api/v1/events/{id}/banner   the JPEG, or 404 (anyone who sees the event)
//	DELETE /api/v1/events/{id}/banner   (events.manage)
//
// The upload is decoded and encoded again as a JPEG no wider or taller than
// bannerSide, so what is stored is pixels and nothing else — no EXIF, no GPS
// position — and a file that only claims to be an image never reaches the
// table. Event.BannerVersion changes with every upload, so clients cache the
// picture under a URL that names it.

import (
	"bytes"
	"errors"
	"image"
	"image/color"
	"image/jpeg"
	_ "image/png" // a banner may arrive as a PNG
	"io"
	"net/http"
	"strconv"
	"time"

	"github.com/gerege-systems/open-gerege-nexus/backend/pkg/nexus"
	"github.com/go-chi/chi/v5"
	"golang.org/x/image/draw"
)

const (
	maxBannerBytes = 8 << 20
	// maxBannerPixels refuses, from the header alone, pictures whose decoded
	// frame would be a memory problem (4 bytes a pixel): 24 MP is ~96 MB.
	// 16-bit PNGs (8 bytes a pixel) are refused outright, below.
	maxBannerPixels = 24_000_000
	minBannerSide   = 200
	bannerSide      = 1600
)

var (
	errNotABanner     = errors.New("send a JPEG or PNG picture at least 200 pixels on each side")
	bannerDecodeSlots = make(chan struct{}, 2)
)

func normaliseBanner(raw []byte) ([]byte, error) {
	cfg, format, err := image.DecodeConfig(bytes.NewReader(raw))
	if err != nil || (format != "jpeg" && format != "png") {
		return nil, errNotABanner
	}
	if cfg.Width < minBannerSide || cfg.Height < minBannerSide || cfg.Width*cfg.Height > maxBannerPixels {
		return nil, errNotABanner
	}
	switch cfg.ColorModel {
	case color.RGBA64Model, color.NRGBA64Model, color.Gray16Model:
		// Twice the memory a pixel; no camera or poster needs it.
		return nil, errNotABanner
	}
	src, _, err := image.Decode(bytes.NewReader(raw))
	if err != nil {
		return nil, errNotABanner
	}
	w, h := cfg.Width, cfg.Height
	if w > bannerSide || h > bannerSide {
		if w >= h {
			h, w = h*bannerSide/w, bannerSide
		} else {
			w, h = w*bannerSide/h, bannerSide
		}
	}
	dst := image.NewRGBA(image.Rect(0, 0, w, h))
	draw.CatmullRom.Scale(dst, dst.Bounds(), src, src.Bounds(), draw.Src, nil)
	var out bytes.Buffer
	if err := jpeg.Encode(&out, dst, &jpeg.Options{Quality: 84}); err != nil {
		return nil, err
	}
	return out.Bytes(), nil
}

// putBanner is PUT /api/v1/events/{id}/banner.
func (m *Module) putBanner(w http.ResponseWriter, r *http.Request) {
	claims, ok := who(w, r)
	if !ok {
		return
	}
	id := chi.URLParam(r, "id")
	if _, err := m.loadEvent(r.Context(), claims.WorkspaceID, claims.UserID, id); err != nil {
		eventError(w, err)
		return
	}
	// The slot is taken before the body is read, so concurrent uploads hold
	// at most two bodies and two frames at once.
	select {
	case bannerDecodeSlots <- struct{}{}:
	case <-r.Context().Done():
		return
	}
	raw, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxBannerBytes))
	if err != nil {
		<-bannerDecodeSlots
		nexus.Error(w, http.StatusRequestEntityTooLarge, "the picture is larger than 8 MB")
		return
	}
	picture, err := normaliseBanner(raw)
	<-bannerDecodeSlots
	if err != nil {
		nexus.Error(w, http.StatusBadRequest, errNotABanner.Error())
		return
	}
	// The version is computed the way the event's own SELECT computes it,
	// so the two never differ by a rounded millisecond.
	var version int64
	if err := m.db.QueryRow(r.Context(), `INSERT INTO events_banners (event_id, tenant_id, content, updated_by)
		VALUES ($1, $2, $3, $4)
		ON CONFLICT (event_id) DO UPDATE SET content = EXCLUDED.content, updated_by = EXCLUDED.updated_by, updated_at = now()
		RETURNING floor(extract(epoch FROM updated_at) * 1000)::bigint`, id, claims.WorkspaceID, picture, claims.UserID).Scan(&version); err != nil {
		nexus.Error(w, http.StatusInternalServerError, "could not save the picture")
		return
	}
	nexus.Audit(r.Context(), claims.WorkspaceID, claims.UserID, "events.banner.save", id, map[string]any{"bytes": len(picture)})
	nexus.JSON(w, http.StatusOK, map[string]any{"banner_version": version})
}

// banner is GET /api/v1/events/{id}/banner: own branch's or a sharing one's.
func (m *Module) banner(w http.ResponseWriter, r *http.Request) {
	if _, ok := who(w, r); !ok {
		return
	}
	var picture []byte
	var at time.Time
	err := m.db.QueryRow(r.Context(), `SELECT content, updated_at FROM events_banners WHERE event_id = $1`,
		chi.URLParam(r, "id")).Scan(&picture, &at)
	if noRows(err) {
		nexus.Error(w, http.StatusNotFound, "this event has no picture")
		return
	}
	if err != nil {
		nexus.Error(w, http.StatusInternalServerError, "could not read the picture")
		return
	}
	// The URL names the version (?v=), so a copy may be kept; only by the
	// person's own browser or app, never a shared cache.
	w.Header().Set("Content-Type", "image/jpeg")
	w.Header().Set("Content-Length", strconv.Itoa(len(picture)))
	w.Header().Set("Cache-Control", "private, max-age=604800")
	w.Header().Set("Last-Modified", at.UTC().Format(http.TimeFormat))
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(picture)
}

// deleteBanner is DELETE /api/v1/events/{id}/banner.
func (m *Module) deleteBanner(w http.ResponseWriter, r *http.Request) {
	claims, ok := who(w, r)
	if !ok {
		return
	}
	id := chi.URLParam(r, "id")
	if _, err := m.db.Exec(r.Context(), `DELETE FROM events_banners WHERE tenant_id = $1 AND event_id = $2`, claims.WorkspaceID, id); err != nil {
		nexus.Error(w, http.StatusInternalServerError, "could not remove the picture")
		return
	}
	nexus.Audit(r.Context(), claims.WorkspaceID, claims.UserID, "events.banner.delete", id, nil)
	nexus.JSON(w, http.StatusOK, map[string]any{"banner_version": 0})
}
