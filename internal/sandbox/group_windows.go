package sandbox

import "os/exec"

func ownGroup(*exec.Cmd)  {}
func killGroup(*exec.Cmd) {}
func canSignal(int) bool  { return false }
