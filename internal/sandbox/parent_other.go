//go:build !darwin

package sandbox

import (
	"os"
	"path/filepath"
	"strings"
)

// callerEnvironment reports whether this process can read marker in the
// environment of any process. The one that started it is bubblewrap, so the
// caller is further away.
func callerEnvironment(marker string) bool {
	files, _ := filepath.Glob("/proc/[0-9]*/environ")
	for _, f := range files {
		if b, err := os.ReadFile(f); err == nil && strings.Contains(string(b), marker) {
			return true
		}
	}
	return false
}
