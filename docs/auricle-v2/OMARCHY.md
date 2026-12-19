# Omarchy integration

[User guide](../../integrations/omarchy/README.md) · [IPC](../IPC.md)

## Source and export

Edit `integrations/omarchy/`. The export adds the MIT license and Auricle's original model stills from `ui/auricle_ui/products`. No build or plugin step edits the vendor shell. The plugin has no external symlinks. Export to a new directory each time.

```sh
scripts/export-omarchy.sh build/omarchy/io.github.alexali29.auricle
omarchy plugin validate build/omarchy/io.github.alexali29.auricle
make check-omarchy
```

Use `scripts/omarchy.sh install` from a checkout to reuse the installed user service or build a fresh installation with `make install-v2`. For an existing daemon, `scripts/omarchy.sh plugin` only installs the exported widget. `scripts/omarchy.sh update` replaces an unchanged managed plugin and leaves an adjacent hidden backup. `scripts/omarchy.sh remove` delegates removal to Omarchy. Use the original application installation method to update or remove Auricle itself.

`make site` assembles three additional downloads from the export and the matching release. The plugin-only archive contains no executable Auricle component. Each full archive contains one architecture's Arch package, its digest and the same plugin and installer. The offline installer verifies the package and unpacks the user-local layout via bsdtar. It never invokes a privileged package manager. Runtime dependencies need to be present. Use the official package installation route if you want distribution-managed updates. The eight original download files, ZIP and release checksums are unchanged. Release verification in Pages still checks all eight inputs before packaging.

## Shell contract

Target the [Omarchy 4.6.1 shell](https://github.com/omacom/omarchy/blob/v4.6.1/docs/omarchy-shell.md).
The [stock audio widget](https://github.com/omacom/omarchy/blob/v4.6.1/shell/plugins/panels/audio/Panel.qml)
owns a KeyboardPanel anchored to its button. The Auricle widget follows that pattern with a companion service under the same id. A separate floating panel entry point would not share the bar's anchor. The service owns one newline-delimited socket, reconnect policy, selection and outstanding command across displays. Bluetooth belongs to auricled. A successful write plus a matching report confirms changes. Changing the selected pair discards pending actions. The plugin never resumes a workout or retries a write automatically.

## Reproduce the checks

Use the packaged Omarchy shell, Qt tools, Sway, PipeWire, pw-cli, wtype, foot, nvim, grim, ImageMagick, Python 3.11+, Node and the Wayland development tools. Pointer scenarios use the virtual pointer XML in Cargo's cached wayland-protocols-wlr source after building the desktop. The harness supplies a clean home, runtime, D-Bus and headless output. It runs the installed Quickshell config directly, with an isolated socket fixture, a virtual PipeWire sink and the stock bar. It never restarts the user's shell. Messages about missing Hyprland, UPower or systemd services are expected on this private bus. Plugin binding errors fail the harness.

```sh
make check-omarchy
python3 scripts/verify-omarchy.py --reference
python3 scripts/verify-omarchy.py --exercise
python3 scripts/verify-omarchy.py --media
python3 scripts/verify-omarchy.py --offline --label offline
python3 scripts/verify-omarchy.py --percent --click 925x62
python3 scripts/verify-omarchy.py --theme catppuccin-latte --edge bottom --scale 1.25 --size 1200x900
python3 scripts/verify-omarchy.py --theme vantablack --edge left --scale 1.5 --size 1440x1080
python3 scripts/verify-omarchy.py --edge right --scale 2 --size 1920x1440
python3 scripts/verify-omarchy.py --large --size 360x640 --lang ru
python3 scripts/verify-omarchy.py --reference --benchmark
python3 scripts/verify-omarchy.py --benchmark
scripts/capture-omarchy.sh
make site
python3 scripts/test-prepare-site.py
python3 scripts/verify-omarchy.py --install-test
```

The media and capture scenarios use python-dbus and PyGObject to provide a test MPRIS player on the private bus. Use `--benchmark` with and without `--reference` to compare the shell process in the same environment.

The installation test substitutes only the user systemd manager and uses the actual installer and plugin manager. To test the GPUI transition add `--launch` with the private GLES2 renderer described in [TESTING.md](TESTING.md). Set WLR_RENDER_DRM_DEVICE and VK_DRIVER_FILES for the test GPU. The desktop reads test values through the real Unix socket protocol. The demo script exports full and phone crops of the actual QML in both languages. Inspect images in `build/omarchy-qa/` and compare the audio and Auricle captures. For browser verification serve `site/` on localhost port 4173 and run `node scripts/verify-omarchy-site.cjs` with Playwright available to Node.

Before a hardware compatibility claim, test an actual pair in a disposable Hyprland session. Verify tray preferences and unit startup at login, move the widget between monitors, disable animations, and check focus restoration with GPUI already running. Change the mode from the stem, the application and the widget. Unplug and reconnect, test case sleep and swap pairs mid-command. Verify that only the selected physical sink changes, then exercise playback with a real MPRIS player. Check tracking after calibration. Only test pulse after explicit opt-in on a supported device and confirm that closing the panel ends the private request.

## Marketplace draft

The repository owner can publish the contents of each clean export at the root of a single dedicated Git repository. Keep the same default branch, append each release to its existing history and check that the previous release is an ancestor. Never recreate the history for an update. Once the repository is public, set PLUGIN_REPO_URL to its Git clone URL and use the standard manager.

```sh
omarchy plugin add "$PLUGIN_REPO_URL" --enable
omarchy plugin update io.github.alexali29.auricle
```

Proposed listing **Auricle**, category **Hardware**, tags **bar, media, quickshell**.

> Check each earbud and the case, change listening modes and adjust playback on the Omarchy bar. Uses the per-user Auricle daemon. The main window can stay closed. Available controls depend on the connected AirPods and their firmware. Preview captured in Omarchy 4.6.1 with simulated device readings.

The public repository URL, ownership confirmation, exact commit scan and maintainer review are pending. Recheck ID availability including retired identifiers and use the current [submission form](https://github.com/omacom/omarchy-plugin-marketplace/blob/main/SUBMISSION.md) when authorized. No repository or listing is created by these scripts.
