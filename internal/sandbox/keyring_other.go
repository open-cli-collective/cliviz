//go:build !linux

package sandbox

func emptyKeyring(bool) error { return nil }
func hasKey(string) bool      { return false }
