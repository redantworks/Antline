#!/usr/bin/env bash
# Installs Antline on one Linux host: binary, system users, runtime and data
# directories, systemd units, and environment files. Run as root from anywhere
# after `make build` has produced bin/antline. It does not start any service.
#
# Existing files in /etc/antline are kept. Empty secrets are generated once.
set -euo pipefail

readonly BIN_SRC="bin/antline"
readonly BIN_DST="/usr/local/bin/antline"
readonly ENV_DIR="/etc/antline"
readonly UNIT_DIR="/etc/systemd/system"
readonly UNITS=(
  antline-api.service
  antline-worker.service
  antline-runner-agent.service
  antline-runner-verify.service
  antline-installer.service
)
readonly SOCKETS=(
  antline-runner-agent.socket
  antline-runner-verify.socket
  antline-installer.socket
)
readonly AGENT_CLIS=(claude codex opencode muse agy)
readonly VERIFY_TOOLS=(go bun git)

die() { echo "install: $*" >&2; exit 1; }
warn() { echo "warning: $*" >&2; }

[[ $EUID -eq 0 ]] || die "run as root (for example: sudo deploy/install.sh)"

cd "$(dirname "$0")/.."
[[ -x $BIN_SRC ]] || die "$BIN_SRC not found; run 'make build' first"
for cmd in install openssl runuser systemctl systemd-sysusers systemd-tmpfiles; do
  command -v "$cmd" >/dev/null || die "missing command: $cmd"
done

echo "==> binary"
install -m 0755 -o root -g root "$BIN_SRC" "$BIN_DST"

echo "==> users and groups"
install -m 0644 -o root -g root deploy/sysusers.d/antline.conf /etc/sysusers.d/antline.conf
systemd-sysusers /etc/sysusers.d/antline.conf

echo "==> directories"
install -m 0644 -o root -g root deploy/tmpfiles.d/antline.conf /etc/tmpfiles.d/antline.conf
systemd-tmpfiles --create /etc/tmpfiles.d/antline.conf
for dir in /run/antline/agent:750:root:antline \
           /run/antline/verify:750:root:antline \
           /run/antline/install:750:root:antline \
           /opt/antline/cli:755:antline-installer:antline-installer \
           /var/lib/antline:750:antline:antline \
           /var/lib/antline-agent:750:root:antline-agent \
           /var/lib/antline-agent/antline-jobs:700:antline-agent:antline-agent \
           /var/lib/antline-verify:750:root:antline-verify \
           /var/lib/antline-verify/antline-jobs:700:antline-verify:antline-verify; do
  IFS=: read -r path mode owner group <<<"$dir"
  [[ "$(stat -c '%a:%U:%G' "$path")" == "$mode:$owner:$group" ]] \
    || die "$path does not have mode $mode $owner:$group"
done

# The env template's value for KEY, or nothing when absent.
env_value() { sed -n "s/^$2=//p" "$1" | head -n 1; }

# Fills KEY= (empty) with a fresh random value. Values never reach the terminal
# or the arguments of any program, which every user can read in /proc: the file
# is rewritten with shell builtins only.
fill_secret() {
  local file=$1 key=$2 value line content=""
  grep -q "^${key}=\$" "$file" || return 0
  value=$(openssl rand -base64 32)
  while IFS= read -r line || [[ -n $line ]]; do
    [[ $line == "$key=" ]] && line+=$value
    content+=$line$'\n'
  done <"$file"
  printf '%s' "$content" >"$file" # in place: owner and mode stay
  echo "    generated $key"
}

echo "==> environment files in $ENV_DIR"
install -d -m 0750 -o root -g root "$ENV_DIR"
install_env() { # template dest mode
  if [[ -e $2 ]]; then
    echo "    kept $2"
    return
  fi
  install -m "$3" -o root -g root "$1" "$2"
  echo "    wrote $2"
}
install_env deploy/env/antline.env.example "$ENV_DIR/antline.env" 0600
install_env deploy/env/runner-agent.env.example "$ENV_DIR/runner-agent.env" 0644
install_env deploy/env/runner-verify.env.example "$ENV_DIR/runner-verify.env" 0644
install_env deploy/env/runner-install.env.example "$ENV_DIR/runner-install.env" 0644
fill_secret "$ENV_DIR/antline.env" ANTLINE_MASTER_KEY
fill_secret "$ENV_DIR/antline.env" JWT_SECRET
if grep -q "CHANGE_ME\|^ALLOWED_EMAILS=\$" "$ENV_DIR/antline.env"; then
  warn "edit $ENV_DIR/antline.env before starting: DATABASE_URL, OIDC_*, ALLOWED_EMAILS, URLs"
fi

echo "==> systemd units"
for unit in "${UNITS[@]}" "${SOCKETS[@]}"; do
  install -m 0644 -o root -g root "deploy/systemd/$unit" "$UNIT_DIR/$unit"
done
systemctl daemon-reload
systemctl enable "${SOCKETS[@]}" "${UNITS[@]}"

# Reports tools a service user cannot find on its PATH. Only warns: installing
# agent CLIs and toolchains is a manual step.
check_tools() { # account path tool...
  local account=$1 path=$2 tool
  shift 2
  local home
  home=$(getent passwd "$account" | cut -d: -f6)
  for tool in "$@"; do
    runuser -u "$account" -- env -i HOME="$home" PATH="$path" \
      sh -c 'command -v "$1" >/dev/null' sh "$tool" \
      || warn "$tool is not on the PATH of $account ($path)"
  done
}

echo "==> tools"
check_tools antline /usr/local/bin:/usr/bin:/bin git
# The agent runner also searches the directory CLIs are installed to from the web.
check_tools antline-agent "$(env_value "$ENV_DIR/runner-agent.env" PATH):/opt/antline/cli/bin" "${AGENT_CLIS[@]}"
check_tools antline-verify "$(env_value "$ENV_DIR/runner-verify.env" PATH)" "${VERIFY_TOOLS[@]}"

cat <<MSG

Installed. Nothing has been started. Next:
  1. Edit $ENV_DIR/antline.env (database, OIDC, ALLOWED_EMAILS, URLs).
  2. Install the verify toolchains root-owned, in /usr/local or
     /opt/antline/verify/bin (see the warnings above). Agent CLIs can be installed
     from the CLIs page, or root-owned in /opt/antline/agent/bin. Check PATH in
     $ENV_DIR/runner-*.env if they were kept from an older install.
  3. Start: systemctl start antline-runner-agent.socket antline-runner-verify.socket antline-installer.socket antline-runner-agent antline-runner-verify antline-installer antline-worker antline-api
  4. Logs: journalctl -u antline-api -f
MSG
