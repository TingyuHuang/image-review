package scanner

import (
	"image"
	"image/color"
	"image/jpeg"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"testing"

	"github.com/tingyuhuang/image-review/internal/db"
	"github.com/tingyuhuang/image-review/internal/domain"
	"github.com/tingyuhuang/image-review/internal/store"
)

func writeJPEG(t *testing.T, path string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	img := image.NewRGBA(image.Rect(0, 0, 32, 32))
	for x := 0; x < 32; x++ {
		for y := 0; y < 32; y++ {
			img.Set(x, y, color.RGBA{uint8(x * 8), uint8(y * 8), 100, 255})
		}
	}
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if err := jpeg.Encode(f, img, nil); err != nil {
		t.Fatal(err)
	}
}

// TestScanSkipsSynologyDirs verifies that DSM system folders (@eaDir thumbnail
// caches, #recycle bins, snapshots) are never indexed, while real photos under
// the same tree are.
func TestScanSkipsSynologyDirs(t *testing.T) {
	dir := t.TempDir()
	inbox := filepath.Join(dir, "photo")

	// Real user photos.
	writeJPEG(t, filepath.Join(inbox, "2024", "DSC0001.jpg"))
	writeJPEG(t, filepath.Join(inbox, "2024", "DSC0002.jpg"))

	// Synology-generated junk that must be ignored.
	writeJPEG(t, filepath.Join(inbox, "2024", "@eaDir", "DSC0001.jpg", "SYNOPHOTO_THUMB_M.jpg"))
	writeJPEG(t, filepath.Join(inbox, "@eaDir", "SYNOPHOTO_THUMB_XL.jpg"))
	writeJPEG(t, filepath.Join(inbox, "#recycle", "deleted.jpg"))
	writeJPEG(t, filepath.Join(inbox, "#snapshot", "snap.jpg"))

	sqlDB, err := db.Open(filepath.Join(dir, "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer sqlDB.Close()
	st := store.New(sqlDB)
	log := slog.New(slog.NewTextHandler(io.Discard, nil))

	srcID, _ := st.UpsertSource("photo", inbox, "inbox")
	sc := New(st, filepath.Join(dir, "_rejected"), nil, log, nil)
	if err := sc.ScanSource(domain.Source{ID: srcID, RootPath: inbox, Kind: "inbox"}); err != nil {
		t.Fatal(err)
	}

	photos, err := st.ListPhotos(store.PhotoFilter{Limit: 100})
	if err != nil {
		t.Fatal(err)
	}
	if len(photos) != 2 {
		var names []string
		for _, p := range photos {
			names = append(names, p.RelPath)
		}
		t.Fatalf("expected 2 real photos, got %d: %v", len(photos), names)
	}
	for _, p := range photos {
		if sc.inIgnoredDir(p.AbsPath) {
			t.Fatalf("indexed a photo inside an ignored dir: %s", p.AbsPath)
		}
	}
}

// TestInIgnoredDir checks the parent-walk guard used for filesystem events.
func TestInIgnoredDir(t *testing.T) {
	sc := New(nil, "", []string{"customjunk"}, slog.New(slog.NewTextHandler(io.Discard, nil)), nil)
	cases := map[string]bool{
		"/volume1/photo/2024/@eaDir/x/SYNOPHOTO_THUMB.jpg": true,
		"/volume1/photo/#recycle/old.jpg":                  true,
		"/volume1/photo/a/customjunk/y.jpg":                true,
		"/volume1/photo/2024/DSC0001.jpg":                  false,
	}
	for path, want := range cases {
		if got := sc.inIgnoredDir(path); got != want {
			t.Errorf("inIgnoredDir(%q)=%v want %v", path, got, want)
		}
	}
}
