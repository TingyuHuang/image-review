// Package media handles type detection, decoding, thumbnailing and metadata.
package media

import (
	"path/filepath"
	"strings"

	"github.com/tingyuhuang/image-review/internal/domain"
)

// extToType maps lowercase file extensions to broad media categories.
var extToType = map[string]domain.MediaType{
	".jpg": domain.MediaImage, ".jpeg": domain.MediaImage, ".png": domain.MediaImage,
	".gif": domain.MediaImage, ".webp": domain.MediaImage, ".bmp": domain.MediaImage,
	".tif": domain.MediaImage, ".tiff": domain.MediaImage,

	".heic": domain.MediaHEIC, ".heif": domain.MediaHEIC,

	".cr2": domain.MediaRaw, ".cr3": domain.MediaRaw, ".nef": domain.MediaRaw,
	".arw": domain.MediaRaw, ".dng": domain.MediaRaw, ".raf": domain.MediaRaw,
	".rw2": domain.MediaRaw, ".orf": domain.MediaRaw, ".pef": domain.MediaRaw,
	".srw": domain.MediaRaw, ".raw": domain.MediaRaw,

	".mp4": domain.MediaVideo, ".mov": domain.MediaVideo, ".m4v": domain.MediaVideo,
	".avi": domain.MediaVideo, ".mkv": domain.MediaVideo, ".webm": domain.MediaVideo,
	".mts": domain.MediaVideo, ".3gp": domain.MediaVideo,
}

// TypeForPath returns the media type for a path, or ("", false) if unrecognized.
func TypeForPath(path string) (domain.MediaType, bool) {
	ext := strings.ToLower(filepath.Ext(path))
	t, ok := extToType[ext]
	return t, ok
}

// IsSupported reports whether the extension is a media file we track.
func IsSupported(path string) bool {
	_, ok := TypeForPath(path)
	return ok
}
