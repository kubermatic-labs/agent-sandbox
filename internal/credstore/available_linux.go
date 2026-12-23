//go:build linux

package credstore

import "os"

const unavailableHint = linuxHint

// CheckAvailable reports whether the Secret Service can be reached: there
// must be a D-Bus session bus.
func CheckAvailable() error {
	return checkDBus(os.Getenv, os.Stat)
}
