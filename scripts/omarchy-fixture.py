#!/usr/bin/env python3
"""Deterministic socket peer for verify-omarchy.py. Never opens the real runtime."""
import asyncio
import copy
import json
import os
from pathlib import Path
import sys

home = Path.home()
runtime = Path(os.environ["XDG_RUNTIME_DIR"])
if runtime.parent != home or not home.name.startswith("auricle-qs-"):
    raise SystemExit("use the private display in verify-omarchy.py")

address = "02:00:00:00:00:01"
device = dict(address=address, paired=True, connected=True, name="AirPods Pro 3",
              model_id="pro-3", model_kind="airpods_pro", aap_connected=True,
              audio_profile="a2dp", noise_mode="anc",
              battery={k: dict(level=n, present=True, charging=False)
                       for k, n in [("left", 87), ("case", 64), ("right", 92)]},
              ear=dict(primary="in_ear", secondary="in_ear", left="in_ear", right="in_ear"),
              levels=dict(adaptive_strength=55, microphone=0),
              settings=dict(conversation_awareness="on", adaptive_volume="off",
                            ear_detection="on", one_bud_anc="off"),
              capabilities=dict(noise_control=True, adaptive_mode=True, head_tracking=True))
state = dict(daemon_version="2.2.1", devices=[device], bluetooth_powered=True,
             spatial=dict(available=True, active=False, mode="off"))
initial = copy.deepcopy(state)
clients = set()
fault = ""


def send(writer, **obj):
    writer.write(json.dumps(obj).encode() + b"\n")


async def control(reader, writer):
    global fault
    try:
        patch = json.loads(await reader.readline())
        fault = patch.pop("fault", "")
        if patch.pop("reset", False):
            state.clear()
            state.update(copy.deepcopy(initial))
        state.update(patch)
        for peer in list(clients):
            if fault == "restart":
                peer.close()
            else:
                send(peer, event="state", data=state)
        send(writer, connections=len(clients), state=state)
        await writer.drain()
    finally:
        writer.close()


async def client(reader, writer):
    print("connected", flush=True)
    clients.add(writer)
    send(writer, event="state", data=state)
    try:
        async for line in reader:
            req = json.loads(line)
            method, p = req["method"], req["params"]
            print(method, p, flush=True)
            if method == "get_state":
                send(writer, id=req["id"], result=state)
                continue
            if method == "get_settings":
                send(writer, id=req["id"], result={"low_battery_threshold": 20})
                continue
            if method == "set_head_events":
                send(writer, id=req["id"], result={})
                continue
            device = next((d for d in state["devices"] if d["address"] == p.get("address")), None)
            if device is None:
                raise AssertionError("wrong address")
            if fault == "reject":
                send(writer, id=req["id"], error={"code":"not_supported"})
                continue
            if fault == "silent":
                send(writer, id=req["id"], result={})
                continue
            if fault == "late":
                await asyncio.sleep(1.2)
            if method == "set_noise_mode":
                device["noise_mode"] = p["mode"]
            elif method == "set_audio_profile":
                device["audio_profile"] = p["profile"]
            elif method == "set_device_setting":
                device["settings"][p["key"]] = "on" if p["enabled"] else "off"
            elif method == "set_device_level":
                device["levels"][p["key"]] = p["value"]
            elif method == "set_spatial_audio":
                state["spatial"].update(address=p["address"], active=p["mode"] != "off", mode=p["mode"])
            elif method in ("connect_device", "disconnect_device"):
                device["connected"] = device["aap_connected"] = method == "connect_device"
            else:
                send(writer, id=req["id"], error={"code": "unknown_method"})
                continue
            send(writer, id=req["id"], result={})
            await asyncio.sleep(.18)
            for peer in clients:
                send(peer, event="state", data=state)
    finally:
        clients.discard(writer)
        writer.close()
        print("disconnected", flush=True)


async def main():
    prefs = home / ".local/share/auricle/desktop/preferences.json"
    prefs.parent.mkdir(parents=True)
    prefs.write_text(json.dumps({"profiles": {address: {"Focus": {"noise": "anc"},
                                                        "Music": {"profile": "a2dp"}}}}))

    path = runtime / "auricle/ipc.sock"
    path.parent.mkdir(exist_ok=True)
    async with await asyncio.start_unix_server(client, path) as server, \
            await asyncio.start_unix_server(control, runtime / "fixture.sock"):
        await server.serve_forever()


def player():
    import dbus.service
    from dbus.mainloop.glib import DBusGMainLoop
    from gi.repository import GLib

    DBusGMainLoop(set_as_default=True)
    interface = "org.mpris.MediaPlayer2.Player"

    class Player(dbus.service.Object):
        @dbus.service.method("org.freedesktop.DBus.Properties", in_signature="ss", out_signature="v")
        def Get(self, target, key):
            return self.GetAll(target)[key]

        @dbus.service.method("org.freedesktop.DBus.Properties", in_signature="s", out_signature="a{sv}")
        def GetAll(self, target):
            if target != interface:
                return {"Identity": "Auricle fixture", "CanQuit": False, "CanRaise": False,
                        "HasTrackList": False, "SupportedUriSchemes": dbus.Array([], signature="s"),
                        "SupportedMimeTypes": dbus.Array([], signature="s")}
            return {"CanGoNext": True, "CanGoPrevious": True, "CanPlay": True, "CanPause": True,
                    "CanControl": True, "PlaybackStatus": "Playing", "CanSeek": False, "Rate": 1.,
                    "MinimumRate": 1., "MaximumRate": 1., "Position": dbus.Int64(0),
                    "Metadata": dbus.Dictionary({"xesam:title": "Night walk"}, signature="sv")}

        @dbus.service.method(interface)
        def Next(self):
            print("Next", flush=True)

        @dbus.service.method(interface)
        def Previous(self):
            print("Previous", flush=True)

        @dbus.service.method(interface)
        def PlayPause(self):
            print("PlayPause", flush=True)

        @dbus.service.method(interface)
        def Pause(self):
            print("Pause", flush=True)

        @dbus.service.method(interface)
        def Play(self):
            print("Play", flush=True)

    name = dbus.service.BusName("org.mpris.MediaPlayer2.auriclefixture", dbus.SessionBus())
    service = Player(name, "/org/mpris/MediaPlayer2")
    GLib.MainLoop().run()
    service.remove_from_connection()


if "--player" in sys.argv:
    player()
else:
    asyncio.run(main())
