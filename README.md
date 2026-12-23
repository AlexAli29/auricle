<img src="data/icons/dev.auricle.Auricle.svg" width="76" alt="">

# Auricle

**Auricle is an unofficial, open-source Linux app.** Apple does not develop, sponsor or endorse it. AirPods is a trademark of Apple Inc.

[![Pro 3 in the Auricle connection panel, simulated data](docs/auricle-v2/media/pairing.png)](docs/auricle-v2/media/pairing.mp4)

[Watch the connection panel](docs/auricle-v2/media/pairing.mp4) · [See the model gallery](docs/auricle-v2/PRODUCT.md)

Run `make studio` from the repository root to preview the 3D pairing animation without hardware. Use ↑/↓ to change models, Space to pause, ←/→ to step through the turn, F for case or color, S for Smart Case, Enter to connect in the simulator and R to restart. Ctrl+7 opens the event controls. Linux handles Bluetooth pairing. Auricle can display the waiting phase when BlueZ reports the transport before the pair is complete.

## Auricle 2.2.2

This release fixes missing motion data on AirPods Pro 3. Guided calibration
now takes one click and a left turn followed by a return to center.
Auricle uses timestamps from the earbuds to keep short Bluetooth delays
from resetting calibration. Update the daemon and desktop app together.
For the same controls in the Omarchy bar, update the plugin to 1.0.2.

The native Rust client uses GPUI on Linux. It shares the per-user Go daemon
and existing settings with the GTK client. Experimental features include
head tracking and a private AirPods Pro 3 workout channel. Physical pulse
acquisition still needs verification. See
[verification status](docs/auricle-v2/STATUS.md) and
[device capabilities](docs/auricle-v2/DEVICE_CAPABILITIES.md).

### Spatial audio

1. Connect your AirPods and choose them as the system output. In **Spatial**, select **Fixed**. Auricle switches the default to **Auricle Spatial Audio** when possible. If an app has its own output setting, select the same output there.
2. For optional **Head tracked** mode, face the screen and press **Calibrate** once. Turn left about 45°, pause, then face forward and pause. Wait for **Head tracking active**. Use **Recenter** to reset the listening direction.
3. **Off** restores the original AirPods output if Auricle selected the spatial output and you haven't changed it since.

The [setup and tests](docs/auricle-v2/SPATIAL_AUDIO.md) explain the PipeWire requirements, hearing the difference with A/B and when to recalibrate.

### Omarchy

[See the panel](https://alexali29.github.io/auricle/#omarchy) ·
[Watch the one-minute tour](https://alexali29.github.io/auricle/?lang=en#om-film) ·
[Setup, compatibility and removal](integrations/omarchy/README.md)

The optional Omarchy widget shares the daemon with both clients. Check the
earbuds and case, change listening modes, control the selected PipeWire
output and open saved profiles without leaving the bar. Use the built-in
Omarchy 4.6.1 bar. No Qt dependency is added to the Linux clients.

The [release](https://github.com/AlexAli29/auricle/releases/latest) includes
full Omarchy bundles for x86_64 and aarch64, a plugin-only archive and
`SHA256SUMS-omarchy` for verifying those downloads.
From this checkout run `scripts/omarchy.sh install` for a fresh user install
of Auricle plus the plugin. If auricled 2.1 or 2.2 is already running, use
`scripts/omarchy.sh plugin` to install just the widget. For a standalone
export run `scripts/export-omarchy.sh` with an unused destination directory.

### Other desktops

~~~sh
# Local installation with both clients
scripts/install-v2.sh
systemctl --user daemon-reload
systemctl --user enable --now auricled auricle-agent
~~~

Launch **Auricle 2** or run `auricle-desktop --quick`. The original
`auricle` command starts GTK. Use Ctrl+1 through Ctrl+6 to navigate.
For builds, upgrades, packaging, and removal see
[Install](docs/auricle-v2/INSTALL.md). The
[desktop agent](docs/auricle-v2/DESKTOP.md) handles optional HUD and profiles.
For development, `make desktop-sim` builds an isolated test executable under
`desktop/target/simulation/`. See the [testing guide](docs/auricle-v2/TESTING.md)
for the model catalogue, replay and hardware checks.

### Packages and download site

`scripts/appimage-runtime.sh` downloads the pinned type-2 runtime for the current
CPU and checks its SHA-256. Run `APPIMAGE_RUNTIME="$PWD/build/runtime-$(uname -m)" make packages`
on each build host. It creates DEB, RPM, Arch and AppImage files in `build/release/`.
The first three contain the daemon, desktop agent and both clients. AppImage
contains only the native client and needs an existing auricled service.

Collect the eight files from x86-64 and ARM64 in `build/release/`, run `make site`,
then preview with `python3 -m http.server 4173 --bind 127.0.0.1 --directory site`.
The generated `site/downloads/` is excluded from Git. The Pages workflow uses
the matching GitHub release and checks the downloaded files against SHA256SUMS
before deployment. See [packaging details](docs/auricle-v2/INSTALL.md).

## Original GTK client

**A polished AirPods experience for the Linux desktop.**

Auricle provides live battery for both earbuds and the case, one-click listening-mode
(noise control) switching, in-ear detection that pauses and resumes your
music, connect/disconnect from a tray icon or a clean GTK4 window, desktop
notifications, and diagnostics that actually explain what's wrong.

| | |
|---|---|
| Battery hero with animated rings, charging bolts and wear status | Listening modes: Off · Transparency · Adaptive · Cancellation |
| Auto-pause on removal, auto-resume on insert (MPRIS) | Tray icon with battery and quick mode switching |
| Connect / disconnect, rename, audio profile (A2DP/HFP) | Diagnostics page + `auricled --diagnose` |

## How it works

A small Go service (`auricled`, a systemd **user** unit) watches BlueZ for
AirPods-family devices and speaks their accessory control protocol over an
unprivileged L2CAP channel — no root, no kernel patches, no drivers. A
GTK4/libadwaita app (`auricle`) renders whatever the service reports, over a
local Unix socket. Details: [docs/ARCHITECTURE.md](docs/ARCHITECTURE.md),
[docs/PROTOCOL.md](docs/PROTOCOL.md), [docs/IPC.md](docs/IPC.md).

The original GTK release was verified on Ubuntu 24.04 (GNOME 46, Wayland, BlueZ 5.72, PipeWire 1.0) with
AirPods Pro 3, including live battery/ear/noise-mode data.

## Install

Requirements: Linux with BlueZ ≥ 5.60 and systemd; GTK 4.14+ and libadwaita
1.5+ with PyGObject for the UI (preinstalled on Ubuntu 24.04+ GNOME); Go
1.26.5+ to build the daemon.

```sh
make            # builds bin/auricled
make install    # installs to ~/.local (no root needed)
make enable     # enables + starts the background service
```

Then launch **Auricle** from the app grid, or click the tray icon.

System-wide instead: `sudo make install PREFIX=/usr`. Debian package:
`make deb` → `build/auricle_<version>_amd64.deb`.

Uninstall: `make disable && make uninstall`.

### GNOME note (tray)

The tray icon uses the StatusNotifier protocol. Ubuntu ships the
AppIndicator extension enabled by default; on vanilla GNOME install/enable
`gnome-shell-extension-appindicator`. Everything else works without it.

## Using it

- **Window** — battery rings for Left / Case / Right animate on change;
  a chip shows wear state ("One bud out", "In case"). The noise-control
  group only shows modes your model supports. Preferences and Diagnostics
  live in the footer and the header menu.
- **Tray** — hover for battery, click for the menu: open the app, switch
  listening modes, or quit the service.
- **Auto-pause** — remove a bud and playing MPRIS players pause; put it
  back and they resume (only if Auricle paused them). Tune in Preferences:
  pause on one bud vs. both, resume on/off.
- **Notifications** — connection (with battery) and low-battery warnings;
  thresholds in Preferences.

## Troubleshooting

Run:

```sh
auricled --diagnose
```

Every check prints ok / warn / fail with an explanation (BlueZ, adapter
power, L2CAP availability, PipeWire/WirePlumber, notification server, tray
host). The same checks live in the app's Diagnostics page, per-device rows
included.

Common cases:

- **"Paired but not connected"** — click Connect in Auricle, or connect
  from GNOME's Bluetooth settings.
- **Connected, but battery/controls show "limited info"** — the control
  channel didn't produce data. This resolves on the next (re)connection of
  the earbuds; Auricle retries automatically. It can also happen while an
  iPhone/iPad owns the earbuds' attention. If it persists across
  reconnects, see `scripts/apple-vendor-id.sh` (advanced, read the
  warnings inside).
- **No tray icon on GNOME** — enable the AppIndicator extension (see
  above); the diagnostics page detects this.
- **Service not running** — the app's status page offers "Start Service";
  or `systemctl --user enable --now auricled`.

## Development

```sh
make test                         # go vet + unit tests (-race)
go run ./cmd/auricled -log-level debug   # run the daemon in the foreground
scripts/dev-fake-daemon.py        # fake daemon for UI work (see --scenario)
AURICLE_SOCKET=/tmp/a.sock python3 ui/auricle-bin   # UI against the fake
scripts/dev-screenshot.py         # offscreen PNGs of the window (Wayland-safe)
```

The UI never talks to Bluetooth directly; everything flows through the IPC
contract in [docs/IPC.md](docs/IPC.md), so frontends and the daemon evolve
independently.

## Naming

"Auricle" is a working name (the auricle is the outer ear). It is
centralized in `internal/branding/branding.go`, `ui/auricle_ui/branding.py`,
the `data/` desktop files and the `Makefile` — grep for `auricle` before a
rename. No Apple assets, fonts, icons or layouts are used.

## License

MIT — see [LICENSE](LICENSE). Protocol knowledge builds on the
reverse-engineering documentation of the
[librepods](https://github.com/librepods-org/librepods) project (GPL-3.0);
Auricle contains an independent implementation of the protocol facts and no
librepods code.
