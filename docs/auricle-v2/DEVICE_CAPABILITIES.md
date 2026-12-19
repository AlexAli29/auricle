# AirPods settings parity · daemon and accessory

The daemon and Rust simulator share [models.json](../../internal/airpods/models.json).
There are 14 AirPods variants including connector and charging-case revisions.
The catalogue covers Apple Bluetooth AirPods. Wired EarPods and Beats are outside
this catalogue. Recognition uses the Apple Bluetooth product ID first, then
the AAP model number when available. A recognizable name provides a fallback
for devices without a known Bluetooth ID. A name or A-number alone cannot
enable the private workout channel.

| Model | Bluetooth product ID (hex) | Listening modes |
|---|---|---|
| AirPods 1, 2, 3, 4 | 2002, 200F, 2013, 2019 | No noise control |
| AirPods 4 ANC | 201B | Adaptive |
| AirPods 5 | 2036, 2037 | Adaptive |
| AirPods 5 with wireless charging | 2030, 2032 | Adaptive |
| Pro 1 | 200E | ANC and transparency |
| Pro 2 Lightning, USB-C | 2014, 2024 | Adaptive |
| Pro 3 | 2027 | Adaptive |
| Max 1 Lightning, USB-C | 200A, 201F | ANC and transparency |
| Max 2 | 202D | Adaptive |

Adaptive models also have ANC and transparency. Head tracking is excluded for
AirPods 1 and 2. These flags are upper bounds. AAP availability, sensor streams
and settings still depend on the connected device. Only Pro 3 has prior local
hardware observations. The other variants are covered by catalogue and simulator
tests. Switching a simulated model resets the device fixture.

Sources include [Apple model numbers](https://support.apple.com/en-us/109525),
[AirPods 5 specifications](https://www.apple.com/airpods-5/specs/),
[Max 2 features](https://www.apple.com/airpods-max/),
[Bluetooth PIDs](https://theapplewiki.com/wiki/Bluetooth_PIDs),
[AirPods 4 mappings](https://github.com/chrisjunlee/airpods-battery-health)
and [AirPods 5 and Max 2 product IDs](https://github.com/mooons/airpods-fw).

## M11 — Settings

Only show keys in the current session's `settings` and `levels`. Use
`set_device_setting` with `{address,key,enabled}` or `set_device_level` with
`{address,key,value}`. The daemon can refresh the subscription or
[renew the Pro 3 control channel](../PROTOCOL.md#pro-3-mode-and-settings-readback-december-2026).
Wait for an accessory-reported value in `state`. If no matching report
arrives, the change remains unconfirmed. Missing keys are unsupported,
including when the control channel is unavailable. No minimum firmware
versions have been verified locally for the new identifiers.

| Apple setting or operation | Mechanism on Linux | Status and limits |
|---|---|---|
| Rename | AAP 0x1A via rename_device | Implemented. BlueZ alias can differ. |
| Connect, disconnect | BlueZ Device1 | Implemented for paired devices. |
| Auto-connect | Linux auto_connect | Implemented, opt in for one known pair. [Limits](PROTOCOL_RESEARCH.md). No Apple host switching. |
| Automatic ear detection | ear_detection, 0x0A | Implemented. Sensor state and pause policy are separate. |
| Pause and resume on one or both buds | MPRIS, auto_pause, auto_resume, pause_on_single_ear | Implemented in software. |
| Microphone | microphone, 0x01 | Implemented. 0 auto, 1 right, 2 left. Separate from Linux source selection. |
| Off, ANC, Transparency, Adaptive | set_noise_mode, 0x0D | Implemented for ANC models. Adaptive on Pro 2/3 and 4 ANC. |
| Allow Off | allow_off, 0x34 | Off is available only when the connected accessory reports `allow_off: "on"`. A mode report by itself is insufficient. |
| ANC with one bud | one_bud_anc, 0x1B | Implemented on reporting models. |
| Adaptive strength | adaptive_strength, 0x2E | 0–100 raw device scale. The tested Pro 3 reported 0, 50 or 100. The desktop and Omarchy clients offer these steps on Pro 3 when a reported value matches this scale. |
| Conversation Awareness, Personalized Volume | conversation_awareness 0x28, adaptive_volume 0x26 | Implemented on reporting models. |
| Loud Sound Reduction, transparency tuning, Conversation Boost, hearing aid and sound adaptation | Additional service, model and region requirements | Not implemented. No hearing protection claims. |
| Press and hold cycle | listening_modes, 0x1A in control packet | Implemented. Select at least two bits. Off 1, ANC 2, Transparency 4, Adaptive 8. |
| Custom long press per bud | Requires verified stem configuration | Not implemented. |
| Swipe, press speed, hold duration, swipe interval | volume_swipe 0x25, press_speed 0x17, hold_duration 0x18, swipe_interval 0x23 | Implemented. Press and hold values 0–2, swipe interval 1–3, smallest is default. |
| Call mute vs end | mute_on_single_press, 0x24 | Implemented. Single press toggles mute and double ends a call when enabled, reversed when disabled. No application call API implied. |
| Tone volume | tone_volume, 0x1F | Implemented. 0–100. |
| Sleep detection, optimized charging | sleep_detection 0x35, optimized_charging 0x3B | Implemented where the accessory reports a boolean. |
| Case sounds, ear tip fit, per-bud serials | No verified case command, fit result or private disclosure UI | Not implemented. Serial numbers excluded from IPC. |
| Charging and battery | AAP 0x04, low_battery_threshold | Implemented. Per component, last known levels, local notifications 5–50%. Daemon has no runtime estimate. |
| Model, firmware | BlueZ, AAP 0x1D | Implemented. Firmware hidden if only a long internal string is available. |
| A2DP and HFP | set_audio_profile | Implemented in Linux audio stack. See playback controls below for codec and balance. No AAP EQ. |
| Nod and shake actions | Motion input, application-specific policy | Not implemented by daemon. |
| Pulse | [Heart rate](HEART_RATE.md) | Experimental. Requires paired 0x2027 and an explicit workout request. |

New field encoding, enum boundaries, masks and UTF-8 metadata are covered by
`go test ./internal/airpods/aap`. Firmware echoes and persistence require
device checks. For each reported setting, save its initial value, send a
different valid value, observe the next subscription, reconnect, then
restore and verify the original value.

Sources include [Apple controls](https://support.apple.com/en-ca/guide/airpods/-dev68116dd52/web),
[Apple accessibility settings](https://support.apple.com/en-euro/guide/iphone/iph345efe861/26/ios/26),
[LibrePods control identifiers](https://github.com/librepods-org/librepods/blob/62216190dcccfea976b1014b362d89d24667c5c1/android/core/src/main/kotlin/me/kavishdevar/librepods/core/bluetooth/aacp/types/ControlCommand.kt)
and its [Android device settings](https://github.com/librepods-org/librepods/tree/62216190dcccfea976b1014b362d89d24667c5c1/android/app/src/main/kotlin/me/kavishdevar/librepods/presentation/screens/apple).

## Linux playback controls

Tested with a temporary pactl double and one AirPods Pro 3 pair. Requires PulseAudio
or PipeWire Pulse and [pactl JSON support](https://man.archlinux.org/man/pactl.1.en).
All calls require a paired, connected accessory by Bluetooth `address`.
`get_audio_controls` reads its card and stereo output. `set_audio_codec`
accepts one exact `codec` ID from that card. `set_balance` accepts an integer
`balance` from −100 (left) to +100 (right). The methods return the actual
readback, e.g. `{"codecs":["a2dp-sink","a2dp-sink-aac"],"codec":"a2dp-sink","balance":0}`.
A generic A2DP profile does not identify the negotiated bitstream codec.
The codec string is empty outside A2DP. Balance is omitted when the selected
sink lacks distinct left/right volumes or both levels are zero. Balance
preserves the peak channel volume, channel order and mute state. There is no
fallback to the default output. Tests in `internal/audio/controls_test.go`
exercise unavailable profiles, unrelated devices, reversed channels, mono
and silent outputs. Live checks covered A2DP → HFP → A2DP and a small
balance change. The original stereo volume, centered balance and default
output were verified after restoration. No microphone audio was recorded.
