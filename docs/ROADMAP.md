# Roadmap

Deliberately deferred, with the awkward parts named so they are not
rediscovered as surprises.

## Landing page

**Done** -- `site/index.html`, published to GitHub Pages by
`.github/workflows/pages.yml`. It links `releases/latest` so the download
never goes stale, is self-contained (CI fails if an external reference slips
in), and adapts to light and dark themes.

**Outstanding: the screenshots.** Two slots are empty and collapse to a note
rather than showing broken images -- see `site/screenshots/README.md`. They
have to be captured from a real session because the device artwork is
state-driven; a mock-up would misrepresent the app.

## Flatpak

The core app is a good fit. Spatial audio is not, and this needs deciding
before any work starts:

* It spawns `pipewire -c <config>` as a child process.
* It shells out to `ffmpeg` once, to derive the impulse responses.
* It drives the graph through a long-lived `pw-cli`.

None of those are available inside a standard sandbox. Realistic options are
to bundle ffmpeg and the PipeWire tools in the manifest (large, and duplicates
the host's), to ship a pre-generated response bank (raises the redistribution
question the current design deliberately sidesteps -- see
docs/ARCHITECTURE.md), or to ship Flatpak without spatial audio and have the
feature report itself unavailable, which it already does correctly.

The last is honest and cheap. It should be a conscious choice, not a
discovery made halfway through.

## Snap

Same three obstacles as Flatpak, plus strict confinement's Bluetooth
interface. The daemon talks to BlueZ over the system bus and opens an L2CAP
socket to the accessory, which needs the `bluez` and `bluetooth-control`
interfaces and likely manual connection on install. Worth prototyping the
Bluetooth path first: if the L2CAP channel cannot be opened under
confinement, nothing else about the package matters.

## Wider hardware coverage

Every protocol finding came from AirPods Pro 3 (`0x2027`). Other models are
identified from product IDs and name heuristics but are unverified. Reports
from other hardware are the only way to close this.

## Known limitations to resolve

* **Yaw polarity is not established per session.** Sensor data arrives
  primary-bud-first and the buds are mirror images, so the sign inverts when
  the primary bud swaps. `Steerer.SetSign` accepts the correction; nothing
  decides it yet.
* **The sensor stream cannot be switched off.** Measured, documented in
  docs/PROTOCOL.md, and not something this project introduced.
