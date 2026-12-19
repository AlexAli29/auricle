#!/usr/bin/env bash
# One entry point for a checkout and the offline bundles assembled for Pages.
set -euo pipefail
id=io.github.alexali29.auricle
here=$(cd "$(dirname "$0")" && pwd)
plugins="$HOME/.config/omarchy/plugins"
target="$plugins/$id"
prefix="$HOME/.local"
export PATH="$prefix/bin:$PATH"
action=${1:-}

fail() { printf '%s\n' "$*" >&2; exit 1; }

case "$action" in
  install|plugin|update) ;;
  remove) exec omarchy plugin remove "$id" ;;
  *) fail "Usage: $0 install | plugin | update | remove" ;;
esac

omarchy-shell shell listPlugins >/dev/null || fail "Start the built-in Omarchy bar first."
mkdir -p "$plugins"
work=$(mktemp -d "$plugins/.auricle.XXXXXXXX")
trap 'rm -rf -- "$work"' EXIT
stage="$work/$id"
if [[ -d "$here/$id" ]]; then
  cp -R "$here/$id" "$stage"
else
  "$here/export-omarchy.sh" "$stage"
fi
omarchy plugin validate "$stage"
[[ $(jq -r .id "$stage/manifest.json") == "$id" ]] || fail "Unexpected plugin ID"

# Never overwrite a Git checkout, a hand-made plugin or local edits.
fingerprint() {
  (cd "$1" && find . -type f ! -name .auricle-files -print0 | LC_ALL=C sort -z | xargs -0 sha256sum)
}
fingerprint "$stage" >"$stage/.auricle-files"
existing=false
if [[ -L "$target" ]]; then
  fail "Refusing to replace a linked plugin."
elif [[ -e "$target" ]]; then
  existing=true
  [[ -f "$target/.auricle-files" && ! -e "$target/.git" ]] || fail "Use the original installation method to update this plugin."
  omarchy plugin validate "$target"
  fingerprint "$target" >"$work/current"
  cmp -s "$work/current" "$target/.auricle-files" || fail "Local changes detected. Back up the plugin before updating."
elif [[ "$action" == update ]]; then
  fail "Install the plugin first."
fi

install_app() {
  echo "Installing Auricle, both clients, the agent and user services in $prefix"
  if [[ -f "$here/SHA256SUMS" ]]; then
    local pkg
    local -a packages=("$here"/auricle-*-"$(uname -m)".pkg.tar.zst)
    pkg=${packages[0]}
    [[ -f "$pkg" ]] || fail "This bundle is for a different CPU."
    (cd "$here" && sha256sum -c SHA256SUMS)
    # Use the release payload with the same user layout as make install-v2.
    bsdtar -xf "$pkg" -C "$work" usr
    local src="$work/usr"
    mkdir -p "$src/share/systemd/user"
    for file in "$src"/lib/systemd/user/auricle*.service; do
      sed 's|^ExecStart=/usr/bin/|ExecStart=%h/.local/bin/|' "$file" >"$src/share/systemd/user/$(basename "$file")"
    done
    for file in "$src"/share/applications/dev.auricle.*.desktop; do
      sed -i 's|^Exec=/usr/bin/|Exec=|' "$file"
    done
    while IFS= read -r -d '' file; do
      dest="$prefix/${file#"$src"/}"
      [[ ! -e "$dest" && ! -L "$dest" ]] || fail "Already present: $dest. Use your existing package manager."
    done < <(find "$src/bin" "$src/share" -type f -print0)
    mkdir -p "$prefix"
    cp -R "$src/bin" "$src/share" "$prefix/"
  elif [[ -x "$here/install-v2.sh" ]]; then
    make -C "$here/.." install-v2 PREFIX="$prefix"
  else
    fail "This is the plugin-only bundle. Use the complete Auricle download."
  fi
  local settings="${XDG_CONFIG_HOME:-$HOME/.config}/auricle/settings.json"
  if [[ ! -e "$settings" && ! -L "$settings" ]]; then
    echo "Using the Omarchy widget instead of starting a second tray indicator."
    mkdir -p "$(dirname "$settings")"
    (umask 077; set -o noclobber; printf '%s\n' '{"tray_enabled":false}' >"$settings")
  fi
  systemctl --user daemon-reload
  systemctl --user enable --now auricled.service auricle-agent.service
}

if [[ "$action" == install ]]; then
  if command -v auricled >/dev/null || systemctl --user cat auricled.service >/dev/null 2>&1; then
    echo "Using the installed Auricle service."
    systemctl --user enable --now auricled.service
  else
    for program in auricle auricle-desktop auricle-agent; do
      if command -v "$program" >/dev/null; then
        fail "Partial Auricle installation found. Complete it using the same installation method."
      fi
    done
    install_app
  fi
fi

refresh=rescanPlugins
if ! $existing; then
  mv -T "$stage" "$target"
elif ! cmp -s "$stage/.auricle-files" "$target/.auricle-files"; then
  backup=$(mktemp -d "$plugins/.auricle-backup.XXXXXXXX")
  mv -T "$target" "$backup/$id"
  if ! mv -T "$stage" "$target"; then
    mv -T "$backup/$id" "$target"
    exit 1
  fi
  echo "Previous version saved in $backup"
  refresh=reloadPlugins
fi
omarchy-shell shell "$refresh" >/dev/null
for ((i=0; i<40; i++)); do
  if omarchy-shell shell listPlugins | jq -e --arg id "$id" 'any(.[]; .id == $id)' >/dev/null; then
    if [[ "$action" != update ]]; then omarchy plugin enable "$id"; fi
    echo "Auricle plugin ready: $id"
    exit 0
  fi
  sleep .1
done
fail "Omarchy did not discover $id. Check omarchy plugin list."
