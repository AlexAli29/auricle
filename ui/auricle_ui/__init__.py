"""Auricle — a GNOME frontend for the auricled AirPods daemon."""

from __future__ import annotations

import logging
import os
import sys

from .branding import VERSION

__all__ = ["main", "VERSION"]


def main(argv: list[str] | None = None) -> int:
    """Run the Auricle application; returns the process exit code."""
    level_name = os.environ.get("AURICLE_LOG", "WARNING").upper()
    logging.basicConfig(
        level=getattr(logging, level_name, logging.WARNING),
        format="%(asctime)s %(name)s %(levelname)s: %(message)s")
    from .app import AuricleApp
    return AuricleApp().run(sys.argv if argv is None else argv)
