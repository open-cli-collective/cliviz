//go:build !linux

package sandbox

import "os/exec"

const filterFD = ""

func filterCalls(*exec.Cmd) (func(), error) { return func() {}, nil }
func reachesKeyrings() bool                 { return false }
