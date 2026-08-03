"""Async IPC client for the auricled daemon.

Pure GLib async I/O (no threads, no python-asyncio): connects to the
newline-delimited JSON socket, matches responses to requests by id,
re-emits pushed ``state`` events, and reconnects automatically with
exponential backoff when the daemon goes away.
"""

from __future__ import annotations

import json
import logging
import os
from collections import deque
from collections.abc import Callable
from typing import Any

import gi

gi.require_version("Gtk", "4.0")
gi.require_version("Adw", "1")

from gi.repository import Gio, GLib, GObject

log = logging.getLogger(__name__)

ResultCallback = Callable[[Any, dict[str, str] | None], None]

_BACKOFF_INITIAL = 0.5
_BACKOFF_CAP = 5.0


def default_socket_path() -> str:
    """Resolve the daemon socket path (AURICLE_SOCKET overrides)."""
    override = os.environ.get("AURICLE_SOCKET")
    if override:
        return override
    runtime = os.environ.get("XDG_RUNTIME_DIR") or f"/run/user/{os.getuid()}"
    return os.path.join(runtime, "auricle", "ipc.sock")


class AuricleClient(GObject.Object):
    """Client connection to auricled over its Unix socket.

    Signals:
        connection-state-changed(bool): socket went up or down.
        state-updated(dict): the daemon pushed a full-state event.
    """

    __gsignals__ = {
        "connection-state-changed": (GObject.SignalFlags.RUN_FIRST, None, (bool,)),
        "state-updated": (GObject.SignalFlags.RUN_FIRST, None, (object,)),
        "settings-updated": (GObject.SignalFlags.RUN_FIRST, None, (object,)),
        "error-event": (GObject.SignalFlags.RUN_FIRST, None, (str,)),
    }

    def __init__(self, socket_path: str | None = None) -> None:
        super().__init__()
        self._path = socket_path or default_socket_path()
        self._connection: Gio.SocketConnection | None = None
        self._reader: Gio.DataInputStream | None = None
        self._cancellable: Gio.Cancellable | None = None
        self._connected = False
        self._started = False
        self._backoff = _BACKOFF_INITIAL
        self._retry_source = 0
        self._next_id = 1
        self._pending: dict[int, ResultCallback] = {}
        self._write_queue: deque[bytes] = deque()
        self._writing = False

    @property
    def connected(self) -> bool:
        """Whether the socket is currently up."""
        return self._connected

    def start(self) -> None:
        """Begin connecting (and keep retrying forever)."""
        if self._started:
            return
        self._started = True
        self._attempt_connect()

    def call(self, method: str, params: dict[str, Any] | None = None,
             callback: ResultCallback | None = None) -> None:
        """Send a request; ``callback(result, error)`` runs on completion."""
        if not self._connected or self._connection is None:
            if callback is not None:
                error = {"code": "disconnected",
                         "message": "Not connected to the Auricle service"}

                def _deliver() -> bool:
                    callback(None, error)
                    return GLib.SOURCE_REMOVE

                GLib.idle_add(_deliver)
            return
        msg_id = self._next_id
        self._next_id += 1
        if callback is not None:
            self._pending[msg_id] = callback
        payload: dict[str, Any] = {"id": msg_id, "method": method}
        if params:
            payload["params"] = params
        self._write_queue.append(json.dumps(payload).encode() + b"\n")
        self._flush()

    # -- connecting -------------------------------------------------------

    def _attempt_connect(self) -> None:
        self._retry_source = 0
        self._cancellable = Gio.Cancellable()
        client = Gio.SocketClient()
        address = Gio.UnixSocketAddress.new(self._path)
        client.connect_async(address, self._cancellable, self._on_connect_ready)

    def _on_connect_ready(self, client: Gio.SocketClient,
                          result: Gio.AsyncResult) -> None:
        try:
            connection = client.connect_finish(result)
        except GLib.Error as err:
            if err.matches(Gio.io_error_quark(), Gio.IOErrorEnum.CANCELLED):
                return
            log.debug("connect to %s failed: %s", self._path, err.message)
            self._schedule_retry()
            return
        self._connection = connection
        self._reader = Gio.DataInputStream.new(connection.get_input_stream())
        self._backoff = _BACKOFF_INITIAL
        log.info("connected to %s", self._path)
        self._set_connected(True)
        self._read_next_line()

    # -- reading ----------------------------------------------------------

    def _read_next_line(self) -> None:
        if self._reader is None:
            return
        self._reader.read_line_async(GLib.PRIORITY_DEFAULT, self._cancellable,
                                     self._on_line_read)

    def _on_line_read(self, reader: Gio.DataInputStream,
                      result: Gio.AsyncResult) -> None:
        if reader is not self._reader:
            return
        try:
            line, _length = reader.read_line_finish_utf8(result)
        except GLib.Error as err:
            if err.matches(Gio.io_error_quark(), Gio.IOErrorEnum.CANCELLED):
                return
            log.debug("read error: %s", err.message)
            self._drop()
            return
        if line is None:  # EOF: daemon went away
            self._drop()
            return
        try:
            # A raising response callback must never kill the read loop —
            # the client would look connected while processing nothing.
            self._handle_line(line)
        except Exception:
            log.exception("error handling IPC message")
        self._read_next_line()

    def _handle_line(self, line: str) -> None:
        try:
            message = json.loads(line)
        except ValueError:
            log.warning("dropping malformed IPC line: %.120s", line)
            return
        if not isinstance(message, dict):
            log.warning("dropping non-object IPC message")
            return
        if "id" in message:
            callback = self._pending.pop(message["id"], None)
            if callback is not None:
                callback(message.get("result"), message.get("error"))
            return
        event = message.get("event")
        if event == "state":
            self.emit("state-updated", message.get("data") or {})
        elif event == "settings":
            self.emit("settings-updated", message.get("data") or {})
        elif event == "error":
            data = message.get("data") or {}
            self.emit("error-event", str(data.get("message", "Operation failed")))

    # -- writing ----------------------------------------------------------

    def _flush(self) -> None:
        if self._writing or not self._write_queue or self._connection is None:
            return
        self._writing = True
        data = self._write_queue.popleft()
        stream = self._connection.get_output_stream()
        stream.write_all_async(data, GLib.PRIORITY_DEFAULT, self._cancellable,
                               self._on_written)

    def _on_written(self, stream: Gio.OutputStream,
                    result: Gio.AsyncResult) -> None:
        self._writing = False
        try:
            stream.write_all_finish(result)
        except GLib.Error as err:
            if err.matches(Gio.io_error_quark(), Gio.IOErrorEnum.CANCELLED):
                return
            log.debug("write error: %s", err.message)
            self._drop()
            return
        self._flush()

    # -- teardown / retry -------------------------------------------------

    def _drop(self) -> None:
        """Tear down the current connection and schedule a reconnect."""
        if self._cancellable is not None:
            self._cancellable.cancel()
            self._cancellable = None
        if self._connection is not None:
            try:
                self._connection.close(None)
            except GLib.Error:
                pass
        self._connection = None
        self._reader = None
        self._writing = False
        self._write_queue.clear()
        pending = self._pending
        self._pending = {}
        error = {"code": "disconnected",
                 "message": "Connection to the service was lost"}
        for callback in pending.values():
            callback(None, error)
        self._set_connected(False)
        self._schedule_retry()

    def _schedule_retry(self) -> None:
        if self._retry_source:
            return
        delay = self._backoff
        self._backoff = min(self._backoff * 2, _BACKOFF_CAP)
        self._retry_source = GLib.timeout_add(int(delay * 1000), self._on_retry)

    def _on_retry(self) -> bool:
        self._retry_source = 0
        self._attempt_connect()
        return GLib.SOURCE_REMOVE

    def _set_connected(self, connected: bool) -> None:
        if connected != self._connected:
            self._connected = connected
            self.emit("connection-state-changed", connected)
