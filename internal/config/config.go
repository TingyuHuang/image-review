// Package config loads service configuration from a YAML file with env overrides.
package config

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"time"

	"gopkg.in/yaml.v3"
)

// Config is the full service configuration.
type Config struct {
	ListenAddr string `yaml:"listen_addr"`

	// Sources are the inbox directories that get scanned for photos.
	Sources []string `yaml:"sources"`
	// RejectedRoot is where removed files are moved to (the holding/trash dir).
	RejectedRoot string `yaml:"rejected_root"`

	CacheDir string `yaml:"cache_dir"`
	DBPath   string `yaml:"db_path"`

	ScanInterval time.Duration `yaml:"scan_interval"`
	WorkerCount  int           `yaml:"worker_count"`

	// IgnoreDirs adds directory names to skip while scanning, on top of the
	// built-in defaults (which already cover Synology DSM folders like @eaDir).
	IgnoreDirs []string `yaml:"ignore_dirs"`

	Auth struct {
		Enabled      bool   `yaml:"enabled"`
		PasswordHash string `yaml:"password_hash"`
		// Token, if set, is accepted as a static bearer token (handy for self-hosting).
		Token string `yaml:"token"`
	} `yaml:"auth"`

	Move struct {
		SameFSRequired bool `yaml:"same_fs_required"`
		MoveSidecars   bool `yaml:"move_sidecars"`
		AllowTrashDel  bool `yaml:"allow_trash_delete"`
	} `yaml:"move"`

	Similarity struct {
		// Threshold is the max Hamming distance (0-64) for two pHashes to be "similar".
		Threshold int `yaml:"threshold"`
		// BurstWindow groups photos shot within this window on the same camera.
		BurstWindow time.Duration `yaml:"burst_window"`
	} `yaml:"similarity"`

	Tools struct {
		FFmpeg   string `yaml:"ffmpeg"`
		FFprobe  string `yaml:"ffprobe"`
		ExifTool string `yaml:"exiftool"`
	} `yaml:"tools"`
}

// Default returns a Config populated with sensible defaults.
func Default() Config {
	var c Config
	c.ListenAddr = ":8080"
	c.CacheDir = "/var/cache/cull"
	c.DBPath = "/var/cache/cull/db/cull.db"
	c.ScanInterval = 10 * time.Minute
	c.WorkerCount = runtime.NumCPU()
	c.Move.SameFSRequired = false
	c.Move.MoveSidecars = true
	c.Move.AllowTrashDel = false
	c.Similarity.Threshold = 10
	c.Similarity.BurstWindow = 3 * time.Second
	c.Tools.FFmpeg = "ffmpeg"
	c.Tools.FFprobe = "ffprobe"
	c.Tools.ExifTool = "exiftool"
	return c
}

// Load reads config from path (if it exists) on top of defaults, then applies
// CULL_* environment overrides.
func Load(path string) (Config, error) {
	c := Default()
	if path != "" {
		data, err := os.ReadFile(path)
		if err == nil {
			if err := yaml.Unmarshal(data, &c); err != nil {
				return c, fmt.Errorf("parse config %s: %w", path, err)
			}
		} else if !os.IsNotExist(err) {
			return c, fmt.Errorf("read config %s: %w", path, err)
		}
	}
	applyEnv(&c)
	return c, c.normalize()
}

func applyEnv(c *Config) {
	if v := os.Getenv("CULL_LISTEN_ADDR"); v != "" {
		c.ListenAddr = v
	}
	if v := os.Getenv("CULL_DB_PATH"); v != "" {
		c.DBPath = v
	}
	if v := os.Getenv("CULL_CACHE_DIR"); v != "" {
		c.CacheDir = v
	}
	if v := os.Getenv("CULL_REJECTED_ROOT"); v != "" {
		c.RejectedRoot = v
	}
	if v := os.Getenv("CULL_SOURCES"); v != "" {
		c.Sources = splitAndTrim(v)
	}
	if v := os.Getenv("CULL_IGNORE_DIRS"); v != "" {
		c.IgnoreDirs = splitAndTrim(v)
	}
	if v := os.Getenv("CULL_TOKEN"); v != "" {
		c.Auth.Token = v
		c.Auth.Enabled = true
	}
	if v := os.Getenv("CULL_WORKER_COUNT"); v != "" {
		if n, err := strconv.Atoi(v); err == nil && n > 0 {
			c.WorkerCount = n
		}
	}
}

func splitAndTrim(s string) []string {
	parts := strings.Split(s, string(os.PathListSeparator))
	if len(parts) == 1 {
		parts = strings.Split(s, ",")
	}
	out := make([]string, 0, len(parts))
	for _, p := range parts {
		if p = strings.TrimSpace(p); p != "" {
			out = append(out, p)
		}
	}
	return out
}

func (c *Config) normalize() error {
	if c.WorkerCount < 1 {
		c.WorkerCount = 1
	}
	if c.Similarity.Threshold < 0 || c.Similarity.Threshold > 64 {
		c.Similarity.Threshold = 10
	}
	// Canonicalize paths to absolute where given.
	for i, s := range c.Sources {
		if abs, err := filepath.Abs(s); err == nil {
			c.Sources[i] = abs
		}
	}
	if c.RejectedRoot != "" {
		if abs, err := filepath.Abs(c.RejectedRoot); err == nil {
			c.RejectedRoot = abs
		}
	}
	if c.RejectedRoot == "" {
		return fmt.Errorf("rejected_root must be configured")
	}
	if len(c.Sources) == 0 {
		return fmt.Errorf("at least one source directory must be configured")
	}
	return nil
}
