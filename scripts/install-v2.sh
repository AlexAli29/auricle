#!/bin/sh
# Install or upgrade both clients. Leave service activation to the user.
set -eu
cd "$(dirname "$0")/.."
make install-v2 PREFIX="${PREFIX:-$HOME/.local}"
printf '%s\n' 'systemctl --user daemon-reload' 'systemctl --user enable --now auricled auricle-agent'
