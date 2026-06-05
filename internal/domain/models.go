// Package domain holds the core data types shared across the service.
package domain

import "time"

// State is the culling decision for a photo.
type State string

const (
	// StatePending means the photo still needs a decision; it shows in the review queue.
	StatePending State = "pending"
	// StateKept means the user decided to keep it; it leaves the review queue for good.
	StateKept State = "kept"
	// StateRejected means the file has been moved to the rejected/holding directory.
	StateRejected State = "rejected"
)

// MediaType is the broad category we use to decide how to decode/thumbnail a file.
type MediaType string

const (
	MediaImage MediaType = "image" // jpeg, png, gif, webp
	MediaRaw   MediaType = "raw"   // cr2, nef, arw, dng, ...
	MediaHEIC  MediaType = "heic"  // heic, heif
	MediaVideo MediaType = "video" // mp4, mov, ...
)

// ThumbStatus tracks where a photo is in the thumbnail/preview pipeline.
type ThumbStatus string

const (
	ThumbQueued      ThumbStatus = "queued"
	ThumbProcessing  ThumbStatus = "processing"
	ThumbReady       ThumbStatus = "ready"
	ThumbError       ThumbStatus = "error"
	ThumbUnsupported ThumbStatus = "unsupported"
)

// Action names recorded in the audit/undo log.
const (
	ActionKeep   = "keep"
	ActionSkip   = "skip"
	ActionRemove = "remove"
	ActionUndo   = "undo"
	ActionRate   = "rate"
)

// Source is a configured root directory that the user dumps photos into,
// or the rejected holding directory.
type Source struct {
	ID        int64
	Name      string
	RootPath  string
	Kind      string // "inbox" | "rejected"
	Enabled   bool
	CreatedAt time.Time
}

// Photo is a single media file tracked by the service.
type Photo struct {
	ID       int64
	SourceID int64
	RelPath  string
	AbsPath  string
	Filename string

	MediaType MediaType
	Ext       string
	SizeBytes int64
	Dev       int64
	Inode     int64
	Hash      string // sha256, lazily computed

	MTime       time.Time
	Width       int
	Height      int
	Orientation int
	ShotAt      *time.Time
	CameraModel string
	DurationMs  int64

	State     State
	Rating    int
	Flag      string
	SkippedAt *time.Time
	SkipCount int

	ThumbStatus ThumbStatus
	ThumbError  string

	// Similarity
	PHash          uint64
	HasPHash       bool
	SimilarGroupID *int64

	CreatedAt time.Time
	UpdatedAt time.Time
}

// IsImageLike reports whether the file can be decoded by the pure-Go image path.
func (p *Photo) IsImageLike() bool { return p.MediaType == MediaImage }

// Action is one entry in the audit/undo log.
type Action struct {
	ID        int64
	PhotoID   int64
	Action    string
	FromPath  string
	ToPath    string
	PrevState State
	NewState  State
	BatchID   string
	Undone    bool
	CreatedAt time.Time
}
