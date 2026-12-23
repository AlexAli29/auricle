# Auricle IPC protocol

The Go service `auricled` serves the GTK 0.x client, the GPUI desktop client,
the desktop agent and local tools through the same version 1 transport.
Clients should ignore unfamiliar fields and events. Older daemons can return
`unknown_method` for newer calls.

## Transport and framing

Connect to the Unix stream socket `$XDG_RUNTIME_DIR/auricle/ipc.sock`
(fallback `/run/user/$UID/auricle/ipc.sock`). The directory is private and
the socket mode is 0600. Send one UTF-8 JSON object per line, terminated by
a newline. Request IDs are signed 64-bit integers. Responses echo the ID
and contain either `result` or `error`. A write returning `{}` acknowledges
submission. Check the next device report to confirm a hardware change.

```jsonl
{"id":7,"method":"set_noise_mode","params":{"address":"AA:BB:CC:DD:EE:FF","mode":"anc"}}
{"id":7,"result":{}}
{"id":8,"error":{"code":"device_not_connected","message":"connect the device first"}}
```

Errors use `bad_request`, `unknown_method`, `device_not_found`,
`device_not_connected`, `not_supported` or `internal`. Each client has a
bounded outbox. A lagging client can be disconnected. Reconnect for a
fresh state and never automatically replay pending writes or workouts.

Events have `event` and `data` fields and no ID. They can precede or
interleave with responses. The first message is a `state` snapshot.
Fetch `get_settings` separately on each connection.

| Event | Data and delivery |
|---|---|
| `state` | FullState on connection and when a new snapshot differs |
| `settings` | Settings after a successful preference update |
| `error` | Asynchronous connection failure with `message` and the affected `address`. Older daemons omit the address. |
| `head` | Motion only. Includes `address`, per-device `seq`, shared `sensor_seq`, six raw `axes`, hex `raw`, `yaw_rate`, `interval_ms`, `queue_ms`, `pitch`, `roll`, `yaw`, `still`, `calibration` and `calibrated`. Only trust signed yaw on fresh calibrated samples. The sensor can stream independently of the toggle. |
| `heart_rate` | Private to the socket owning a workout. Includes `address`, `bpm`, `quality` and host Unix `timestamp_ms`. No BPM in shared state. |

## Methods

Parameter names below form the request's `params` object. Use a paired
device's Bluetooth address from the current snapshot.

| Method | Parameters | Result |
|---|---|---|
| `ping` | none | Object with daemon `version` |
| `get_state` | none | FullState |
| `get_settings` | none | Settings |
| `set_head_events` | enabled boolean | `{}` changes delivery of `head` events on this connection only |
| `set_settings` | partial Settings object | Updated Settings |
| `connect_device`, `disconnect_device` | address | `{}`, progress via state |
| `rename_device` | address, name (1–64 UTF-8 bytes) | `{}` |
| `set_noise_mode` | address, mode (off, anc, transparency, adaptive) | `{}` |
| `set_conversation_awareness` | address, enabled | `{}`, legacy alias |
| `set_device_setting` | address, key from settings, enabled boolean | `{}` |
| `set_device_level` | address, key from levels, value integer | `{}` |
| `set_audio_profile` | address, profile (a2dp or hfp) | `{}` |
| `get_audio_controls` | address | AudioControls |
| `set_audio_codec` | address, codec from codecs | AudioControls |
| `set_balance` | address, balance integer −100 through +100 | AudioControls |
| `set_head_tracking` | address, enabled boolean | Requested `enabled` value. Firmware may ignore the command. |
| `set_spatial_audio` | spatial patch below | SpatialState |
| `spatial_calibrate` | address, action (guided, start, left, center) | Object with `action` |
| `spatial_test` | kind (left, right, demo, ab) | Object with `kind` |
| `set_heart_rate` | address, enabled boolean | Requested `enabled` value. Start and stop on the same socket. |
| `get_diagnostics` | none | Object with `checks` array of id, title, status (ok, warn, fail) and detail |

See [device capabilities](auricle-v2/DEVICE_CAPABILITIES.md) for identifiers,
enum ranges and masks. Offer the Off listening mode only when the current
accessory reports `settings.allow_off == "on"`. The same rule applies
to saved profiles and the `0x01` bit of `levels.listening_modes`. A provisional
`noise_mode` of `off` does not grant permission. Spatial audio has its
own independent Off control.

Numeric levels include enumerations as well as
percentages. AudioControls contains the exact A2DP profile IDs in `codecs`,
active `codec` (empty outside A2DP) and optional `balance`. Balance zero
means centered. Omission means unavailable.

## FullState

`bluetooth_powered` is optional. True means at least one known adapter
is powered. False means BlueZ reported adapters and all are off. When
unavailable or running an older daemon the field is omitted. An empty
device list alone says nothing about adapter power.

Head events default to enabled on every connection. Status clients may
opt out after their initial snapshot. This never changes the sensor,
private workout events or another client's subscription. The published
2.1.0 build predates both additions. It replies `unknown_method` to the
opt-out request, so clients should also discard unwanted head frames.

The optional `model_id` matches an entry in the
[AirPods catalogue](../internal/airpods/models.json). Older snapshots and
generic name matches can omit it. For `model_kind: airpods_max`, the single
headset battery reading is mirrored in the two bud slots for compatibility.
Display and record it once using `battery.left`. There is no case reading.

Illustrative snapshot with a single paired device. The daemon version
identifies the service build independently of the desktop version.

```json
{
  "daemon_version": "2.2.2",
  "bluetooth_powered": true,
  "devices": [{
    "address": "AA:BB:CC:DD:EE:FF",
    "name": "Earbuds",
    "model": "AirPods Pro 3",
    "model_kind": "airpods_pro",
    "model_id": "pro-3",
    "paired": true,
    "connected": true,
    "connecting": false,
    "aap_connected": true,
    "battery": {
      "left": {"level": 87, "charging": false, "present": true},
      "right": {"level": 85, "charging": true, "present": true},
      "case": {"level": 60, "charging": false, "present": false}
    },
    "ear": {"primary": "in_ear", "secondary": "in_case", "primary_side": "left", "left": "in_ear", "right": "in_case"},
    "worn_side": "left",
    "stowed_side": "right",
    "noise_mode": "anc",
    "conversation_awareness": "on",
    "settings": {"conversation_awareness": "on", "one_bud_anc": "on"},
    "levels": {"tone_volume": 80, "microphone": 0},
    "capabilities": {
      "noise_control": true, "adaptive_mode": true, "ear_detection": true,
      "conversation_awareness": true, "head_tracking": true, "heart_rate": true
    },
    "heart_rate_service": 20,
    "heart_rate_enabled": false,
    "audio_profile": "a2dp"
  }],
  "spatial": {
    "mode": "off", "layout": "stereo", "intensity": 100, "eq": [0, 0, 0],
    "hrtf": "default", "profiles": ["default"],
    "enabled": false, "active": false, "tracking": false, "available": true
  }
}
```

- `connected` describes BlueZ. `aap_connected` indicates a responsive
  accessory channel. Only paired, recognized devices appear in `devices`. Optional
  `firmware` and `model_number` come from accessory metadata.
- Optional top-level `introductions` lists active, unpaired BlueZ transports
  with an exact AirPods product ID. Each entry contains `address`, `model_id`
  and the catalogue `name`. These observations are for presentation only.
  Their presence does not confirm a pairing request or authorize commands.
  Their disappearance does not indicate success. Only a paired, connected
  entry in `devices` confirms a usable link. BlueZ may skip this intermediate
  state. The daemon does not start pairing or discovery to obtain it.
- Battery `level` is −1 when unknown. Zero is valid. Render absent components
  as stale and ignore their charging indicators.
- Placement values are `in_ear`, `out_of_ear`, `in_case`, `disconnected` and
  `unknown`. Use `ear.left` and `ear.right` when present. On old daemons,
  never interpret the primary and secondary indexes as physical sides.
  The legacy side aliases apply only to a known outside/stowed pair.
  See [role and proximity attribution](auricle-v2/PROTOCOL_RESEARCH.md).
- Accessory `settings` and `levels` can be null. Only offer reported keys.
  Missing keys differ from an explicit off or zero.
- Heart capability, advertised service and active request are distinct.
  Only a private measurement event proves sample reception. Closing the
  owner's connection ends the request. See [heart rate](auricle-v2/HEART_RATE.md).

## Settings

These are daemon preferences. Desktop appearance and workout files are
managed separately. The legacy GTK client can continue sending partial
patches. Existing files without `auto_connect` default to false.

```json
{
  "auto_connect": false,
  "auto_pause": true,
  "auto_resume": true,
  "pause_on_single_ear": true,
  "notify_connect": true,
  "notify_low_battery": true,
  "low_battery_threshold": 20,
  "tray_enabled": true,
  "fast_updates": true
}
```

The low-battery threshold is clamped to 5–50 percent. Tray and LE scanner
startup settings take effect when the daemon restarts. Auto-connect requires
one unambiguous pair. A manual disconnect through Auricle suppresses retries.

## SpatialState and GTK compatibility

The GTK 0.x client uses the `enabled` boolean. Turning it on from Off
selects Fixed. Repeating true preserves an existing tracked mode. False
disables the graph. GPUI can send a partial patch with `mode` (off, fixed,
tracked), `layout` (stereo, 5.1, 7.1), `hrtf` from `profiles` and `intensity`
(0–100). An explicit zero selects a dry mix. The optional `eq` array contains integer gains of −6 through +6 dB for 100, 1000 and 8000 Hz. If both `enabled` and `mode`
are supplied they must agree.

```jsonl
{"id":1,"method":"set_spatial_audio","params":{"address":"AA:BB:CC:DD:EE:FF","enabled":true}}
{"id":2,"method":"set_spatial_audio","params":{"mode":"tracked","address":"AA:BB:CC:DD:EE:FF","layout":"stereo","hrtf":"default","intensity":80}}
{"id":3,"method":"spatial_calibrate","params":{"address":"AA:BB:CC:DD:EE:FF","action":"start"}}
{"id":4,"method":"spatial_calibrate","params":{"address":"AA:BB:CC:DD:EE:FF","action":"left"}}
{"id":5,"method":"spatial_calibrate","params":{"address":"AA:BB:CC:DD:EE:FF","action":"center"}}
{"id":6,"method":"spatial_test","params":{"kind":"ab"}}
{"id":7,"method":"set_spatial_audio","params":{"enabled":false}}
```

To use the guided flow, send one `spatial_calibrate` request with
`{"address":"AA:BB:CC:DD:EE:FF","action":"guided"}` when
`state.spatial.calibration` is `ready`. The display can follow
`waiting`, `ready`, `turn`, `return`, `calibrated` in state snapshots
without subscribing to high-rate head events. The three manual actions
remain available. A calibrated user can send `center` to recenter.

Use an actual connected address. With an address selected, enabling
requires its unique BlueZ output. Tracked additionally requires AAP.
Face forward for start, turn left for left and return forward for center.
Tests require an active graph and its original connected output.

The result matches `state.spatial`. The requested `mode` and `enabled`
express intent. `active` reports a running graph. `tracking` indicates
fresh calibrated input at snapshot time. Missing or stale tracking leaves
the stage fixed. `available` reports prerequisites and optional `reason`
and `fix` describe problems. A running graph exposes `sink` named
`auricle_spatial`. The UI requests `auto_route:true` on mode selection.
IPC clients can omit the option for manual routing. It persists for patches
on the same active device and clears on Off or device change. The daemon
uses pactl only to switch from the selected Bluetooth output. It leaves
other defaults and explicit per-app routes alone. `default_output` reports
a confirmed system default during automatic routing, independent of whether
a particular app is playing. Manual output changes take precedence.
See [spatial audio](auricle-v2/SPATIAL_AUDIO.md) for routing, calibration
and measurement limits.
