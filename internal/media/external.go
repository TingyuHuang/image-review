package media

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"strconv"
	"time"

	"github.com/tingyuhuang/image-review/internal/domain"
)

const execTimeout = 60 * time.Second

// processRaw extracts the embedded preview JPEG from a RAW file (fast path) via
// exiftool, then thumbnails that. Falls back to unsupported if no tool present.
func (t *Thumbnailer) processRaw(p *domain.Photo) Result {
	if !t.tools.HasExifTool {
		return Result{Status: domain.ThumbUnsupported, Err: "exiftool not available for RAW preview"}
	}
	tmp, err := os.CreateTemp("", "cull-raw-*.jpg")
	if err != nil {
		return Result{Status: domain.ThumbError, Err: err.Error()}
	}
	tmpPath := tmp.Name()
	tmp.Close()
	defer os.Remove(tmpPath)

	ctx, cancel := context.WithTimeout(context.Background(), execTimeout)
	defer cancel()
	// Try the largest embedded preview, then fall back to thumbnail.
	extracted := false
	for _, tag := range []string{"-JpgFromRaw", "-PreviewImage", "-ThumbnailImage"} {
		cmd := exec.CommandContext(ctx, t.tools.ExifTool, "-b", tag, p.AbsPath)
		out, err := cmd.Output()
		if err == nil && len(out) > 1000 {
			if err := os.WriteFile(tmpPath, out, 0o644); err == nil {
				extracted = true
				break
			}
		}
	}
	if !extracted {
		return Result{Status: domain.ThumbUnsupported, Err: "no embedded preview in RAW"}
	}
	res := t.processImage(p, tmpPath)
	// Enrich with EXIF (RAW originals carry the real capture metadata).
	t.enrichExif(p, &res)
	return res
}

// processHEIC converts HEIC to an intermediate JPEG via ffmpeg, then thumbnails.
func (t *Thumbnailer) processHEIC(p *domain.Photo) Result {
	if !t.tools.HasFFmpeg {
		return Result{Status: domain.ThumbUnsupported, Err: "ffmpeg not available for HEIC"}
	}
	tmp, err := os.CreateTemp("", "cull-heic-*.jpg")
	if err != nil {
		return Result{Status: domain.ThumbError, Err: err.Error()}
	}
	tmpPath := tmp.Name()
	tmp.Close()
	defer os.Remove(tmpPath)

	ctx, cancel := context.WithTimeout(context.Background(), execTimeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, t.tools.FFmpeg, "-y", "-i", p.AbsPath, "-frames:v", "1", tmpPath)
	if err := cmd.Run(); err != nil {
		return Result{Status: domain.ThumbError, Err: fmt.Sprintf("ffmpeg heic: %v", err)}
	}
	res := t.processImage(p, tmpPath)
	t.enrichExif(p, &res)
	return res
}

// processVideo extracts a poster frame via ffmpeg and reads duration via ffprobe.
func (t *Thumbnailer) processVideo(p *domain.Photo) Result {
	if !t.tools.HasFFmpeg {
		return Result{Status: domain.ThumbUnsupported, Err: "ffmpeg not available for video"}
	}
	tmp, err := os.CreateTemp("", "cull-vid-*.jpg")
	if err != nil {
		return Result{Status: domain.ThumbError, Err: err.Error()}
	}
	tmpPath := tmp.Name()
	tmp.Close()
	defer os.Remove(tmpPath)

	ctx, cancel := context.WithTimeout(context.Background(), execTimeout)
	defer cancel()
	// Grab a frame ~1s in (or first frame for very short clips).
	cmd := exec.CommandContext(ctx, t.tools.FFmpeg, "-y", "-ss", "1", "-i", p.AbsPath, "-frames:v", "1", tmpPath)
	if err := cmd.Run(); err != nil {
		// retry at t=0
		cmd = exec.CommandContext(ctx, t.tools.FFmpeg, "-y", "-i", p.AbsPath, "-frames:v", "1", tmpPath)
		if err := cmd.Run(); err != nil {
			return Result{Status: domain.ThumbError, Err: fmt.Sprintf("ffmpeg video: %v", err)}
		}
	}
	res := t.processImage(p, tmpPath)
	// The "grid"/"preview" thumbs double as poster frames; tag a poster alias.
	if g, ok := res.Thumbs["preview"]; ok {
		res.Thumbs["poster"] = g
	}
	res.DurationMs = t.probeDurationMs(p.AbsPath)
	return res
}

func (t *Thumbnailer) probeDurationMs(path string) int64 {
	if !t.tools.HasFFprobe {
		return 0
	}
	ctx, cancel := context.WithTimeout(context.Background(), execTimeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, t.tools.FFprobe, "-v", "error", "-show_entries",
		"format=duration", "-of", "default=noprint_wrappers=1:nokey=1", path)
	out, err := cmd.Output()
	if err != nil {
		return 0
	}
	secs, err := strconv.ParseFloat(trimSpace(string(out)), 64)
	if err != nil {
		return 0
	}
	return int64(secs * 1000)
}

// enrichExif uses exiftool to fill in shot time and camera model when available.
func (t *Thumbnailer) enrichExif(p *domain.Photo, res *Result) {
	if !t.tools.HasExifTool {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), execTimeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, t.tools.ExifTool, "-j", "-DateTimeOriginal", "-Model", p.AbsPath)
	out, err := cmd.Output()
	if err != nil {
		return
	}
	var rows []map[string]any
	if err := json.Unmarshal(out, &rows); err != nil || len(rows) == 0 {
		return
	}
	row := rows[0]
	if v, ok := row["Model"].(string); ok {
		res.Camera = v
	}
	if v, ok := row["DateTimeOriginal"].(string); ok {
		if ts, err := time.Parse("2006:01:02 15:04:05", v); err == nil {
			res.ShotAt = &ts
		}
	}
}

func trimSpace(s string) string {
	for len(s) > 0 && (s[len(s)-1] == '\n' || s[len(s)-1] == '\r' || s[len(s)-1] == ' ' || s[len(s)-1] == '\t') {
		s = s[:len(s)-1]
	}
	return s
}
