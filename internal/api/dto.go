package api

import (
	"time"

	"github.com/tingyuhuang/image-review/internal/domain"
)

// photoDTO is the JSON shape returned for a photo.
type photoDTO struct {
	ID           int64      `json:"id"`
	Filename     string     `json:"filename"`
	RelPath      string     `json:"rel_path"`
	MediaType    string     `json:"media_type"`
	SizeBytes    int64      `json:"size_bytes"`
	Width        int        `json:"width"`
	Height       int        `json:"height"`
	State        string     `json:"state"`
	Rating       int        `json:"rating"`
	Flag         string     `json:"flag,omitempty"`
	SkipCount    int        `json:"skip_count"`
	ThumbStatus  string     `json:"thumb_status"`
	ShotAt       *time.Time `json:"shot_at,omitempty"`
	Camera       string     `json:"camera,omitempty"`
	DurationMs   int64      `json:"duration_ms,omitempty"`
	SimilarGroup *int64     `json:"similar_group_id,omitempty"`
	SimilarCount int        `json:"similar_count"`
}

func toDTO(p *domain.Photo, similarCount int) photoDTO {
	return photoDTO{
		ID:           p.ID,
		Filename:     p.Filename,
		RelPath:      p.RelPath,
		MediaType:    string(p.MediaType),
		SizeBytes:    p.SizeBytes,
		Width:        p.Width,
		Height:       p.Height,
		State:        string(p.State),
		Rating:       p.Rating,
		Flag:         p.Flag,
		SkipCount:    p.SkipCount,
		ThumbStatus:  string(p.ThumbStatus),
		ShotAt:       p.ShotAt,
		Camera:       p.CameraModel,
		DurationMs:   p.DurationMs,
		SimilarGroup: p.SimilarGroupID,
		SimilarCount: similarCount,
	}
}

type listResponse struct {
	Photos     []photoDTO `json:"photos"`
	NextCursor int64      `json:"next_cursor"`
}

type bulkRequest struct {
	IDs    []int64 `json:"ids"`
	Action string  `json:"action"`
	Rating int     `json:"rating"`
	Flag   string  `json:"flag"`
}

type bulkResponse struct {
	BatchID string `json:"batch_id"`
	Count   int    `json:"count"`
}

type rateRequest struct {
	Rating int    `json:"rating"`
	Flag   string `json:"flag"`
}

type undoRequest struct {
	BatchID string `json:"batch_id"`
}
