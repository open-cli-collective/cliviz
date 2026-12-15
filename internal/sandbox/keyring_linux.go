package sandbox

import (
	"errors"
	"fmt"

	"golang.org/x/sys/unix"
)

// emptyKeyring gives this thread, and what it starts, a new session keyring.
// Bubblewrap leaves the caller's in place. With plant, the one it replaces first
// gets a key, so that the probe can tell whether it was replaced.
func emptyKeyring(plant bool) error {
	if plant {
		if joinNew() == nil {
			_, _ = unix.AddKey("user", probeKey, []byte("x"), unix.KEY_SPEC_SESSION_KEYRING)
		}
	}
	err := joinNew()
	if errors.Is(err, unix.ENOSYS) {
		return nil // this kernel has no keyrings
	}
	if err != nil {
		return fmt.Errorf("leave the session keyring: %w", err)
	}
	return nil
}

// joinNew asks for an unnamed keyring, which takes a null name. The library's own
// function sends an empty one, and the kernel refuses that.
func joinNew() error {
	_, err := unix.KeyctlInt(unix.KEYCTL_JOIN_SESSION_KEYRING, 0, 0, 0, 0)
	return err
}

func hasKey(name string) bool {
	_, err := unix.KeyctlSearch(unix.KEY_SPEC_SESSION_KEYRING, "user", name, 0)
	return err == nil
}
