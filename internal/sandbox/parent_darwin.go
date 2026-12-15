package sandbox

import (
	"os"
	"strings"

	"golang.org/x/sys/unix"
)

// callerEnvironment reports whether this process can read marker in the
// environment of the process that started it, as it can without isolation.
func callerEnvironment(marker string) bool {
	b, err := unix.SysctlRaw("kern.procargs2", os.Getppid())
	return err == nil && strings.Contains(string(b), marker)
}
