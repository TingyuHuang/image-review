package mover

import (
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"testing"

	"github.com/tingyuhuang/image-review/internal/db"
	"github.com/tingyuhuang/image-review/internal/domain"
	"github.com/tingyuhuang/image-review/internal/store"
)

func setup(t *testing.T) (*store.Store, *Mover, string, string) {
	t.Helper()
	dir := t.TempDir()
	inbox := filepath.Join(dir, "inbox")
	rejected := filepath.Join(dir, "_rejected")
	if err := os.MkdirAll(filepath.Join(inbox, "2024", "06"), 0o755); err != nil {
		t.Fatal(err)
	}
	sqlDB, err := db.Open(filepath.Join(dir, "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { sqlDB.Close() })
	st := store.New(sqlDB)
	mv, err := New(st, Options{RejectedRoot: rejected, MoveSidecars: true}, slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err != nil {
		t.Fatal(err)
	}
	return st, mv, inbox, rejected
}

func writeFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func insertPhoto(t *testing.T, st *store.Store, sourceID int64, abs, rel string) *domain.Photo {
	t.Helper()
	p := &domain.Photo{
		SourceID: sourceID, RelPath: rel, AbsPath: abs, Filename: filepath.Base(abs),
		MediaType: domain.MediaImage, State: domain.StatePending, ThumbStatus: domain.ThumbQueued,
		SizeBytes: 10,
	}
	id, err := st.InsertPhoto(p)
	if err != nil {
		t.Fatal(err)
	}
	got, err := st.GetPhoto(id)
	if err != nil {
		t.Fatal(err)
	}
	return got
}

func TestRejectMovesFilePreservingStructure(t *testing.T) {
	st, mv, inbox, rejected := setup(t)
	srcID, _ := st.UpsertSource("inbox", inbox, "inbox")

	rel := filepath.Join("2024", "06", "IMG_1.jpg")
	abs := filepath.Join(inbox, rel)
	writeFile(t, abs, "hello")
	writeFile(t, abs[:len(abs)-4]+".xmp", "sidecar") // companion sidecar

	p := insertPhoto(t, st, srcID, abs, rel)
	if err := mv.Reject(p, "batch1"); err != nil {
		t.Fatal(err)
	}

	dst := filepath.Join(rejected, rel)
	if _, err := os.Stat(dst); err != nil {
		t.Fatalf("expected file moved to %s: %v", dst, err)
	}
	if _, err := os.Stat(abs); !os.IsNotExist(err) {
		t.Fatalf("expected original gone, still present at %s", abs)
	}
	// Sidecar moved too.
	if _, err := os.Stat(dst[:len(dst)-4] + ".xmp"); err != nil {
		t.Fatalf("expected sidecar moved: %v", err)
	}
	got, _ := st.GetPhoto(p.ID)
	if got.State != domain.StateRejected {
		t.Fatalf("expected rejected state, got %s", got.State)
	}
	if got.AbsPath != dst {
		t.Fatalf("expected abs_path updated to %s, got %s", dst, got.AbsPath)
	}
}

func TestUndoRestoresFile(t *testing.T) {
	st, mv, inbox, _ := setup(t)
	srcID, _ := st.UpsertSource("inbox", inbox, "inbox")

	rel := "IMG_2.jpg"
	abs := filepath.Join(inbox, rel)
	writeFile(t, abs, "world")
	p := insertPhoto(t, st, srcID, abs, rel)

	if err := mv.Reject(p, "batch2"); err != nil {
		t.Fatal(err)
	}
	acts, err := st.ActionsForBatch("batch2")
	if err != nil || len(acts) != 1 {
		t.Fatalf("expected 1 action, got %d (err %v)", len(acts), err)
	}
	if err := mv.Undo(acts[0]); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(abs); err != nil {
		t.Fatalf("expected file restored to %s: %v", abs, err)
	}
	got, _ := st.GetPhoto(p.ID)
	if got.State != domain.StatePending {
		t.Fatalf("expected pending after undo, got %s", got.State)
	}
}

func TestRejectCollisionDedup(t *testing.T) {
	st, mv, inbox, rejected := setup(t)
	srcID, _ := st.UpsertSource("inbox", inbox, "inbox")

	rel := "dup.jpg"
	abs := filepath.Join(inbox, rel)
	writeFile(t, abs, "same-content")
	// Pre-existing identical file already in trash.
	writeFile(t, filepath.Join(rejected, rel), "same-content")

	p := insertPhoto(t, st, srcID, abs, rel)
	if err := mv.Reject(p, "b"); err != nil {
		t.Fatal(err)
	}
	// Source should be gone (deduped), trash keeps one copy.
	if _, err := os.Stat(abs); !os.IsNotExist(err) {
		t.Fatalf("expected source removed on dedup")
	}
}
