#!/usr/bin/env bash
# End-to-end check of a Kiln install on a StartOS server you can SSH into.
#
#   scripts/smoke.sh <ssh-host>
#
#   <ssh-host>  e.g. start9@my-server.local. The account needs passwordless sudo.
#
# What it checks, and from where:
#   on the server      the package is installed and running; what StartOS's own health checks say
#   in the container   kilnd answers /healthz, /healthz/engine and /healthz/port; the image
#                      carries no QEMU emulators; BuildKit offers native platforms only
#   on the volume      store.json holds a dashboard password; runtime/addresses.json is
#                      well formed and lists somewhere to dial
#   from this machine  the build port accepts a TCP connection (and presents a certificate)
#
# Exit status is the number of failed checks. Warnings do not fail the run.
#
# Environment:
#   ALLOW_NO_ENGINE=1    report a stopped build engine as a warning (placeholder daemon)
#   KILN_BUILDKIT_ADDR   BuildKit address inside the container
#                        (default unix:///run/buildkit/buildkitd.sock)
set -uo pipefail

host="${1:?usage: smoke.sh <ssh-host>}"
cd "$(dirname "$0")/.."

pkg=kiln
sub=kiln-sub
ui_port=8371
vol="/media/startos/data/package-data/volumes/$pkg/data/main"
bk_addr="${KILN_BUILDKIT_ADDR:-unix:///run/buildkit/buildkitd.sock}"

fails=0
warns=0
pass() { printf '  \033[32mPASS\033[0m  %s\n' "$*"; }
fail() { printf '  \033[31mFAIL\033[0m  %s\n' "$*"; fails=$((fails + 1)); }
warn() { printf '  \033[33mWARN\033[0m  %s\n' "$*"; warns=$((warns + 1)); }
note() { printf '        %s\n' "$*"; }
section() { printf '\n\033[1m%s\033[0m\n' "$*"; }

on_host() { ssh -o BatchMode=yes "$host" "$@"; }
# Runs the script on stdin inside the service container. `attach` rather than `exec`:
# Uses `attach`, which every supported start-cli has. It writes a carriage return before the
# first line of output, hence the tr.
in_container() { on_host "sudo start-cli package attach $pkg -n $sub -- sh -s" | tr -d '\r'; }

for tool in ssh jq; do
  command -v "$tool" >/dev/null || { echo "smoke: $tool is required on this machine" >&2; exit 99; }
done

# ── on the server ──────────────────────────────────────────────────────────
section "Package ($host)"

arch="$(on_host uname -m 2>/dev/null)" || { echo "smoke: cannot reach $host over SSH" >&2; exit 99; }
os="$(on_host 'sed -n "s/^PRETTY_NAME=\"\(.*\)\"$/\1/p" /etc/os-release' 2>/dev/null)"
note "$os, $arch"

db="$(on_host "sudo start-cli db dump" 2>/dev/null | jq -c ".value.packageData.$pkg // empty" 2>/dev/null)"
if [ -z "$db" ]; then
  fail "$pkg is not installed"
  echo; echo "1 failed"; exit 1
fi

installed="$(on_host "sudo start-cli package installed-version $pkg" 2>/dev/null | tr -d '"')"
expected="$(./scripts/version.sh 2>/dev/null || true)"
if [ -n "$expected" ] && [ "$installed" = "$expected" ]; then
  pass "installed version $installed"
else
  warn "installed version is ${installed:-unknown}; this checkout is ${expected:-unknown}"
fi

started="$(jq -r '.statusInfo.started // empty' <<<"$db")"
if [ -n "$started" ]; then pass "running since $started"; else fail "the service is not running"; fi

section "Health checks, as StartOS reports them"
while IFS=$'\t' read -r id name result message; do
  [ -n "$id" ] || continue
  line="$name: $result${message:+ ($message)}"
  case "$result" in
    success) pass "$line" ;;
    starting | loading) warn "$line" ;;
    *)
      if [ "$id" = engine ] && [ -n "${ALLOW_NO_ENGINE:-}" ]; then warn "$line"; else fail "$line"; fi
      ;;
  esac
done < <(jq -r '.statusInfo.health // {} | to_entries[] | [.key, .value.name, .value.result, (.value.message // "")] | @tsv' <<<"$db")

tasks="$(jq -r '.tasks // {} | to_entries[] | select(.value.active) | "\(.value.task.severity): \(.value.task.reason)"' <<<"$db")"
[ -z "$tasks" ] || while IFS= read -r t; do note "open task, $t"; done <<<"$tasks"

# ── in the container ───────────────────────────────────────────────────────
section "Inside the service container"

probe_out="$(in_container <<EOF 2>/dev/null
echo "version=\$(kilnd version 2>/dev/null)"
echo "qemu=\$(ls /usr/bin /usr/local/bin 2>/dev/null | grep -c qemu)"
for p in healthz healthz/engine healthz/port; do
  if wget -q -T 5 -O /dev/null "http://127.0.0.1:$ui_port/\$p" 2>/dev/null; then echo "\$p=ok"; else echo "\$p=bad"; fi
done
echo "healthz_body=\$(wget -q -T 5 -O - http://127.0.0.1:$ui_port/healthz 2>/dev/null | tr -d '\n')"
EOF
)"
get() { sed -n "s|^$1=||p" <<<"$probe_out" | head -n 1; }

if [ -z "$probe_out" ]; then
  fail "could not run commands in the '$sub' subcontainer"
else
  upstream="$(./scripts/version.sh upstream 2>/dev/null || true)"
  if [ -n "$upstream" ] && [ "$(get version)" = "$upstream" ]; then
    pass "kilnd version $(get version)"
  else
    warn "kilnd version is '$(get version)'; this checkout builds '${upstream:-unknown}'"
  fi

  if [ "$(get healthz)" = ok ]; then pass "GET /healthz -> 200 $(get healthz_body)"; else fail "GET /healthz did not return 200"; fi
  if [ "$(get healthz/port)" = ok ]; then pass "GET /healthz/port -> 200"; else fail "GET /healthz/port did not return 200"; fi
  if [ "$(get healthz/engine)" = ok ]; then
    pass "GET /healthz/engine -> 200"
  elif [ -n "${ALLOW_NO_ENGINE:-}" ]; then
    warn "GET /healthz/engine is not 200: no build engine (allowed by ALLOW_NO_ENGINE)"
  else
    fail "GET /healthz/engine is not 200: the build engine is not running"
  fi

  if [ "$(get qemu)" = 0 ]; then pass "no QEMU emulators in the image"; else fail "$(get qemu) QEMU emulator binaries found in the image"; fi
fi

# Native platforms only. Ask the running engine; with none running (the placeholder
# daemon), start a throwaway buildkitd just long enough to ask it the same question.
platforms="$(in_container <<EOF 2>/dev/null
addr='$bk_addr'
if ! buildctl --addr "\$addr" debug workers >/dev/null 2>&1; then
  addr=unix:///run/kiln-smoke/buildkitd.sock
  mkdir -p /run/kiln-smoke /cache/.kiln-smoke
  buildkitd --root /cache/.kiln-smoke --addr "\$addr" --oci-worker-net=host >/tmp/kiln-smoke.log 2>&1 &
  bk=\$!
  i=0; while ! buildctl --addr "\$addr" debug workers >/dev/null 2>&1 && [ \$i -lt 20 ]; do sleep 1; i=\$((i+1)); done
  echo "source=throwaway"
else
  echo "source=engine"
fi
buildctl --addr "\$addr" debug workers -v 2>/dev/null | sed -n 's/^Platforms:[[:space:]]*/platforms=/p'
buildctl --addr "\$addr" debug workers -v 2>/dev/null | sed -n 's/.*worker\.snapshotter:[[:space:]]*/snapshotter=/p'
buildctl --addr "\$addr" debug workers -v 2>/dev/null | sed -n 's/.*worker\.network:[[:space:]]*/network=/p'
if [ -n "\${bk:-}" ]; then
  kill "\$bk" 2>/dev/null
  i=0; while kill -0 "\$bk" 2>/dev/null && [ \$i -lt 20 ]; do sleep 1; i=\$((i+1)); done
  rm -rf /cache/.kiln-smoke /run/kiln-smoke /tmp/kiln-smoke.log
fi
EOF
)"
plist="$(sed -n 's/^platforms=//p' <<<"$platforms" | head -n 1)"
case "$arch" in
  x86_64) native='^linux/(amd64|386)(/|$)' ;;
  aarch64) native='^linux/(arm64|arm)(/|$)' ;;
  riscv64) native='^linux/riscv64(/|$)' ;;
  *) native='^$' ;;
esac
if [ -z "$plist" ]; then
  fail "could not ask BuildKit which platforms it offers"
else
  foreign="$(tr ',' '\n' <<<"$plist" | grep -Ev "$native" | paste -sd, -)"
  src="$(sed -n 's/^source=//p' <<<"$platforms")"
  if [ -z "$foreign" ]; then
    pass "BuildKit offers native platforms only: $plist"
  else
    fail "BuildKit offers emulated platforms: $foreign"
    note "native: $(tr ',' '\n' <<<"$plist" | grep -E "$native" | paste -sd, -)"
  fi
  note "asked the ${src:-?} buildkitd; snapshotter $(sed -n 's/^snapshotter=//p' <<<"$platforms" | head -n 1), network $(sed -n 's/^network=//p' <<<"$platforms" | head -n 1)"
fi

# Build step containment: a real step must have no CAP_NET_RAW, and its port on the build
# bridge must be isolated from other steps'. Needs the running engine and internet access
# (it pulls busybox).
if [ "$(sed -n 's/^source=//p' <<<"$platforms")" = engine ]; then
  contain="$(in_container <<EOF 2>/dev/null
d=\$(mktemp -d)
printf 'FROM busybox\nRUN grep CapEff /proc/self/status && sleep 4\n' > "\$d/Dockerfile"
buildctl --addr '$bk_addr' build --frontend dockerfile.v0 --local context="\$d" --local dockerfile="\$d" \
  --no-cache --progress plain >"\$d/log" 2>&1 &
b=\$!
i=0; while [ -z "\$(ls /sys/class/net/kiln0/brif 2>/dev/null)" ] && [ \$i -lt 120 ]; do sleep 0.5; i=\$((i+1)); done
sleep 1
for p in /sys/class/net/kiln0/brif/*; do [ -e "\$p/isolated" ] && echo "port=\$(cat \$p/isolated)"; done
wait \$b; echo "rc=\$?"
sed -n 's/.*CapEff:[[:space:]]*\([0-9a-f]*\).*/capeff=\1/p' "\$d/log" | head -n 1
rm -rf "\$d"
EOF
)"
  capeff="$(sed -n 's/^capeff=//p' <<<"$contain")"
  if [ -z "$capeff" ]; then
    warn "could not run a test build step (no internet to pull busybox?)"
  elif [ $(( 0x$capeff & 0x2000 )) -eq 0 ]; then
    pass "build steps have no CAP_NET_RAW (CapEff $capeff)"
  else
    fail "build steps have CAP_NET_RAW (CapEff $capeff): the runc shim did not run"
  fi
  if ! grep -q '^port=' <<<"$contain"; then
    warn "saw no build step on the build bridge"
  elif ! grep -q '^port=0' <<<"$contain"; then
    pass "build steps' bridge ports are isolated"
  else
    fail "a build step's bridge port is not isolated"
  fi
fi

# ── on the volume ──────────────────────────────────────────────────────────
section "Files the wrapper writes"

# Only the length of the password ever leaves the server.
pw_len="$(on_host "sudo cat $vol/store.json" 2>/dev/null | jq -r '.uiPassword // "" | length' 2>/dev/null)"
if [ "${pw_len:-0}" -ge 16 ]; then
  pass "store.json holds a dashboard password ($pw_len characters)"
else
  fail "store.json is missing, unreadable, or has no usable uiPassword"
fi

addresses="$(on_host "sudo cat $vol/runtime/addresses.json" 2>/dev/null)"
if jq -e '(.buildPort | type == "number") and (.addresses | type == "array") and (has("hostname"))
          and all(.addresses[]; (.host | type == "string") and (.port | type == "number")
                                and (.kind | type == "string") and (.public | type == "boolean"))' \
  >/dev/null 2>&1 <<<"$addresses"; then
  pass "runtime/addresses.json is well formed (hostname $(jq -r '.hostname // "none"' <<<"$addresses"), build port $(jq -r .buildPort <<<"$addresses"))"
else
  fail "runtime/addresses.json is missing or malformed"
fi
count="$(jq -r '.addresses | length' <<<"$addresses" 2>/dev/null || echo 0)"
if [ "${count:-0}" -gt 0 ]; then
  pass "$count address(es) a workstation can dial"
  jq -r '.addresses[] | "\(.kind)\t\(if .public then "(public address)" else .host end)\t\(.port)"' <<<"$addresses" |
    while IFS=$'\t' read -r kind h p; do note "$kind  $h  port $p"; done
else
  fail "addresses.json lists no addresses"
fi
if jq -e 'any(.addresses[]; .host == "startos.internal" or .host == "localhost" or (.host | startswith("127.")) or (.host | startswith("fe80:")))' >/dev/null 2>&1 <<<"$addresses"; then
  fail "addresses.json lists an address no workstation can reach (loopback, link-local or the internal bridge)"
fi

# ── from this machine ──────────────────────────────────────────────────────
section "Build port, from this machine"

dial_host="$(jq -r '[.addresses[] | select(.public | not) | select(.kind == "ipv4")][0].host // empty' <<<"$addresses" 2>/dev/null)"
dial_port="$(jq -r '[.addresses[] | select(.public | not) | select(.kind == "ipv4")][0].port // empty' <<<"$addresses" 2>/dev/null)"
if [ -z "$dial_host" ]; then
  fail "no private IPv4 address to dial"
elif timeout 5 bash -c "exec 3<>/dev/tcp/$dial_host/$dial_port" 2>/dev/null; then
  pass "TCP connect to $dial_host:$dial_port"
  if command -v openssl >/dev/null; then
    cert="$(echo | timeout 8 openssl s_client -connect "$dial_host:$dial_port" -servername kiln -alpn h2 2>/dev/null | openssl x509 -noout -subject -enddate 2>/dev/null | paste -sd' ' -)"
    if [ -n "$cert" ]; then
      pass "TLS on the build port: $cert"
    else
      warn "the build port accepted the connection but offered no TLS certificate (placeholder daemon?)"
    fi
  fi
else
  fail "cannot connect to $dial_host:$dial_port from this machine"
fi

echo
if [ "$fails" -eq 0 ]; then
  printf '\033[32mAll checks passed\033[0m%s\n' "$([ "$warns" -gt 0 ] && echo " ($warns warning(s))")"
else
  printf '\033[31m%d check(s) failed\033[0m%s\n' "$fails" "$([ "$warns" -gt 0 ] && echo ", $warns warning(s)")"
fi
exit "$fails"
