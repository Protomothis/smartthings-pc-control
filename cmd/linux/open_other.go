//go:build !linux

package main

// openBrowser has no xdg-open outside Linux (see open_linux.go).
func openBrowser(string) error { return errNotLinux }
