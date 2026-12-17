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
