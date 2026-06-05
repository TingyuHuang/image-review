// Package api exposes the REST/JSON HTTP surface and serves the embedded web UI.
package api

import (
	"encoding/json"
	"errors"
	"io/fs"
	"net/http"
	"strconv"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/go-chi/chi/v5/middleware"
	"github.com/google/uuid"
	"github.com/tingyuhuang/image-review/internal/config"
	"github.com/tingyuhuang/image-review/internal/domain"
	"github.com/tingyuhuang/image-review/internal/mover"
	"github.com/tingyuhuang/image-review/internal/store"
	"github.com/tingyuhuang/image-review/internal/worker"
)

// Server wires HTTP handlers to the service components.
type Server struct {
	st    *store.Store
	mv    *mover.Mover
	pool  *worker.Pool
	cfg   config.Config
	webFS fs.FS
}

// New constructs a Server.
func New(st *store.Store, mv *mover.Mover, pool *worker.Pool, cfg config.Config, webFS fs.FS) *Server {
	return &Server{st: st, mv: mv, pool: pool, cfg: cfg, webFS: webFS}
}

// Handler builds the chi router.
func (s *Server) Handler() http.Handler {
	r := chi.NewRouter()
	r.Use(middleware.Recoverer)
	r.Use(middleware.Logger)
	r.Use(s.authMiddleware)

	r.Route("/api/v1", func(r chi.Router) {
		r.Get("/health", func(w http.ResponseWriter, _ *http.Request) { writeJSON(w, 200, map[string]string{"status": "ok"}) })
		r.Post("/auth/login", s.handleLogin)

		r.Get("/photos", s.handleListPhotos)
		r.Get("/photos/{id}", s.handleGetPhoto)
		r.Get("/photos/{id}/similar", s.handleSimilar)
		r.Get("/photos/{id}/thumb", s.handleThumb)
		r.Get("/photos/{id}/original", s.handleOriginal)
		r.Post("/photos/{id}/keep", s.actionHandler(domain.ActionKeep))
		r.Post("/photos/{id}/skip", s.actionHandler(domain.ActionSkip))
		r.Post("/photos/{id}/remove", s.actionHandler(domain.ActionRemove))
		r.Post("/photos/{id}/rate", s.handleRate)
		r.Post("/photos/bulk", s.handleBulk)
		r.Post("/undo", s.handleUndo)

		r.Get("/rejected", s.handleRejected)
		r.Get("/trash/summary", s.handleTrashSummary)

		r.Get("/sources", s.handleSources)
		r.Post("/recluster", s.handleRecluster)
		r.Get("/stats", s.handleStats)
		r.Get("/events", s.handleEvents)
	})

	// Serve the embedded SPA for everything else.
	r.Handle("/*", s.spaHandler())
	return r
}

func (s *Server) handleListPhotos(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	f := store.PhotoFilter{
		State:     q.Get("state"),
		MediaType: q.Get("media_type"),
		SourceID:  atoiDefault(q.Get("source_id"), 0),
		Sort:      q.Get("sort"),
		Cursor:    atoiDefault(q.Get("cursor"), 0),
		Limit:     int(atoiDefault(q.Get("limit"), 100)),
	}
	photos, err := s.st.ListPhotos(f)
	if err != nil {
		writeError(w, 500, err.Error())
		return
	}
	// Collect similar counts for the page.
	var groupIDs []int64
	for _, p := range photos {
		if p.SimilarGroupID != nil {
			groupIDs = append(groupIDs, *p.SimilarGroupID)
		}
	}
	counts, _ := s.st.SimilarGroupCounts(groupIDs)

	resp := listResponse{Photos: make([]photoDTO, 0, len(photos))}
	for _, p := range photos {
		sc := 0
		if p.SimilarGroupID != nil {
			sc = counts[*p.SimilarGroupID]
		}
		resp.Photos = append(resp.Photos, toDTO(p, sc))
		resp.NextCursor = p.ID
	}
	if len(photos) < f.Limit && f.Limit > 0 {
		resp.NextCursor = 0 // no more pages
	}
	writeJSON(w, 200, resp)
}

func (s *Server) handleGetPhoto(w http.ResponseWriter, r *http.Request) {
	p, err := s.loadPhoto(r)
	if err != nil {
		writeError(w, 404, "not found")
		return
	}
	sc := 0
	if p.SimilarGroupID != nil {
		if counts, _ := s.st.SimilarGroupCounts([]int64{*p.SimilarGroupID}); counts != nil {
			sc = counts[*p.SimilarGroupID]
		}
	}
	writeJSON(w, 200, toDTO(p, sc))
}

func (s *Server) handleSimilar(w http.ResponseWriter, r *http.Request) {
	id := atoiDefault(chi.URLParam(r, "id"), 0)
	photos, err := s.st.ListSimilar(id)
	if err != nil {
		writeError(w, 500, err.Error())
		return
	}
	out := make([]photoDTO, 0, len(photos))
	for _, p := range photos {
		out = append(out, toDTO(p, len(photos)+1))
	}
	writeJSON(w, 200, map[string]any{"photos": out})
}

func (s *Server) handleThumb(w http.ResponseWriter, r *http.Request) {
	id := atoiDefault(chi.URLParam(r, "id"), 0)
	size := r.URL.Query().Get("size")
	if size == "" {
		size = "grid"
	}
	path, err := s.st.ThumbnailPath(id, size)
	if errors.Is(err, store.ErrNotFound) {
		// Fall back to preview/grid if the requested size isn't ready.
		for _, alt := range []string{"preview", "grid"} {
			if p, e := s.st.ThumbnailPath(id, alt); e == nil {
				path = p
				err = nil
				break
			}
		}
	}
	if err != nil || path == "" {
		writeError(w, 404, "thumbnail not ready")
		return
	}
	w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
	http.ServeFile(w, r, path)
}

func (s *Server) handleOriginal(w http.ResponseWriter, r *http.Request) {
	p, err := s.loadPhoto(r)
	if err != nil {
		writeError(w, 404, "not found")
		return
	}
	// http.ServeFile supports Range requests for zoom/video scrubbing.
	http.ServeFile(w, r, p.AbsPath)
}

// actionHandler returns a handler for keep/skip/remove on a single photo.
func (s *Server) actionHandler(action string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		p, err := s.loadPhoto(r)
		if err != nil {
			writeError(w, 404, "not found")
			return
		}
		if err := s.applyAction(p, action, ""); err != nil {
			writeError(w, 500, err.Error())
			return
		}
		writeJSON(w, 200, map[string]string{"status": "ok", "action": action})
	}
}

// applyAction performs one of keep/skip/remove and records it for undo.
func (s *Server) applyAction(p *domain.Photo, action, batchID string) error {
	switch action {
	case domain.ActionKeep:
		if _, err := s.st.RecordAction(&domain.Action{PhotoID: p.ID, Action: action, PrevState: p.State, NewState: domain.StateKept, BatchID: batchID}); err != nil {
			return err
		}
		return s.st.SetState(p.ID, domain.StateKept)
	case domain.ActionSkip:
		if _, err := s.st.RecordAction(&domain.Action{PhotoID: p.ID, Action: action, PrevState: p.State, NewState: domain.StatePending, BatchID: batchID}); err != nil {
			return err
		}
		return s.st.MarkSkipped(p.ID)
	case domain.ActionRemove:
		return s.mv.Reject(p, batchID)
	default:
		return errors.New("unknown action")
	}
}

func (s *Server) handleRate(w http.ResponseWriter, r *http.Request) {
	p, err := s.loadPhoto(r)
	if err != nil {
		writeError(w, 404, "not found")
		return
	}
	var req rateRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, 400, "bad request")
		return
	}
	if err := s.st.SetRating(p.ID, req.Rating, req.Flag); err != nil {
		writeError(w, 500, err.Error())
		return
	}
	writeJSON(w, 200, map[string]string{"status": "ok"})
}

func (s *Server) handleBulk(w http.ResponseWriter, r *http.Request) {
	var req bulkRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, 400, "bad request")
		return
	}
	batchID := uuid.NewString()
	count := 0
	for _, id := range req.IDs {
		p, err := s.st.GetPhoto(id)
		if err != nil {
			continue
		}
		if req.Action == domain.ActionRate {
			if err := s.st.SetRating(p.ID, req.Rating, req.Flag); err == nil {
				count++
			}
			continue
		}
		if err := s.applyAction(p, req.Action, batchID); err == nil {
			count++
		}
	}
	writeJSON(w, 200, bulkResponse{BatchID: batchID, Count: count})
}

func (s *Server) handleUndo(w http.ResponseWriter, r *http.Request) {
	var req undoRequest
	_ = json.NewDecoder(r.Body).Decode(&req)

	var actions []*domain.Action
	if req.BatchID != "" {
		a, err := s.st.ActionsForBatch(req.BatchID)
		if err != nil {
			writeError(w, 500, err.Error())
			return
		}
		actions = a
	} else {
		a, err := s.st.LastUndoableAction()
		if errors.Is(err, store.ErrNotFound) {
			writeError(w, 404, "nothing to undo")
			return
		} else if err != nil {
			writeError(w, 500, err.Error())
			return
		}
		actions = []*domain.Action{a}
	}

	undone := 0
	for _, a := range actions {
		if err := s.undoAction(a); err != nil {
			continue
		}
		undone++
	}
	writeJSON(w, 200, map[string]int{"undone": undone})
}

func (s *Server) undoAction(a *domain.Action) error {
	switch a.Action {
	case domain.ActionRemove:
		return s.mv.Undo(a)
	case domain.ActionKeep, domain.ActionSkip:
		if err := s.st.SetState(a.PhotoID, a.PrevState); err != nil {
			return err
		}
		return s.st.MarkActionUndone(a.ID)
	default:
		return nil
	}
}

func (s *Server) handleRejected(w http.ResponseWriter, r *http.Request) {
	photos, err := s.st.ListPhotos(store.PhotoFilter{State: string(domain.StateRejected), Limit: 500})
	if err != nil {
		writeError(w, 500, err.Error())
		return
	}
	out := make([]photoDTO, 0, len(photos))
	for _, p := range photos {
		out = append(out, toDTO(p, 0))
	}
	writeJSON(w, 200, map[string]any{"photos": out})
}

func (s *Server) handleTrashSummary(w http.ResponseWriter, r *http.Request) {
	count, bytes, err := s.st.RejectedSummary()
	if err != nil {
		writeError(w, 500, err.Error())
		return
	}
	writeJSON(w, 200, map[string]any{
		"count":              count,
		"bytes":              bytes,
		"rejected_root":      s.cfg.RejectedRoot,
		"delete_enabled":     s.cfg.Move.AllowTrashDel,
		"hint":               "Files are moved here, not deleted. Remove them manually when ready.",
	})
}

func (s *Server) handleSources(w http.ResponseWriter, r *http.Request) {
	sources, err := s.st.ListSources()
	if err != nil {
		writeError(w, 500, err.Error())
		return
	}
	writeJSON(w, 200, map[string]any{"sources": sources})
}

func (s *Server) handleRecluster(w http.ResponseWriter, r *http.Request) {
	if err := s.pool.Recluster(); err != nil {
		writeError(w, 500, err.Error())
		return
	}
	writeJSON(w, 200, map[string]string{"status": "ok"})
}

func (s *Server) handleStats(w http.ResponseWriter, r *http.Request) {
	st, err := s.st.GetStats()
	if err != nil {
		writeError(w, 500, err.Error())
		return
	}
	writeJSON(w, 200, st)
}

// handleEvents is a minimal SSE stream emitting stats periodically.
func (s *Server) handleEvents(w http.ResponseWriter, r *http.Request) {
	fl, ok := w.(http.Flusher)
	if !ok {
		writeError(w, 500, "streaming unsupported")
		return
	}
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Connection", "keep-alive")
	ticker := time.NewTicker(2 * time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-r.Context().Done():
			return
		case <-ticker.C:
			st, err := s.st.GetStats()
			if err != nil {
				continue
			}
			b, _ := json.Marshal(st)
			w.Write([]byte("event: stats\ndata: "))
			w.Write(b)
			w.Write([]byte("\n\n"))
			fl.Flush()
		}
	}
}

// --- helpers ---

func (s *Server) loadPhoto(r *http.Request) (*domain.Photo, error) {
	id := atoiDefault(chi.URLParam(r, "id"), 0)
	if id == 0 {
		return nil, store.ErrNotFound
	}
	return s.st.GetPhoto(id)
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func writeError(w http.ResponseWriter, status int, msg string) {
	writeJSON(w, status, map[string]string{"error": msg})
}

func atoiDefault(s string, def int64) int64 {
	if s == "" {
		return def
	}
	n, err := strconv.ParseInt(s, 10, 64)
	if err != nil {
		return def
	}
	return n
}
