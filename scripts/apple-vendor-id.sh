#!/bin/sh
# Toggle an Apple vendor DeviceID in the BlueZ configuration.
#
# Some AirPods firmware checks the host's SDP DeviceID record and withholds
# parts of the accessory protocol (and, on all firmware, the hearing-aid
# feature) from non-Apple hosts. This script makes bluetoothd advertise
# Apple's Bluetooth vendor ID (0x004C).
#
# CAVEATS — read before using:
#   * Requires root, restarts the system Bluetooth service.
#   * You must RE-PAIR the earbuds afterwards (they cache the host identity).
#   * Some firmware occasionally drops the link when the host claims to be
#     an Apple device but doesn't speak the full Apple protocol suite;
#     Auricle reconnects automatically, but if you see instability, revert.
#
# Usage: sudo apple-vendor-id.sh enable|disable|status

set -eu

CONF=/etc/bluetooth/main.conf
MARK="# added by auricle"
LINE="DeviceID = bluetooth:004C:0000:0000 ${MARK}"

status() {
    if grep -q "^DeviceID.*004C" "$CONF" 2>/dev/null; then
        echo "enabled: bluetoothd advertises an Apple vendor DeviceID"
    else
        echo "disabled: default DeviceID"
    fi
}

require_root() {
    if [ "$(id -u)" -ne 0 ]; then
        echo "error: must run as root (sudo $0 $1)" >&2
        exit 1
    fi
}

case "${1:-status}" in
enable)
    require_root enable
    if grep -q "^DeviceID" "$CONF" 2>/dev/null; then
        echo "error: $CONF already sets DeviceID; edit it manually." >&2
        exit 1
    fi
    # Append under [General]; if the section is missing, create it.
    if grep -q '^\[General\]' "$CONF" 2>/dev/null; then
        sed -i "/^\[General\]/a ${LINE}" "$CONF"
    else
        printf '\n[General]\n%s\n' "$LINE" >> "$CONF"
    fi
    systemctl restart bluetooth
    echo "done. Now REMOVE and RE-PAIR your earbuds, then restart auricled:"
    echo "  systemctl --user restart auricled"
    ;;
disable)
    require_root disable
    sed -i "/${MARK}\$/d" "$CONF"
    systemctl restart bluetooth
    echo "reverted. Re-pair your earbuds if they misbehave."
    ;;
status)
    status
    ;;
*)
    echo "usage: $0 enable|disable|status" >&2
    exit 2
    ;;
esac
