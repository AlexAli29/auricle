# Roadmap

Deliberately deferred, with the awkward parts named so they are not
rediscovered as surprises.

## Landing page with screenshots

A page presenting the app and linking the newest build.

The build link should resolve to GitHub's `releases/latest` rather than a
pinned version, so it never goes stale. Screenshots must be captured from a
real session: the device artwork is state-driven (case open, one bud out,
both worn), and mocked-up images would misrepresent it.

Trademark constraints apply here as much as in the app -- no Apple logos,
product photography, or marks. Describing compatibility in prose is fine.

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
