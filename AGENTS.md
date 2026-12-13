# AGENTS.md

> **Here to *use* Kiln** (build a StartOS package's aarch64 image, or any image, natively on a
> Kiln node)? Read [docs/building-with-kiln.md](docs/building-with-kiln.md) instead. This file is
> for changing Kiln itself.

This is a StartOS service-package repository: it builds a `.s9pk` for StartOS 0.4. Unlike most packages it is also its own upstream. The daemon (`daemon/`, Go), the dashboard (`web/`) and the StartOS wrapper (`startos/`) live here together and ship as one image built by `./Dockerfile`.

The packaging guide is at <https://docs.start9.com/packaging>. Keep `README.md` (technical reference) and `instructions.md` (end-user help) in sync with your changes.

## Where things are, and what must change together

- `startos/` — the wrapper. It starts `kilnd`, publishes the two interfaces, and owns two small files the daemon reads: `store.json` (the dashboard password) and `runtime/addresses.json` (how workstations reach the build port).
- `daemon/` — `kilnd`: the dashboard's API, the build port's TLS, and the BuildKit engine it supervises.
- `web/` — the dashboard, embedded into `kilnd` at build time. `web/src/lib/api/types.ts` is the contract for every JSON shape the daemon serves; the Go structs in `daemon/internal/model` mirror it field for field. Change both in one commit. `docs/architecture.md` describes the daemon's pieces and the runtime contract.
- The daemon's runtime contract (ports, environment variables, file paths, health endpoints) is written twice: in `startos/utils.ts` and the `env` block of `startos/main.ts`, and as the daemon's own defaults. A port or path changed on one side only produces a service that starts and answers nothing.
- `assets/` is brand artwork and is never packed. `startos/assets/` is what `start-cli` packs as the package's assets.

## Do not

- **Do not read anything with `.const()` in `startos/main.ts`.** A reactive read there restarts `kilnd` when its value changes, and restarting `kilnd` stops the engine and cancels every running build. What changes at run time (the password, the server's addresses) is written to a file from an action or an init handler, and the daemon re-reads the file.
- **Do not add the `cache` volume to `startos/backups.ts`.** It is BuildKit's state: it can reach hundreds of gigabytes and all of it can be rebuilt.
- **Do not remove `host.IsolateBinfmt` from the engine's start, and do not ship `buildkit-qemu-*` in the image.** StartOS registers QEMU with the kernel for every container; `kilnd` mounts its own, empty `binfmt_misc` instance before starting BuildKit, and BuildKit is also given the native platform list explicitly. Without both, the node advertises foreign architectures and builds them emulated. `scripts/smoke.sh` checks the result.
- **Do not set `virtualNetworking`, and do not drop `userspaceFilesystems`.** The build bridge works without the first (it grants only `/dev/net/tun`, which nothing here uses). The second provides `/dev/fuse` for the fuse-overlayfs snapshotter BuildKit falls back to where overlayfs is refused.
- **Do not change the build port to `secure: { ssl: true }`.** `kilnd` serves its own TLS under one fixed server name; with `ssl: true` StartOS routes on the name the client asks for and refuses that one.
- **Do not write the package version anywhere but `startos/versions/current.ts`** (the `kiln` helper's `VERSION` in `cli/kiln` is bumped by hand with it; see UPDATING.md), and keep that line in the exact form `  version: '<upstream>:<revision>',`. `scripts/version.sh` parses it for the Makefile, the Dockerfile and the release folder name.
- **Do not `COPY` a new path in the Dockerfile without adding it to `.dockerignore`.** That file is an allowlist; a path missing from it is not in the build context.
- **Do not expect to build Kiln itself on riscv64.** The `web` stage runs on the build machine and Vite's native toolchain has no riscv64 build. The riscv64 image builds fine from x86_64 or aarch64.
- **Do not rebuild a release that has been signed.** `make test-builds` and `make release-builds` refuse when `builds/<version>/SHA256SUMS.asc` exists, because the signature covers the bytes already there. Bump the version instead.
- **Do not give a health check a function that can fail to return.** A run that never returns leaves the check frozen on its last answer. Wrap it in `bounded` (`startos/utils.ts`).
- **Do not add an explicit `osVersion` to the manifest.** start-sdk 5 stamps the StartOS version it requires (0.4.3); an explicit lower value would offer the package to servers that cannot run it.
- **Do not renumber `startos/i18n/dictionaries/default.ts`.** Translations are keyed by those indices. A new string takes the next free index and gets an entry in all four languages in `translations.ts`; `${name}` placeholders stay exactly as written.
- **Do not rename an action without clearing its task.** The install task's key is `kiln:dashboard-password`; a renamed action leaves the old task behind unless a migration calls `sdk.action.clearTask`.
- **Use `start-cli package attach` in scripts**, and strip the carriage return it writes before the first line of output.

## Build, test, release

- `make check` type-checks, lints and bundles `startos/`. `make test` runs `go vet`, `go test` and the dashboard's type check. `.github/workflows/ci.yml` runs the same gates plus an image build for each architecture; a check added to one belongs in the other.
- Packing needs a StartOS packaging workspace (a `.startos/` directory in a parent of this repo, made by `start-cli s9pk init-workspace`) and a Buildx builder that can export OCI, which the plain `docker` driver cannot. Choose one with `BUILDX_BUILDER=<name>`; the Makefile never picks.
- `make test-builds` (x86_64 only) and `make release-builds` (x86_64, aarch64 and riscv64 in one package) write `builds/<version>/kiln-040.s9pk` and `SHA256SUMS`. `SHA256SUMS` is signed on an offline machine and `SHA256SUMS.asc` copied in beside it. `builds/` is gitignored.
- `make web` stages the dashboard in `daemon/internal/webui/dist/` (gitignored apart from `.gitkeep`). Without it a local `kilnd` serves a placeholder page; the image always builds the real dashboard.

## What only a server can tell you

A clean type check and a successful pack say nothing about emulator isolation, the address filtering, the health-check messages or signal delivery. After changing `startos/`, the Dockerfile or the daemon's startup:

```sh
scripts/dev-install.sh start9@<server>   # packs that server's architecture and sideloads it
scripts/smoke.sh start9@<server>         # health, files, native-only platforms, the build port
```

No riscv64 server has run Kiln. Its image is built and its binaries are checked under emulation, nothing more; say so wherever riscv64 support is described.
