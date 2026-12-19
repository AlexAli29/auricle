# The AirPods accessory protocol (AAP), as implemented

AirPods expose a proprietary control protocol over an L2CAP
connection-oriented channel on **PSM 0x1001** of the classic (BR/EDR)
transport. Payloads are unencrypted (the baseband link itself is encrypted).
On Linux this channel is reachable with a plain unprivileged
`SOCK_SEQPACKET` Bluetooth socket — no kernel patches, no bluetoothd
configuration, no root.

This document describes the subset Auricle implements, plus operational
findings from live hardware. Byte-level facts come from the public
reverse-engineering work of the **librepods** project
(<https://github.com/librepods-org/librepods>, GPL-3.0) and our own
observations; Auricle's implementation is original (protocol facts are not
copyrightable, and no librepods code or documentation text is included).

## Framing

Every frame after the handshake begins:

```
04 00 04 00  <opcode: uint16 LE>  <payload…>
```

## Session setup

Order matters; the accessory ignores everything until the handshake.

| step | bytes | note |
|---|---|---|
| handshake | `00 00 04 00 01 00 02 00 00 00 00 00 00 00 00 00` | distinct prefix; ack begins `01 00 04 00` |
| feature flags | `04 00 04 00 4D 00 FF 00 00 00 00 00 00 00` | unlocks adaptive mode + conversation awareness |
| notifications | `04 00 04 00 0F 00 FF FF FF FF` | subscribe; safe to re-send any time |
| host capabilities | `04 00 04 00 29 00 FF FF FF FF FF FF FF FF` | as Apple hosts do |

On a normal connection Auricle spaces the first packets ~300 ms apart and re-sends the
notification request (up to 3×, 2 s apart) until the first inbound frame
arrives. A short Pro 3 settings readback on an existing audio connection
uses 100 ms gaps and a two-second first-frame timeout.

## Inbound frames Auricle decodes

| opcode | meaning | payload |
|---|---|---|
| 0x0004 | battery | `count`, then per component: `id 01 level status 01` — id: 01 headset, 02 right, 04 left, 08 case; status: 01 charging, 02 discharging, 04 disconnected |
| 0x0006 | ear detection | `primary secondary` — 00 in ear, 01 out, 02 in case, 03 disconnected. Left/right attribution is NOT carried; buds swap primary dynamically |
| 0x0009 | setting report | `identifier value …` — the accessory may only report some settings at session start |
| 0x0019 | stem press | `press bud` — 05 single / 06 double / 07 triple / 08 long; 01 left / 02 right |
| 0x001D | device info | NUL-separated UTF-8 strings: name, model number, manufacturer, serial, firmware… (preamble length varies; names may contain non-ASCII) |
| 0x004B | conversation awareness | `02 00 01 level` — 01/02 speaking, 03 stopped |

## Commands Auricle sends

Control commands are fixed 11 bytes:
`04 00 04 00 09 00 <identifier> <d1> <d2> <d3> <d4>` — booleans are
**01 = on, 02 = off**.

| identifier | setting |
|---|---|
| 0x0D | listening mode: 01 off, 02 ANC, 03 transparency, 04 adaptive |
| 0x28 | conversation awareness toggle |
| 0x0A | ear detection toggle |

Rename: `04 00 04 00 1A 00 01 <len> 00 <utf-8 name>`.

## Pro 3 mode and settings readback (December 2026)

On one tested pair, feature negotiation could yield Off followed by
Adaptive. Repeating 0x4D prompted a fresh listening mode report. Auricle
refreshes the feature mask before requesting Adaptive and allows 425 ms
for a provisional Off report to settle. A persistent Off is still reported.
During a one-bud transition the other modes settle for 100 ms.

Repeating 0x0F refreshed batteries but did not confirm Conversation
Awareness, volume swipe or adaptive strength. When an echo is missing
after 450 ms, Auricle can renew the accessory channel once to read
its initial settings. It leaves the Bluetooth audio connection up,
skips renewal during a workout or active head tracking, and never
repeats the write. Clients wait for the requested value in device state.

## Live findings (July 2026, this repository)

- **Bluetooth PID 0x2027 is AirPods Pro 3** — confirmed via the device-info
  frame reporting model number **A3064**. Public PID tables didn't list it
  at the time of writing.
- **Attach timing matters on current Pro 3 firmware.** Opening the AAP
  channel against a connection that had been up for hours produced a
  channel that connected but stayed completely silent (not even a
  handshake ack), and was occasionally reset by the peer. Attaching
  immediately after the Bluetooth connection is (re-)established works
  reliably — which is exactly what the daemon's connect-event-driven
  session supervisor does. Manual probes against stale sessions are not
  representative.
- Pro 3 firmware fills the "firmware version" metadata slot with a long
  numeric blob (`81.26…`); the daemon hides implausible values.
- The multipoint/ownership dimension (an iPhone holding the audio session)
  remains the main suspect when a channel stays silent despite fresh
  attachment; the daemon keeps retrying with backoff and the UI reports
  "limited info" honestly.
- Some Apple-gated features (documented: hearing aid) require the host to
  advertise an Apple vendor DeviceID in its SDP record. Auricle never does
  this by default; `scripts/apple-vendor-id.sh` exists for users who want
  to experiment, with warnings and a revert path.

## BLE proximity advertisements (the fast path)

AirPods continuously broadcast an Apple manufacturer-data advertisement
(company `0x004C`, type `0x07`) several times per second — connected or
not, lid open or shut. This is what makes Apple devices' battery cards feel
instant, and Auricle now reads it (`internal/ble`).

Verified live against AirPods Pro 3 (payload captured 2026-07-31):

```
07 19 01 27 20 0b a9 8f 11 00 05 | ea99…(16 bytes)
│  │  │  └──┬──┘ │  │  │  │  │     └── encrypted remainder
│  │  │     │    │  │  │  │  └── unknown
│  │  │     │    │  │  │  └── device colour
│  │  │     │    │  │  └── lid byte (open/close counter + state bits)
│  │  │     │    │  └── case level (high nibble) + charge flags (low)
│  │  │     │    └── bud levels: high nibble / low nibble
│  │  │     └── status flags (includes which bud is primary)
│  │  └── model 0x2027 — matches the BlueZ modalias product ID
│  └── length
└── type 0x07 (proximity pairing)
```

Battery nibbles are `0`–`10` in 10% steps (`0x0F` = not reporting). **Only
the trailing 16 bytes are encrypted** — levels, flags and the lid byte are
in the clear, so no key exchange is needed. Decoded values matched the
accessory protocol exactly (left 100%/100%, right 92%→90%, case 80%/80%).

**Byte 7 holds the case level in its LOW nibble**, with flags in the high
nibble — verified three times against hardware (case truly 32% → `0xd3`;
case truly 42% → `0x?4`; lid shut → `0x?f`, "not reporting"). Reading the
high nibble instead produces plausible-looking but wrong percentages
(80%, 130%, 140%), which is worth stating plainly because that mistake cost
a long debugging detour here.

Byte 6 holds the two bud levels, ordered primary-first: bit `0x20` of the
status byte says which physical side is primary, so it decides which nibble
is the left bud.

### What broadcasts are used for

Two things, both in `internal/daemon/advertisements.go`:

1. **Noticing that something happened.** Opening a lid makes AirPods start
   advertising from a *fresh* random address, and that happens seconds
   before the sleeping bud wakes and reports over the control channel
   (measured: 3–6 s earlier). Since the payload from the new address can be
   byte-identical to the previous one, both a payload change *and* a
   previously unheard broadcaster count as a hint. This needs no
   attribution: a spurious hint costs one small refresh frame.
2. **The case level while the lid is shut**, which the control channel can
   never provide (see below). Only used when a broadcaster's bud levels
   match the exact protocol levels, which identifies it as this pair;
   exact values always win, and a coarse reading that merely agrees with a
   known exact one does not overwrite it (otherwise 99% would visibly drop
   to 90% whenever the protocol went quiet).

Attribution deserves care: BLE addresses rotate, so the only identifier in
the payload is the product ID, which every unit of the model shares — and
BlueZ keeps the *old* device object alive across a rotation, so one pair can
appear as several broadcasters with stale, disagreeing readings. That is
easily misread as a second device nearby.

Implementation note: some bits of the lid byte flip several times per
second, so the "state moved" fingerprint excludes it and keys on the status
and level fields instead.

### Why the case battery is not instant

A closed case and the bud inside it are **asleep, and the connected bud does
not know their levels**: those components arrive as
`state 0x04` (disconnected) with level 0. The real values exist only after
the case wakes and syncs internally, which is why they appear a moment after
a lid is opened or a bud is handled — not because of polling latency.

A single refresh at the instant of the change therefore usually returns the
old data. `scheduleRefreshBurst` re-reads at 0 / 0.6 / 1.2 / 2 / 3.5 / 5 s
after any placement or broadcast change, so the new values are picked up
within a few hundred milliseconds of the accessory having them.

## Head tracking — working (opcode 0x0017)

Head tracking **does** work on AirPods Pro 3, but not with the documented
request. Frames on this opcode wrap a protobuf-shaped body:

```
04 00 04 00 17 00 | 00 00 10 00 | <len u16le> | <body>
```

`body.field8.field1` selects a sensor feature. The value published by
librepods (**14**, validated there on AirPods Pro 2) is *refused* by Pro 3
firmware — it answers with a status message and streams nothing:

```
04 00 04 00 17 00 | 00 00 10 00 | 09 00 | 08 92 04 10 03 4a 02 08 0e
                                          field1=530 field2=3 field9={field1=14}
```

That reply is what made the feature findable without an Apple device: it is
a *structured refusal*, so sweeping feature ids and watching the status
gives a search signal. **Feature 16 is accepted** and produces a steady
~25 Hz stream of 81-byte frames (451 frames in 18 s, measured).

A stream frame nests the requested feature id and a 58-byte sensor blob:

```
field1=2037 field2=3 field7={ field1=16, field3=<58 bytes> }
```

Six int16 axes sit at **frame offset 61** (blob offset 38), little-endian.
They were located by measuring which int16 fields change *smoothly* between
consecutive samples while the wearer moved their head — counters and
identifiers span the full range and were rejected that way, whereas these
move in small steps:

| offset | median step | observed range |
|---|---|---|
| 61 | 13 | −130 … 102 |
| 65 | 8 | −98 … 163 |
| 67 | 13 | −857 … −323 |
| 69 | 13 | 233 … 881 |
| 71 | 18 | −154 … 593 |

### What the axes are (measured)

A guided calibration (`scripts/head-calibrate.py --calibrate`) moved the
head one way at a time and compared each axis's excursion against its own
resting noise:

| movement | axis0 | axis1 | axis2 | axis3 | axis4 | axis5 |
|---|---|---|---|---|---|---|
| turn (yaw) | 2.0 | 5.2 | 2.6 | 2.0 | 3.3 | 6.3 |
| nod (pitch) | 2.3 | 3.7 | 1.4 | **25.8** | **20.7** | 4.6 |
| tilt (roll) | 2.9 | 4.6 | 5.6 | 16.2 | 16.2 | **59.6** |

**Axes 3–5 are an accelerometer.** Pitch and roll tilt the head relative to
gravity and produce large responses; yaw rotates *around* the gravity vector
and produces almost none. That asymmetry is diagnostic. Within them,
**axis 5 tracks roll** and **axis 3 tracks pitch**.

Axes 0–2 respond only weakly to everything, consistent with a gyroscope
(angular rate, non-zero only while moving) rather than absolute orientation.

### Absolute vs. rate (hold test, measured)

`--hold` compares the *mean* of each axis while holding fixed poses:

| pose | axis0 | axis1 | axis2 | axis3 | axis4 | axis5 |
|---|---|---|---|---|---|---|
| straight ahead | −17 | 8 | 8 | −862 | 470 | 343 |
| full LEFT | −17 | 6 | 13 | −880 | 458 | 329 |
| full RIGHT | −5 | 12 | 24 | −792 | 617 | 260 |
| looking UP | −13 | 8 | 5 | −856 | 570 | 154 |

Two conclusions:

- **Axes 0–2 hold the same value in every pose** (a full left turn moved
  them by 1, −2, 5). They read zero whenever the head is still, whatever
  direction it faces — a rate sensor, not an orientation one.
- **Yaw produces no absolute signal.** Holding a full left turn shifted the
  accelerometer axes by under 4% (−18, −12, −15). The larger RIGHT row
  (71, 147, −83) is inconsistent with yaw — rotation about the gravity
  vector cannot move an accelerometer — and is best explained by an
  incidental head tilt while turning. Looking UP moved axis 5 by −190,
  confirming those axes track tilt rather than heading.

**Consequence for spatial audio.** Pitch and roll are directly available
and stable (gravity-referenced). Yaw — the dominant cue, the one that keeps
a source anchored when the listener turns — is not. Recovering it means
integrating the rate axes, which drifts, and correcting that drift by
re-centering when the head is still. That is how head trackers without a
magnetometer generally work (Apple's own spatial audio re-centres too), so
it is viable, but it is sensor fusion work on top of the renderer, not a
free readout.

### Yaw is not recoverable (measured)

A guided scale calibration (`scripts/head-calibrate.py`) integrated the
best-responding rate axis across two deliberate 90° turns:

| turn | integral (count-seconds) |
|---|---|
| left 90° | +16 |
| right 90° | +6 |

**Opposite turns produced the same sign, both tiny.** A rotation-rate axis
must integrate to opposite signs with magnitudes proportional to the angle
turned; these are noise. Repeated runs also picked a different "best" axis
each time (1, then 2), which is what a noise-driven argmax does.

Conclusion: axes 0–2 carry no usable rotation rate. Combined with the hold
test showing no absolute yaw anywhere, **heading cannot be obtained from
the fields decoded so far** — not directly, and not by integration.

What remains available is genuinely useful but partial: **absolute,
drift-free pitch and roll** from gravity.

### A turn-rate field does exist, at offset 49

Scanning every frame offset under five encodings (int16 LE/BE, int32 LE,
float32 LE/BE) for a field that reacts to *turning* far more than to
*tilting* found one that repeats across three independent runs:

| run | turn gain | tilt gain | ratio |
|---|---|---|---|
| 1 | 32.7 | 5.2 | 6.3 |
| 2 | 35.9 | 3.1 | 11.6 |
| 3 | 45.3 | 5.2 | 8.8 |

It is an **int16, little-endian, at frame offset 49** — not one of the six
axes decoded earlier. (`int32le@47` and `int16be@50` score identically
because they overlap the same two bytes.)

It is a **rate, not a heading**. Held poses give: straight mean −0.5,
held-left +82, held-right −106 — but with spreads of 1168 and 1932, i.e.
the field spikes during the movement and settles back toward zero when the
head stops. Deliberate 90° turns integrate to **+888 (left)** and
**−398 (right)** — opposite signs and substantial, unlike axes 0–2 which
gave +16 and +6 with the *same* sign.

So heading is obtainable by integrating offset 49 with bias removal and
re-centring while still, which is what `internal/headtrack` implements.

**Scale: ~0.193 deg/s per count.** Measured from repeated 90° turns
(`--scale`), taking the median of several and rejecting outliers. Three runs
gave 0.2096, 0.1739 and 0.1932; the best was consistent to ±5% with left and
right turns of opposite sign (−481, +474, −471, −438 count-seconds per 90°).
Roughly 470–490 count-seconds corresponds to 90°. This is a good estimate
rather than a specification — re-measure per device.

**The sign is not stable across sessions.** One session measured left turns
as negative and right as positive (−481, +474); a later one measured the
same physical directions with the signs reversed (+592, −546). Within a
session the two directions were always cleanly opposite, so this is not
noise — the axis polarity itself flips between sessions.

The likely cause is the primary-bud swap. The accessory reports sensor and
battery data primary-bud-first, and which physical earbud is primary changes
(ear-detection frames show the roles swapping). The two buds are mirror
images, so their sensor axes point opposite ways, and the stream inverts with
them.

Consequence for anything consuming heading: **do not hardcode the sign.**
It has to be established for the current session — or tied to which bud is
primary — and re-checked when the primary changes. Getting this wrong would
make head tracking invert, which is worse than not having it.

Caution for anyone extending this: a first version of the classifier called
this field an absolute heading, because it compared the *mean* while a pose
was held without checking that the value was *steady*. Movement transients
skewed the mean. Any test here must require the offset to dominate the
spread.

**Yaw was the open question, and it matters most.** Spatial audio depends
chiefly on yaw — it is what keeps a sound source anchored when the listener
turns. An accelerometer cannot supply it, and a rate gyro can only supply it
by integration, which drifts. `--hold` distinguishes the two: it compares
the *mean* of each axis while holding fixed poses, because a rate sensor
reads zero whenever the head is still regardless of direction, while an
absolute sensor holds a distinct value per pose. Units and scale remain
unestablished, so `HeadSample` exposes raw counts rather than mislabelling
them.

Sending the start packet costs battery on the accessory, so it is not
enabled by default.

### Spatial audio still needs a renderer

Head tracking is only half of it. Spatial audio is rendered by the *source*:
the host convolves the stream with head-related transfer functions steered
by live orientation — which is why an iPhone greys the control out when
nothing is playing. Delivering it on Linux means a real-time binaural
renderer as a PipeWire filter node with all output routed through it. That
remains a substantial project; the difference is that its prerequisite is
now solved and verified.

## What is deliberately NOT implemented (yet)
- Audio-session "hijack" (smart routing, opcodes 0x10/0x11) for stealing
  playback from another connected host.
- Head tracking (0x0017), heart rate, hearing-aid features, EQ/accommodation
  frames.

### Correction: the sensor stream is not under our control

Measured 2026-08-03, and it contradicts what this document previously claimed
about enabling head tracking.

Observations, all on AirPods Pro 3 with a fresh daemon and a fresh AAP session:

* **Frames arrive before any request is sent.** A fresh session with no `0x17`
  request produced 50 frames in 2 seconds — the full ~25 Hz stream. Nothing in
  the daemon enables it at connect.
* **The start request changes nothing measurable.** Rate and payload shape are
  identical before and after it.
* **Nothing stops it.** Five stop formulations were tried: the original
  (`field1=126`, inner `field1=78`), the same with the feature number in place
  of 78, start's shape with the rate config zeroed, and start's shape with the
  mode field set to 1 and to 0. Every one left the stream running at full rate.
* **A feature sweep is therefore meaningless.** Every selector from 1 to 40
  "worked", returning identical 81-byte payloads — because none of them starts
  or stops anything; the stream was already running throughout.

So the earlier claim that head tracking is *enabled* by feature 16 while the
documented 14 is *refused* is not supported. The stream appears either
unconditional once a session exists, or latched in the accessory from some
earlier state and not clearable by any request we can construct. Both readings
mean the same thing in practice: **this selector does not control the sensor,
and `SetHeadTracking` is very likely inert in both directions.**

What is still solid: the frame format, the accelerometer axes (3–5), the
turn-rate field at offset 49, and the ~0.19 deg/s per count scale. Those were
measured from the data itself and do not depend on how the stream is started.

Consequence for finding other sensors (heart rate on this model): probing by
feature number cannot work while the selector is inert. A different mechanism
has to be found first — most likely a separate opcode, or a session the
accessory requires before it will expose anything beyond this stream.
