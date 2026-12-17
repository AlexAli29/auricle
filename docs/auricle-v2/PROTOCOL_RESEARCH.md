# Auricle 2 · Device protocol

## M1 — Attribution

The daemon opens Classic L2CAP PSM 0x1001 for AirPods recognized by
BlueZ as paired and connected. It subscribes to AAP notifications, then
accepts the following evidence per connection.

| Input | Interpretation | Limits |
|---|---|---|
| AAP 0x04 | Component ID 2 is right, 4 left and 8 case. | A remembered percentage with `present=false` is stale. No lid inference. |
| AAP 0x06 | Primary then secondary placement, values 0 in ear, 1 out, 2 in case, 3 disconnected. | A disconnected bud might be flat or out of range. |
| AAP 0x08 | Primary role byte 1 left or 2 right. | Firmware availability unverified. Discard old asymmetric attribution on a role change. |
| BLE Apple proximity advertising | A state change can trigger an AAP refresh for one connected model match. | Addresses rotate. A model, a matching percentage, RSSI or proximity alone cannot identify a pair. No displayed BLE charge, placement, lid or connection. |
| AAP 0x17 | SensorDataWX carries service-specific messages. | See [heart rate](HEART_RATE.md) and [motion](../PROTOCOL.md) for validation requirements. |

The IPC `ear` object preserves `primary` and `secondary`, adding
`primary_side`, `left` and `right`. Physical placements can be resolved
directly for equal statuses. Without a role packet, a single explicitly
stowed bud can also be mapped using a subsequent battery packet that shows
one bud charging and the other discharging. Otherwise return `unknown`.
Aliases `worn_side` and `stowed_side` are empty when no stowed/outside pair
is established. Exact lid position remains **Not implemented**. The fallback
retains the last known AAP case level.

The old fallback accepted a different case reporting 80% when just one
visible bud happened to match at 100%. Reproduced by
`TestNearbyCaseCannotSupplyBattery` before removal. Coverage includes
ambiguous sides and reversed roles in `go test ./internal/airpods/... ./internal/daemon`.
Status **Simulator verified**. Check on one pair, then next to another
same-model pair, opening each case separately. Repeat after a primary swap
and record whether 0x08 precedes the next ear notification.

## Sources and license boundary

- [Original local observations](../PROTOCOL.md) include packet captures and conflicting sign measurements.
- [LibrePods Android rewrite at 6221619](https://github.com/librepods-org/librepods/tree/62216190dcccfea976b1014b362d89d24667c5c1/android/core/src/main/kotlin/me/kavishdevar/librepods/core/bluetooth/aacp/packet) documents BudRolePacket, EarDetectionResponsePacket and InformationPacket. Its [BLE manager](https://github.com/librepods-org/librepods/blob/62216190dcccfea976b1014b362d89d24667c5c1/android/core/src/main/kotlin/me/kavishdevar/librepods/core/bluetooth/ble/BLEManager.kt) resolves addresses and uses paired proximity material. Auricle does not request or persist those keys.
- [LibrePods Linux Rust at 672e65a](https://github.com/librepods-org/librepods/blob/672e65ad36eebf21ff1c1a508066f9197ee56d17/linux-rust/src/bluetooth/aacp.rs) processes ordered detection statuses. A status index by itself cannot identify a physical side.
- [BlueZ Device API](https://bluez.readthedocs.io/en/latest/device-api/) defines the pairing and connection boundary.

Only protocol facts inform this independent MIT implementation. No GPL
sources, generated protobufs or third-party assets are included.

## M12 — Recovery

- **Implemented**. On loss of the BlueZ bus name invalidate its paired
  device mirror. Reload objects when the name returns and re-establish
  discovery. Device removal and unpairing revoke access. Periodic reconciliation
  removes vanished entries too. Discovery still uses the primary hci0 adapter.
- **Simulator verified**. Reuse of an address cannot make an old AAP
  session's queued frame authoritative. Retain stale percentages while
  clearing live flags, settings, roles and calibration. Idle sessions are
  retried after 18 seconds without a packet. Nonblocking L2CAP connection
  setup has a ten-second timeout, followed by cancellable handshake delays.
- **Simulator verified**. Global `auto_connect` defaults to false. Only
  one recognized pair may be known. Try at most three times after login or
  loss, with a grace period and spaced retries on normal reconciliation.
  An explicit Auricle disconnect suppresses retries for this address until
  a manual Auricle connect or daemon restart. Disconnection elsewhere
  cannot be distinguished from a radio failure.
- **Implemented**. Ignore RSSI-only changes on the classic-device path.
  Read the auto-pause ownership flag on the serialized effects worker to
  avoid losing a rapid reinsertion while MPRIS is still pausing.

Checks use `go test -race ./internal/airpods/... ./internal/daemon ./internal/ble ./internal/bluetooth`.
Socket cancellation uses a local SEQPACKET pair. BlueZ restart,
suspend/resume and multipoint handover require separate live checks.
