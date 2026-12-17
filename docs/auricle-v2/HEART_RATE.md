# AirPods Pro 3 heart rate

**Implemented**, **Integration verified** with synthetic input over local
SEQPACKET and two real Unix IPC connections. Physical acquisition is **not
hardware verified**. There was no supervised workout with paired Pro 3
hardware. No claim of medical accuracy is made.

## Evidence

- [Apple's instructions](https://support.apple.com/en-us/123184) require
  wearing at least one bud and good sensor contact. Fitness supports
  continuous monitoring during a workout. The system privacy preference
  can disable heart rate.
- The Bluetooth SIG [Heart Rate Service](https://www.bluetooth.com/specifications/specs/heart-rate-service-1-0/)
  describes GATT heart rate on compatible peripherals. There is no
  evidence here that Pro 3 publishes that service to Linux. Subscribing
  to an arbitrary nearby BLE heart monitor would break device attribution.
- [LibrePods Android rewrite](https://github.com/librepods-org/librepods/blob/62216190dcccfea976b1014b362d89d24667c5c1/android/core/src/main/proto/rtbuddy.proto)
  describes SensorDataWX on Classic AACP. Its [device logic](https://github.com/librepods-org/librepods/blob/62216190dcccfea976b1014b362d89d24667c5c1/android/core/src/main/kotlin/me/kavishdevar/librepods/core/devices/AppleDevice.kt)
  distinguishes service 19 and command 84 by firmware. Linux Rust at
  672e65a did not contain that heart monitor.
- [RTBuddy probe](https://github.com/tomppi/airpods_rtbuddy_v37_probe/tree/596ad7ac1a176fe4aa1b882af4616415d588c030)
  describes the startup status bytes and sample envelope.
  [LibrePods PR 702](https://github.com/librepods-org/librepods/pull/702)
  and [ntpods transport notes](https://github.com/arctumn/ntpods/blob/main/windows/docs/heart-rate.md)
  report a critical transport constraint. A ~920-byte descriptor cannot
  traverse the default 672-byte inbound MTU. The peer may acknowledge a
  request and produce no data. A 1691-byte receive MTU and command 84
  yielded service 20 samples on newer firmware. These reports come from
  other stacks. No third-party code is included.

## M18 — Transport and lifecycle

Only the paired Apple PID 0x2027 path requests a local receive MTU of at
least 1691, at least BT_SECURITY_MEDIUM and a service-4 AACP 1.3 handshake.
[Linux L2CAP options](https://github.com/torvalds/linux/blob/master/net/bluetooth/l2cap_sock.c)
are applied before connection and only to the process socket. Nothing
changes kernel defaults or global BlueZ settings. The daemon requires a
sensor descriptor from this AAP connection. Prefer service 20 when both
are advertised. The accessory's 0x30 privacy setting is never written.
If the device announces that it is off, deny or stop a workout.

| Service descriptor | Command field | Report field | Qualification |
|---|---|---|---|
| 19 | 19 | 19 | Structurally valid, signal confidence unknown |
| 20 | 84 | 20 | Additionally require byte 2 ≥ 128, an empirical lock threshold |

Opcode 0x0017 contains descriptor 0x00100000, little-endian length and a
protobuf envelope. For start, set field 8 service setting 2 with config
version 1 and a 32-bit interval of 1,000,000 µs. Stop requests interval
zero. No external Fitness app is used. A sample requires state 3, field 7
matching the requested service, 18 data bytes and a final 10 00 00 hex
status. BPM is unsigned byte 1. Reject zero, 255, malformed packets,
warm-up, duplicate v2 counters and reports received while neither bud is
known to be worn. The daemon sends no BPM until a valid sample. Do not
interpolate missing readings. Signal quality is a protocol hint.

The same parser now separates service 16 motion packets from HR and large
metadata. Axis and turn-rate offsets are relative to the 58-byte sensor
payload because a variable-length sequence counter shifts absolute frame
offsets. Timestamping happens at host read time, not at IPC delivery.
Sensor acquisition time and absolute Bluetooth latency remain unknown.

## IPC and privacy

- Device flags are `capabilities.heart_rate` (model), `heart_rate_service`
  (currently advertised sensor, absent until observed), and
  `heart_rate_enabled` (a workout is requested). None proves signal lock.
- Send `{"id":1,"method":"set_heart_rate","params":{"address":"AA:BB:CC:DD:EE:FF","enabled":true}}`
  on one persistent socket. Only the owner receives private `heart_rate`
  events with `address`, `timestamp_ms` (Unix milliseconds), `bpm` and
  `quality` (good or unknown). Stop on the same socket with false.
- Closing the owning socket stops the interval. AAP loss clears ownership
  without a restart. Removing both buds suppresses readings while leaving
  the workout open. Always stop after use. The daemon neither stores nor
  logs samples. Desktop workout storage and explicit exports are separate.

## Reproduction

1. Run the updated daemon normally. Do not start a second copy. Check
   the device is your own paired Pro 3, wear both buds, ensure tracking
   has not been disabled in accessory privacy settings and select the
   address from BlueZ.
2. Run the following with your actual address. The default report contains
   timing and counts only. Append `--show-bpm` only in a private terminal.

   ```sh
   scripts/heart-rate-check.py AA:BB:CC:DD:EE:FF --seconds 120
   ```

3. Keep still for 20 seconds, remove one bud for 20 seconds, then both.
   Reinsert only the other bud. Check gaps against the observed placements,
   first-lock time and cadence. Compare manually with an independent
   reference. Stop with Ctrl+C. Repeat with a Bluetooth interruption and
   check there is no automatic restart or stale reading.
4. Compare component battery deltas over equal playback durations with and
   without tracking, using the same codec, volume, ANC, fit and temperature.
   Repeat after a primary swap. Power impact and one-bud accuracy are
   unmeasured. Note model, firmware, descriptor, timings and counts only.
5. An absent descriptor, unsupported model, no in-ear report or zero
   samples is a failed acquisition. Check a fresh Bluetooth session, fit
   and conflicting workouts on another host. Do not infer success from an
   ACK. No vendor spoof, pairing-key access or global adapter edits are
   required by this implementation.

## Local verification

`go test -race ./internal/airpods/... ./internal/daemon ./internal/ble ./internal/bluetooth ./internal/ipc ./internal/settings -count=8`
and `go vet` for these packages passed. `TestLocalSensorMTU` observed
672 → 1691 on an unconnected Linux socket. `TestPrivateWorkoutPipeline`
supplied a synthetic descriptor and sample through a local packet socket,
checked start and stop bytes, a second client's isolation and owner exit.
`FuzzSensorEnvelope` completed a five-second smoke run. The terminal
probe was exercised against a temporary local IPC fixture with one
synthetic sample and with none. The latter exited nonzero.

## M19 · Desktop

The client subscribes only after explicit workout start. It separates unavailable hardware, missing descriptors, another owner's active session, waiting for lock, current readings and loss of signal. An address mismatch or a timestamp outside five seconds is rejected. The numeric animation and heartbeat follow accepted BPM. A discontinuity of over five seconds breaks the line. The graph is a time series of pulse measurements, never an ECG. Aggregates are computed from accepted samples.

On a normal stop or disconnect the client writes completed workouts under XDG_DATA_HOME/auricle/desktop/workouts.json. The UI reads history on the workout page. CSV export writes workouts.csv with session and sample Unix timestamps in milliseconds. The two-step delete action removes that CSV before the JSON store and refreshes the UI on success. Copies moved outside the directory remain with the user. Storage uses local account permissions, without encryption. Do not share these files with bug reports.

Use `--sim --page heart` to check the explicitly labelled demo. It never subscribes to an actual sensor or saves the demo series. Automated tests cover timestamp and address rejection, concurrent session persistence, CSV and erasure. The current user requested that no on-device pulse measurement be performed.
