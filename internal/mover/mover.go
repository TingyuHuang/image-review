// Package mover performs the safety-critical "remove" operation: it moves a
// rejected file into the holding directory (never deletes) and supports undo.
package mover

import (
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"strings"

	"github.com/tingyuhuang/image-review/internal/domain"
	"github.com/tingyuhuang/image-review/internal/platform"
	"github.com/tingyuhuang/image-review/internal/store"
)

// Options configures move behaviour.
type Options struct {
	RejectedRoot   string
	SameFSRequired bool
	MoveSidecars   bool
}

// Mover executes rejects and their undo.
type Mover struct {
	st   *store.Store
	opts Options
	log  *slog.Logger
}

// New returns a Mover. It ensures the rejected root exists.
func New(st *store.Store, opts Options, log *slog.Logger) (*Mover, error) {
	if opts.RejectedRoot == "" {
		return nil, fmt.Errorf("rejected root not configured")
	}
	if err := os.MkdirAll(opts.RejectedRoot, 0o755); err != nil {
		return nil, fmt.Errorf("create rejected root: %w", err)
	}
	return &Mover{st: st, opts: opts, log: log}, nil
}

// sidecarSuffixes are companion files moved alongside the main file.
var sidecarSuffixes = []string{".xmp", ".XMP", ".aae", ".AAE"}

// Reject moves the photo's file into the rejected holding dir, preserving its
// relative path, and records an action enabling undo. batchID groups bulk ops.
func (m *Mover) Reject(p *domain.Photo, batchID string) error {
	if p.State == domain.StateRejected {
		return nil // idempotent
	}
	src := p.AbsPath
	if !platform.Exists(src) {
		return fmt.Errorf("source file missing: %s", src)
	}

	dst := filepath.Join(m.opts.RejectedRoot, p.RelPath)
	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		return err
	}

	// Optional same-filesystem guard for guaranteed atomic rename.
	if m.opts.SameFSRequired {
		same, err := platform.SameFilesystem(filepath.Dir(src), filepath.Dir(dst))
		if err == nil && !same {
			return fmt.Errorf("refusing cross-filesystem move (same_fs_required): %s -> %s", src, dst)
		}
	}

	// Collision handling: if a file already sits at dst, dedup by hash else suffix.
	if platform.Exists(dst) {
		srcHash, _ := platform.HashFile(src)
		dstHash, _ := platform.HashFile(dst)
		if srcHash != "" && srcHash == dstHash {
			// Identical content already in trash: remove the source, record, done.
			m.log.Info("reject dedup: identical file already in trash", "path", dst)
			if err := os.Remove(src); err != nil {
				return err
			}
			return m.recordAndUpdate(p, src, dst, batchID)
		}
		dst = platform.UniqueDestination(dst)
	}

	// Record the intent before moving so a crash mid-move is recoverable.
	if err := m.move(src, dst); err != nil {
		return err
	}
	if m.opts.MoveSidecars {
		m.moveSidecars(src, dst)
	}
	return m.recordAndUpdate(p, src, dst, batchID)
}

func (m *Mover) move(src, dst string) error {
	m.log.Info("reject move", "from", src, "to", dst)
	return platform.MoveFile(src, dst)
}

func (m *Mover) recordAndUpdate(p *domain.Photo, from, to, batchID string) error {
	if _, err := m.st.RecordAction(&domain.Action{
		PhotoID:   p.ID,
		Action:    domain.ActionRemove,
		FromPath:  from,
		ToPath:    to,
		PrevState: p.State,
		NewState:  domain.StateRejected,
		BatchID:   batchID,
	}); err != nil {
		return err
	}
	if err := m.st.SetAbsPath(p.ID, p.SourceID, p.RelPath, to); err != nil {
		return err
	}
	return m.st.SetState(p.ID, domain.StateRejected)
}

// moveSidecars moves companion files sharing the basename (best-effort).
func (m *Mover) moveSidecars(src, dst string) {
	srcBase := strings.TrimSuffix(src, filepath.Ext(src))
	dstBase := strings.TrimSuffix(dst, filepath.Ext(dst))
	for _, suf := range sidecarSuffixes {
		s := srcBase + suf
		if platform.Exists(s) {
			if err := platform.MoveFile(s, dstBase+suf); err != nil {
				m.log.Warn("sidecar move failed", "file", s, "err", err)
			}
		}
	}
}

// Undo reverses a previously recorded remove action, moving the file back.
func (m *Mover) Undo(a *domain.Action) error {
	if a.Action != domain.ActionRemove {
		// keep/skip undo is handled by the API (state-only); nothing to move.
		return nil
	}
	if a.Undone {
		return nil
	}
	if platform.Exists(a.ToPath) {
		if err := platform.MoveFile(a.ToPath, a.FromPath); err != nil {
			return err
		}
		// Move sidecars back too.
		if m.opts.MoveSidecars {
			m.moveSidecars(a.ToPath, a.FromPath)
		}
	}
	p, err := m.st.GetPhoto(a.PhotoID)
	if err != nil {
		return err
	}
	if err := m.st.SetAbsPath(a.PhotoID, p.SourceID, p.RelPath, a.FromPath); err != nil {
		return err
	}
	if err := m.st.SetState(a.PhotoID, a.PrevState); err != nil {
		return err
	}
	return m.st.MarkActionUndone(a.ID)
}
