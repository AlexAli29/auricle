"""Main application window: offline / no-device / device states."""

from __future__ import annotations

import logging

import gi

gi.require_version("Gtk", "4.0")
gi.require_version("Adw", "1")

from gi.repository import Adw, Gio, GLib, Gtk

from .branding import PRODUCT_NAME
from .client import AuricleClient
from .device_page import DevicePage
from .diagnostics import DiagnosticsPage
from .preferences import AuriclePreferences

log = logging.getLogger(__name__)


class AuricleWindow(Adw.ApplicationWindow):
    """Single window with a stack of offline / no-device / device views."""

    def __init__(self, application: Adw.Application,
                 client: AuricleClient) -> None:
        super().__init__(application=application, title=PRODUCT_NAME)
        self._client = client
        self._devices: list[dict] = []
        self._selected_address: str | None = None
        self._syncing_switcher = False
        self._preferences: AuriclePreferences | None = None

        self.set_default_size(420, 820)
        self.set_size_request(360, 480)

        self._toasts = Adw.ToastOverlay()
        self._nav = Adw.NavigationView()
        self._toasts.set_child(self._nav)
        self.set_content(self._toasts)

        header = Adw.HeaderBar()
        menu = Gio.Menu()
        menu.append("Preferences", "app.preferences")
        menu.append("Diagnostics", "app.diagnostics")
        menu.append(f"About {PRODUCT_NAME}", "app.about")
        menu_button = Gtk.MenuButton(icon_name="open-menu-symbolic",
                                     menu_model=menu, primary=True,
                                     tooltip_text="Main Menu")
        header.pack_end(menu_button)

        # The device switcher IS the window context, so it lives where a
        # title would; with a single (or no) device it collapses back to
        # the product name.
        self._title = Adw.WindowTitle(title=PRODUCT_NAME)
        self._switcher = Gtk.DropDown(visible=False,
                                      tooltip_text="Switch device")
        self._switcher.add_css_class("flat")
        self._switcher_model = Gtk.StringList()
        self._switcher.set_model(self._switcher_model)
        self._switcher.connect("notify::selected", self._on_switcher_changed)
        title_area = Gtk.Stack(hhomogeneous=False)
        title_area.add_named(self._title, "title")
        title_area.add_named(self._switcher, "switcher")
        self._title_area = title_area
        header.set_title_widget(title_area)

        self._stack = Gtk.Stack(
            transition_type=Gtk.StackTransitionType.CROSSFADE,
            transition_duration=200)
        self._stack.add_named(self._build_offline_page(), "offline")
        self._stack.add_named(self._build_no_device_page(), "no-device")
        self._device_page = DevicePage(client, self)
        scrolled = Gtk.ScrolledWindow(
            child=self._device_page, hscrollbar_policy=Gtk.PolicyType.NEVER)
        self._stack.add_named(scrolled, "device")

        toolbar_view = Adw.ToolbarView(content=self._stack)
        toolbar_view.add_top_bar(header)
        self._nav.add(Adw.NavigationPage(child=toolbar_view,
                                         title=PRODUCT_NAME, tag="main"))

        client.connect("connection-state-changed", self._on_connection)
        client.connect("state-updated", self._on_state)
        client.connect("error-event",
                       lambda _c, message: self.show_toast(message))

    # -- static pages -----------------------------------------------------

    def _build_offline_page(self) -> Gtk.Widget:
        page = Adw.StatusPage(
            icon_name="bluetooth-disabled-symbolic",
            title="Service Not Running",
            description=("The Auricle background service is not available.\n"
                         "Enable it with “systemctl --user enable --now "
                         "auricled”."))
        button = Gtk.Button(label="Start Service", halign=Gtk.Align.CENTER)
        button.add_css_class("pill")
        button.add_css_class("suggested-action")
        button.connect("clicked", self._on_start_service)
        page.set_child(button)
        return page

    def _build_no_device_page(self) -> Gtk.Widget:
        page = Adw.StatusPage(
            icon_name="audio-headphones-symbolic",
            title="No Earbuds Found",
            description=("Pair your AirPods in the system Bluetooth settings "
                         "and they will appear here.\nAuricle is an unofficial app, independent of Apple."))
        button = Gtk.Button(label="Open Bluetooth Settings",
                            halign=Gtk.Align.CENTER)
        button.add_css_class("pill")
        button.connect("clicked", self._on_open_bluetooth)
        page.set_child(button)
        return page

    # -- state handling ---------------------------------------------------

    def _on_connection(self, _client: AuricleClient, connected: bool) -> None:
        if not connected:
            self._devices = []
            self._device_page.clear_device()
            self._update_switcher()
            self._stack.set_visible_child_name("offline")

    def _on_state(self, _client: AuricleClient, state: dict) -> None:
        self._devices = list(state.get("devices") or [])
        self._spatial = state.get("spatial") or {}
        self._update_switcher()
        device = self._selected_device()
        if device is None:
            self._device_page.clear_device()
            self._stack.set_visible_child_name("no-device")
            return
        self._device_page.update(device)
        self._device_page.update_spatial(self._spatial, device.get("capabilities"))
        self._stack.set_visible_child_name("device")

    def _selected_device(self) -> dict | None:
        if not self._devices:
            return None
        for device in self._devices:
            if device.get("address") == self._selected_address:
                return device
        self._selected_address = self._devices[0].get("address")
        return self._devices[0]

    def _update_switcher(self) -> None:
        self._syncing_switcher = True
        try:
            self._switcher_model.splice(
                0, self._switcher_model.get_n_items(),
                [d.get("name") or d.get("address", "?")
                 for d in self._devices])
            multiple = len(self._devices) > 1
            self._switcher.set_visible(multiple)
            self._title_area.set_visible_child_name(
                "switcher" if multiple else "title")
            for index, device in enumerate(self._devices):
                if device.get("address") == self._selected_address:
                    self._switcher.set_selected(index)
                    break
        finally:
            self._syncing_switcher = False

    def _on_switcher_changed(self, dropdown: Gtk.DropDown,
                             _pspec: object) -> None:
        if self._syncing_switcher:
            return
        index = dropdown.get_selected()
        if 0 <= index < len(self._devices):
            self._selected_address = self._devices[index].get("address")
            device = self._selected_device()
            if device is not None:
                self._device_page.update(device)
                self._device_page.update_spatial(getattr(self, "_spatial", {}),
                                                 device.get("capabilities"))

    # -- helpers exposed to child pages -------------------------------------

    def show_toast(self, message: str) -> None:
        """Display a transient toast."""
        self._toasts.add_toast(Adw.Toast(title=message))

    def push_diagnostics(self) -> None:
        """Open (or re-focus) the diagnostics page."""
        visible = self._nav.get_visible_page()
        if isinstance(visible, DiagnosticsPage):
            visible.refresh()
            return
        self._nav.push(DiagnosticsPage(self._client, self))

    def open_preferences(self) -> None:
        """Open the preferences dialog, refreshing settings first."""
        if self._preferences is None:
            self._preferences = AuriclePreferences(self._client)
        self._preferences.refresh()
        self._preferences.present(self)

    # -- shell actions ------------------------------------------------------

    def _on_start_service(self, _button: Gtk.Button) -> None:
        try:
            Gio.Subprocess.new(
                ["systemctl", "--user", "start", "auricled"],
                Gio.SubprocessFlags.STDOUT_SILENCE
                | Gio.SubprocessFlags.STDERR_SILENCE)
        except GLib.Error as err:
            log.warning("could not start auricled: %s", err.message)
            self.show_toast("Could not start the service")
        else:
            self.show_toast("Starting service…")

    def _on_open_bluetooth(self, _button: Gtk.Button) -> None:
        try:
            Gio.Subprocess.new(
                ["gnome-control-center", "bluetooth"],
                Gio.SubprocessFlags.STDOUT_SILENCE
                | Gio.SubprocessFlags.STDERR_SILENCE)
        except GLib.Error as err:
            log.debug("could not open Bluetooth settings: %s", err.message)
