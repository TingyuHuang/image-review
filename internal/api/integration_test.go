package api_test

import (
	"encoding/json"
	"image"
	"image/color"
	"image/jpeg"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"github.com/tingyuhuang/image-review/internal/api"
	"github.com/tingyuhuang/image-review/internal/config"
	"github.com/tingyuhuang/image-review/internal/db"
	"github.com/tingyuhuang/image-review/internal/domain"
	"github.com/tingyuhuang/image-review/internal/media"
	"github.com/tingyuhuang/image-review/internal/mover"
	"github.com/tingyuhuang/image-review/internal/scanner"
	"github.com/tingyuhuang/image-review/internal/store"
	"github.com/tingyuhuang/image-review/internal/worker"
	"io"
	"log/slog"
)

// scene renders structured content so that two frames with the same params
// produce near-identical perceptual hashes (a genuine "burst").
func scene(dx, bright int, hue color.RGBA) image.Image {
	img := image.NewRGBA(image.Rect(0, 0, 320, 240))
	for y := 0; y < 240; y++ {
		for x := 0; x < 320; x++ {
			v := x*200/320 + bright
			r := clamp(int(hue.R) * v / 255)
			g := clamp(int(hue.G) * v / 255)
			b := clamp(int(hue.B) * v / 255)
			if x > 100+dx && x < 200+dx && y > 70 && y < 160 {
				r, g, b = 240, 240, 200
			}
			if (x+y)%64 < 6 {
				r, g, b = 20, 20, 30
			}
			img.Set(x, y, color.RGBA{uint8(r), uint8(g), uint8(b), 255})
		}
	}
	return img
}

func clamp(v int) int {
	if v < 0 {
		return 0
	}
	if v > 255 {
		return 255
	}
	return v
}

func writeJPEG(t *testing.T, path string, img image.Image) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if err := jpeg.Encode(f, img, &jpeg.Options{Quality: 90}); err != nil {
		t.Fatal(err)
	}
}

func setupServer(t *testing.T) (http.Handler, *store.Store, string, string) {
	t.Helper()
	dir := t.TempDir()
	inbox := filepath.Join(dir, "inbox")
	rejected := filepath.Join(dir, "_rejected")
	cache := filepath.Join(dir, "cache")

	// A true burst pair + two distinct scenes.
	base := color.RGBA{200, 120, 80, 255}
	writeJPEG(t, filepath.Join(inbox, "2024/06/burst_1.jpg"), scene(0, 0, base))
	writeJPEG(t, filepath.Join(inbox, "2024/06/burst_2.jpg"), scene(2, 4, base))
	writeJPEG(t, filepath.Join(inbox, "2024/06/portrait.jpg"), scene(60, 40, color.RGBA{80, 120, 220, 255}))
	writeJPEG(t, filepath.Join(inbox, "2024/07/night.jpg"), scene(20, -60, color.RGBA{120, 120, 160, 255}))

	cfg := config.Default()
	cfg.Sources = []string{inbox}
	cfg.RejectedRoot = rejected
	cfg.CacheDir = cache
	cfg.WorkerCount = 2
	cfg.Similarity.Threshold = 12

	sqlDB, err := db.Open(filepath.Join(cache, "cull.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { sqlDB.Close() })
	st := store.New(sqlDB)
	log := slog.New(slog.NewTextHandler(io.Discard, nil))

	tools := media.DetectTools("ffmpeg", "ffprobe", "exiftool")
	thumb := media.NewThumbnailer(cache, tools)
	pool := worker.NewPool(st, thumb, cfg, log)

	mv, err := mover.New(st, mover.Options{RejectedRoot: rejected, MoveSidecars: true}, log)
	if err != nil {
		t.Fatal(err)
	}

	srcID, _ := st.UpsertSource("inbox", inbox, "inbox")
	_, _ = st.UpsertSource("rejected", rejected, "rejected")
	sc := scanner.New(st, rejected, nil, log, nil)
	if err := sc.ScanSource(domain.Source{ID: srcID, RootPath: inbox, Kind: "inbox"}); err != nil {
		t.Fatal(err)
	}

	// Process every queued photo synchronously, then cluster.
	photos, _ := st.PhotosNeedingThumbnails(1000)
	for _, p := range photos {
		pool.ProcessSync(p.ID)
	}
	if err := pool.Recluster(); err != nil {
		t.Fatal(err)
	}

	srv := api.New(st, mv, pool, cfg, nil)
	return srv.Handler(), st, inbox, rejected
}

func getJSON(t *testing.T, h http.Handler, method, path string, out any) int {
	t.Helper()
	req := httptest.NewRequest(method, path, nil)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if out != nil && rec.Body.Len() > 0 {
		_ = json.Unmarshal(rec.Body.Bytes(), out)
	}
	return rec.Code
}

func TestEndToEnd(t *testing.T) {
	h, st, inbox, rejected := setupServer(t)

	// 1. All four photos are pending and thumbnailed.
	var list struct {
		Photos []map[string]any `json:"photos"`
	}
	if code := getJSON(t, h, "GET", "/api/v1/photos?state=pending&limit=50", &list); code != 200 {
		t.Fatalf("list status %d", code)
	}
	if len(list.Photos) != 4 {
		t.Fatalf("expected 4 pending photos, got %d", len(list.Photos))
	}

	// 2. The burst pair must share a similarity group (similar_count >= 2).
	burstGrouped := false
	var burstID int64
	for _, p := range list.Photos {
		name := p["filename"].(string)
		sc := int(p["similar_count"].(float64))
		if name == "burst_1.jpg" || name == "burst_2.jpg" {
			burstID = int64(p["id"].(float64))
			if sc >= 2 {
				burstGrouped = true
			}
		}
	}
	if !burstGrouped {
		t.Fatalf("expected burst frames to be grouped as similar; list=%v", list.Photos)
	}

	// /similar returns the partner.
	var sim struct {
		Photos []map[string]any `json:"photos"`
	}
	getJSON(t, h, "GET", "/api/v1/photos/"+itoa(burstID)+"/similar", &sim)
	if len(sim.Photos) < 1 {
		t.Fatalf("expected at least one similar photo for %d", burstID)
	}

	// 3. KEEP one photo -> leaves pending.
	keepID := int64(list.Photos[0]["id"].(float64))
	if code := getJSON(t, h, "POST", "/api/v1/photos/"+itoa(keepID)+"/keep", nil); code != 200 {
		t.Fatalf("keep status %d", code)
	}
	if p, _ := st.GetPhoto(keepID); p.State != domain.StateKept {
		t.Fatalf("expected kept, got %s", p.State)
	}

	// 4. SKIP another -> stays pending, skip_count incremented.
	skipID := int64(list.Photos[1]["id"].(float64))
	getJSON(t, h, "POST", "/api/v1/photos/"+itoa(skipID)+"/skip", nil)
	if p, _ := st.GetPhoto(skipID); p.State != domain.StatePending || p.SkipCount != 1 {
		t.Fatalf("expected pending w/ skip_count 1, got state=%s skip=%d", p.State, p.SkipCount)
	}

	// 5. REMOVE another -> file moves to rejected, preserving structure.
	removeID := int64(list.Photos[2]["id"].(float64))
	before, _ := st.GetPhoto(removeID)
	getJSON(t, h, "POST", "/api/v1/photos/"+itoa(removeID)+"/remove", nil)
	after, _ := st.GetPhoto(removeID)
	if after.State != domain.StateRejected {
		t.Fatalf("expected rejected, got %s", after.State)
	}
	wantDst := filepath.Join(rejected, before.RelPath)
	if _, err := os.Stat(wantDst); err != nil {
		t.Fatalf("expected file at %s: %v", wantDst, err)
	}
	if _, err := os.Stat(before.AbsPath); !os.IsNotExist(err) {
		t.Fatalf("expected original gone at %s", before.AbsPath)
	}

	// 6. UNDO the last action (the remove) -> file restored, pending again.
	if code := getJSON(t, h, "POST", "/api/v1/undo", nil); code != 200 {
		t.Fatalf("undo status %d", code)
	}
	restored, _ := st.GetPhoto(removeID)
	if restored.State != domain.StatePending {
		t.Fatalf("expected pending after undo, got %s", restored.State)
	}
	if _, err := os.Stat(filepath.Join(inbox, before.RelPath)); err != nil {
		t.Fatalf("expected file restored under inbox: %v", err)
	}

	// 7. Stats reflect the transitions.
	var stats store.Stats
	getJSON(t, h, "GET", "/api/v1/stats", &stats)
	if stats.Kept != 1 {
		t.Fatalf("expected 1 kept, got %+v", stats)
	}
}

func itoa(n int64) string {
	if n == 0 {
		return "0"
	}
	neg := n < 0
	if neg {
		n = -n
	}
	var b [20]byte
	i := len(b)
	for n > 0 {
		i--
		b[i] = byte('0' + n%10)
		n /= 10
	}
	if neg {
		i--
		b[i] = '-'
	}
	return string(b[i:])
}
