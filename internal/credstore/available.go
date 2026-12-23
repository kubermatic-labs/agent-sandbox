package credstore

import (
	"fmt"
	"io/fs"
	"path/filepath"
)

// checkDBus refuses a host without a D-Bus session bus. go-keyring's Secret
// Service backend would otherwise fail with an untyped error, or godbus would
// try to autolaunch a bus with dbus-launch.
func checkDBus(getenv func(string) string, stat func(string) (fs.FileInfo, error)) error {
	if getenv("DBUS_SESSION_BUS_ADDRESS") != "" {
		return nil
	}
	if rt := getenv("XDG_RUNTIME_DIR"); rt != "" {
		if fi, err := stat(filepath.Join(rt, "bus")); err == nil && fi.Mode().Type() == fs.ModeSocket {
			return nil
		}
	}
	return fmt.Errorf("no D-Bus session bus for the Secret Service keychain (%s)", linuxHint)
}

// checkSecurity refuses a host without the macOS security tool, which
// go-keyring drives.
func checkSecurity(stat func(string) (fs.FileInfo, error)) error {
	if fi, err := stat(securityPath); err != nil || !fi.Mode().IsRegular() {
		return fmt.Errorf("%s is missing, so the keychain cannot be used (%s)", securityPath, darwinHint)
	}
	return nil
}

const (
	securityPath = "/usr/bin/security"
	linuxHint    = "a Secret Service provider such as gnome-keyring or KWallet must run in the desktop session; or use secrets.env"
	darwinHint   = "the login keychain must be unlocked; or use secrets.env"
)
