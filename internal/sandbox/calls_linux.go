package sandbox

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"runtime"

	"golang.org/x/sys/unix"
)

// filterFD is where bubblewrap finds the filter: the first of cmd.ExtraFiles.
const filterFD = "3"

// filterCalls keeps cmd from using the kernel's keyrings. They can hold the
// caller's credentials, and namespaces do not separate them: a process that
// learns or guesses a keyring's number can link it and read what it holds.
// The returned function releases the filter once cmd has run.
func filterCalls(cmd *exec.Cmd) (func(), error) {
	arch, ok := map[string]uint32{"amd64": unix.AUDIT_ARCH_X86_64, "arm64": unix.AUDIT_ARCH_AARCH64}[runtime.GOARCH]
	if !ok {
		return nil, fmt.Errorf("%w on linux/%s; use amd64 or arm64", ErrUnavailable, runtime.GOARCH)
	}
	const (
		load  = unix.BPF_LD | unix.BPF_W | unix.BPF_ABS
		equal = unix.BPF_JMP | unix.BPF_JEQ | unix.BPF_K
		above = unix.BPF_JMP | unix.BPF_JGE | unix.BPF_K
		ret   = unix.BPF_RET | unix.BPF_K
	)
	// Each jump counts the instructions it skips. The last one refuses the call.
	program := []unix.SockFilter{
		{Code: load, K: 4},               // the architecture
		{Code: equal, Jf: 6, K: arch},    // a 32-bit call has other numbers
		{Code: load, K: 0},               // the call's number
		{Code: above, Jt: 4, K: 1 << 30}, // so does an x32 call
		{Code: equal, Jt: 3, K: unix.SYS_KEYCTL},
		{Code: equal, Jt: 2, K: unix.SYS_ADD_KEY},
		{Code: equal, Jt: 1, K: unix.SYS_REQUEST_KEY},
		{Code: ret, K: unix.SECCOMP_RET_ALLOW},
		{Code: ret, K: unix.SECCOMP_RET_ERRNO | uint32(unix.EPERM)},
	}
	var code bytes.Buffer
	if err := binary.Write(&code, binary.NativeEndian, program); err != nil {
		return nil, err
	}
	r, w, err := os.Pipe()
	if err != nil {
		return nil, err
	}
	// This fits in the pipe, so it does not wait for a reader.
	_, err = w.Write(code.Bytes())
	if err = errors.Join(err, w.Close()); err != nil {
		_ = r.Close()
		return nil, err
	}
	cmd.ExtraFiles = []*os.File{r}
	return func() { _ = r.Close() }, nil
}

func reachesKeyrings() bool {
	_, err := unix.KeyctlInt(unix.KEYCTL_GET_KEYRING_ID, unix.KEY_SPEC_USER_KEYRING, 0, 0, 0)
	if listed, _ := os.ReadFile("/proc/keys"); len(listed) > 0 {
		return true
	}
	return !errors.Is(err, unix.EPERM) && !errors.Is(err, unix.ENOSYS)
}
