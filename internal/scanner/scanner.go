// Package scanner discovers media files under source roots and keeps the
// database in sync with the filesystem.
package scanner

import (
	"log/slog"
	"os"
	"path/filepath"
	"strings"

	"github.com/tingyuhuang/image-review/internal/domain"
	"github.com/tingyuhuang/image-review/internal/media"
	"github.com/tingyuhuang/image-review/internal/platform"
	"github.com/tingyuhuang/image-review/internal/store"
)

// Scanner walks configured sources and upserts discovered photos.
type Scanner struct {
	st           *store.Store
	log          *slog.Logger
	rejectedRoot string
	// notify is called with a photo id whenever a new/changed photo needs thumbnailing.
	notify func(id int64)
}

// New returns a Scanner. notify may be nil.
func New(st *store.Store, rejectedRoot string, log *slog.Logger, notify func(id int64)) *Scanner {
	return &Scanner{st: st, log: log, rejectedRoot: rejectedRoot, notify: notify}
}

// ScanSource walks one source root and upserts every supported media file.
func (s *Scanner) ScanSource(src domain.Source) error {
	root := src.RootPath
	return filepath.WalkDir(root, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			s.log.Warn("walk error", "path", path, "err", err)
			return nil // keep going
		}
		if d.IsDir() {
			// Never descend into the rejected holding directory.
			if s.rejectedRoot != "" && pathWithin(path, s.rejectedRoot) {
				return filepath.SkipDir
			}
			if strings.HasPrefix(d.Name(), ".") && path != root {
				return filepath.SkipDir
			}
			return nil
		}
		if !media.IsSupported(path) {
			return nil
		}
		if err := s.upsert(src, path, d); err != nil {
			s.log.Warn("upsert failed", "path", path, "err", err)
		}
		return nil
	})
}

// pathWithin reports whether path is equal to or nested under root.
func pathWithin(path, root string) bool {
	rel, err := filepath.Rel(root, path)
	if err != nil {
		return false
	}
	return rel == "." || (!strings.HasPrefix(rel, ".."+string(os.PathSeparator)) && rel != "..")
}

func (s *Scanner) upsert(src domain.Source, path string, d os.DirEntry) error {
	info, err := d.Info()
	if err != nil {
		return err
	}
	rel, err := filepath.Rel(src.RootPath, path)
	if err != nil {
		return err
	}
	mediaType, _ := media.TypeForPath(path)
	dev, inode := platform.FileIdentity(info)

	existing, err := s.st.FindBySourceRel(src.ID, rel)
	if err == nil {
		// Already tracked: re-queue thumbnails only if size or mtime changed.
		if existing.SizeBytes != info.Size() || !existing.MTime.Equal(info.ModTime().Truncate(0)) {
			if err := s.st.UpdateFileMeta(existing.ID, info.Size(), info.ModTime().Unix()); err != nil {
				return err
			}
			s.fire(existing.ID)
		}
		return nil
	}
	if err != store.ErrNotFound {
		return err
	}

	p := &domain.Photo{
		SourceID:    src.ID,
		RelPath:     rel,
		AbsPath:     path,
		Filename:    filepath.Base(path),
		MediaType:   mediaType,
		Ext:         strings.ToLower(filepath.Ext(path)),
		SizeBytes:   info.Size(),
		Dev:         dev,
		Inode:       inode,
		MTime:       info.ModTime(),
		Orientation: 1,
		State:       domain.StatePending,
		ThumbStatus: domain.ThumbQueued,
	}
	id, err := s.st.InsertPhoto(p)
	if err != nil {
		return err
	}
	s.log.Info("discovered", "path", path, "type", mediaType)
	s.fire(id)
	return nil
}

func (s *Scanner) fire(id int64) {
	if s.notify != nil {
		s.notify(id)
	}
}
