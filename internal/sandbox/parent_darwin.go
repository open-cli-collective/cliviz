package sandbox

import (
	"os"

	"golang.org/x/sys/unix"
)

// parentEnvironment reads the arguments and environment of the process that
// started this one, as any process of the same user can without isolation.
func parentEnvironment() (string, error) {
	b, err := unix.SysctlRaw("kern.procargs2", os.Getppid())
	return string(b), err
}
