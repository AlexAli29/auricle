#!/usr/bin/env python3
"""Test GTK device controls with a display and PYTHONPATH=ui, without Bluetooth."""

import time

from auricle_ui.device_page import Adw, DevicePage, GLib


class Fixture:
    def __init__(self):
        self.calls = []
        self.toasts = []

    def call(self, method, params, callback):
        self.calls.append((method, params, callback))

    def show_toast(self, message):
        self.toasts.append(message)


def wait_until(condition, seconds):
    end = time.monotonic() + seconds
    while not condition() and time.monotonic() < end:
        GLib.MainContext.default().iteration(False)
        time.sleep(.01)
    assert condition()


def main():
    Adw.init()
    fixture = Fixture()
    page = DevicePage(fixture, fixture)
    d = dict(address="A", connected=True, aap_connected=True,
             model="AirPods Pro 3", model_kind="airpods_pro", noise_mode="anc",
             capabilities=dict(noise_control=True, adaptive_mode=True),
             settings=dict(volume_swipe="off"), levels=dict(tone_volume=10),
             battery={k: dict(level=60, present=True) for k in ("left", "right")})
    page.update(d)
    assert page._left_cell.get_visible() and page._right_cell.get_visible()
    modes = page._noise_control
    assert not modes._buttons["off"].get_visible()
    assert all(modes._buttons[k].get_visible() for k in ("anc", "transparency", "adaptive"))
    modes._buttons["adaptive"].emit("clicked")
    modes._buttons["transparency"].emit("clicked")
    assert len(fixture.calls) == 1 and modes._active == "anc"
    fixture.calls[-1][2]({}, None)
    page.update(d)
    assert modes._active == "anc" and not modes.get_sensitive()
    d = dict(d, noise_mode="adaptive")
    page.update(d)
    assert modes._active == "adaptive" and modes.get_sensitive()
    switch = page._setting_rows["volume_swipe"]
    switch.set_active(True)
    assert len(fixture.calls) == 2 and not switch.get_active()
    d = dict(d, settings={"volume_swipe": "on"})
    page.update(d)
    assert not switch.get_sensitive()
    fixture.calls[-1][2]({}, None)
    assert switch.get_sensitive() and switch.get_active() and switch.get_state()
    switch.set_active(False)
    fixture.calls[-1][2](None, {"message": "Rejected"})
    assert switch.get_active() and fixture.toasts == ["Rejected"]
    page.update(dict(d, settings={**d["settings"], "allow_off": "off"}))
    assert not modes._buttons["off"].get_visible()
    page.update(dict(d, settings={**d["settings"], "allow_off": "on"}))
    assert modes._buttons["off"].get_visible()
    modes._buttons["off"].emit("clicked")
    late = fixture.calls[-1][2]
    wait_until(modes.get_sensitive, 4)
    assert modes._active == "adaptive" and "did not confirm Off" in fixture.toasts[-1]
    modes._buttons["anc"].emit("clicked")
    late(None, {"message": "Old reply"})
    assert not modes.get_sensitive() and len(fixture.toasts) == 2
    page.update(dict(d, address="B"))
    assert not modes._buttons["off"].get_visible()
    assert modes.get_sensitive() and "Connection changed" in fixture.toasts[-1]
    level = page._level_rows["tone_volume"]
    level.set_value(20)
    wait_until(lambda: not level.get_sensitive(), 1)
    assert level.get_value() == 20
    fixture.calls[-1][2](None, {"message": "Unavailable"})
    assert level.get_value() == 10 and level.get_sensitive()
    level.set_value(30)
    assert page._level_timers
    page.clear_device()
    assert not page._level_timers
    print("GTK controls passed")


if __name__ == "__main__":
    main()
