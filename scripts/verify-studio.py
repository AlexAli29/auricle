#!/usr/bin/env python3
"""Exercise product motion through the real GPUI simulator and replay subscriber."""
import argparse
import importlib.util
import json
from pathlib import Path
import time

SPEC = importlib.util.spec_from_file_location("verify", Path(__file__).with_name("verify-desktop.py"))
verify = importlib.util.module_from_spec(SPEC)
SPEC.loader.exec_module(verify)
verify.OUT = verify.ROOT / "build/studio/after"
MODELS = json.loads((verify.ROOT / "internal/airpods/models.json").read_text())
FINISHES = {
    "airpods-1": ["A1602", "A1938"], "airpods-2": ["A1602", "A1938"],
    "airpods-3": ["A2897", "A2566"], "pro-1": ["A2190", "A2190-MagSafe"],
    "max-1": ["silver", "space-gray", "sky-blue", "pink", "green"],
    "max-1-usbc": ["midnight", "starlight", "blue", "purple", "orange"],
    "max-2": ["midnight", "starlight", "blue", "purple", "orange"],
}


def replay(path, model):
    """Include resolved sides, contradictory legacy roles, and independent power."""
    events = []
    now = 1
    device = dict(name=model["name"], model_id=model["id"], address="SIM", paired=True,
                  connected=True, aap_connected=True, battery={})

    def event(delay, **values):
        nonlocal now
        device.update(values)
        events.append(json.dumps(dict(time=now, event="state", data=dict(devices=[device]))))
        now += delay

    def power(left, right, case, charging=False):
        return {k: dict(level=n, charging=charging, present=n >= 0)
                for k, n in zip(("left", "right", "case"), (left, right, case))}

    a, b, c = "in_case", "out_of_ear", "in_ear"
    for first, second in (("left", "right"), ("right", "left")):
        device["battery"] = power(88, 92, 64)
        for x, y, lid in [(a, a, "closed"), (a, a, "open"), (b, a, "open"),
                          (c, a, "open"), (c, b, "open"), (c, c, "closed"),
                          (c, c, "open"), (a, c, "open"), (a, a, "open"), (a, a, "closed")]:
            event(590, lid=lid, ear={first: x, second: y})
    for duration, x, y, lid in [(480, a, a, "open"), (134, b, b, "open"),
                                (92, a, b, "open"), (360, b, b, "open"),
                                (108, b, b, "closed"), (400, b, b, "open"),
                                (460, c, a, "closed"), (460, c, a, "open"),
                                (460, a, c, "closed"), (460, a, c, "open")]:
        event(duration, lid=lid, ear={"left": x, "right": y})
    for battery in [power(0, 0, 100, True), power(100, 100, 100), power(9, 8, -1)]:
        event(620, battery=battery, ear={"left": c, "right": c})
    event(600, lid="unknown", ear={"left": "unknown", "right": b})
    event(600, aap_connected=False, connected=False, link="lost")
    event(600, link="reconnecting", connecting=True)
    event(900, connected=True, connecting=False, link="connected", battery={})
    path.write_text("\n".join(events) + "\n")
    return (now + 999) // 1000


def key(name):
    verify.run("wtype", "-s", "60", "-k", name)


def ready(name):
    deadline = time.monotonic() + 6
    while "first_product_ms=" not in (verify.OUT / (name + ".log")).read_text():
        if time.monotonic() >= deadline:
            raise TimeoutError(name)
        time.sleep(.035)
    time.sleep(.33)


def capture(model, args, base):
    ident = model["id"]
    common = ["--model", ident, "--lang", "ru"]
    for finish in FINISHES.get(ident, [""]):
        variant = "-".join(filter(None, [ident, finish]))
        opts = common + ["--studio"] + (["--finish", finish] if finish else [])
        for scale, theme, mode in [(1, "dark", "620x850"), (1.25, "light", "775x1062"),
                                   (2, "dark", "1240x1700")]:
            verify.sway(f"output HEADLESS-1 mode {mode} scale {scale}")
            name = f"turn-{variant}-{scale}"
            with verify.app(name, *opts, "--theme", theme):
                ready(name)
                verify.shot(name, None)
                if scale == 1 and args.video:
                    verify.record("cycle-" + variant, 8)
                if scale == 1 and ident.startswith("max"):
                    key("s")
                    time.sleep(.52)
                    verify.shot("smart-" + variant, None)
        print(variant, flush=True)
    verify.sway("output HEADLESS-1 mode 430x656 scale 1")
    with verify.app("compact-" + ident, *common, "--quick", "--studio", "--theme", "light"):
        ready("compact-" + ident)
        verify.shot("compact-" + ident, None)
    verify.sway("output HEADLESS-1 mode 620x850 scale 1")
    if args.events and model["art"] != "max":
        path = base / f"{ident}.jsonl"
        duration = replay(path, model)
        with verify.app("events-" + ident, "--replay", path, "--lang", "ru", "--theme", "dark"):
            verify.record("events-" + ident, duration)


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--video", action="store_true")
    parser.add_argument("--events", action="store_true")
    parser.add_argument("--models", nargs="+", choices=[m["id"] for m in MODELS])
    args = parser.parse_args()
    verify.OUT.mkdir(exist_ok=True, parents=True)
    with verify.session() as base:
        for model in MODELS:
            if not args.models or model["id"] in args.models:
                capture(model, args, base)
        if (base / "data/auricle").exists():
            raise RuntimeError("Simulator wrote production data")


if __name__ == "__main__":
    main()
