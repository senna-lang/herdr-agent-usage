#!/usr/bin/env bash
# Installs the herdr-app flavour of Agent Usage (app/ in this repo) into a
# herdr-app home, or removes what it installed.
#
#   scripts/herdr-app-install.sh install     build usagebar, copy the mods and the layout
#   scripts/herdr-app-install.sh uninstall   remove exactly what install recorded
#   scripts/herdr-app-install.sh status      show what is installed where
#
# It only ever writes agent-usage* names under the herdr-app home, refuses to
# install over anything it did not install itself (a shipped mod, a personal
# file, another tool's), and runs `herdr-app check` on every mod it copies.
# The herdr TUI plugin is not needed and not touched.
#
# Environment:
#   HERDR_APP_HOME            herdr-app home (default ~/.config/herdr-app)
#   AGENT_USAGE_BIN           where the binary goes (default ~/.local/bin/usagebar,
#                             ~/.local/bin/usagebar.exe on Windows)
#   AGENT_USAGE_CONFIG_DIR    usagebar config for the app (default ~/.config/agent-usage);
#                             config.toml there holds [[claude.profiles]] etc.
#   AGENT_USAGE_OPEN_COMMAND  command a toast runs to open the panel, only for a
#                             layout whose tab bar is not agent-usage-tabs (the
#                             mod's default is agent-usage-tabs.open-usage)
set -euo pipefail

# Windows runs this script in Git Bash (Git for Windows / MSYS2). herdr-app is a
# native Windows program there: it needs usagebar.exe and C:/... paths in
# local.json. Cygwin is unsupported. OSTYPE and MSYSTEM are set by bash and the
# MSYS2 runtime themselves: no external command, so a minimal PATH still works.
# Git Bash reports OSTYPE=msys, or cygwin where Git for Windows builds bash for
# x86_64-pc-cygwin (2.56: "GNU bash ... (x86_64-pc-cygwin)"); either way it sets
# MSYSTEM (MINGW64, UCRT64, ...), which Cygwin never does. Reject Cygwin before
# any install, status, or uninstall stage and before any state change.
windows=0
case "${OSTYPE:-}" in
  msys*) windows=1 ;;
  cygwin*)
    if [[ -z "${MSYSTEM:-}" ]]; then
      echo "herdr-app-install: Cygwin is unsupported; use Git Bash (Git for Windows)" >&2
      exit 1
    fi
    windows=1
    ;;
esac

repo="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
app_home="${HERDR_APP_HOME:-$HOME/.config/herdr-app}"

if [[ $windows -eq 1 ]]; then
  bin="${AGENT_USAGE_BIN:-$HOME/.local/bin/usagebar.exe}"
else
  bin="${AGENT_USAGE_BIN:-$HOME/.local/bin/usagebar}"
fi
config_dir="${AGENT_USAGE_CONFIG_DIR:-$HOME/.config/agent-usage}"
manifest="$config_dir/herdr-app-install.manifest"

die() { echo "herdr-app-install: $*" >&2; exit 1; }
say() { echo "herdr-app-install: $*"; }

recorded() { [[ -f "$manifest" ]] && grep -qxF "$1" "$manifest"; }

# Each entry is a final target, its same-directory staged copy and backup.
# State 0 is untouched, 1 has a backup, and 2 is a newly created target.
# Backups are never disposable staging paths.
targets=()
staged=()
backups=()
states=()
target_count=0

stage_target() {
  local dst="$1" tmp="$1.tmp.$$" prev="$1.prev.$$"
  if [[ -e "$tmp" || -L "$tmp" || -e "$prev" || -L "$prev" ]]; then
    echo "herdr-app-install: staging or backup path already exists for $dst" >&2
    return 1
  fi
  targets[target_count]="$dst"
  staged[target_count]="$tmp"
  backups[target_count]="$prev"
  states[target_count]=0
  target_count=$((target_count + 1))
}

install_failed() {
  local status=$?
  [[ $# -gt 0 ]] && status=$1
  trap - ERR
  set +e
  local i path prev state
  i=$((target_count - 1))
  while [[ $i -ge 0 ]]; do
    path="${targets[$i]}"
    prev="${backups[$i]}"
    state="${states[$i]}"
    case "$state" in
      1)
        if rm -rf "$path" && { mv "$prev" "$path" || cp -Rp "$prev" "$path"; }; then
          if [[ -e "$prev" || -L "$prev" ]]; then
            rm -rf "$prev" || echo "herdr-app-install: restored $path; backup remains at $prev" >&2
          fi
        else
          echo "herdr-app-install: could not restore $path; previous install remains at $prev" >&2
        fi
        ;;
      2) rm -rf "$path" || echo "herdr-app-install: could not remove $path" >&2 ;;
    esac
    rm -rf "${staged[$i]}" || echo "herdr-app-install: could not remove staging path ${staged[$i]}" >&2
    i=$((i - 1))
  done
  rm -f "$manifest.new" || echo "herdr-app-install: could not remove $manifest.new" >&2
  exit "$status"
}

publish_staged() {
  local i=0 path prev
  while [[ $i -lt $target_count ]]; do
    path="${targets[$i]}"
    prev="${backups[$i]}"
    if [[ -e "$path" || -L "$path" ]]; then
      if [[ -d "${staged[$i]}" || -d "$path" ]]; then
        mv "$path" "$prev"
      elif ! cp -Rp "$path" "$prev"; then
        rm -rf "$prev" || echo "herdr-app-install: could not remove incomplete backup $prev" >&2
        return 1
      fi
      states[i]=1
    else
      states[i]=2
    fi
    mv -f "${staged[$i]}" "$path"
    i=$((i + 1))
  done
}

discard_backups() {
  local i=0 prev
  while [[ $i -lt $target_count ]]; do
    prev="${backups[$i]}"
    if [[ -e "$prev" || -L "$prev" ]]; then
      rm -rf "$prev" || echo "herdr-app-install: installed successfully; old backup remains at $prev" >&2
    fi
    i=$((i + 1))
  done
}

# The app's files: every mod folder and layout under app/, all agent-usage*.
sources() {
  local d f
  for d in "$repo"/app/mods/*/; do echo "mods/$(basename "$d")"; done
  for f in "$repo"/app/layouts/*.json; do echo "layouts/$(basename "$f")"; done
}

shipped() {
  # installed.json is herdr-app's own list of what it ships.
  [[ -f "$app_home/installed.json" ]] && grep -q "\"$1\"" "$app_home/installed.json"
}

preflight() {
  [[ -d "$app_home" ]] || die "no herdr-app home at $app_home (start herdr-app once, or set HERDR_APP_HOME)"
  command -v herdr-app >/dev/null || die "herdr-app is not on PATH"
  local rel name clash=0
  while read -r rel; do
    name="$(basename "$rel" .json)"
    [[ "$name" == agent-usage* ]] || die "refusing to install $rel: only agent-usage* names are allowed"
    if shipped "$name" || shipped "layout:$name"; then
      echo "  $rel: herdr-app ships this name" >&2; clash=1
    elif [[ ( -e "$app_home/$rel" || -L "$app_home/$rel" ) ]] && ! recorded "$app_home/$rel"; then
      echo "  $app_home/$rel exists and was not installed by this script" >&2; clash=1
    fi
  done < <(sources)
  if [[ ( -e "$bin" || -L "$bin" ) ]] && ! recorded "$bin"; then
    echo "  $bin exists and was not installed by this script (set AGENT_USAGE_BIN)" >&2; clash=1
  fi
  [[ $clash -eq 0 ]] || die "name clash, nothing was changed"
}

stage_binary() {
  local output
  stage_target "$bin"
  mkdir -p "$(dirname "$bin")"
  output="$(cd "$(dirname "$bin")" && pwd)/$(basename "$bin").tmp.$$"
  bash "$repo/bin/ensure-binary.sh" --build "$output" >/dev/null
  chmod 0755 "$bin.tmp.$$"
  echo "$bin" >> "$manifest.new"
}

seed_config() {
  mkdir -p "$config_dir"
  [[ -e "$config_dir/config.toml" ]] && return 0
  cat > "$config_dir/config.toml" <<'TOML'
# usagebar config for the herdr-app Agent Usage panel
# (HERDR_PLUGIN_CONFIG_DIR points here; see README "herdr-app").

[notify]
# The panel posts toasts through herdr-app (usagebar notify --json); keep the
# herdr CLI delivery and the Claude statusLine bridge from sending them too.
delivery = "external"

# Accounts, one entry per config dir / home, e.g.:
# [[claude.profiles]]
# id = "claude-1"
# label = "claude-1"
# config_dir = "~/.claude-1"
#
# [[codex.profiles]]
# id = "codex"
# label = "codex"
# codex_home = "~/.codex"
TOML
  say "wrote $config_dir/config.toml (no accounts configured yet)"
}

# json_string quotes one value as a JSON string, escaping only backslash, quote,
# \n, \r and \t, which is enough for paths.
json_string() {
  local s="$1"
  s="${s//\\/\\\\}"; s="${s//\"/\\\"}"
  s="${s//$'\n'/\\n}"; s="${s//$'\r'/\\r}"; s="${s//$'\t'/\\t}"
  printf '"%s"' "$s"
}

# native_path gives the path as herdr-app sees it: unchanged on macOS and
# Linux, C:/Users/... (cygpath -m) for a /c/Users/... path on Windows.
native_path() {
  if [[ $windows -eq 1 ]] && command -v cygpath >/dev/null; then
    cygpath -m "$1"
  else
    printf '%s' "$1"
  fi
}

# local.json tells the panel where its binary and config are. openCommand is
# written only when AGENT_USAGE_OPEN_COMMAND is set, for a layout whose tab bar
# is not agent-usage-tabs; otherwise the mod's own default applies.
write_local_json() {
  local out="$1/local.json"
  {
    printf '{\n  "binary": %s,\n  "configDir": %s' "$(json_string "$(native_path "$bin")")" "$(json_string "$(native_path "$config_dir")")"
    if [[ -n "${AGENT_USAGE_OPEN_COMMAND:-}" ]]; then
      printf ',\n  "openCommand": %s' "$(json_string "$AGENT_USAGE_OPEN_COMMAND")"
    fi
    printf '\n}\n'
  } > "$out"
}

# A checkout without symlink support (Git for Windows' default) holds a link
# such as mods/agent-usage-tabs/model.js as a text file with the target path,
# which cp -L copies as is. Replace each such file with its target's contents.
# Without git (a release tarball) there is nothing to look up; the trailing
# || true keeps set -E's ERR trap from firing inside the process substitution.
materialize_links() {
  local rel="$1" tmp="$2" mode path target
  command -v git >/dev/null || return 0
  while read -r mode _ _ path; do
    [[ "$mode" == 120000 && ! -L "$repo/$path" ]] || continue
    target="$(dirname "$repo/$path")/$(cat "$repo/$path")"
    [[ -f "$target" ]] || die "$path links to a missing $target"
    cp "$target" "$tmp/${path#app/$rel/}"
  done < <(git -C "$repo" ls-files -s -- "app/$rel" 2>/dev/null || true)
}

stage_app() {
  local rel src dst tmp
  while IFS= read -r rel; do
    src="$repo/app/$rel"; dst="$app_home/$rel"
    tmp="$dst.tmp.$$"
    stage_target "$dst"
    mkdir -p "$(dirname "$dst")"
    if [[ -d "$src" ]]; then
      mkdir -p "$tmp"
      cp -RL "$src/." "$tmp/"
      materialize_links "$rel" "$tmp"
      # herdr-app writes its own gpui-kit.d.ts / jsconfig.json into mod folders;
      # the mods' tests are not part of what gets installed.
      find "$tmp" -type f \( -name gpui-kit.d.ts -o -name jsconfig.json -o -name '*.test.js' \) -delete
      if [[ "$rel" == "mods/agent-usage" ]]; then
        write_local_json "$tmp"
      fi
    else
      cp "$src" "$tmp"
    fi
    echo "$dst" >> "$manifest.new"
  done < <(sources)
}

check_mods() {
  local d failed=0
  for d in "$repo"/app/mods/*/; do
    herdr-app check "$app_home/mods/$(basename "$d")" || failed=1
  done
  return $failed
}

remove_recorded() {
  local path
  [[ -f "$manifest" ]] || return 0
  while read -r path; do
    case "$path" in
      "$app_home"/mods/agent-usage*|"$app_home"/layouts/agent-usage*|"$bin") rm -rf "$path" ;;
      *) echo "  skipping unexpected manifest entry $path" >&2 ;;
    esac
  done < "$manifest"
  rm -f "$manifest"
}

leave_layout() {
  # Don't pull a layout out from under the window: go back to main first.
  if herdr-app status 2>/dev/null | grep -q '"layout": "agent-usage'; then
    herdr-app "do" layout.switch '{"name":"main"}' >/dev/null || true
  fi
}

cmd_install() {
  preflight
  mkdir -p "$config_dir"
  rm -f "$manifest.new"
  targets=()
  staged=()
  backups=()
  states=()
  target_count=0
  set -E
  trap install_failed ERR
  : > "$manifest.new"
  seed_config
  stage_binary
  stage_app
  publish_staged
  if ! check_mods; then
    say "herdr-app check failed; rolling back this attempt"
    leave_layout || true
    install_failed 1
  fi
  mv -f "$manifest.new" "$manifest"
  trap - ERR
  set +E
  discard_backups
  say "installed (recorded in $manifest):"
  sed 's/^/  /' "$manifest"
  say "switch to it: herdr-app do layout.switch '{\"name\":\"agent-usage\"}'"
  say "back to stock: herdr-app do layout.switch '{\"name\":\"main\"}'"
}

cmd_uninstall() {
  [[ -f "$manifest" ]] || die "nothing recorded in $manifest"
  leave_layout
  remove_recorded
  say "removed. $config_dir/config.toml is kept (your accounts)."
}

cmd_status() {
  echo "herdr-app home: $app_home"
  echo "binary:         $bin"
  echo "config:         $config_dir/config.toml"
  if [[ -f "$manifest" ]]; then echo "installed:"; sed 's/^/  /' "$manifest"; else echo "installed:      nothing"; fi
}

case "${1:-}" in
  install) cmd_install ;;
  uninstall) cmd_uninstall ;;
  status) cmd_status ;;
  *) echo "usage: $0 install|uninstall|status" >&2; exit 2 ;;
esac
