# Spatial audio

## Using the renderer

- Choose the connected AirPods as your system output. Select **Spatial → Fixed**. Auricle can switch the default through PipeWire's PulseAudio compatibility service when `pactl` is installed. Otherwise select **Auricle Spatial Audio** manually. Check the player's own output if it bypasses the system default.
- For **Head tracked**, look ahead and press **Calibrate**. Turn left about 45°, hold for a second, then look ahead and pause. The controller recognizes both holds. Use **Recenter** while facing the new forward direction. A session or ear change requires another calibration.
- Use **A/B** to compare two test cues. **Demo** checks the live processing path. Neither test changes a player's output selection.

## M13 · Session calibration

**Pro 3 and simulator checks.** The existing [captures](../PROTOCOL.md#a-turn-rate-field-does-exist-at-offset-49) include opposite yaw signs in different sessions. They establish correlation with movement, not which bud produced the data. Motion payload offset 26 LE (absolute offset 49 in the original capture only) supplies angular velocity, estimated at 0.193°/s per count. The six accelerometer and auxiliary axes are not a yaw fallback. Version 1 uses the accessory clock to integrate yaw. For reports without a timestamp Auricle falls back to monotonic arrival time. A live Bluetooth delivery delay of 273 ms occurred between samples spaced 39.81 ms apart. The controller accounts for buffered time when deciding whether a pose is fresh.

A deliberate 30–90° left turn and return must produce two opposed integrals, with residual at most half the first excursion. Calibration expires after 30 s if unfinished. A sensor gap above 160 ms, a clock reset, a host stall of at least a second or an implausible rate invalidates the sign. A short radio delay can mute steering without losing calibration. Guided mode requires a turn of 22–115° and a return within 30% of the excursion, capped at 12°. The accelerometer basis follows measured sensitivity to pitch on axes 3/4 and roll on axis 5. A 40 ms gravity low-pass rejects impacts outside 0.75–1.25 g. Pitch and roll signs still require physical validation. Yaw bias adapts at rest, followed by exponential recentering after 1.5 s. This is relative tracking.

Run `go test -race ./internal/headtrack` and `go test -bench=Fusion -benchmem ./internal/headtrack`. Both simulated signs, missing and malformed intervals, return consistency, pitch, roll, manual and automatic center are covered. The initial benchmark on i7-10750H measured 129.3 ns/op and zero allocations. This excludes transport and rendering.

To reproduce the physical experiment, run `python3 scripts/head-calibrate.py --scale` with just the intended device connected. Keep each session's signed 90° integrals and recording conditions. Repeat after reconnecting and changing the first bud worn, with both buds and each bud alone. Confirm opposite signs within each session, then compare across sessions. A first bud worn does not prove primary identity.

## M14 · Local binaural filter preparation

**Integration verified** with a private PipeWire server and the distribution's MIT KEMAR dataset. The previous graph failed before startup on this host with `No such filter: sofalizer`. Even with that filter present, the generator ignored the selected SOFA file and emitted the initial gain matrix as a comment, leaving other directions at unity until a control write. In the raw +30° left response the measured 60 Hz amplitude was about 0.07 versus 3.07 at 3.2 kHz.

The generator now calls [libmysofa](https://github.com/hoene/libmysofa) for a local [SimpleFreeFieldHRIR](https://www.sofaconventions.org/mediawiki/index.php/SimpleFreeFieldHRIR) dataset. Provide `AURICLE_SOFA` or put trusted personal files in `$XDG_DATA_HOME/auricle/sofa` (default `~/.local/share/auricle/sofa`). IPC accepts a profile name from the discovered collection. Derived data stays local. No HRTF data or third-party source is redistributed. Runtime packages are Python 3.10+, libmysofa.so.1, PipeWire with filter-chain and its CLI tools.

1. Interpolate 24 horizontal directions, at 48 kHz, retaining delay differences between ears. Reject non-finite input, reversed ears, silence or implausible delays. Validate before publishing the bank. Temporary generation and per-profile cache keys prevent partial or stale filters from a different profile.
2. An offline radix-2 FFT applies one smoothed horizontal diffuse-field magnitude and frontal phase correction per frequency to **both** ears. This preserves interaural phase, with a cosine transition from coherent bass below 100 Hz through 260 Hz. No added reverb. A 128-sample reference offset holds negative relative delays. Each file has headroom for summation. Summed PCM can still exceed full scale on pathological input.
3. [PipeWire filter-chain](https://docs.pipewire.org/page_module_filter_chain.html) performs partitioned FFT convolution, 128-sample heads and 512-sample tails, outside Go. Control traffic only reaches the graph through a persistent process. A dry downmix with the same nominal reference delay and an independent LFE path allow wet/dry adjustment. The graph declares its initial gain matrix on each mixer. The CPU's SIMD dispatch belongs to PipeWire and was not instrumented.
4. [OpenAL Soft](https://github.com/kcat/openal-soft/blob/master/core/hrtf.cpp) also handles HRTF interpolation. [Steam Audio](https://valvesoftware.github.io/steam-audio/doc/capi/hrtf.html) supports custom SOFA datasets. Both would require hosting an additional renderer for system playback. The existing virtual sink retains session-manager routing without a second audio callback or a new build-time runtime dependency.

`go test -race ./internal/spatial` passes, including real Props readback after steering in a private graph. On this machine KEMAR front peaks at samples 128/128 (2.67 ms), +90° at 116/151, −90° at 151/116. The compensated +30° left response measures 0.51 at 60 Hz and 0.66 at 3.2 kHz. **FIR peaks exclude scheduling, Bluetooth and end-to-end latency.** No claim of Dolby decoding. No listening or xrun result follows from these checks.

## M15 · Fixed and multichannel

**Integration verified** for graph startup, gain readback and local routing declarations on PipeWire 1.6.12. Stereo uses ±30°. Six-channel PCM uses FL FR FC LFE RL RR with rear speakers at ±110°. Eight-channel PCM adds SL SR at ±90° and moves the rears to ±150°. The stereo output comes from the per-ear filter sum. LFE has its own delayed path. The intensity control crossfades the delayed direct downmix and the processed path in 5% steps. Changing layout or profile recreates the virtual sink. An invalid profile cannot replace an active graph. Applications following the system default can use automatic routing. Explicit application routes stay under user control.

## M16 · Tracking and IPC

**Integration verified** using synthetic poses on a real, isolated PipeWire server. `go test -race ./internal/spatial -run TestLiveModes` exercises 5.1 and 7.1, dry mixes, rejected profiles, simultaneous readers, wrong-device rejection, pose transfer and timeout by reading back the mixer gains. An opposing yaw rotates the horizontal field. Beyond 160 ms without a calibrated sample, steering returns in 3° control steps every 10 ms to Fixed. Tilt is exposed for visualization only. No temporal prediction or vertical HRIR interpolation is applied. IPC keeps the existing boolean. New examples use one JSON object per line.

```jsonl
{"id":1,"method":"set_spatial_audio","params":{"enabled":true,"mode":"fixed","layout":"stereo","hrtf":"default","intensity":80}}
{"id":2,"method":"set_spatial_audio","params":{"address":"AA:BB:CC:DD:EE:FF","mode":"tracked"}}
{"id":3,"method":"spatial_calibrate","params":{"address":"AA:BB:CC:DD:EE:FF","action":"start"}}
{"id":4,"method":"spatial_calibrate","params":{"address":"AA:BB:CC:DD:EE:FF","action":"left"}}
{"id":5,"method":"spatial_calibrate","params":{"address":"AA:BB:CC:DD:EE:FF","action":"center"}}
{"id":6,"method":"set_spatial_audio","params":{"enabled":false}}
```

Use the actual connected address. Face forward for start, turn left 30–90° for left and return forward for center. A later center resets the neutral direction. If the primary bud, ear placement or link changes, repeat the round trip. Only a fresh `head.calibrated` event provides a signed yaw. `state.spatial.mode` expresses intent, `active` reports a running graph and `tracking` indicates a fresh pose at snapshot time. The optional `auto_route` setting is described in the [IPC contract](../IPC.md#spatialstate-and-gtk-compatibility).

## M17 · Calibration diagnostics and listening tests

**Implemented** and tested with generated PCM, mocked accessory events and local SOFA data. The updated `scripts/head-calibrate.py` discards the countdown backlog using an IPC request barrier. It filters the selected address, checks both turn directions and reads `yaw_rate` and `interval_ms` from the daemon. Its local scale file calibrates the diagnostic integral only. Production uses the measured default scale, explicit polarity calibration and monotonic packet timestamps taken in the socket reader. `sensor_seq` is shared by sensor services. A sequence gap need not mean a lost motion sample. `queue_ms` measures only reader-to-dispatch delay.

When a device address is supplied, `pw-dump` resolves its BlueZ sink and the generated graph sets [WirePlumber routing properties](https://pipewire.pages.freedesktop.org/wireplumber/policies/linking.html) on its own output stream. If the target disappears, the graph waits for that node instead of following the default speakers. A changed Bluetooth node name can require reselecting the mode. The renderer stays pinned to the physical sink even when Auricle is the system default. Playing a test requires an active graph with a selected output. Each request opens a short [pw-play](https://docs.pipewire.org/page_man_pw-cat_1.html) stream with a five-second timeout.

```json
{"id":7,"method":"spatial_test","params":{"kind":"left"}}
```

- `left` and `right` send tapered PCM directly to one channel of the selected sink.
- `demo` sends alternating tones through the active spatial graph.
- `ab` plays the same stereo phrase dry, then at the fixed ±30° directions of the selected HRTF bank. The second example is rendered offline and RMS matched. This does not change gain for other applications or imply equal perceived loudness on all devices.

`go test -race ./internal/{headtrack,spatial,audio,daemon,ipc}`, `go vet` on those packages, Python byte compilation and Ruff passed. A local Unix socket exercise verified that buffered stale readings and readings from a second address are discarded and that calls resume after a collection timeout. No playback was directed to a physical output. Verify signs, comfortable loudness, speech intelligibility, phase and click-free switching on the intended hardware before release.

## M22–23 · Measurement and replay

Run `scripts/spatial-bench.sh 90` on a host with PipeWire, WirePlumber's policy-only profile and `dbus-run-session`. It launches a private server and null sink with no hardware monitors. Four channels in the same recording carry the virtual sink input and processed output, allowing a sample-clock comparison of impulse peaks. The optional duration accepts 3–3600 seconds, consuming about 768 kB of temporary disk space per second.

| Metric | p50 | p95 | p99 |
| --- | ---: | ---: | ---: |
| Near ear, 360 impulses | 123 samples | 123 | 123 |
| Far ear, 360 impulses | 135 samples | 135 | 135 |
| Output node BUSY, 89 pw-top snapshots | 390.7 µs | 720.3 µs | 864.8 µs |

On PipeWire 1.6.12, fixed stereo, 128-frame quantum, MIT KEMAR, i7-10750H, the measured additional monitor-to-monitor DSP peak delay was **2.5625/2.8125 ms** at 48 kHz. The maximum observed ERR counter across both Auricle nodes was zero. An initial timed recording collected 352 of 360 impulses and failed. The revised capture waits for playback to drain before termination. Both the 30-second and 90-second runs then collected every impulse (120/120 and 360/360). BUSY snapshots are periodic observations, not per-buffer percentiles. Neither the input device, Bluetooth path, real desktop routing, nor long-duration music playback was measured.

`go test -run '^$' -bench Changed -benchmem ./internal/spatial` observed 63 allocations (2307 B) per moving stereo update before precomputing control names, and one allocation (192 B) after. This is control-thread work, separate from the real-time graph. `go test -race ./internal/headtrack` includes two hours of synthetic sensor time with polarity changes, packet gaps and quiet periods. No claim of a two-hour physical test follows.

Relevant implementation commits are `5de497a` (M13), `5bcfcfe` (M14), `407221f` and `8bc3320` (M15–16), and `f664107` (M17). Next verify sound, routing, session polarity, primary changes and total Bluetooth latency using the intended device.

## Integration audit

Commit `652678c` adds the latency bench and synthetic replay. A temporary Go test overlay exercised `Controller.PlayTest` with each of the four cues against a policy-only WirePlumber session and a private null sink. All four `pw-play` processes completed. This bypassed the production BlueZ identity check, which has separate tests for conflicting identifiers, wrong channels and ambiguous sinks. A real IPC preview requires a paired, connected device whose unique current output matches the running graph. The daemon rejects disappeared or changed outputs, and teardown cancels a pending test. GPUI uses the same addresses and method names as the daemon. The GTK client retains its boolean toggle and starts in Fixed mode.

## M11 · Three-band software EQ

**Integration verified.** The IPC patch `{"eq":[-4,6,-2]}` on `set_spatial_audio` sets integer gains in dB for 100 Hz, 1 kHz and 8 kHz, each in the range −6 to +6. The snapshot reports `spatial.eq`. The virtual sink applies [PipeWire peaking biquads](https://docs.pipewire.org/page_module_filter_chain.html) with Q=1 after the binaural/direct mix, identically to both channels. The EQ affects applications routed through this sink only. The EQ does not adjust system volume or Bluetooth settings. Positive gains consume headroom and can clip hot inputs.

The default `[0,0,0]` removes all six filters from the graph. Entering or leaving bypass recreates the virtual sink, so playback may briefly interrupt or need reselecting. Other edits update the current graph in 1 dB steps. While spatial mode is off, the daemon keeps the requested values in memory until enabled.

- `go test -race ./internal/{spatial,daemon} -run Equalizer` checks patch validation, graph bypass, live node identity, both ears' frequencies and gain readback.
- `scripts/spatial-bench.sh 4 --eq` measures the output against the original FIRs in a private session. For −4/+6/−2 dB, the measured responses were −3.94/+5.93/−1.92 dB on all four input-to-ear paths. The small differences include the adjacent bands' overlap. Captured 16/16 impulses, ERR=0. A byte comparison against the pre-EQ generator using the same bank confirmed identical bypass configs.
