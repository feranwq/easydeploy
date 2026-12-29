//go:build !linux

package discovery

func free(string) uint64 { return 0 }
