# Auricle IPC protocol

Contract between the `auricled` daemon and any frontend (the GTK UI, `auricle-cli`,
scripts). Version 1.

## Transport

- Unix domain stream socket at `$XDG_RUNTIME_DIR/auricle/ipc.sock`
  (fallback `/run/user/$UID/auricle/ipc.sock`). Mode `0600`, directory `0700`.
- Newline-delimited JSON: exactly one JSON object per line, UTF-8, `\n` terminated.
- Any number of concurrent clients. The daemon never blocks on a slow client
  (per-client buffered writer; a client that falls hopelessly behind is dropped).

## Framing

Client → server (request):

```json
{"id": 7, "method": "set_noise_mode", "params": {"address": "F4:33:B7:2C:CE:20", "mode": "anc"}}
```

Server → client (response — always carries the request's `id`):

```json
{"id": 7, "result": {}}
{"id": 7, "error": {"code": "device_not_connected", "message": "…human readable…"}}
```

Server → client (unsolicited event — no `id`):

```json
{"event": "state", "data": { …FullState… }}
```

Immediately after a client connects, the daemon pushes one `state` event, so a
frontend never has to poll. Every subsequent change to any device or setting
re-broadcasts the full state. State objects are small; full-state broadcast keeps
clients trivially correct.

Event kinds:

| event | data | when |
|---|---|---|
| `state` | FullState | on connect and on every device/state change |
| `settings` | Settings | after any successful settings update |
| `error` | `{"message": "…"}` | an async operation (e.g. connect_device) failed; show a toast |
| `head` | `{"address", "seq", "axes": [6 ints]}` | ~25 Hz while head tracking is enabled. Raw sensor counts — units and axis order are not yet established (see docs/PROTOCOL.md). Sent as its own event so the full state is not rebroadcast 25×/s. |

## Methods

| method | params | result |
|---|---|---|
| `ping` | — | `{"version": "0.1.0"}` |
| `get_state` | — | FullState |
| `get_settings` | — | Settings |
| `set_settings` | partial Settings object (only keys to change) | full updated Settings |
| `set_noise_mode` | `{"address", "mode"}` mode ∈ `off, anc, transparency, adaptive` | `{}` |
| `set_conversation_awareness` | `{"address", "enabled"}` | `{}` (alias for `set_device_setting`) |
| `set_device_setting` | `{"address", "key", "enabled"}` key ∈ `ear_detection, one_bud_anc, volume_swipe, adaptive_volume, conversation_awareness` | `{}` |
| `set_device_level` | `{"address", "key", "value"}` key ∈ `tone_volume`, value 0–100 | `{}` |
| `set_head_tracking` | `{"address", "enabled"}` — starts/stops the ~25 Hz sensor stream | `{"enabled": true}` |
| `connect_device` | `{"address"}` | `{}` (completion is signalled via state events) |
| `disconnect_device` | `{"address"}` | `{}` |
| `set_audio_profile` | `{"address", "profile"}` profile ∈ `a2dp, hfp` | `{}` |
| `rename_device` | `{"address", "name"}` | `{}` |
| `get_diagnostics` | — | `{"checks": [Check…]}` (runs fresh checks; may take ~1 s) |

Error codes: `bad_request`, `unknown_method`, `device_not_found`,
`device_not_connected`, `not_supported`, `internal`.

## FullState

```json
{
  "daemon_version": "0.1.0",
  "devices": [
    {
      "address": "F4:33:B7:2C:CE:20",
      "name": "Alex's AirPods Pro",
      "model": "AirPods Pro 2",
      "model_kind": "airpods_pro",        // airpods | airpods_pro | airpods_max | unknown
      "paired": true,
      "connected": false,                  // BlueZ classic connection
      "connecting": false,                 // a connect_device call is in flight
      "aap_connected": false,              // control channel is up (battery etc. live)
      "battery": {
        "left":  {"level": 87, "charging": false, "present": true},
        "right": {"level": 85, "charging": false, "present": true},
        "case":  {"level": 60, "charging": false, "present": false}
      },
      "ear": {"primary": "in_ear", "secondary": "out_of_ear"},
      // values: in_ear | out_of_ear | in_case | disconnected | unknown.
      // The protocol reports primary/secondary buds; left/right attribution
      // is not available, so frontends should summarize ("One bud out").
      "noise_mode": "anc",                 // off | anc | transparency | adaptive | unknown
      "worn_side": "left",                 // left | right | "" (unknown)
      "stowed_side": "right",              // the bud inside the case
      "conversation_awareness": "on",      // on | off | unknown
      "settings": {                        // only keys the device reports
        "conversation_awareness": "off",
        "adaptive_volume": "on",
        "volume_swipe": "on",
        "one_bud_anc": "off"
      },
      "levels": {"tone_volume": 80},  // 0-100 settings the device reports
      "capabilities": {
        "noise_control": true,
        "adaptive_mode": true,
        "ear_detection": true,
        "conversation_awareness": true
      },
      "audio_profile": "a2dp"              // a2dp | hfp | unknown
    }
  ]
}
```

Notes for frontends:

- `battery.*.level` is `-1` when never seen. `present:false` means the
  component is currently asleep/out of range (case lid closed, bud dormant
  inside); `level` then holds the **last known** reading, which frontends
  should render as stale (dimmed), not as current.
- `ear.primary/secondary` are `"unknown"` until the first report. They carry
  no left/right meaning — use `worn_side` / `stowed_side` for that.
- Only devices recognized as AirPods-family are listed.
- `model_kind` selects the illustration; `model` is the display string.

## Settings

```json
{
  "auto_pause": true,            // pause media when a bud leaves the ear
  "auto_resume": true,           // resume when it returns (only if we paused)
  "pause_on_single_ear": true,   // false: only pause when BOTH are out
  "notify_connect": true,        // desktop notification with battery on connect
  "notify_low_battery": true,
  "low_battery_threshold": 20,   // percent
  "tray_enabled": true,
  "fast_updates": true           // BLE advertisement scanning; see docs/PROTOCOL.md
}
```

## Check (diagnostics)

```json
{"id": "bluez", "title": "BlueZ daemon", "status": "ok", "detail": "BlueZ 5.72 on org.bluez"}
```

`status` ∈ `ok | warn | fail`.

## set_spatial_audio

Turns the binaural renderer on or off.

```json
{"id": 1, "method": "set_spatial_audio",
 "params": {"address": "F4:33:B7:2C:CE:20", "enabled": true}}
```

Enabling does everything the feature needs: derives the impulse responses if
this machine has none (a few seconds, once), starts the PipeWire filter graph,
begins steering it from head pose, and switches head tracking on. Disabling
centres the stage, stops the graph — which removes the virtual sink — and
turns head tracking back off.

`address` selects which accessory provides head tracking. The renderer itself
is system-wide, so the call still succeeds without a connected device: audio
is spatialised, just not steered.

The result is the same shape as the `spatial` object in `state`:

```json
{"enabled": true, "active": true, "available": true, "sink": "auricle_spatial"}
```

`enabled` is intent; `active` is whether audio is genuinely being spatialised.
They differ while the graph starts, or after a failure the user has not yet
been told about. When `available` is false the feature cannot run here, and
`reason` and `fix` say why and what to install:

```json
{"enabled": false, "active": false, "available": false,
 "reason": "ffmpeg is required once, to derive the spatial audio filters",
 "fix": "install ffmpeg (it is not needed afterwards)"}
```

Selecting the output is left to the desktop: the renderer appears as an
ordinary sink named `auricle_spatial` ("Auricle Spatial Audio"), so audio is
routed to it through Settings → Sound like any other device.
