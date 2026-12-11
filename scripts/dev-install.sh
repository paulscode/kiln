#!/usr/bin/env bash
# Pack Kiln for one architecture and sideload it onto a StartOS server over SSH.
#
#   scripts/dev-install.sh <ssh-host> [arch]
#
#   <ssh-host>  e.g. start9@my-server.local. The account needs passwordless sudo.
#   [arch]      x86_64, aarch64 or riscv64. Defaults to the server's own (`uname -m`).
#
# This is the development loop, not a release: it builds a single-architecture package in
# the repo root (make pack-*) and leaves builds/ alone. It needs no StartOS login, because
# start-cli on the server itself does the install.
#
# Environment, passed through to make: START_CLI, ICON, BUILDX_BUILDER.
# KILN_NO_START=1 installs without starting the service.
set -euo pipefail

host="${1:?usage: dev-install.sh <ssh-host> [arch]}"
arch="${2:-}"
cd "$(dirname "$0")/.."

ssh_run() { ssh -o BatchMode=yes "$host" "$@"; }

if [ -z "$arch" ]; then
  arch="$(ssh_run uname -m)"
fi
case "$arch" in
  x86_64 | amd64) arch=x86_64 target=pack-x86 ;;
  aarch64 | arm64) arch=aarch64 target=pack-arm ;;
  riscv64) target=pack-riscv ;;
  *)
    echo "dev-install: unsupported architecture '$arch'" >&2
    exit 1
    ;;
esac

pkg_id="$(sed -n "s/^  id: '\([a-z0-9-]*\)',\$/\1/p" startos/manifest/index.ts)"
s9pk="${pkg_id}_${arch}.s9pk"

echo "==> packing $s9pk"
make "$target"

echo "==> copying to $host"
# A private directory on the server, so nothing can swap the file before root installs it.
remote_dir="$(ssh_run 'mktemp -d /tmp/kiln-install.XXXXXX')"
scp -q -o BatchMode=yes "$s9pk" "$host:$remote_dir/$s9pk"

echo "==> installing"
# A package signed with a developer key needs --trust on servers that check the signer.
# Older start-cli builds do not know the flag, so only pass it where it exists.
ssh_run "
  trap 'rm -r -- \"$remote_dir\"' EXIT
  set -e
  trust=''
  if sudo start-cli package install --help 2>&1 | grep -q -- '--trust'; then trust='--trust'; fi
  sudo start-cli package install \$trust -s '$remote_dir/$s9pk'
"

if [ -z "${KILN_NO_START:-}" ]; then
  echo "==> starting"
  ssh_run "sudo start-cli package start $pkg_id" || true
fi

version="$(ssh_run "sudo start-cli package installed-version $pkg_id" 2>/dev/null | tr -d '"' || true)"
echo "==> $pkg_id ${version:-installed} on $host"
echo "    next: scripts/smoke.sh $host"
