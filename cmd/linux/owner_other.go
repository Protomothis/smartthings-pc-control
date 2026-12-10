//go:build !linux

package main

// keepDirOwner has nothing to do outside Linux (see owner_linux.go).
func keepDirOwner(dir, file string) error { return nil }

// isRoot is false outside Linux.
func isRoot() bool { return false }
