#!/usr/bin/env python3
"""Development fake of the auricled IPC daemon (stdlib only).

Serves the newline-delimited JSON protocol from docs/IPC.md on
$AURICLE_SOCKET (default $XDG_RUNTIME_DIR/auricle/ipc.sock), pushes an
initial ``state`` event to every client, and simulates a living device:
battery drift every few seconds and occasional wear-state changes.

Scenarios (--scenario):
  normal        one AirPods Pro 2, connected, full data (default)
  disconnected  device paired but not connected
  empty         no devices at all
  no-aap        connected, but the AAP control channel is down
"""

from __future__ import annotations

import argparse
import copy
import json
import logging
import os
import random
import socket
import threading
import time

log = logging.getLogger("dev-fake-daemon")

VERSION = "0.1.0"
NOISE_MODES = ("off", "anc", "transparency", "adaptive")
EAR_STATES = ("in_ear", "out_of_ear", "in_case")

DEFAULT_SETTINGS = {
    "auto_pause": True,
    "auto_resume": True,
    "pause_on_single_ear": True,
    "notify_connect": True,
    "notify_low_battery": True,
    "low_battery_threshold": 20,
    "tray_enabled": True,
}

BASE_DEVICE = {
    "address": "F4:33:B7:2C:CE:20",
    "name": "Alex's AirPods Pro",
    "model": "AirPods Pro 2",
    "model_id": "pro-2",
    "model_kind": "airpods_pro",
    "paired": True,
    "connected": True,
    "connecting": False,
    "aap_connected": True,
    "battery": {
        "left": {"level": 87, "charging": False, "present": True},
        "right": {"level": 85, "charging": False, "present": True},
        "case": {"level": 60, "charging": True, "present": True},
    },
    "ear": {"primary": "in_ear", "secondary": "in_ear"},
    "noise_mode": "anc",
    "capabilities": {
        "noise_control": True,
        "adaptive_mode": True,
        "ear_detection": True,
        "conversation_awareness": True,
    },
    "audio_profile": "a2dp",
}


def socket_path() -> str:
    override = os.environ.get("AURICLE_SOCKET")
    if override:
        return override
    runtime = os.environ.get("XDG_RUNTIME_DIR") or f"/run/user/{os.getuid()}"
    return os.path.join(runtime, "auricle", "ipc.sock")


def make_devices(scenario: str) -> list[dict]:
    device = copy.deepcopy(BASE_DEVICE)
    match scenario:
        case "empty":
            return []
        case "disconnected":
            device["connected"] = False
            device["aap_connected"] = False
            for component in device["battery"].values():
                component["present"] = False
                component["level"] = -1
            device["ear"] = {"primary": "unknown", "secondary": "unknown"}
            device["noise_mode"] = "unknown"
        case "no-aap":
            device["aap_connected"] = False
            for component in device["battery"].values():
                component["present"] = False
                component["level"] = -1
                component["charging"] = False
            device["ear"] = {"primary": "unknown", "secondary": "unknown"}
            device["noise_mode"] = "unknown"
    return [device]


class FakeDaemon:
    """Threaded fake IPC server with a shared, lock-guarded state."""

    def __init__(self, path: str, scenario: str, interval: float) -> None:
        self._path = path
        self._interval = interval
        self._lock = threading.Lock()
        self._clients: list[socket.socket] = []
        self._clients_lock = threading.Lock()
        self._devices = make_devices(scenario)
        self._settings = dict(DEFAULT_SETTINGS)
        self._server: socket.socket | None = None

    # -- lifecycle ---------------------------------------------------------

    def run(self) -> None:
        directory = os.path.dirname(self._path)
        os.makedirs(directory, mode=0o700, exist_ok=True)
        if os.path.exists(self._path):
            os.unlink(self._path)
        server = socket.socket(socket.AF_UNIX, socket.SOCK_STREAM)
        server.bind(self._path)
        os.chmod(self._path, 0o600)
        server.listen(8)
        self._server = server
        threading.Thread(target=self._simulate, daemon=True).start()
        log.info("listening on %s", self._path)
        try:
            while True:
                conn, _addr = server.accept()
                threading.Thread(target=self._serve_client, args=(conn,),
                                 daemon=True).start()
        except (KeyboardInterrupt, OSError):
            pass
        finally:
            server.close()
            if os.path.exists(self._path):
                os.unlink(self._path)

    # -- client handling ----------------------------------------------------

    def _serve_client(self, conn: socket.socket) -> None:
        with self._clients_lock:
            self._clients.append(conn)
        try:
            self._send(conn, {"event": "state", "data": self._state()})
            buffer = b""
            while True:
                chunk = conn.recv(4096)
                if not chunk:
                    break
                buffer += chunk
                while b"\n" in buffer:
                    line, buffer = buffer.split(b"\n", 1)
                    if line.strip():
                        self._handle(conn, line)
        except OSError:
            pass
        finally:
            with self._clients_lock:
                if conn in self._clients:
                    self._clients.remove(conn)
            conn.close()

    def _send(self, conn: socket.socket, message: dict) -> None:
        conn.sendall(json.dumps(message).encode() + b"\n")

    def _broadcast_state(self) -> None:
        message = {"event": "state", "data": self._state()}
        with self._clients_lock:
            clients = list(self._clients)
        for conn in clients:
            try:
                self._send(conn, message)
            except OSError:
                with self._clients_lock:
                    if conn in self._clients:
                        self._clients.remove(conn)

    def _state(self) -> dict:
        with self._lock:
            return {"daemon_version": VERSION,
                    "devices": copy.deepcopy(self._devices)}

    # -- request dispatch ----------------------------------------------------

    def _handle(self, conn: socket.socket, raw: bytes) -> None:
        try:
            request = json.loads(raw)
        except ValueError:
            return
        msg_id = request.get("id")
        method = request.get("method")
        params = request.get("params") or {}

        def reply(result: dict | None = None, error: dict | None = None) -> None:
            message: dict = {"id": msg_id}
            if error is not None:
                message["error"] = error
            else:
                message["result"] = result if result is not None else {}
            try:
                self._send(conn, message)
            except OSError:
                pass

        def err(code: str, text: str) -> None:
            reply(error={"code": code, "message": text})

        match method:
            case "ping":
                reply({"version": VERSION})
            case "get_state":
                reply(self._state())
            case "get_settings":
                with self._lock:
                    reply(dict(self._settings))
            case "set_settings":
                unknown = set(params) - set(DEFAULT_SETTINGS)
                if unknown:
                    err("bad_request",
                        f"unknown settings: {', '.join(sorted(unknown))}")
                    return
                with self._lock:
                    self._settings.update(params)
                    reply(dict(self._settings))
            case "set_noise_mode":
                self._set_noise_mode(params, reply, err)
            case "connect_device":
                self._connect_device(params, reply, err)
            case "disconnect_device":
                self._disconnect_device(params, reply, err)
            case "set_audio_profile":
                self._set_audio_profile(params, reply, err)
            case "rename_device":
                self._rename_device(params, reply, err)
            case "get_diagnostics":
                time.sleep(0.3)  # checks "take ~1 s"
                reply({"checks": self._diagnostics()})
            case _:
                err("unknown_method", f"unknown method {method!r}")

    def _find(self, address: str | None) -> dict | None:
        for device in self._devices:
            if device["address"] == address:
                return device
        return None

    def _set_noise_mode(self, params, reply, err) -> None:
        mode = params.get("mode")
        if mode not in NOISE_MODES:
            err("bad_request", f"invalid noise mode {mode!r}")
            return
        with self._lock:
            device = self._find(params.get("address"))
            if device is None:
                err("device_not_found", "no such device")
                return
            if not device["connected"]:
                err("device_not_connected", "device is not connected")
                return
            if mode == "adaptive" and not device["capabilities"]["adaptive_mode"]:
                err("not_supported", "adaptive mode is not supported")
                return
            device["noise_mode"] = mode
        reply()
        self._broadcast_state()

    def _connect_device(self, params, reply, err) -> None:
        with self._lock:
            device = self._find(params.get("address"))
            if device is None:
                err("device_not_found", "no such device")
                return
            device["connecting"] = True
        reply()
        self._broadcast_state()

        def finish() -> None:
            time.sleep(1.5)
            with self._lock:
                device.update(connecting=False, connected=True,
                              aap_connected=True, noise_mode="anc")
                for name, level in (("left", 87), ("right", 85), ("case", 60)):
                    device["battery"][name].update(level=level, present=True)
                device["ear"] = {"primary": "in_ear", "secondary": "in_ear"}
            self._broadcast_state()

        threading.Thread(target=finish, daemon=True).start()

    def _disconnect_device(self, params, reply, err) -> None:
        with self._lock:
            device = self._find(params.get("address"))
            if device is None:
                err("device_not_found", "no such device")
                return
            device.update(connected=False, connecting=False,
                          aap_connected=False, noise_mode="unknown")
            for component in device["battery"].values():
                component.update(level=-1, present=False, charging=False)
            device["ear"] = {"primary": "unknown", "secondary": "unknown"}
        reply()
        self._broadcast_state()

    def _set_audio_profile(self, params, reply, err) -> None:
        profile = params.get("profile")
        if profile not in ("a2dp", "hfp"):
            err("bad_request", f"invalid profile {profile!r}")
            return
        with self._lock:
            device = self._find(params.get("address"))
            if device is None:
                err("device_not_found", "no such device")
                return
            if not device["connected"]:
                err("device_not_connected", "device is not connected")
                return
            device["audio_profile"] = profile
        reply()
        self._broadcast_state()

    def _rename_device(self, params, reply, err) -> None:
        name = params.get("name")
        if not name or not isinstance(name, str):
            err("bad_request", "invalid name")
            return
        with self._lock:
            device = self._find(params.get("address"))
            if device is None:
                err("device_not_found", "no such device")
                return
            device["name"] = name
        reply()
        self._broadcast_state()

    def _diagnostics(self) -> list[dict]:
        with self._lock:
            any_aap_down = any(d["connected"] and not d["aap_connected"]
                               for d in self._devices)
            n = len(self._devices)
        checks = [
            {"id": "bluez", "title": "BlueZ daemon", "status": "ok",
             "detail": "BlueZ 5.72 on org.bluez"},
            {"id": "adapter", "title": "Bluetooth adapter", "status": "ok",
             "detail": "hci0 powered, discoverable off"},
            {"id": "socket", "title": "IPC socket", "status": "ok",
             "detail": self._path},
            {"id": "devices", "title": "AirPods devices",
             "status": "ok" if n else "warn",
             "detail": f"{n} device(s) known" if n else "no paired AirPods"},
            {"id": "aap", "title": "AAP control channel",
             "status": "warn" if any_aap_down else "ok",
             "detail": ("l2cap PSM 0x1001 refused; battery data unavailable"
                        if any_aap_down else "control channel established")},
            {"id": "fake", "title": "Fake daemon", "status": "warn",
             "detail": "this is dev-fake-daemon.py, not the real auricled"},
        ]
        return checks

    # -- simulation ----------------------------------------------------------

    def _simulate(self) -> None:
        while True:
            time.sleep(self._interval)
            changed = False
            with self._lock:
                for device in self._devices:
                    if not (device["connected"] and device["aap_connected"]):
                        continue
                    for component in device["battery"].values():
                        if not component["present"] or component["level"] < 0:
                            continue
                        if component["charging"]:
                            component["level"] = min(
                                100, component["level"] + random.randint(0, 2))
                        elif random.random() < 0.7:
                            component["level"] = max(
                                1, component["level"] - 1)
                        changed = True
                    if random.random() < 0.15 \
                            and device["capabilities"]["ear_detection"]:
                        side = random.choice(("primary", "secondary"))
                        device["ear"][side] = random.choice(EAR_STATES)
                        changed = True
            if changed:
                self._broadcast_state()


def main() -> int:
    parser = argparse.ArgumentParser(
        description="Fake auricled IPC daemon for UI development.")
    parser.add_argument("--scenario", default="normal",
                        choices=("normal", "disconnected", "empty", "no-aap"))
    parser.add_argument("--interval", type=float, default=3.0,
                        help="seconds between simulated state changes")
    parser.add_argument("--verbose", action="store_true")
    args = parser.parse_args()
    logging.basicConfig(
        level=logging.INFO if args.verbose else logging.WARNING,
        format="%(name)s %(levelname)s: %(message)s")
    FakeDaemon(socket_path(), args.scenario, args.interval).run()
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
