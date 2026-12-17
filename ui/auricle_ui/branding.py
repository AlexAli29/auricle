"""Product identity constants — the single place for names and versions."""

import os

# AURICLE_APP_ID is a development knob: it lets test instances run alongside
# the real app (GApplication enforces single-instance per application id).
APP_ID: str = os.environ.get("AURICLE_APP_ID", "dev.auricle.Auricle")
PRODUCT_NAME: str = "Auricle"
VERSION: str = "2.0.0-alpha.1"
