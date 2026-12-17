// Package branding centralizes every user-visible product identifier so the
// working name can be swapped in one place before a public release.
//
// The name "Auricle" (the anatomical term for the outer ear) is a temporary,
// original working name. It intentionally contains no Apple trademarks; the
// product merely interoperates with AirPods hardware, which documentation may
// state factually.
package branding

const (
	// ProductName is the user-facing application name.
	ProductName = "Auricle"

	// DaemonName is the background service binary name.
	DaemonName = "auricled"

	// UIName is the desktop application binary name.
	UIName = "auricle"

	// AppID is the reverse-DNS application identifier used for the desktop
	// entry, icon name, and D-Bus ownership. Placeholder domain until the
	// project has a public home.
	AppID = "dev.auricle.Auricle"

	// Version is the product version, stamped into diagnostics and IPC.
	Version = "2.0.0-alpha.1"

	// SocketDir is the directory (under XDG_RUNTIME_DIR) holding the IPC socket.
	SocketDir = "auricle"

	// SocketName is the IPC socket file name.
	SocketName = "ipc.sock"

	// SettingsDir is the directory (under XDG_CONFIG_HOME) holding settings.
	SettingsDir = "auricle"
)
