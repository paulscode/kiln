# How Kiln works

A reference for anyone changing Kiln. The JSON shapes are defined in
[`web/src/lib/api/types.ts`](../web/src/lib/api/types.ts) and mirrored in
[`daemon/internal/model`](../daemon/internal/model/model.go).

## Pieces

```
 workstation                          StartOS server (Kiln's service container)
 ───────────                          ──────────────────────────────────────────
 docker buildx ──mTLS──► build port ─► kilnd ──unix socket──► buildkitd ──► build steps
                         (8372)        │                                     (cgroup kiln/builds,
 browser ──HTTPS──► StartOS proxy ──► dashboard + API (8371)                  bridge kiln0)
```

`kilnd` (`daemon/`) is the only process StartOS starts. It:

- **supervises `buildkitd`** (`internal/engine`): writes `buildkitd.toml` from the settings,
  starts it, restarts it with backoff when it dies, and reports its state. BuildKit is given the
  native platform list explicitly, and `kilnd` mounts a private, empty `binfmt_misc` first, so the
  host's QEMU emulators are invisible to builds.
- **owns the build port** (`internal/frontdoor`): terminates TLS with Kiln's own CA
  (`internal/pki`). A gRPC client (ALPN `h2`, or no ALPN and an HTTP/2 preface, as buildx's remote
  driver sends) must present an enrolled, unrevoked certificate (`internal/clients`), and is then
  spliced byte for byte to BuildKit's socket. A tap reads each request before it is passed on
  (`tap.go`, `claims.go`): the build ref of each `Solve` request is how builds are attributed to
  workstations, and the build and session ids named in each request are claimed by the first
  workstation to use them. A request naming another workstation's id (or the ref of a build Kiln
  recorded for another), a `Solve` while the disk guard holds, a header block that does not open
  a new stream, or anything the tap cannot parse or grpc-go would refuse closes the connection.
  (Pauses and the memory guard refuse new connections only, so a bake's running targets finish.) Anything else is HTTP/1.1 and
  reaches only the enrollment endpoints.
- **governs build steps** (`internal/governor`, `internal/runcshim`): BuildKit runs the shim
  (`/usr/local/bin/kiln-runc`, a link to `kilnd`) in place of runc; for `run`/`create`/`exec` the
  shim removes `CAP_NET_RAW` from the container's process and moves itself into
  `kiln/builds/runc`, so runc creates each container's cgroup next to it under `kiln/builds`. The CPU cap (`cpu.max`),
  memory cap (`memory.max`, recomputed every 2 s in automatic mode) and process limit apply there,
  live. Pausing with freeze freezes each container's cgroup, never runc's.
- **firewalls the build network** (`internal/netpolicy`): build steps sit on the `kiln0` bridge
  (`10.212.0.0/16`). `KILN-IN` rejects anything from the bridge to the service container itself;
  in isolated mode `KILN-FWD` rejects private, link-local, CGNAT, loopback, multicast and reserved
  ranges and the server's own public IPv4 addresses (from `addresses.json`), except DNS to the
  container's resolver. Every port on the bridge is set `isolated` (checked four times a second),
  so steps reach the gateway but not each other. If the rules cannot be installed, the engine
  stays down.
- **records builds** (`internal/builds`): follows `ListenBuildHistory` and each build's `Status`
  stream, keeps steps, output (gzip, capped per build) and statistics under `/data/history`, and
  serves live per-build event streams.
- **looks after the disk** (`internal/storage`): cache measurement, prunes, its own
  garbage-collection runs, and the disk guard.
- **serves the dashboard** (`internal/api`, `internal/webui`): the Svelte app from `web/` is
  embedded in the binary.

## Runtime contract

Environment (all optional; the StartOS wrapper sets the first seven):

| Variable | Default | Meaning |
| --- | --- | --- |
| `KILN_DATA_DIR` | `/data` | settings, PKI, clients, history, sessions (backed up) |
| `KILN_CACHE_DIR` | `/cache` | BuildKit's state (never backed up) |
| `KILN_UI_ADDR` | `:8371` | dashboard and API, plain HTTP (StartOS terminates TLS) |
| `KILN_BUILD_ADDR` | `[::]:8372` | build port, Kiln's own TLS |
| `KILN_STORE_FILE` | `$KILN_DATA_DIR/store.json` | `{"uiPassword": "…"}`, written by StartOS actions |
| `KILN_ADDRESSES_FILE` | `$KILN_DATA_DIR/runtime/addresses.json` | written by the wrapper's init |
| `KILN_NODE_NAME` | hostname | default display name |
| `KILN_BUILDKIT_SOCKET` | `/run/buildkit/buildkitd.sock` | BuildKit's socket |
| `KILN_RUN_DIR` | `/run/kiln` | generated `buildkitd.toml`, pid file |
| `KILN_BUILDKITD` | `buildkitd` | the BuildKit daemon binary |
| `KILN_RUNC`, `KILN_RUNC_SHIM` | `buildkit-runc`, `/usr/local/bin/kiln-runc` | real runc, and the shim BuildKit runs instead (a link to `kilnd`; its file name must be `kiln-runc`, which is how `kilnd` knows to act as the shim) |
| `KILN_CGROUP_ROOT` | `/sys/fs/cgroup` | where the `kiln/` cgroup tree is made (`KILN_BUILDS_CGROUP` tells the shim its path) |
| `KILN_LOG_LEVEL` | `info` | `debug`, `info`, `warn`, `error` |

`kilnd` re-reads `store.json` and `addresses.json` when they change, so neither a new password
nor a new address restarts the daemon (which would cancel running builds).

`addresses.json`:

```json
{
  "hostname": "my-server.local",
  "buildPort": 8372,
  "addresses": [
    { "host": "192.168.1.50", "port": 8372, "kind": "ipv4", "public": false },
    { "host": "my-server.local", "port": 8372, "kind": "mdns", "public": false }
  ]
}
```

Off-box addresses only; `port` is the external port StartOS assigned.

Health endpoints, unauthenticated, on the UI port:

- `GET /healthz` → `200` once the HTTP server is up.
- `GET /healthz/engine` → `200 {"state":"running"}` or `200 {"state":"paused","pauseReason":…}`;
  otherwise `503 {"state":…, "message":…}`.
- `GET /healthz/port` → `200` while the build port is listening.

On `SIGTERM`, `kilnd` closes the build port and gives BuildKit 20 s to stop before killing it.

## Build port endpoints (HTTP/1.1, no client certificate)

| Method | Path | |
| --- | --- | --- |
| `GET` | `/enroll/{code}?builder=&node=&mode=auto\|create\|append&local=0\|1&host=&port=` | the enrollment shell script |
| `POST` | `/enroll/{code}` | body: a PEM certificate request. Returns the client certificate then the CA certificate (PEM), or JSON with `Accept: application/json`. Consumes the code. |
| `GET` | `/ca.pem` | the CA certificate |

The dashboard composes the one-liner:

```sh
curl -fsSk --pinnedpubkey 'sha256//…' 'https://192.168.1.50:8372/enroll/K7QF-2M9X-HD4P?builder=kiln&node=my-server-arm64&mode=create&host=192.168.1.50&port=8372' | sh
```

`-k` skips CA validation (the workstation does not know Kiln's CA yet) while `--pinnedpubkey` still
authenticates the server. The TLS server name is always `kiln`; buildx is given it as
`servername=kiln`, so certificates never depend on the server's addresses.

## Dashboard API

Base path `/api/v1` on the UI port. Cookie session (`kiln_session`), and every non-GET request
must carry `X-Kiln-CSRF` with the token from `GET /session`. Routes are registered in
[`daemon/internal/api/server.go`](../daemon/internal/api/server.go); the global event stream
(`GET /events`) and per-build stream (`GET /builds/{id}/events`) are described in `types.ts`. The
per-build stream replays the steps and output so far on every connection, then follows live, then
sends `end` and closes.
