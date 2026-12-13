<p align="center">
  <img src="icon.svg" alt="Kiln" width="128">
</p>

<h1 align="center">Kiln</h1>

<p align="center"><b>Native multi-architecture builds on your own StartOS servers.</b></p>

Kiln turns a [StartOS](https://start9.com) server into a native build node for
[`docker buildx`](https://docs.docker.com/build/builders/). Multi-architecture builds, StartOS
packages included, normally compile the foreign architecture under QEMU emulation, which is many
times slower than native. Add a Kiln server to a buildx builder on your workstation and those
builds run on the server's real CPU instead, with the build cache kept warm between builds.

For example, the aarch64 image of a StartOS package that compiles llama.cpp with CUDA, both
builds with an empty cache:

| Where the aarch64 image was built | Time |
| --- | --- |
| x86_64 workstation (Core i9-10850K, 20 threads), QEMU emulation | 2 h 49 min |
| Kiln on an aarch64 StartOS server (NVIDIA GB10) | 17 min |

Nothing in your projects changes. `docker buildx build --platform linux/arm64 …` and
`start-cli s9pk pack` work exactly as before; buildx sends each platform to the node that runs it
natively.

**Building a project on Kiln?** [docs/building-with-kiln.md](docs/building-with-kiln.md) covers
pointing builds, Makefiles and `start-cli` at a Kiln node, checking they ran natively, and what
each refusal means. It is written so a coding agent given this repository can follow it.

![Kiln's dashboard](docs/screenshots/overview.png)

## What you get

- **A BuildKit node on the server's own architecture**, reachable from your workstations over
  mutual TLS. Each workstation gets its own certificate, issued with a one-line command and
  revocable at any time.
- **A dashboard** with running builds and their live output, build history per project, cache and
  disk usage, connected workstations, and an activity log.
- **Limits that protect the rest of the server.** Cap the CPU and memory builds may use (changes
  apply to running builds), pause and resume builds, or freeze running steps in place. Builds
  take turns with the server's other heavy work (a language model, say): nothing is set aside
  while either is idle, builds give way the moment something else needs the memory, and while it
  is taken new builds wait with a clear "busy" message. A disk guard stops builds before the
  shared disk fills up.
- **Isolation.** Build steps get a private network that can reach the internet but not your LAN,
  the server's other services, or Kiln itself. They never see StartOS data or other services'
  volumes.
- **Notifications** to [ntfy](https://ntfy.sh) or any webhook (HMAC-signed) for failed, finished
  or long builds, and for guard and certificate events.
- **`kiln`, a small command-line helper** for running any command natively on a node, for
  example a test suite on real arm64 hardware.

## Architectures

Install Kiln on one server of each architecture you build for, and add them all to the same
builder.

| Architecture | Status |
| --- | --- |
| x86_64 | Tested on StartOS 0.4.3 |
| aarch64 | Tested on StartOS 0.4.3 (NVIDIA GB10) |
| riscv64 | **Untested.** The image is built, and its binaries were started once under QEMU, but no riscv64 server has run Kiln yet. If you have one, please try it and [open an issue](https://github.com/paulscode/kiln/issues) with what you find, working or not. |

A Kiln node builds only for its own architecture. It never falls back to emulation: a build for a
platform the node cannot run natively is refused.

## Getting started

1. Install Kiln on your StartOS server (0.4.3 or newer), either way:
   - from the PaulsCode.Com registry: in StartOS, **Marketplace → add registry →**
     `https://start9.paulscode.com`, then install **Kiln** (under Developer Tools);
   - or download `kiln-040.s9pk` from [Releases](https://github.com/paulscode/kiln/releases)
     and upload it with StartOS's **Sideload**. One file covers x86_64, aarch64 and riscv64.

   Open its dashboard; the password is under the service's **Actions → Dashboard Password**.
2. In the dashboard, go to **Clients → Add client**, name your workstation, and run the one-line
   command it shows on that workstation. The command creates a key that never leaves your
   machine, has Kiln sign it with the one-time code in the URL, and creates a buildx builder named
   `kiln` (or adds the node to one you name).
3. Build:

   ```sh
   docker buildx build --builder kiln --platform linux/arm64 .
   BUILDX_BUILDER=kiln start-cli s9pk pack       # StartOS packages
   docker buildx use kiln                        # or make it the default
   ```

To build several architectures natively, enroll the same workstation on each Kiln server with the
same builder name and "add to the existing builder" selected. The dashboard can also add your
workstation itself as a node for its own architecture.

Workstations need Docker with buildx, `curl` and `openssl`. The command uses the server's IP
address rather than its `.local` name, because buildx cannot resolve mDNS names.

### Running commands natively: `kiln`

[`cli/kiln`](cli/kiln) is a POSIX shell script; copy it anywhere on your `PATH`. It runs a command
in the current directory on a Kiln node, streams its output, copies results back and exits with
the command's own status:

```sh
kiln run -p linux/arm64 -i rust:1 -c /usr/local/cargo/registry -- cargo test
kiln run -p linux/arm64 -o dist -- make release      # copies ./dist back into ./kiln-out
kiln run --secret npm=$HOME/.npmrc -- npm ci         # files at /run/secrets/<id>, never stored
kiln nodes                                           # the builder's nodes and their platforms
kiln doctor                                          # check that every node answers
```

It is a thin wrapper over `docker buildx build`: the command runs as a build step, so it gets
BuildKit's caching, live output and Ctrl-C cancellation, and shows up in the dashboard like any
other build. `kiln run --help` lists every option.

## Troubleshooting

- **The enrollment command cannot connect.** Use an IP address, not the `.local` name, and check
  the Build Port interface in StartOS has a LAN address enabled.
- **`exec format error` during a build.** The builder has no node for that architecture; Kiln
  nodes never emulate. Add a node for it (or the workstation's own `local` node).
- **"this build node is busy".** Other services on the server are using the memory; builds are
  accepted again on their own once it is free. To let builds run anyway, set a fixed memory cap
  in **Settings**.
- **"paused: its disk is nearly full".** Free space on the server, or prune Kiln's cache from
  **Storage**.
- **A certificate is not accepted.** Renew it from **Clients** in the dashboard (or add the
  workstation again if it was revoked).
- **Builds are slow the first time.** A node's cache starts empty; later builds reuse it.
- **`ping` fails inside a build.** Build steps have no raw sockets (`CAP_NET_RAW`), so that one
  step cannot spoof another's network traffic. Use `curl` or `nc` instead.

[docs/building-with-kiln.md](docs/building-with-kiln.md) lists every refusal message.

## Security

A build is code execution on the Kiln server. Treat every client certificate like SSH access to a
sandbox on that machine, and only enroll machines you trust. Every enrolled workstation shares
one build engine: it can see the others' builds and shares their cache (see
[SECURITY.md](SECURITY.md#what-an-enrolled-workstation-can-do)), so build artifacts you sign on a
node only you use.

- The build port speaks mutual TLS with Kiln's own certificate authority, which never leaves the
  server. A connection without a valid, enrolled and unrevoked certificate never reaches BuildKit.
  Revoking a client drops its open connections at once. A workstation cannot attach to a build
  another workstation started, or take over its session stream.
- Enrollment codes are single-use, expire after 15 minutes and are rate-limited. The enrollment
  command pins the server's public key, so it cannot be redirected to another server.
- Build steps run in a separate network namespace behind firewall rules. By default they reach
  the internet only; the dashboard's **Settings → Build network** can allow your LAN, or share the
  service's network. Steps are kept off each other's ports and cannot spoof each other's
  traffic. If the private network cannot be set up, builds stay stopped rather than running
  with fewer protections.
- Kiln mounts only its own two volumes. Build secrets belong in BuildKit's `--secret` mounts;
  build arguments are visible to every enrolled workstation, and masked only in the dashboard.
- Both interfaces are LAN-only unless you publish them through StartOS. Do not expose the build
  port to the internet unless you mean to.

To report a vulnerability, see [SECURITY.md](SECURITY.md).

## How it works

A small Go daemon, `kilnd`, supervises [BuildKit](https://github.com/moby/buildkit) inside the
StartOS service container. It terminates TLS on the build port itself and splices authorised
connections, byte for byte, to BuildKit's local socket; BuildKit never listens on the network.
Build steps run under a cgroup `kilnd` controls (CPU cap, memory guard, freezer) and on a bridge
network behind its firewall rules. `kilnd` follows BuildKit's build history to keep its own
records, and serves the dashboard and its API. See [docs/architecture.md](docs/architecture.md).

## Building Kiln

Requirements: Docker with a buildx builder that can export OCI images (the `docker-container` or
`remote` driver; the plain `docker` driver cannot), Node 24, Go 1.26.8 or newer, `jq`, and
[`start-cli`](https://docs.start9.com/packaging/environment-setup.html) 3.0.0 or newer in a StartOS packaging
workspace (a `.startos/` directory in a parent folder).

```sh
make test                                    # go vet + go test, dashboard type check
BUILDX_BUILDER=<builder> make test-builds    # x86_64 only -> builds/<version>/kiln-040.s9pk
BUILDX_BUILDER=<builder> make release-builds # x86_64, aarch64 and riscv64 in one package
make verify                                  # what the package declares; checks SHA256SUMS
make help                                    # everything else
```

Releases go to `builds/<version>/` with a `SHA256SUMS`, which is signed offline
(`SHA256SUMS.asc` beside it). A signed release is never rebuilt in place.

With an x86_64 and an aarch64 Kiln node in the builder, Kiln builds those two images of itself
natively. Leave riscv64 nodes out of the builder you release with: the image cannot be built *on*
riscv64 (the dashboard's toolchain has no riscv64 build), so the riscv64 image has to come from
an x86_64 or aarch64 machine, under emulation.

The dashboard can be developed without a server: `npm --prefix web run dev` serves it against a
built-in mock (password `kiln`). [UPDATING.md](UPDATING.md) covers bumping BuildKit and the base
images; [AGENTS.md](AGENTS.md) lists the things that are easy to break.

## License

[MIT](LICENSE) © 2026 Paul Lamb. The service image also contains
[BuildKit](https://github.com/moby/buildkit), [runc](https://github.com/opencontainers/runc) and
the [CNI plugins](https://github.com/containernetworking/plugins) (Apache-2.0), and Alpine Linux
packages under their own licenses (git and iptables are GPL-2.0).
