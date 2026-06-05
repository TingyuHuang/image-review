// Package store provides typed data-access helpers over the SQLite database.
package store

import (
	"database/sql"
	"errors"
	"time"

	"github.com/tingyuhuang/image-review/internal/domain"
)

// ErrNotFound is returned when a requested row does not exist.
var ErrNotFound = errors.New("not found")

// Store wraps the database handle with query helpers.
type Store struct {
	db *sql.DB
}

// New returns a Store over the given database handle.
func New(db *sql.DB) *Store { return &Store{db: db} }

// DB exposes the underlying handle for callers that need raw access.
func (s *Store) DB() *sql.DB { return s.db }

func nowUnix() int64 { return time.Now().Unix() }

func nullTime(t *time.Time) sql.NullInt64 {
	if t == nil {
		return sql.NullInt64{}
	}
	return sql.NullInt64{Int64: t.Unix(), Valid: true}
}

func timeFromNull(n sql.NullInt64) *time.Time {
	if !n.Valid {
		return nil
	}
	t := time.Unix(n.Int64, 0)
	return &t
}

// --- Sources ---

// UpsertSource inserts a source by root_path or returns the existing one's ID.
func (s *Store) UpsertSource(name, rootPath, kind string) (int64, error) {
	_, err := s.db.Exec(
		`INSERT INTO sources(name, root_path, kind, enabled, created_at)
		 VALUES(?,?,?,1,?)
		 ON CONFLICT(root_path) DO UPDATE SET name=excluded.name, kind=excluded.kind`,
		name, rootPath, kind, nowUnix())
	if err != nil {
		return 0, err
	}
	var id int64
	err = s.db.QueryRow(`SELECT id FROM sources WHERE root_path = ?`, rootPath).Scan(&id)
	return id, err
}

// ListSources returns all configured sources.
func (s *Store) ListSources() ([]domain.Source, error) {
	rows, err := s.db.Query(`SELECT id, name, root_path, kind, enabled, created_at FROM sources ORDER BY id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []domain.Source
	for rows.Next() {
		var src domain.Source
		var enabled int
		var created int64
		if err := rows.Scan(&src.ID, &src.Name, &src.RootPath, &src.Kind, &enabled, &created); err != nil {
			return nil, err
		}
		src.Enabled = enabled != 0
		src.CreatedAt = time.Unix(created, 0)
		out = append(out, src)
	}
	return out, rows.Err()
}

// --- Photos ---

const photoCols = `id, source_id, rel_path, abs_path, filename, media_type, ext, size_bytes,
	dev, inode, content_hash, mtime, width, height, orientation, shot_at, camera_model,
	duration_ms, state, rating, flag, skipped_at, skip_count, thumb_status, thumb_error,
	phash, has_phash, similar_group_id, created_at, updated_at`

func scanPhoto(sc interface{ Scan(...any) error }) (*domain.Photo, error) {
	var p domain.Photo
	var ext, hash, camera, flag, thumbErr sql.NullString
	var shotAt, skippedAt, groupID, phash sql.NullInt64
	var hasP int
	var created, updated, mtime int64
	err := sc.Scan(
		&p.ID, &p.SourceID, &p.RelPath, &p.AbsPath, &p.Filename, &p.MediaType, &ext, &p.SizeBytes,
		&p.Dev, &p.Inode, &hash, &mtime, &p.Width, &p.Height, &p.Orientation, &shotAt, &camera,
		&p.DurationMs, &p.State, &p.Rating, &flag, &skippedAt, &p.SkipCount, &p.ThumbStatus, &thumbErr,
		&phash, &hasP, &groupID, &created, &updated,
	)
	if err != nil {
		return nil, err
	}
	p.Ext = ext.String
	p.Hash = hash.String
	p.CameraModel = camera.String
	p.Flag = flag.String
	p.ThumbError = thumbErr.String
	p.MTime = time.Unix(mtime, 0)
	p.ShotAt = timeFromNull(shotAt)
	p.SkippedAt = timeFromNull(skippedAt)
	if groupID.Valid {
		p.SimilarGroupID = &groupID.Int64
	}
	if phash.Valid {
		p.PHash = uint64(phash.Int64)
	}
	p.HasPHash = hasP != 0
	p.CreatedAt = time.Unix(created, 0)
	p.UpdatedAt = time.Unix(updated, 0)
	return &p, nil
}

// GetPhoto returns one photo by ID.
func (s *Store) GetPhoto(id int64) (*domain.Photo, error) {
	row := s.db.QueryRow(`SELECT `+photoCols+` FROM photos WHERE id = ?`, id)
	p, err := scanPhoto(row)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	return p, err
}

// FindBySourceRel returns a photo by (source, rel_path) or ErrNotFound.
func (s *Store) FindBySourceRel(sourceID int64, rel string) (*domain.Photo, error) {
	row := s.db.QueryRow(`SELECT `+photoCols+` FROM photos WHERE source_id = ? AND rel_path = ?`, sourceID, rel)
	p, err := scanPhoto(row)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	return p, err
}

// InsertPhoto inserts a newly discovered photo and returns its ID.
func (s *Store) InsertPhoto(p *domain.Photo) (int64, error) {
	res, err := s.db.Exec(
		`INSERT INTO photos(source_id, rel_path, abs_path, filename, media_type, ext, size_bytes,
			dev, inode, content_hash, mtime, width, height, orientation, shot_at, camera_model,
			duration_ms, state, rating, flag, skip_count, thumb_status, created_at, updated_at)
		 VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)`,
		p.SourceID, p.RelPath, p.AbsPath, p.Filename, p.MediaType, p.Ext, p.SizeBytes,
		p.Dev, p.Inode, nullStr(p.Hash), p.MTime.Unix(), p.Width, p.Height, p.Orientation,
		nullTime(p.ShotAt), nullStr(p.CameraModel), p.DurationMs, p.State, p.Rating, nullStr(p.Flag),
		p.SkipCount, p.ThumbStatus, nowUnix(), nowUnix())
	if err != nil {
		return 0, err
	}
	return res.LastInsertId()
}

func nullStr(s string) sql.NullString {
	if s == "" {
		return sql.NullString{}
	}
	return sql.NullString{String: s, Valid: true}
}

// UpdateFileMeta refreshes the mutable filesystem-derived fields for an existing photo.
func (s *Store) UpdateFileMeta(id int64, sizeBytes, mtime int64) error {
	_, err := s.db.Exec(`UPDATE photos SET size_bytes=?, mtime=?, thumb_status='queued', updated_at=? WHERE id=?`,
		sizeBytes, mtime, nowUnix(), id)
	return err
}

// SetThumbStatus updates the thumbnail pipeline status (and optional error).
func (s *Store) SetThumbStatus(id int64, status domain.ThumbStatus, errMsg string) error {
	_, err := s.db.Exec(`UPDATE photos SET thumb_status=?, thumb_error=?, updated_at=? WHERE id=?`,
		status, nullStr(errMsg), nowUnix(), id)
	return err
}

// SetMediaMeta records dimensions/orientation/shot time discovered during decoding.
func (s *Store) SetMediaMeta(id int64, width, height, orientation int, shotAt *time.Time, camera string, durationMs int64) error {
	_, err := s.db.Exec(
		`UPDATE photos SET width=?, height=?, orientation=?, shot_at=?, camera_model=?, duration_ms=?, updated_at=? WHERE id=?`,
		width, height, orientation, nullTime(shotAt), nullStr(camera), durationMs, nowUnix(), id)
	return err
}

// SetPHash stores the computed perceptual hash.
func (s *Store) SetPHash(id int64, phash uint64) error {
	_, err := s.db.Exec(`UPDATE photos SET phash=?, has_phash=1, updated_at=? WHERE id=?`,
		int64(phash), nowUnix(), id)
	return err
}

// SetSimilarGroup assigns a similarity group id.
func (s *Store) SetSimilarGroup(id int64, groupID int64) error {
	_, err := s.db.Exec(`UPDATE photos SET similar_group_id=? WHERE id=?`, groupID, id)
	return err
}

// ClearSimilarGroup removes a photo's similarity group.
func (s *Store) ClearSimilarGroup(id int64) error {
	_, err := s.db.Exec(`UPDATE photos SET similar_group_id=NULL WHERE id=?`, id)
	return err
}

// SetState changes the culling state and bumps updated_at.
func (s *Store) SetState(id int64, state domain.State) error {
	_, err := s.db.Exec(`UPDATE photos SET state=?, updated_at=? WHERE id=?`, state, nowUnix(), id)
	return err
}

// SetAbsPath updates the file's current absolute path (after a move) and rel_path/source.
func (s *Store) SetAbsPath(id int64, sourceID int64, relPath, absPath string) error {
	_, err := s.db.Exec(`UPDATE photos SET source_id=?, rel_path=?, abs_path=?, updated_at=? WHERE id=?`,
		sourceID, relPath, absPath, nowUnix(), id)
	return err
}

// MarkSkipped keeps a photo pending but records the skip for de-prioritized ordering.
func (s *Store) MarkSkipped(id int64) error {
	_, err := s.db.Exec(`UPDATE photos SET state='pending', skipped_at=?, skip_count=skip_count+1, updated_at=? WHERE id=?`,
		nowUnix(), nowUnix(), id)
	return err
}

// SetRating updates rating and/or flag.
func (s *Store) SetRating(id int64, rating int, flag string) error {
	_, err := s.db.Exec(`UPDATE photos SET rating=?, flag=?, updated_at=? WHERE id=?`,
		rating, nullStr(flag), nowUnix(), id)
	return err
}

// PhotoFilter selects and paginates photos for listing.
type PhotoFilter struct {
	State     string
	MediaType string
	SourceID  int64
	Sort      string // "shot_at" | "skipped_at" | "filename"
	Cursor    int64  // keyset: last seen id
	Limit     int
}

// SimilarCount holds the size of a similarity group for badge display.
type SimilarCount struct {
	GroupID int64
	Count   int
}

// ListPhotos returns photos matching the filter using keyset pagination on id,
// plus a map of similar_group_id -> count for the returned page.
func (s *Store) ListPhotos(f PhotoFilter) ([]*domain.Photo, error) {
	q := `SELECT ` + photoCols + ` FROM photos WHERE 1=1`
	var args []any
	if f.State != "" {
		q += ` AND state = ?`
		args = append(args, f.State)
	}
	if f.MediaType != "" {
		q += ` AND media_type = ?`
		args = append(args, f.MediaType)
	}
	if f.SourceID != 0 {
		q += ` AND source_id = ?`
		args = append(args, f.SourceID)
	}
	if f.Cursor != 0 {
		q += ` AND id > ?`
		args = append(args, f.Cursor)
	}
	// Skipped photos sort after un-skipped ones within the pending queue.
	switch f.Sort {
	case "shot_at":
		q += ` ORDER BY shot_at IS NULL, shot_at, id`
	case "filename":
		q += ` ORDER BY filename, id`
	default:
		q += ` ORDER BY id`
	}
	limit := f.Limit
	if limit <= 0 || limit > 500 {
		limit = 100
	}
	q += ` LIMIT ?`
	args = append(args, limit)

	rows, err := s.db.Query(q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []*domain.Photo
	for rows.Next() {
		p, err := scanPhoto(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

// SimilarGroupCounts returns the count of photos for each given group id.
func (s *Store) SimilarGroupCounts(groupIDs []int64) (map[int64]int, error) {
	res := make(map[int64]int)
	for _, g := range groupIDs {
		var n int
		if err := s.db.QueryRow(`SELECT COUNT(1) FROM photos WHERE similar_group_id = ?`, g).Scan(&n); err != nil {
			return nil, err
		}
		res[g] = n
	}
	return res, nil
}

// ListSimilar returns the other photos sharing a photo's similarity group.
func (s *Store) ListSimilar(photoID int64) ([]*domain.Photo, error) {
	rows, err := s.db.Query(
		`SELECT `+photoCols+` FROM photos
		 WHERE similar_group_id = (SELECT similar_group_id FROM photos WHERE id = ?)
		   AND similar_group_id IS NOT NULL AND id != ?
		 ORDER BY rating DESC, shot_at, id`, photoID, photoID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []*domain.Photo
	for rows.Next() {
		p, err := scanPhoto(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

// PhotosNeedingThumbnails returns up to limit photos in queued state.
func (s *Store) PhotosNeedingThumbnails(limit int) ([]*domain.Photo, error) {
	rows, err := s.db.Query(`SELECT `+photoCols+` FROM photos WHERE thumb_status IN ('queued','processing') ORDER BY id LIMIT ?`, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []*domain.Photo
	for rows.Next() {
		p, err := scanPhoto(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

// AllWithPHash streams every photo that has a perceptual hash, for (re)clustering.
func (s *Store) AllWithPHash() ([]*domain.Photo, error) {
	rows, err := s.db.Query(`SELECT ` + photoCols + ` FROM photos WHERE has_phash = 1 ORDER BY shot_at IS NULL, shot_at, id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []*domain.Photo
	for rows.Next() {
		p, err := scanPhoto(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

// --- Thumbnails ---

// UpsertThumbnail records a generated thumbnail file.
func (s *Store) UpsertThumbnail(photoID int64, size, cachePath, format string, w, h int, bytes int64) error {
	_, err := s.db.Exec(
		`INSERT INTO thumbnails(photo_id, size, width, height, cache_path, format, bytes, created_at)
		 VALUES(?,?,?,?,?,?,?,?)
		 ON CONFLICT(photo_id, size) DO UPDATE SET
		   width=excluded.width, height=excluded.height, cache_path=excluded.cache_path,
		   format=excluded.format, bytes=excluded.bytes, created_at=excluded.created_at`,
		photoID, size, w, h, cachePath, format, bytes, nowUnix())
	return err
}

// ThumbnailPath returns the cached file path for a photo+size, or ErrNotFound.
func (s *Store) ThumbnailPath(photoID int64, size string) (string, error) {
	var path string
	err := s.db.QueryRow(`SELECT cache_path FROM thumbnails WHERE photo_id = ? AND size = ?`, photoID, size).Scan(&path)
	if errors.Is(err, sql.ErrNoRows) {
		return "", ErrNotFound
	}
	return path, err
}

// --- Actions / undo ---

// RecordAction appends an entry to the audit/undo log.
func (s *Store) RecordAction(a *domain.Action) (int64, error) {
	res, err := s.db.Exec(
		`INSERT INTO actions(photo_id, action, from_path, to_path, prev_state, new_state, batch_id, undone, created_at)
		 VALUES(?,?,?,?,?,?,?,0,?)`,
		a.PhotoID, a.Action, nullStr(a.FromPath), nullStr(a.ToPath), string(a.PrevState), string(a.NewState),
		nullStr(a.BatchID), nowUnix())
	if err != nil {
		return 0, err
	}
	return res.LastInsertId()
}

// ActionsForBatch returns the not-yet-undone actions in a batch (newest first).
func (s *Store) ActionsForBatch(batchID string) ([]*domain.Action, error) {
	rows, err := s.db.Query(
		`SELECT id, photo_id, action, from_path, to_path, prev_state, new_state, batch_id, undone, created_at
		 FROM actions WHERE batch_id = ? AND undone = 0 ORDER BY id DESC`, batchID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	return scanActions(rows)
}

// LastUndoableAction returns the most recent not-undone reversible action.
func (s *Store) LastUndoableAction() (*domain.Action, error) {
	row := s.db.QueryRow(
		`SELECT id, photo_id, action, from_path, to_path, prev_state, new_state, batch_id, undone, created_at
		 FROM actions WHERE undone = 0 AND action IN ('keep','skip','remove') ORDER BY id DESC LIMIT 1`)
	acts, err := scanActions(rowsOfOne{row})
	if err != nil {
		return nil, err
	}
	if len(acts) == 0 {
		return nil, ErrNotFound
	}
	return acts[0], nil
}

// MarkActionUndone flags an action as reversed.
func (s *Store) MarkActionUndone(id int64) error {
	_, err := s.db.Exec(`UPDATE actions SET undone = 1 WHERE id = ?`, id)
	return err
}

type rowScanner interface{ Scan(...any) error }

// rowsOfOne adapts a single *sql.Row to the rows iteration shape used by scanActions.
type rowsOfOne struct{ row *sql.Row }

func scanActions(rows interface {
	Next() bool
	Scan(...any) error
}) ([]*domain.Action, error) {
	var out []*domain.Action
	for rows.Next() {
		var a domain.Action
		var from, to, prev, next, batch sql.NullString
		var undone int
		var created int64
		if err := rows.Scan(&a.ID, &a.PhotoID, &a.Action, &from, &to, &prev, &next, &batch, &undone, &created); err != nil {
			if errors.Is(err, sql.ErrNoRows) {
				return out, nil
			}
			return nil, err
		}
		a.FromPath = from.String
		a.ToPath = to.String
		a.PrevState = domain.State(prev.String)
		a.NewState = domain.State(next.String)
		a.BatchID = batch.String
		a.Undone = undone != 0
		a.CreatedAt = time.Unix(created, 0)
		out = append(out, &a)
	}
	return out, nil
}

func (r rowsOfOne) Next() bool          { return true }
func (r rowsOfOne) Scan(d ...any) error { return r.row.Scan(d...) }

var _ rowScanner = (*sql.Row)(nil)

// --- Stats ---

// Stats holds aggregate counts for the dashboard.
type Stats struct {
	Pending  int `json:"pending"`
	Kept     int `json:"kept"`
	Rejected int `json:"rejected"`
	Total    int `json:"total"`
	Queued   int `json:"thumb_queued"`
}

// GetStats returns aggregate photo counts.
func (s *Store) GetStats() (Stats, error) {
	var st Stats
	rows, err := s.db.Query(`SELECT state, COUNT(1) FROM photos GROUP BY state`)
	if err != nil {
		return st, err
	}
	defer rows.Close()
	for rows.Next() {
		var state string
		var n int
		if err := rows.Scan(&state, &n); err != nil {
			return st, err
		}
		switch domain.State(state) {
		case domain.StatePending:
			st.Pending = n
		case domain.StateKept:
			st.Kept = n
		case domain.StateRejected:
			st.Rejected = n
		}
		st.Total += n
	}
	if err := s.db.QueryRow(`SELECT COUNT(1) FROM photos WHERE thumb_status IN ('queued','processing')`).Scan(&st.Queued); err != nil {
		return st, err
	}
	return st, rows.Err()
}

// RejectedSummary returns count and total bytes of rejected files.
func (s *Store) RejectedSummary() (count int, bytes int64, err error) {
	err = s.db.QueryRow(`SELECT COUNT(1), COALESCE(SUM(size_bytes),0) FROM photos WHERE state = 'rejected'`).Scan(&count, &bytes)
	return
}
