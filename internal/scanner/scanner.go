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

// defaultIgnoreDirs are directory names that must never be scanned. Several are
// created by Synology DSM (a modified Linux): @eaDir holds DSM's own thumbnail
// and metadata caches, #recycle is the per-share recycle bin, and #snapshot /
// #sharesnap are Btrfs snapshot mounts. Indexing these would flood the library
// with Synology-generated thumbnails.
var defaultIgnoreDirs = []string{
	"@eaDir",                    // Synology thumbnail/metadata cache
	"#recycle",                  // Synology recycle bin
	"#snapshot", "#sharesnap",   // Synology snapshots
	"@tmp", "@sharebin",         // Synology temp / share trash
	".SynologyWorkingDirectory", // Synology working dir
	"lost+found",                // ext/btrfs fsck dir
}

// Scanner walks configured sources and upserts discovered photos.
type Scanner struct {
	st           *store.Store
	log          *slog.Logger
	rejectedRoot string
	ignore       map[string]bool
	// notify is called with a photo id whenever a new/changed photo needs thumbnailing.
	notify func(id int64)
}

// New returns a Scanner. ignoreExtra adds directory names to skip on top of the
// built-in defaults (e.g. Synology system folders). notify may be nil.
func New(st *store.Store, rejectedRoot string, ignoreExtra []string, log *slog.Logger, notify func(id int64)) *Scanner {
	ignore := make(map[string]bool, len(defaultIgnoreDirs)+len(ignoreExtra))
	for _, d := range defaultIgnoreDirs {
		ignore[d] = true
	}
	for _, d := range ignoreExtra {
		if d != "" {
			ignore[d] = true
		}
	}
	return &Scanner{st: st, log: log, rejectedRoot: rejectedRoot, ignore: ignore, notify: notify}
}

// skipDir reports whether a directory should not be descended into.
func (s *Scanner) skipDir(path, name, root string) bool {
	if s.rejectedRoot != "" && pathWithin(path, s.rejectedRoot) {
		return true
	}
	if s.ignore[name] {
		return true
	}
	return strings.HasPrefix(name, ".") && path != root
}

// inIgnoredDir reports whether any parent directory of path is ignored. Used as
// a safety net for filesystem events that target files inside e.g. @eaDir.
func (s *Scanner) inIgnoredDir(path string) bool {
	for p := filepath.Dir(path); ; {
		if s.ignore[filepath.Base(p)] {
			return true
		}
		parent := filepath.Dir(p)
		if parent == p {
			return false
		}
		p = parent
	}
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
			if s.skipDir(path, d.Name(), root) {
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
	// Safety net: never index files living under an ignored directory.
	if s.inIgnoredDir(path) {
		return nil
	}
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
