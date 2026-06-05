package media

import (
	"fmt"
	"image"
	"os"
	"os/exec"
	"path/filepath"
	"time"

	"github.com/corona10/goimagehash"
	"github.com/disintegration/imaging"
	"github.com/tingyuhuang/image-review/internal/domain"
)

// Sizes describes the eager thumbnail sizes generated per photo.
type sizeSpec struct {
	name    string
	maxEdge int
}

var thumbSizes = []sizeSpec{
	{"grid", 320},
	{"preview", 1600},
}

// Tools records which optional external binaries are available.
type Tools struct {
	FFmpeg   string
	FFprobe  string
	ExifTool string

	HasFFmpeg   bool
	HasFFprobe  bool
	HasExifTool bool
}

// DetectTools resolves and feature-detects the configured external binaries.
func DetectTools(ffmpeg, ffprobe, exiftool string) Tools {
	t := Tools{FFmpeg: ffmpeg, FFprobe: ffprobe, ExifTool: exiftool}
	if p, err := exec.LookPath(ffmpeg); err == nil {
		t.FFmpeg, t.HasFFmpeg = p, true
	}
	if p, err := exec.LookPath(ffprobe); err == nil {
		t.FFprobe, t.HasFFprobe = p, true
	}
	if p, err := exec.LookPath(exiftool); err == nil {
		t.ExifTool, t.HasExifTool = p, true
	}
	return t
}

// Result is the outcome of thumbnailing a single photo.
type Result struct {
	Status      domain.ThumbStatus
	Err         string
	Width       int
	Height      int
	Orientation int
	ShotAt      *time.Time
	Camera      string
	DurationMs  int64
	PHash       uint64
	HasPHash    bool
	// Thumbs maps size name -> generated file path.
	Thumbs map[string]thumbOut
}

type thumbOut struct {
	Path   string
	Format string
	W, H   int
	Bytes  int64
}

// Thumbnailer generates thumbnails and extracts metadata, writing into cacheDir.
type Thumbnailer struct {
	cacheDir string
	tools    Tools
}

// NewThumbnailer returns a Thumbnailer writing thumbs under cacheDir/thumbs.
func NewThumbnailer(cacheDir string, tools Tools) *Thumbnailer {
	return &Thumbnailer{cacheDir: filepath.Join(cacheDir, "thumbs"), tools: tools}
}

// Process generates thumbnails + metadata for a photo based on its media type.
func (t *Thumbnailer) Process(p *domain.Photo) Result {
	switch p.MediaType {
	case domain.MediaImage:
		res := t.processImage(p, p.AbsPath)
		if res.Status == domain.ThumbReady {
			t.enrichExif(p, &res)
		}
		return res
	case domain.MediaRaw:
		return t.processRaw(p)
	case domain.MediaHEIC:
		return t.processHEIC(p)
	case domain.MediaVideo:
		return t.processVideo(p)
	default:
		return Result{Status: domain.ThumbUnsupported, Err: "unknown media type"}
	}
}

// processImage decodes a browser/native image, produces thumbs + pHash.
func (t *Thumbnailer) processImage(p *domain.Photo, path string) Result {
	src, err := imaging.Open(path, imaging.AutoOrientation(true))
	if err != nil {
		return Result{Status: domain.ThumbError, Err: fmt.Sprintf("decode: %v", err)}
	}
	res := Result{
		Status: domain.ThumbReady,
		Width:  src.Bounds().Dx(),
		Height: src.Bounds().Dy(),
		Thumbs: map[string]thumbOut{},
	}
	if h, err := goimagehash.PerceptionHash(src); err == nil {
		res.PHash = h.GetHash()
		res.HasPHash = true
	}
	for _, spec := range thumbSizes {
		out, err := t.writeThumb(p, spec, src)
		if err != nil {
			return Result{Status: domain.ThumbError, Err: fmt.Sprintf("thumb %s: %v", spec.name, err)}
		}
		res.Thumbs[spec.name] = out
	}
	return res
}

// writeThumb resizes src to fit spec.maxEdge and writes a JPEG into the cache.
func (t *Thumbnailer) writeThumb(p *domain.Photo, spec sizeSpec, src image.Image) (thumbOut, error) {
	thumb := imaging.Fit(src, spec.maxEdge, spec.maxEdge, imaging.Lanczos)
	dir := filepath.Join(t.cacheDir, fmt.Sprintf("%02d", p.ID%100))
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return thumbOut{}, err
	}
	path := filepath.Join(dir, fmt.Sprintf("%d_%s.jpg", p.ID, spec.name))
	if err := imaging.Save(thumb, path, imaging.JPEGQuality(85)); err != nil {
		return thumbOut{}, err
	}
	info, _ := os.Stat(path)
	var size int64
	if info != nil {
		size = info.Size()
	}
	return thumbOut{Path: path, Format: "jpeg", W: thumb.Bounds().Dx(), H: thumb.Bounds().Dy(), Bytes: size}, nil
}
