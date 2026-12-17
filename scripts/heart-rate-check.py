#!/usr/bin/env python3
"""Check one paired Pro 3 over auricled IPC. No file writes or external services."""

import argparse
import json
import os
import socket
import sys
import time


def check(address: str, duration: int, show_bpm: bool) -> None:
    base = os.environ.get("XDG_RUNTIME_DIR") or f"/run/user/{os.getuid()}"
    path = os.path.join(base, "auricle", "ipc.sock")
    with socket.socket(socket.AF_UNIX) as conn:
        conn.settimeout(5)
        conn.connect(path)
        pending = bytearray()

        def message(deadline: float) -> dict | None:
            while b"\n" not in pending:
                remaining = deadline - time.monotonic()
                if remaining <= 0:
                    return None
                conn.settimeout(remaining)
                try:
                    chunk = conn.recv(65536)
                except TimeoutError:
                    return None
                if not chunk:
                    raise RuntimeError("auricled disconnected")
                pending.extend(chunk)
                if len(pending) > 1024 * 1024:
                    raise RuntimeError("unexpected IPC frame size")
            line, _, rest = pending.partition(b"\n")
            pending[:] = rest
            return json.loads(line)

        def command(active: bool) -> None:
            ident = 1 if active else 2
            request = {"id": ident, "method": "set_heart_rate",
                       "params": {"address": address, "enabled": active}}
            conn.settimeout(5)
            conn.sendall(json.dumps(request).encode() + b"\n")
            deadline = time.monotonic() + 7
            while (frame := message(deadline)) is not None:
                if frame.get("id") == ident:
                    if "error" in frame:
                        raise RuntimeError(frame["error"]["message"])
                    if frame["result"].get("enabled") is not active:
                        raise RuntimeError("unexpected sensor command response")
                    return
            raise RuntimeError("sensor command timed out")

        def device(frame: dict) -> dict:
            for dev in frame["data"]["devices"]:
                if dev["address"].upper() == address and dev["paired"] and dev["aap_connected"]:
                    return dev
            raise RuntimeError("selected paired accessory is not connected over AAP")

        initial = message(time.monotonic() + 5)
        if not initial or initial.get("event") != "state":
            raise RuntimeError("missing initial state")
        dev = device(initial)
        if not dev["capabilities"].get("heart_rate"):
            raise RuntimeError("unsupported model or daemon")
        print("Model", dev["model"], "firmware", dev.get("firmware", "unknown"),
              "sensor service", dev.get("heart_rate_service", "not advertised"))
        command(True)
        start = time.monotonic()
        previous = None
        count = 0
        longest_gap = 0
        try:
            while (frame := message(start + duration)) is not None:
                if frame.get("event") == "state" and not device(frame)["heart_rate_enabled"]:
                    raise RuntimeError("workout interrupted")
                if frame.get("event") != "heart_rate":
                    continue
                sample = frame["data"]
                if sample["address"].upper() != address:
                    raise RuntimeError("unexpected measurement source")
                now = time.monotonic()
                count += 1
                if previous is None:
                    print(f"First sample in {now - start:.2f} s")
                else:
                    longest_gap = max(longest_gap, now - previous)
                previous = now
                if show_bpm:
                    print(f"{now - start:6.2f} s  {sample['bpm']} BPM  {sample['quality']}")
        finally:
            command(False)
        if not count:
            raise RuntimeError("no valid measurements received")
        print(f"{count} samples in {duration} s, longest inter-sample gap {longest_gap:.2f} s")


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("address", help="Bluetooth address of your paired AirPods Pro 3")
    parser.add_argument("--seconds", type=int, default=60)
    parser.add_argument("--show-bpm", action="store_true", help="print personal readings to this terminal")
    args = parser.parse_args()
    if not 1 <= args.seconds <= 3600:
        parser.error("--seconds must be between 1 and 3600")
    try:
        check(args.address.upper(), args.seconds, args.show_bpm)
    except (OSError, ValueError, KeyError, RuntimeError) as exc:
        sys.exit(f"Check failed: {exc}")
    except KeyboardInterrupt:
        sys.exit(130)
