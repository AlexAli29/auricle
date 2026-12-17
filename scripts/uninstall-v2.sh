#!/bin/sh
# Remove the desktop preview, retaining GTK, its daemon and user data.
set -eu
cd "$(dirname "$0")/.."
if [ -z "${DESTDIR:-}" ] && systemctl --user cat auricle-agent.service >/dev/null 2>&1; then
    systemctl --user disable --now auricle-agent.service
fi
make uninstall-v2 PREFIX="${PREFIX:-$HOME/.local}"
if [ -z "${DESTDIR:-}" ]; then
    systemctl --user daemon-reload
fi
