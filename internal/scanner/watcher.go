package scanner

import (
	"context"
	"os"
	"path/filepath"
	"time"

	"github.com/fsnotify/fsnotify"
	"github.com/tingyuhuang/image-review/internal/domain"
)

// Watch starts an fsnotify watcher over the source roots plus a periodic
// reconcile sweep. It blocks until ctx is cancelled. fsnotify is best-effort;
// the periodic full ScanSource is the source of truth.
func (s *Scanner) Watch(ctx context.Context, sources []domain.Source, interval time.Duration) error {
	w, err := fsnotify.NewWatcher()
	if err != nil {
		return err
	}
	defer w.Close()

	for _, src := range sources {
		s.addRecursive(w, src.RootPath)
	}

	if interval <= 0 {
		interval = 10 * time.Minute
	}
	ticker := time.NewTicker(interval)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-ticker.C:
			for _, src := range sources {
				if err := s.ScanSource(src); err != nil {
					s.log.Warn("periodic scan failed", "source", src.RootPath, "err", err)
				}
			}
		case ev, ok := <-w.Events:
			if !ok {
				return nil
			}
			s.handleEvent(w, sources, ev)
		case err, ok := <-w.Errors:
			if !ok {
				return nil
			}
			s.log.Warn("fsnotify error", "err", err)
		}
	}
}

func (s *Scanner) handleEvent(w *fsnotify.Watcher, sources []domain.Source, ev fsnotify.Event) {
	if ev.Op&(fsnotify.Create|fsnotify.Write) == 0 {
		return
	}
	info, err := os.Stat(ev.Name)
	if err != nil {
		return
	}
	if info.IsDir() {
		s.addRecursive(w, ev.Name)
		return
	}
	src, ok := s.sourceFor(sources, ev.Name)
	if !ok {
		return
	}
	d := fsDirEntry{info}
	if err := s.upsert(src, ev.Name, d); err != nil {
		s.log.Warn("event upsert failed", "path", ev.Name, "err", err)
	}
}

func (s *Scanner) sourceFor(sources []domain.Source, path string) (domain.Source, bool) {
	for _, src := range sources {
		if pathWithin(path, src.RootPath) {
			return src, true
		}
	}
	return domain.Source{}, false
}

func (s *Scanner) addRecursive(w *fsnotify.Watcher, root string) {
	filepath.WalkDir(root, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if d.IsDir() {
			if s.rejectedRoot != "" && pathWithin(path, s.rejectedRoot) {
				return filepath.SkipDir
			}
			_ = w.Add(path)
		}
		return nil
	})
}

// fsDirEntry adapts an os.FileInfo to the os.DirEntry interface used by upsert.
type fsDirEntry struct{ info os.FileInfo }

func (e fsDirEntry) Name() string               { return e.info.Name() }
func (e fsDirEntry) IsDir() bool                 { return e.info.IsDir() }
func (e fsDirEntry) Type() os.FileMode           { return e.info.Mode().Type() }
func (e fsDirEntry) Info() (os.FileInfo, error)  { return e.info, nil }
