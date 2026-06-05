// Package platform holds OS/filesystem helpers used by the scanner and mover.
package platform

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"syscall"
)

// FileIdentity returns the device and inode numbers for a file, used to detect
// renames/moves that preserve identity.
func FileIdentity(info os.FileInfo) (dev, inode int64) {
	if st, ok := info.Sys().(*syscall.Stat_t); ok {
		return int64(st.Dev), int64(st.Ino)
	}
	return 0, 0
}

// SameFilesystem reports whether two existing paths live on the same filesystem
// (so that rename(2) is atomic). dirA/dirB should be directories that exist.
func SameFilesystem(a, b string) (bool, error) {
	var sa, sb syscall.Stat_t
	if err := syscall.Stat(a, &sa); err != nil {
		return false, err
	}
	if err := syscall.Stat(b, &sb); err != nil {
		return false, err
	}
	return sa.Dev == sb.Dev, nil
}

// HashFile computes the SHA-256 of a file's contents.
func HashFile(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

// MoveFile moves src to dst. It tries an atomic rename first; if that fails with
// EXDEV (cross-device), it falls back to copy+fsync+verify+unlink.
func MoveFile(src, dst string) error {
	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		return err
	}
	if err := os.Rename(src, dst); err == nil {
		return nil
	} else if !isCrossDevice(err) {
		return err
	}
	return copyThenRemove(src, dst)
}

func isCrossDevice(err error) bool {
	var errno syscall.Errno
	if pe, ok := err.(*os.LinkError); ok {
		if e, ok := pe.Err.(syscall.Errno); ok {
			errno = e
		}
	}
	return errno == syscall.EXDEV
}

func copyThenRemove(src, dst string) error {
	srcHash, err := HashFile(src)
	if err != nil {
		return err
	}
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	tmp := dst + ".part"
	out, err := os.Create(tmp)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		out.Close()
		os.Remove(tmp)
		return err
	}
	if err := out.Sync(); err != nil {
		out.Close()
		os.Remove(tmp)
		return err
	}
	if err := out.Close(); err != nil {
		os.Remove(tmp)
		return err
	}
	dstHash, err := HashFile(tmp)
	if err != nil {
		os.Remove(tmp)
		return err
	}
	if dstHash != srcHash {
		os.Remove(tmp)
		return fmt.Errorf("copy verify failed: hash mismatch for %s", src)
	}
	if err := os.Rename(tmp, dst); err != nil {
		os.Remove(tmp)
		return err
	}
	return os.Remove(src)
}

// UniqueDestination returns a non-colliding path derived from dst by appending
// ~1, ~2, ... before the extension if dst already exists.
func UniqueDestination(dst string) string {
	if _, err := os.Stat(dst); os.IsNotExist(err) {
		return dst
	}
	ext := filepath.Ext(dst)
	base := dst[:len(dst)-len(ext)]
	for i := 1; ; i++ {
		cand := fmt.Sprintf("%s~%d%s", base, i, ext)
		if _, err := os.Stat(cand); os.IsNotExist(err) {
			return cand
		}
	}
}

// Exists reports whether a path exists.
func Exists(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}
