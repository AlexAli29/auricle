# Spatial audio

## M13 · Session calibration

**Simulator verified.** The existing [captures](../PROTOCOL.md#a-turn-rate-field-does-exist-at-offset-49) include opposite yaw signs in different sessions. They establish correlation with movement, not which bud produced the data. No physical sign measurement was made during this change. Offset 49 LE supplies angular velocity, estimated at 0.193°/s per count. The six accelerometer and auxiliary axes are not a yaw fallback. Angular velocity is integrated using monotonic packet arrival times because an accessory timestamp has not been established.

A deliberate 30–90° left turn and return must produce two opposed integrals, with residual at most half the first excursion. Calibration expires after 30 s if unfinished. A gap above 160 ms or an implausible rate invalidates the sign. The accelerometer basis follows measured sensitivity to pitch on axes 3/4 and roll on axis 5. A 40 ms gravity low-pass rejects impacts outside 0.75–1.25 g. Pitch and roll signs still require physical validation. Yaw bias adapts at rest, followed by exponential recentering after 1.5 s. This is relative tracking.

Run `go test -race ./internal/headtrack` and `go test -bench=Fusion -benchmem ./internal/headtrack`. Both simulated signs, missing and malformed intervals, return consistency, pitch, roll, manual and automatic center are covered. The initial benchmark on i7-10750H measured 129.3 ns/op and zero allocations. This excludes transport and rendering.

To reproduce the physical experiment, run `python3 scripts/head-calibrate.py --scale` with just the intended device connected. Keep each session's signed 90° integrals and recording conditions. Repeat after reconnecting and changing the first bud worn, with both buds and each bud alone. Confirm opposite signs within each session, then compare across sessions. A first bud worn does not prove primary identity.
