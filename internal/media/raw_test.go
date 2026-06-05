package media

import (
	"bytes"
	"image"
	"image/color"
	"image/jpeg"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/tingyuhuang/image-review/internal/domain"
)

// makeJPEG renders a structured image and returns its encoded JPEG bytes. This
// stands in for the embedded preview JPEG that every Sony ARW carries.
func makeJPEG(t *testing.T, w, h int) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			v := x * 255 / w
			r, g, b := v, 255-v, (x+y)%256
			if x > w/3 && x < 2*w/3 && y > h/3 && y < 2*h/3 {
				r, g, b = 240, 230, 180 // a subject region so the pHash isn't flat
			}
			img.Set(x, y, color.RGBA{uint8(r), uint8(g), uint8(b), 255})
		}
	}
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, img, &jpeg.Options{Quality: 90}); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

// TestSonyARWDisplay confirms a Sony .ARW file becomes displayable: it is
// detected as RAW, its embedded preview is extracted, and grid/preview
// thumbnails plus a perceptual hash are produced. The preview extractor is
// injected so the test is deterministic and needs no external tools.
func TestSonyARWDisplay(t *testing.T) {
	// 1. Extension detection: Sony RAW must be classified as a raw media type.
	mt, ok := TypeForPath("/volume1/photo/2024/DSC09876.ARW")
	if !ok || mt != domain.MediaRaw {
		t.Fatalf("expected .ARW -> raw, got %q ok=%v", mt, ok)
	}

	cache := t.TempDir()
	previewJPEG := makeJPEG(t, 1024, 683) // a typical 3:2 Sony preview

	th := NewThumbnailer(cache, Tools{}) // no real tools...
	// ...inject the embedded-preview extractor (what exiftool/libraw would return).
	var gotPath string
	th.rawPreview = func(absPath string) ([]byte, error) {
		gotPath = absPath
		return previewJPEG, nil
	}

	arw := filepath.Join(t.TempDir(), "DSC09876.ARW")
	if err := os.WriteFile(arw, []byte("PRETEND-SONY-RAW-SENSOR-DATA"), 0o644); err != nil {
		t.Fatal(err)
	}
	p := &domain.Photo{ID: 42, AbsPath: arw, Filename: "DSC09876.ARW", MediaType: domain.MediaRaw}

	res := th.Process(p)

	if res.Status != domain.ThumbReady {
		t.Fatalf("expected ready, got status=%s err=%s", res.Status, res.Err)
	}
	if gotPath != arw {
		t.Fatalf("extractor got %q, want %q", gotPath, arw)
	}
	for _, size := range []string{"grid", "preview"} {
		out, ok := res.Thumbs[size]
		if !ok {
			t.Fatalf("missing %s thumbnail", size)
		}
		// The thumbnail file must exist and decode as a real image (displayable).
		f, err := os.Open(out.Path)
		if err != nil {
			t.Fatalf("open %s thumb: %v", size, err)
		}
		img, format, err := image.Decode(f)
		f.Close()
		if err != nil {
			t.Fatalf("decode %s thumb: %v", size, err)
		}
		if format != "jpeg" || img.Bounds().Dx() == 0 {
			t.Fatalf("%s thumb not a valid image (format=%s)", size, format)
		}
	}
	if !res.HasPHash {
		t.Fatalf("expected a perceptual hash for the ARW preview")
	}
}

// TestSonyARWUnsupportedWithoutExtractor confirms graceful degradation: with no
// exiftool/libraw, an ARW is marked unsupported rather than crashing.
func TestSonyARWUnsupportedWithoutExtractor(t *testing.T) {
	th := NewThumbnailer(t.TempDir(), Tools{}) // HasExifTool=false -> rawPreview nil
	p := &domain.Photo{ID: 1, AbsPath: "/x/DSC1.ARW", MediaType: domain.MediaRaw}
	res := th.Process(p)
	if res.Status != domain.ThumbUnsupported {
		t.Fatalf("expected unsupported without extractor, got %s", res.Status)
	}
}

// TestSonyARWWithRealExiftool exercises the genuine exiftool extraction path on
// a file named like a Sony ARW. It generates a fixture carrying an embedded
// preview (what a real ARW has) using exiftool itself, then runs our real
// extractor. Skipped when exiftool isn't installed.
func TestSonyARWWithRealExiftool(t *testing.T) {
	exif, err := exec.LookPath("exiftool")
	if err != nil {
		t.Skip("exiftool not installed; skipping real-extraction test")
	}
	dir := t.TempDir()

	// Build the fixture as a real JPEG (exiftool validates format on write), embed
	// a sizeable preview JPEG as the EXIF ThumbnailImage — exactly what a camera
	// stores inside a RAW — then rename to .ARW. exiftool reads by content, so our
	// extractor (run against the .ARW name) still finds the embedded preview.
	base := filepath.Join(dir, "DSC09876.jpg")
	if err := os.WriteFile(base, makeJPEG(t, 800, 533), 0o644); err != nil {
		t.Fatal(err)
	}
	prev := filepath.Join(dir, "preview.jpg")
	if err := os.WriteFile(prev, makeJPEG(t, 480, 320), 0o644); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(exif, "-overwrite_original", "-ThumbnailImage<="+prev, base)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Skipf("could not build ARW fixture with exiftool: %v (%s)", err, out)
	}
	main := filepath.Join(dir, "DSC09876.ARW")
	if err := os.Rename(base, main); err != nil {
		t.Fatal(err)
	}

	tools := DetectTools("ffmpeg", "ffprobe", "exiftool")
	if !tools.HasExifTool {
		t.Skip("exiftool not resolved")
	}
	th := NewThumbnailer(dir, tools)
	p := &domain.Photo{ID: 7, AbsPath: main, Filename: "DSC09876.ARW", MediaType: domain.MediaRaw}

	res := th.Process(p)
	if res.Status != domain.ThumbReady {
		t.Fatalf("real exiftool ARW extraction failed: status=%s err=%s", res.Status, res.Err)
	}
	if _, ok := res.Thumbs["grid"]; !ok {
		t.Fatalf("expected grid thumbnail from real ARW preview")
	}
}
