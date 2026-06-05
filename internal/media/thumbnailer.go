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

// toolDirs are extra locations searched when a tool isn't on PATH. These cover
// Synology DSM packages (Media Server / ffmpeg) and Entware (/opt/bin), where
// the daemon's PATH often doesn't include the installed binaries.
var toolDirs = []string{
	"/opt/bin",       // Entware
	"/usr/local/bin", // common manual install
	"/var/packages/ffmpeg/target/bin",
	"/var/packages/ffmpeg6/target/bin",
	"/var/packages/CodecPack/target/bin",
	"/var/packages/MediaServer/target/bin",
}

// resolveTool locates a binary by name on PATH, falling back to known DSM/Entware
// directories. Absolute paths are honored as-is.
func resolveTool(name string) (string, bool) {
	if p, err := exec.LookPath(name); err == nil {
		return p, true
	}
	base := filepath.Base(name)
	for _, dir := range toolDirs {
		cand := filepath.Join(dir, base)
		if fi, err := os.Stat(cand); err == nil && !fi.IsDir() {
			return cand, true
		}
	}
	return name, false
}

// DetectTools resolves and feature-detects the configured external binaries.
func DetectTools(ffmpeg, ffprobe, exiftool string) Tools {
	t := Tools{}
	t.FFmpeg, t.HasFFmpeg = resolveTool(ffmpeg)
	t.FFprobe, t.HasFFprobe = resolveTool(ffprobe)
	t.ExifTool, t.HasExifTool = resolveTool(exiftool)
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
	// rawPreview extracts an embedded preview JPEG from a RAW file (e.g. Sony ARW).
	// Defaults to exiftool; injectable for testing. nil means RAW is unsupported.
	rawPreview func(absPath string) ([]byte, error)
}

// NewThumbnailer returns a Thumbnailer writing thumbs under cacheDir/thumbs.
func NewThumbnailer(cacheDir string, tools Tools) *Thumbnailer {
	t := &Thumbnailer{cacheDir: filepath.Join(cacheDir, "thumbs"), tools: tools}
	if tools.HasExifTool {
		t.rawPreview = t.exiftoolRawPreview
	}
	return t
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
