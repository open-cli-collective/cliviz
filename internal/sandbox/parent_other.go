//go:build !darwin

package sandbox

import (
	"fmt"
	"os"
)

// parentEnvironment reads the environment of the process that started this one,
// as any process of the same user can without isolation.
func parentEnvironment() (string, error) {
	b, err := os.ReadFile(fmt.Sprintf("/proc/%d/environ", os.Getppid()))
	return string(b), err
}
