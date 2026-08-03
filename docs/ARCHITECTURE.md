# Architecture

## Overview

Auricle is two cooperating programs:

```
┌─────────────────────────────┐        ┌──────────────────────────────┐
│  auricled (Go, no cgo)      │        │  auricle (Python, GTK4/Adw)  │
│  systemd user service       │◄──────►│  desktop app                 │
│                             │  UDS   │                              │
│  BlueZ (system D-Bus)       │  JSON  │  battery hero, noise control │
│  AAP over L2CAP 0x1001      │        │  preferences, diagnostics    │
│  MPRIS auto-pause           │        └──────────────────────────────┘
│  notifications, tray (SNI)  │
│  PipeWire profile control   │
└─────────────────────────────┘
```

- **`auricled`** owns every long-lived responsibility: device tracking,
  the accessory protocol session, auto-pause, notifications, the tray icon,
  settings persistence, and the local IPC socket. It has no GUI dependency
  and runs whether or not a window is open.
- **`auricle`** is a stateless view over the daemon: it renders the last
  `state` event and issues commands. If the daemon restarts, the UI
  reconnects and repaints; if the UI closes, nothing about the product's
  behavior changes.

Contract between them: [IPC.md](IPC.md). Everything user-visible about
naming lives in `internal/branding` (Go) and `ui/auricle_ui/branding.py`
(Python) so the working name can be replaced in one sitting.

## Deviations from the original brief, and why

The brief suggested Go + React/TypeScript in a Wails (or similar) shell.
After inspecting the target environment, the UI is **PyGObject +
GTK4/libadwaita** instead. Reasons, in order of weight:

1. **Webview stacks fail the product goals on this target.** Wails v2 has no
   system-tray support, and neither Wails nor Tauri can do sane popup
   positioning on Wayland (no global coordinates). Both need
   webkit2gtk — an ~80 MB dependency chain that isn't preinstalled — and a
   webview app never inherits GNOME's theme, fonts, dark mode, or
   accessibility for free.
2. **"Feels first-party" is the core requirement.** libadwaita *is* the
   GNOME platform look. HIG-correct spacing, typography, dark/light,
   animations and accessible widgets come from the toolkit instead of being
   re-implemented in CSS.
3. **Zero-compile UI with stock dependencies.** Ubuntu GNOME ships
   `python3-gi`, GTK 4 and libadwaita out of the box. There is no Node
   toolchain, no bundler, and no webview to package. (The battery rings use
   the GSK path API rather than cairo because `python3-gi-cairo` is *not*
   guaranteed to be installed.)
4. **The Go/GTK alternative was not viable here**: gotk4 requires GTK dev
   headers and long cgo builds; the build machine (and typical user
   machines) don't have them.

Go remains exactly where it earns its keep — the daemon: static binary,
first-class D-Bus (`godbus`, pure Go), raw L2CAP sockets via `x/sys/unix`
(pure Go), trivial systemd packaging, `-race`-tested concurrency.

Other deliberate choices:

- **Tray lives in the daemon** (`fyne.io/systray`, a pure-Go
  StatusNotifierItem implementation). The tray must exist when no window
  does; putting it in the UI process would force the UI to always run.
  On stock GNOME the AppIndicator extension must be enabled (preinstalled
  on Ubuntu); diagnostics detect and explain its absence.
- **Full-state broadcast over a Unix socket** instead of a granular D-Bus
  API. The state object is tiny (a few hundred bytes); pushing all of it on
  every change makes every client trivially correct — no cache-invalidation
  bugs, easy `socat` debugging, no bus-name policy files.
- **Audio profile control shells out** to `wpctl`/`pw-dump` (preferred) or
  `pactl` (fallback) behind one interface. PipeWire has no stable external
  C/D-Bus control API; the CLIs are the supported surface and keep us free
  of cgo and version-coupled libraries.
- **MPRIS for auto-pause** (pause/resume the *player*) rather than muting
  the sink: it matches what users expect from ear detection on other
  platforms and never leaves audio silently running.

## Portability boundaries

Portable core (any BlueZ/PipeWire distro): `bluetooth`, `airpods`,
`audio`, `media`, `ipc`, `settings`, `daemon`, and the entire protocol
layer. Desktop-specific integrations are isolated:

- `tray` — StatusNotifier hosts (GNOME w/ extension, KDE, most others).
- `notify` — org.freedesktop.Notifications (universal in practice).
- UI — GTK4/libadwaita (GNOME-native; runs fine on KDE with GTK installed).

KDE/X11/Fedora/Arch need no architectural change: the daemon has no
Wayland/GNOME assumptions, and a future Qt/QML or COSMIC front-end would
reuse `docs/IPC.md` unchanged.

## Package layout

```
cmd/auricled/           entry point (flags, signals, run())
internal/
  branding/             single source of naming truth
  bluetooth/            BlueZ ObjectManager mirror + connect/disconnect
  airpods/              model identification (modalias → capabilities)
  airpods/aap/          the accessory protocol: pure codec + L2CAP client
  audio/                profile control (pipewire | pactl backends)
  media/                MPRIS pause/resume with "we paused it" memory
  notify/               desktop notifications (tagged, replacing)
  tray/                 StatusNotifierItem presence
  diagnostics/          environment checks (shared by CLI + IPC)
  ipc/                  wire types + Unix-socket server
  settings/             JSON settings store with change notification
  daemon/               composition root: device loop, AAP sessions, handlers
ui/
  auricle-bin           launcher
  auricle_ui/           GTK4/libadwaita application (one class per file)
scripts/                dev-fake-daemon, offscreen screenshots, DeviceID helper
data/                   .desktop, systemd unit, icons (SVG master + renders)
packaging/              debian control template
```

## Reliability model

- Every goroutine is context-bound; the daemon shuts down cleanly on
  SIGTERM (systemd) and restarts on failure (`Restart=on-failure`).
- The AAP session is a supervised loop: dial → pump events → on error,
  exponential backoff (2 s → 30 s) while the device remains connected.
  `aap_connected` is only reported true after the accessory *sends a
  frame*, so the UI can honestly distinguish "channel up" from "device
  talking".
- The IPC server never blocks on a slow client (bounded per-client outbox,
  overflow = disconnect).
- Settings writes are atomic (temp file + rename); corrupt files degrade
  to defaults instead of crashing.
- Everything that can fail per-environment is a diagnostics check with a
  human explanation (`auricled --diagnose` and the Diagnostics page).

## Spatial audio renderer

Findings from probing this machine, which shaped the design:

* Ubuntu's PipeWire 1.0.5 is built **without** the `sofa` filter — the
  module has no libmysofa linkage and zero references to its symbols — so
  the graph cannot load HRTF data itself. Available builtins are `clamp`,
  `convolver`, `copy`, `invert`, `linear`, `mixer` and `recip`. Notably
  there is **no `delay`**, so no runtime-variable delay line exists.
* ffmpeg's `sofalizer` **can** read SOFA files, but its `rotation` option
  is not runtime-settable (no `T` flag in `ffmpeg -h filter=sofalizer`), so
  ffmpeg cannot be steered by head movement during playback.

So ffmpeg is used offline and PipeWire at runtime. `scripts/build-hrir-bank.py`
pushes a single-sample impulse through `sofalizer` once per direction; the
output of an impulse is the impulse response, so each render yields that
direction's HRIR pair as a WAV, which `convolver` does read. Responses are
derived on the target machine from the SOFA file libmysofa installs, so no
HRTF data is redistributed here.

Rotation must come from gains, since a loaded graph's impulse responses are
fixed. Expanding the HRIRs as a Fourier series in azimuth (ambisonics) would
put all direction-dependence into gains, but **this was measured and
rejected**: error stalls at −8 dB and worsens at the grid's aliasing limit,
because interaural delay swings ~29 samples across the circle and a Fourier
series cannot represent a shifting delay. The usual remedy needs a variable
delay line, which this PipeWire build lacks. See `scripts/build-decoder.py`
for the numbers.

The renderer therefore convolves each direction exactly and crossfades
between neighbours with mixer gains, which preserves each direction's ITD by
construction.

### Graph shape and measured cost

Steering is done with mixer gains, because a loaded graph's impulse
responses are fixed. Each bank direction gets a mixer deciding how much of
each input channel arrives from that direction, feeding two convolvers (one
per ear). The mixer sits *before* the convolvers rather than gain-mixing
their outputs: convolution is linear, so this is equivalent and halves the
convolver count to two per direction — 48 for a 24-direction bank.

**PipeWire 1.0.5 bug worked around.** Linking one output port to many input
ports corrupts the heap: 12 directions load, 24 aborts with
`malloc(): corrupted top size` before the sink appears. Each input channel
therefore fans out through a tree of `copy` nodes, keeping links per output
port within the bound `mixer` uses for its own ports. Purely a workaround —
if a later PipeWire handles wide fan-out the tree can collapse to direct
links with no other change.

Measured with `pw-top` at 48 convolvers of 1024 taps, a stereo tone routed
through the sink to a Bluetooth output:

| node                  | BUSY        | share of quantum |
|-----------------------|-------------|------------------|
| auricle_spatial_out   | 363–445 us  | 2%               |
| auricle_spatial       | 6–7 us      | <1%              |

Quantum was 1024 frames at 48 kHz (21.3 ms), and `ERR` stayed 0 across
samples — no xruns. So the whole HRTF stage costs about 2% of one core with
large headroom, which settles the question of whether convolving every
direction is affordable: it is.

### Acoustic verification

Confirmed by listening, 2026-08-03: with the graph rotating the stage
continuously (`scripts/spatial-demo.py`), the mix audibly moves around the
listener. That validates the whole chain -- bank, graph, routing, control
writes and crossfade -- not just the mechanism.

Worth noting how it was verified. A static offset proved impossible to
judge: HRTF colouring makes "different" easy to mistake for "moved", and the
first report was "it seems to work but I can't say for sure". Continuous
motion is unmistakable by comparison. An attempt to verify objectively by
capturing the sink's output was abandoned after the capture path produced
invalid data (full-scale, both channels identical, no impulse structure)
while `pw-record` exited non-zero -- so the listening test is currently the
only trustworthy evidence, and a capture-based regression test remains
unwritten.

`scripts/spatial-demo.py` drives the same controls the daemon will, so what
was heard is the real audio path with a synthetic pose in place of the head.
