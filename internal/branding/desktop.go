package branding

import (
	"os"
	"os/exec"
	"path/filepath"
)

// DesktopPath also finds per-user installations when the systemd user
// manager does not include the install directory in PATH.
func DesktopPath() string {
	if self, err := os.Executable(); err == nil {
		path := filepath.Join(filepath.Dir(self), "auricle-desktop")
		if _, err := exec.LookPath(path); err == nil {
			return path
		}
	}
	return "auricle-desktop"
}
