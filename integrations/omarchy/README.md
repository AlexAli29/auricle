# Auricle for Omarchy

Check AirPods, change listening mode, adjust the selected output and control playback from the built-in bar. The desktop app can stay closed. This is an independent community plugin for Auricle, unaffiliated with Apple and Omarchy.

![Actual Omarchy panel with simulated AirPods data](preview.webp)

## Requirements

- Built-in `omarchy.bar` on Omarchy 4.6.1. Tested with the installed Quickshell 0.3.2.r7 build and Qt 6.12.1. Replacement bars may withhold the shared service.
- [Auricle 2.2](https://github.com/AlexAli29/auricle/releases/tag/v2.2.2) user service `auricled` and a paired device. Basic controls work with auricled 2.1 and later in the 2.x series. Guided calibration and automatic output selection require auricled 2.2.2 or later. The full Arch package supplies the daemon. AppImage alone contains only the GUI. GPUI and the automation agent are optional for the panel.
- For the full bundle use an Omarchy desktop with BlueZ, PipeWire, a systemd user session, Vulkan drivers, libxkbcommon-x11, libxcb, Python, GTK 4 and libadwaita. Use PipeWire Pulse and pactl for profiles. Spatial audio also needs the Auricle renderer prerequisites. MPRIS controls appear for a controllable local player.
- MIT, including Auricle's original product images. The exported plugin contains no service binary, installer hook or copy of the desktop application.

## Install

For the combined installation, download the matching full bundle in the Omarchy section of the [Auricle site](https://alexali29.github.io/auricle/), extract it and run `./install.sh install` in the extracted directory. For an existing service use the small plugin bundle and `./install.sh plugin`. These commands apply to bundles built from this version of the site. For a local source checkout use `scripts/omarchy.sh install` or `scripts/omarchy.sh plugin` from the repository root.

The full installer installs missing Auricle components into `~/.local` on a clean system, enables the user services and adds the widget. It reuses an installed daemon. A new settings file starts with the legacy tray disabled. Existing settings are preserved. To hide an existing duplicate tray icon, disable the tray in Auricle preferences and restart auricled after any workout ends. Include `~/.local/bin` in your session PATH for local installs.

With an unpacked standalone export, first validate the directory from its parent. Copy it only when the target is absent.

```sh
id=io.github.alexali29.auricle
omarchy plugin validate "./$id" &&
mkdir -p "$HOME/.config/omarchy/plugins" &&
test ! -e "$HOME/.config/omarchy/plugins/$id" &&
cp -RT "./$id" "$HOME/.config/omarchy/plugins/$id" &&
omarchy-shell shell rescanPlugins
omarchy plugin enable "$id"
```

The widget defaults to the right section. Drag to move it. The optional percentage is the lowest live reading among buds outside the case, excluding the case. An incomplete pair shows a dash. Vertical bars always use the icon.

```sh
omarchy bar set io.github.alexali29.auricle showPercentage true --json
```

Click the icon to open or close. Arrows move focus, Enter or Space activates a control, Tab switches panels, Escape closes. The arrow in the header focuses the main Auricle window or launches it with the selected address. An existing window retains its selection.

A tilde marks a last reading. An empty reading uses a dash. The hourglass means the change is waiting for confirmation. Only options reported by the current model and session are offered. Off appears among the listening modes only when the accessory explicitly allows it. Adaptive strength appears in Adaptive mode. More controls includes microphone, ear detection, call/music profiles and saved desktop profiles. Open Auricle to edit profiles.

Volume targets a unique Bluetooth PipeWire output whose name matches the selected address. Playback acts on the active MPRIS player. Spatial audio creates a shared virtual output. If AirPods are the current output, choosing Fixed or Head tracked selects Auricle Spatial Audio automatically when pactl is available. Otherwise use Super+Ctrl+A to select it. For tracking, face the screen, press Calibrate, turn left about 45°, pause and face forward again. Experimental live pulse requires an explicit action on a reporting device. Leaving the panel stops its private request. No measurements are saved.

## Update and remove

For a bundled install, extract the new download in a fresh folder and run `./install.sh update`. From a source checkout run `scripts/omarchy.sh update`. Both update just the plugin, keep its placement and refuse locally edited files. Update Auricle independently through its original installation method. For a manually copied folder, use the removal command first and copy the new export.

```sh
omarchy plugin disable io.github.alexali29.auricle
omarchy plugin enable io.github.alexali29.auricle
omarchy plugin remove io.github.alexali29.auricle
```

Removal leaves Auricle, its services, data and settings intact. The Omarchy manager backs up manually installed folders. You can enable the original tray again in Auricle preferences.

## Troubleshooting

Use `systemctl --user status auricled.service`, `auricled --diagnose` and `omarchy plugin list`. For a stopped installed service use `systemctl --user enable --now auricled.service`. Check the system Bluetooth panel for pairing, power or connection issues. Limited data means the accessory channel has not produced a report. Released 2.1.0 lacks the optional adapter power field. A model with no noise control still shows batteries.

The plugin runs inside the shell with your user permissions. It connects to the local user socket, reads saved profile choices when expanded, uses local PipeWire and MPRIS services and opens the download page only on request. All device labels are plain text. The preview uses a private test socket, a virtual sink and an editor containing sample code.
