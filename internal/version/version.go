package version

import (
	"crypto/sha256"
	"encoding/hex"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
)

// Version and Commit are injected at build time via -ldflags "-X ...".
var (
	Version = "dev"
	Commit  = ""
)

var (
	selfHashOnce sync.Once
	selfHashVal  string
)

// SelfBinarySHA256 returns the lowercase hex SHA-256 of the running executable.
func SelfBinarySHA256() string {
	selfHashOnce.Do(func() {
		exe, err := os.Executable()
		if err != nil {
			return
		}
		if resolved, err := filepath.EvalSymlinks(exe); err == nil {
			exe = resolved
		}
		if h, err := FileSHA256(exe); err == nil {
			selfHashVal = h
		}
	})
	return selfHashVal
}

// FileSHA256 computes the lowercase hex SHA-256 digest of a file on disk.
func FileSHA256(path string) (string, error) {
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

// IsRunningInDocker reports whether the process is executing inside a container.
func IsRunningInDocker() bool {
	if v := os.Getenv("CONVERTARR_IN_DOCKER"); v == "1" || strings.EqualFold(v, "true") {
		return true
	}
	if _, err := os.Stat("/.dockerenv"); err == nil {
		return true
	}
	return false
}

// CompareSemver compares two version strings (e.g. "v1.2.3" vs "v1.2.4").
// Returns -1 if a < b, 0 if a == b, 1 if a > b.
// Non-semver dev builds are treated as older than any tagged semver release.
func CompareSemver(a, b string) int {
	pa, okA := parseSemver(a)
	pb, okB := parseSemver(b)
	if !okA && !okB {
		return 0
	}
	if !okA {
		return -1
	}
	if !okB {
		return 1
	}
	for i := 0; i < 3; i++ {
		if pa[i] < pb[i] {
			return -1
		}
		if pa[i] > pb[i] {
			return 1
		}
	}
	return 0
}

func parseSemver(raw string) ([3]int, bool) {
	var out [3]int
	s := strings.TrimSpace(raw)
	s = strings.TrimPrefix(s, "v")
	if idx := strings.IndexAny(s, "-+"); idx >= 0 {
		s = s[:idx]
	}
	parts := strings.Split(s, ".")
	if len(parts) < 2 || len(parts) > 3 {
		return out, false
	}
	for i, p := range parts {
		n, err := strconv.Atoi(p)
		if err != nil || n < 0 {
			return out, false
		}
		out[i] = n
	}
	return out, true
}
