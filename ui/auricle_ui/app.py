"""Application object: actions, accelerators, CSS, window lifecycle."""

from __future__ import annotations

import logging
import os

import gi

gi.require_version("Gtk", "4.0")
gi.require_version("Adw", "1")

from gi.repository import Adw, Gdk, Gio, GLib, Gtk

from .branding import APP_ID, PRODUCT_NAME, VERSION
from .client import AuricleClient
from .window import AuricleWindow

log = logging.getLogger(__name__)


class AuricleApp(Adw.Application):
    """The Auricle application."""

    def __init__(self) -> None:
        super().__init__(application_id=APP_ID,
                         flags=Gio.ApplicationFlags.DEFAULT_FLAGS)
        self._client = AuricleClient()
        self._window: AuricleWindow | None = None

    def do_startup(self) -> None:
        Adw.Application.do_startup(self)
        self._load_css()
        for name, handler in (("quit", self._on_quit),
                              ("preferences", self._on_preferences),
                              ("diagnostics", self._on_diagnostics),
                              ("about", self._on_about)):
            action = Gio.SimpleAction.new(name, None)
            action.connect("activate", handler)
            self.add_action(action)
        self.set_accels_for_action("app.quit", ["<Control>q"])
        self.set_accels_for_action("window.close", ["<Control>w"])
        self._client.start()

    def do_activate(self) -> None:
        if self._window is None:
            self._window = AuricleWindow(self, self._client)
        self._window.present()

    def _load_css(self) -> None:
        provider = Gtk.CssProvider()
        provider.load_from_path(
            os.path.join(os.path.dirname(__file__), "style.css"))
        display = Gdk.Display.get_default()
        if display is not None:
            Gtk.StyleContext.add_provider_for_display(
                display, provider, Gtk.STYLE_PROVIDER_PRIORITY_APPLICATION)

    # -- actions ------------------------------------------------------------

    def _on_quit(self, _action: Gio.SimpleAction, _param: GLib.Variant | None) -> None:
        self.quit()

    def _on_preferences(self, _action: Gio.SimpleAction,
                        _param: GLib.Variant | None) -> None:
        if self._window is not None:
            self._window.open_preferences()

    def _on_diagnostics(self, _action: Gio.SimpleAction,
                        _param: GLib.Variant | None) -> None:
        if self._window is not None:
            self._window.push_diagnostics()

    def _on_about(self, _action: Gio.SimpleAction,
                  _param: GLib.Variant | None) -> None:
        if self._window is None:
            return
        if hasattr(Adw, "AboutDialog"):
            about = Adw.AboutDialog(
                application_name=PRODUCT_NAME,
                application_icon=APP_ID,
                version=VERSION,
                developer_name="The Auricle Project",
                license_type=Gtk.License.GPL_3_0,
                comments="Unofficial AirPods controls for Linux. Auricle is independent of Apple.")
            about.present(self._window)
        else:  # libadwaita < 1.5
            about = Adw.AboutWindow(
                transient_for=self._window,
                application_name=PRODUCT_NAME,
                application_icon=APP_ID,
                version=VERSION,
                developer_name="The Auricle Project",
                comments="Unofficial AirPods controls for Linux. Auricle is independent of Apple.",
                license_type=Gtk.License.GPL_3_0)
            about.present()
