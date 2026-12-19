#!/usr/bin/env python3
"""Photograph real Omarchy widgets on a private Wayland display using fixture IPC."""
import argparse
import base64
import copy
import json
import os
from pathlib import Path
import shutil
import socket
import subprocess
import sys
import tempfile
import time
import tomllib

ROOT = Path(__file__).resolve().parents[1]
OM = Path("/usr/share/omarchy")
ID = "io.github.alexali29.auricle"
OUT = ROOT / "build/omarchy-qa"


def run(*args):
    return subprocess.check_output(args, timeout=12, text=True).strip()


def wait_for(test):
    for _ in range(150):
        if test():
            return
        time.sleep(.06)
    raise TimeoutError(test)


def theme(name):
    current = Path.home() / ".local/state/omarchy/current"
    src = current / "next-theme"
    src.mkdir(parents=True, exist_ok=True)
    shutil.copy(OM / "themes" / name / "colors.toml", src)
    run("omarchy-theme-set-templates")
    dest = current / "theme"
    shutil.copytree(src, dest, dirs_exist_ok=True)
    src.rename(current / ("generated-" + name))
    (current / "theme.name").write_text(name)
    return dest


def editor(palette):
    colors = tomllib.loads((palette / "colors.toml").read_text())
    config = Path.home() / "foot.ini"
    config.write_text("[main]\nfont=monospace:size=10\npad=12x18\n[colors-dark]\n" +
                      "\n".join(f"{key}={colors[key][1:]}" for key in ("background", "foreground")))
    sample = Path.home() / "mix.go"
    sample.write_text("""package audio

import "math"

// Fade between two tracks.
func blend(a, b []float64) {
    for i := range a {
        t := float64(i) / float64(len(a))
        gain := math.Sin(t * math.Pi / 2)
        a[i] += (b[i] - a[i]) * gain
    }
}

type Track struct {
    Title   string
    Samples []float64
}
""")
    style = ["set number noruler noshowmode laststatus=0 termguicolors",
             "syntax enable", "hi Normal guibg=NONE guifg=" + colors["foreground"]]
    for group, key in [("LineNr", "dark_foreground"), ("Comment", "blue"), ("Type", "cyan"),
                       ("Function", "green"), ("Constant", "orange"), ("Statement", "magenta")]:
        style.append(f"hi {group} guifg={colors[key]}")
    return ["foot", "-c", config, "nvim", "--clean", "-n", "-c", " | ".join(style), sample]


def main(args):
    home = Path.home()
    runtime = Path(os.environ["XDG_RUNTIME_DIR"])
    if home != runtime.parent or not home.name.startswith("auricle-qs-") or os.getenv("WAYLAND_DISPLAY"):
        raise RuntimeError("refusing to use a live desktop")
    os.environ["DBUS_SYSTEM_BUS_ADDRESS"] = os.environ["DBUS_SESSION_BUS_ADDRESS"]
    config = home / ".config/omarchy"
    config.mkdir(parents=True)
    (config / "language").write_text(args.lang + "\n")
    palette = theme(args.theme)
    if args.large:
        (config / "shell.toml").write_text("[font]\nbase-size = 16\n")
    plugins = config / "plugins"
    plugins.mkdir()
    if not args.reference and not args.install_test:
        run(ROOT / "scripts/export-omarchy.sh", plugins / ID)
    # Keep all session services off, including lock, power, polkit and idle.
    disabled = [m["id"] for f in (OM / "shell/plugins").rglob("manifest.json")
                if "service" in (m := json.loads(f.read_text()))["kinds"]]
    right = ["omarchy.bluetooth", "omarchy.audio", "omarchy.power"]
    if not args.reference and not args.install_test:
        right.insert(1, ID)
    layout = {"left": [{"id": "omarchy.menu"}, {"id": "omarchy.clock", "format": "dddd"}], "center": [],
              "right": [{"id": i} for i in right], "centerEnd": [], "centerBegin": []}
    (config / "shell.json").write_text(json.dumps(dict(
        version=1, disabledPlugins=disabled, plugins=[],
        bar=dict(position=args.edge, background="opaque", layout=layout))))
    conf = home / "sway.conf"
    conf.write_text(f"xwayland disable\ndefault_border none\noutput * mode {args.size} scale {args.scale}\n")
    children = []

    def start(name, argv):
        with (OUT / (name + ".log")).open("w") as log:
            proc = subprocess.Popen(argv, stdout=log, stderr=log, cwd=home)
        children.append(proc)
        return proc

    try:
        start("sway", ["sway", "-c", conf])
        wait_for(lambda: list(runtime.glob("sway-ipc*.sock")) and
                 any(p.is_socket() for p in runtime.glob("wayland-*")))
        os.environ.update(SWAYSOCK=str(next(runtime.glob("sway-ipc*.sock"))),
                          WAYLAND_DISPLAY=next(p.name for p in runtime.glob("wayland-*") if p.is_socket()))
        outputs = json.loads(run("swaymsg", "-t", "get_outputs", "-r"))
        if [o["name"] for o in outputs] != ["HEADLESS-1"]:
            raise RuntimeError("unexpected display")
        if args.click or args.demo or args.exercise or args.launch or args.media:
            xml = os.environ["POINTER_XML"]
            run("wayland-scanner", "client-header", xml, home / "pointer.h")
            run("wayland-scanner", "private-code", xml, home / "pointer.c")
            run("cc", "-I", home, ROOT / "scripts/omarchy-pointer.c", home / "pointer.c",
                "-o", home / "pointer", "-lwayland-client")
            start("pointer", [home / "pointer"])
        start("pipewire", ["pipewire"])
        wait_for(lambda: (runtime / "pipewire-0").is_socket())
        run("pw-cli", "create-node", "adapter",
            "{ factory.name=support.null-audio-sink node.name=bluez_output.02_00_00_00_00_01.1 "
            "node.description=\"AirPods Pro 3\" media.class=Audio/Sink "
            "audio.position=[ FL FR ] object.linger=true }")
        run("pw-cli", "set-param", "bluez_output.02_00_00_00_00_01.1", "Props",
            "{ volume: 0.373, channelVolumes: [ 0.373, 0.373 ] }")
        start("editor", editor(palette))
        if not args.reference and not args.offline:
            start("fixture", [sys.executable, ROOT / "scripts/omarchy-fixture.py"])
        if args.media:
            start("player", [sys.executable, ROOT / "scripts/omarchy-fixture.py", "--player"])
        shell = start("shell", ["qs", "-n", "-p", OM / "shell"])
        wait_for(lambda: list(runtime.glob("omarchy-shell-*.sock")) or shell.poll() is not None)
        time.sleep(1)
        assert shell.poll() is None, "inspect shell.log"

        def shot(title):
            time.sleep(.55)
            path = OUT / f"{title}.png"
            run("grim", "-o", "HEADLESS-1", path)
            # The upper-right of the test editor is a flat background.
            # Check that a single press opened the adjacent Audio panel.
            if args.exercise and title in ("neighbor","outside","second-click","escape"):
                deviation = float(run("magick", path, "-crop", "340x90+590+40", "+repage",
                                      "-format", "%[fx:standard_deviation]", "info:"))
                assert (deviation > .02) == (title == "neighbor"), title
            print(path, flush=True)

        def ipc(*cmd):
            return run("omarchy-shell", *cmd)

        def wait_widget():
            wait_for(lambda: subprocess.run(["omarchy-shell", ID, "close"], capture_output=True,
                                            timeout=5).returncode == 0)
            time.sleep(.35)

        if not args.reference and not args.install_test:
            wait_widget()

        def click(x, y):
            run("swaymsg", f"seat seat0 cursor set {x} {y}")
            time.sleep(.1)
            run("swaymsg", "seat seat0 cursor press button1")
            time.sleep(.08)
            run("swaymsg", "seat seat0 cursor release button1")
            run("swaymsg", "seat seat0 cursor set 4 400")

        def fixture(**change):
            with socket.socket(socket.AF_UNIX) as sock:
                sock.settimeout(2)
                sock.connect(str(runtime / "fixture.sock"))
                sock.sendall(json.dumps(change).encode() + b"\n")
                return json.loads(sock.makefile().readline())

        if args.benchmark:
            def sample():
                stat = Path(f"/proc/{shell.pid}/stat").read_text().split()
                return dict(cpu_ticks=int(stat[13]) + int(stat[14]), rss_kib=int(stat[23]) * 4,
                            fds=len(list(Path(f"/proc/{shell.pid}/fd").iterdir())))

            def report(label):
                before = sample()
                time.sleep(3)
                now = sample()
                now["cpu_ticks"] -= before["cpu_ticks"]
                print(label, now)

            print("ticks per second", os.sysconf("SC_CLK_TCK"))
            report("baseline" if args.reference else "idle")
            if not args.reference:
                ipc(ID, "open")
                time.sleep(.5)
                report("open")
                for i in range(20):
                    ipc(ID, "close")
                    time.sleep(.2)
                    ipc(ID, "open")
                    time.sleep(.23)
                report("after 20 cycles")
                assert fixture()["connections"] == 1
                state = fixture()["state"]
                d = state["devices"][0]
                for i in range(250):
                    d["battery"]["left"]["level"] = 50 + i % 50
                    fixture(**state)
                    time.sleep(.01)
                assert fixture()["connections"] == 1
                ipc(ID, "close")
                time.sleep(.5)
                report("after 250 updates")
        elif args.exercise:
            assert fixture()["connections"] == 1
            click(911, 13)
            shot("test-open")
            click(845, 309)
            click(845, 309)
            time.sleep(.4)
            assert fixture()["state"]["devices"][0]["noise_mode"] == "transparency"
            assert (OUT / "fixture.log").read_text().count("set_noise_mode") == 1
            click(695, 385)
            time.sleep(.35)
            assert fixture()["state"]["devices"][0]["settings"]["conversation_awareness"] == "off"
            click(767, 451)
            time.sleep(.35)
            assert fixture()["state"]["spatial"]["mode"] == "fixed"
            click(700, 232)
            shot("volume")
            run("wtype", "-s", "120", "-k", "Escape")
            shot("escape")
            fixture(reset=True)
            ipc(ID, "open")
            shot("ready")
            # The last row is one full-width Adaptive button until Off is allowed.
            click(845, 343)
            time.sleep(.4)
            d = fixture()["state"]["devices"][0]
            assert d["noise_mode"] == "adaptive"
            d["settings"]["allow_off"] = "on"
            fixture(devices=[d])
            shot("off-allowed")
            click(845, 343)
            time.sleep(.4)
            assert fixture()["state"]["devices"][0]["noise_mode"] == "off"
            fixture(reset=True)
            time.sleep(.4)
            fixture(fault="reject")
            click(845, 305)
            shot("rejected")
            fixture(fault="restart")
            time.sleep(1.1)
            assert fixture()["connections"] == 1
            shot("recovered")
            fixture(fault="silent")
            click(845, 305)
            shot("pending")
            time.sleep(3)
            shot("timeout")
            # The error must leave the original button at the same coordinates.
            fixture(fault="")
            click(845, 305)
            time.sleep(.4)
            assert fixture()["state"]["devices"][0]["noise_mode"] == "transparency"
            fixture(reset=True)
            fixture(fault="restart")
            time.sleep(1.2)
            d = fixture()["state"]["devices"][0]
            extra = dict(copy.deepcopy(d), name="AirPods 3", address="02:00:00:00:00:02", model_id="airpods-3",
                         capabilities={}, settings={}, levels={}, noise_mode="unknown")
            fixture(devices=[d, extra], fault="late")
            shot("multiple")
            click(844, 377)
            click(730, 149)
            time.sleep(1.4)
            devices = fixture()["state"]["devices"]
            assert devices[0]["noise_mode"] == "transparency" and devices[1]["noise_mode"] == "unknown"
            shot("switched")
            d["name"] = "<b>🎧 & Ω</b>" * 12
            d["ear"] = dict(primary="in_ear", secondary="in_case")
            d["battery"]["left"]["level"] = 0
            d["battery"]["right"].update(charging=True, level=100)
            d["battery"]["case"].update(present=False, charging=True)
            fixture(devices=[d])
            shot("partial")
            d["ear"].update(left="in_ear", right="in_case")
            fixture(devices=[d])
            shot("stowed")
            fixture(devices=[dict(extra, model_id="max-1", model_kind="airpods_max", name="AirPods Max")])
            shot("max")
            fixture(devices=[], bluetooth_powered=False)
            shot("no-bt")
            fixture(reset=True, devices=[])
            shot("empty")
            fixture(reset=True, daemon_version="0.1.0")
            shot("old")
            fixture(reset=True)
            ipc(ID, "close")
            time.sleep(.4)
            click(911, 12)
            time.sleep(.4)
            click(938, 12)
            shot("neighbor")
            click(340, 420)
            shot("outside")
            click(911, 12)
            time.sleep(.4)
            click(911, 12)
            shot("second-click")
            ipc(ID, "open")
            time.sleep(.4)
            run("omarchy", "bar", "move", ID, "--section", "left")
            time.sleep(.5)
            ipc(ID, "open")
            shot("moved")
            run("omarchy", "bar", "move", ID, "--before", "omarchy.audio")
            time.sleep(.6)
            run("swaymsg", "create_output")
            time.sleep(1)
            assert fixture()["connections"] == 1
            ipc(ID, "open")
            time.sleep(.45)
            next_theme = theme("catppuccin-latte")
            ipc("shell", "applyTheme", *(base64.b64encode((next_theme / f).read_bytes()).decode()
                                         for f in ["colors.toml", "shell.toml"]))
            shot("live-theme")
            assert float(run("magick", OUT / "live-theme.png", "-format", "%[fx:p{588,80}.r]", "info:")) > .8
            ipc("shell", "reloadPlugins")
            time.sleep(1)
            assert fixture()["connections"] == 1
            print("Interactive checks passed")
        elif args.install_test:
            # A desktop session manager cannot run in this private bus. Record
            # unit requests, but use the real package, installer and shell.
            stub = home / "fake-systemd"
            stub.mkdir()
            ctl = stub / "systemctl"
            ctl.write_text('#!/bin/sh\necho "$@" >> "$HOME/units.log"\n[ "$2" != cat ]\n')
            ctl.chmod(0o755)
            os.environ["PATH"] = str(stub) + ":" + os.environ["PATH"]
            bundle = "auricle-omarchy-" + os.uname().machine
            run("tar", "-xzf", ROOT / "site/downloads" / (bundle + ".tar.gz"), "-C", home)
            install = home / bundle / "install.sh"
            print(run(install, "install"))
            wait_for(lambda: ID in (config / "shell.json").read_text())
            wait_widget()
            app = home / ".local/bin/auricle-desktop"
            assert json.loads(run(app, "--call", "get_state"))["devices"][0]["connected"]
            assert "enable --now auricled.service auricle-agent.service" in (home / "units.log").read_text()
            assert "%h/.local/bin/" in (home / ".local/share/systemd/user/auricled.service").read_text()
            ipc(ID, "open")
            shot("install")
            if args.launch:
                click(930, 63)
                wait_for(lambda: "dev.auricle.Desktop" in run("swaymsg", "-rt", "get_tree"))
                ipc(ID, "close")
                shot("desktop")
                run("swaymsg", '[app_id="^dev.auricle.Desktop$"] kill')
            ipc(ID, "close")
            print(run(install, "install"))
            print(run(install, "plugin"))
            assert (config / "shell.json").read_text().count(ID) == 1
            original = json.loads((config / "shell.json").read_text())["bar"]
            (install.parent / ID / "README.md").write_text("Updated fixture")
            print(run(install, "update"))
            assert (plugins / ID / "README.md").read_text() == "Updated fixture"
            time.sleep(.8)
            assert json.loads((config / "shell.json").read_text())["bar"] == original
            print(run("omarchy", "plugin", "disable", ID))
            wait_for(lambda: ID not in (config / "shell.json").read_text())
            wait_for(lambda: fixture()["connections"] == 0)
            print(run("omarchy", "plugin", "enable", ID))
            wait_for(lambda: ID in (config / "shell.json").read_text())
            print(run("omarchy", "plugin", "remove", ID, "--yes"))
            wait_for(lambda: not (plugins / ID).exists())
            assert app.exists() and (home / ".local/share/auricle/desktop/preferences.json").exists()
            print(run(install, "plugin"))
            wait_widget()
            actual = json.loads((config / "shell.json").read_text())["bar"]["layout"]
            assert actual["left"] == layout["left"]
            assert [i["id"] for i in actual["right"]] == right + [ID]
            ipc(ID, "open")
            shot("reinstall")
        elif args.demo:
            title = args.lang + "-" + args.theme
            shot(title + "-bar")
            click(751, 12)
            shot(title + "-anc")
            click(692, 332)
            shot(title + "-transparency")
            if "set_noise_mode" not in (OUT / "fixture.log").read_text():
                raise AssertionError("mode switch did not reach the fixture")
            ipc(ID, "close")
            time.sleep(.35)
            ipc("omarchy.audio", "open")
            shot(title + "-audio")
        elif args.media:
            ipc(ID, "open")
            shot("media")
            for x in (869,898,927):
                click(x, 259)
            time.sleep(.3)
            assert (OUT / "player.log").read_text().splitlines() == ["Previous", "Pause", "Next"]
        elif args.reference:
            for name in ("audio", "bluetooth", "power"):
                ipc("omarchy." + name, "open")
                shot(name)
                ipc("omarchy." + name, "close")
        else:
            if args.percent:
                run("omarchy", "bar", "set", ID, "showPercentage", "true", "--json")
                time.sleep(.6)
            shot("bar")
            ipc(ID, "open")
            shot(args.label)
            if args.click:
                for i, pair in enumerate(args.click.split(",")):
                    click(*map(int, pair.split("x")))
                    shot("click" + str(i))
            if args.key:
                for i, key in enumerate(args.key.split(",")):
                    run("wtype", "-s", "100", "-k", key)
                    shot("key" + str(i))
            time.sleep(args.hold)
    finally:
        for proc in reversed(children):
            if proc.poll() is None:
                proc.terminate()
            try:
                proc.wait(timeout=3)
            except subprocess.TimeoutExpired:
                proc.kill()
                proc.wait()
        log = (OUT / "shell.log").read_text()
        errors = [line for line in log.splitlines() if ID + "/" in line or "Binding loop" in line]
        if errors:
            raise AssertionError("\n".join(errors[:8]))


if __name__ == "__main__":
    OUT.mkdir(parents=True, exist_ok=True)
    if "--private-session" not in sys.argv:
        with tempfile.TemporaryDirectory(prefix="auricle-qs-") as folder:
            home = Path(folder)
            (home / "run").mkdir(mode=0o700)
            env = dict(HOME=folder, PATH="/usr/share/omarchy/bin:/usr/bin", LANG="en_US.UTF-8",
                       XDG_RUNTIME_DIR=str(home / "run"), XDG_CONFIG_HOME=folder + "/.config",
                       XDG_STATE_HOME=folder + "/.local/state", OMARCHY_PATH=str(OM),
                       WLR_BACKENDS="headless", WLR_RENDERER="pixman", WLR_LIBINPUT_NO_DEVICES="1",
                       QT_QUICK_BACKEND="software", QS_DISABLE_CRASH_HANDLER="1", QS_NO_RELOAD_POPUP="1")
            if "--launch" in sys.argv:
                env["WLR_RENDERER"] = "gles2"
                for key in ["WLR_RENDER_DRM_DEVICE", "VK_DRIVER_FILES"]:
                    if key in os.environ:
                        env[key] = os.environ[key]
            files = sorted(Path.home().glob(".cargo/registry/src/*/wayland-protocols-wlr-*/wlr-protocols/unstable/wlr-virtual-pointer-unstable-v1.xml"))
            if files:
                env["POINTER_XML"] = str(files[-1])
            sys.exit(subprocess.call(["dbus-run-session", "--", sys.executable, __file__,
                                      "--private-session", *sys.argv[1:]], env=env))
    parser = argparse.ArgumentParser()
    parser.add_argument("--private-session", action="store_true", help=argparse.SUPPRESS)
    parser.add_argument("--reference", action="store_true")
    parser.add_argument("--install-test", action="store_true")
    parser.add_argument("--launch", action="store_true")
    parser.add_argument("--offline", action="store_true")
    parser.add_argument("--media", action="store_true")
    parser.add_argument("--percent", action="store_true")
    parser.add_argument("--exercise", action="store_true")
    parser.add_argument("--benchmark", action="store_true")
    parser.add_argument("--label", default="auricle")
    parser.add_argument("--large", action="store_true")
    parser.add_argument("--demo", action="store_true")
    parser.add_argument("--lang", choices=("ru", "en"), default="en")
    parser.add_argument("--edge", choices=("top", "bottom", "left", "right"), default="top")
    parser.add_argument("--scale", default="1")
    parser.add_argument("--size", default="960x720")
    parser.add_argument("--theme", default="tokyo-night")
    parser.add_argument("--hold", type=float, default=0)
    parser.add_argument("--click")
    parser.add_argument("--key")
    opts = parser.parse_args()
    if opts.demo:
        opts.size, opts.scale, opts.media = "1600x1260", "2", True
    main(opts)
