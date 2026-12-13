# Building with Kiln

How to use a Kiln build node from another project: a StartOS package, a multi-architecture image,
or a test suite that should run on real hardware. Written so that a coding agent pointed at this
repository can do it without further instructions.

**In one sentence:** a Kiln node is an ordinary `docker buildx` node that builds its own CPU
architecture natively, so to use it you build with a buildx builder that contains it, typically
by setting `BUILDX_BUILDER`.

Why it matters: an aarch64 StartOS package that compiles CUDA code took 2 h 49 min under QEMU
on an x86_64 workstation, and 17 min on a Kiln node (both builds with an empty cache). If a
build that used to take hours now takes minutes, it ran natively.

## 1. Find the builder

Kiln does not install anything on the workstation. Enrolling a workstation (a person does that
once, from the Kiln dashboard) creates a buildx builder, named `kiln` unless they chose another
name, whose nodes are Kiln servers.

```sh
docker buildx ls
```

A Kiln node is a node of a builder with the `remote` driver and a `tcp://<ip>:8372` endpoint
(8372 is Kiln's build port; StartOS may assign another). Its node name is the server's name plus
its architecture, for example `my-server-arm64`. Its platform list contains only what the server
runs natively: `linux/arm64` on aarch64; `linux/amd64` (with `/v2`, `/v3`, `linux/386`) on
x86_64. A builder can also contain a `local` node (`docker-container://buildx_buildkit_kiln-local0`)
that builds the workstation's own architecture.

If there is no such builder, stop and ask the person to add this workstation as a client in the
Kiln dashboard. Do not try to create one: enrollment needs a one-time code from the dashboard.

Check that it answers:

```sh
docker buildx inspect <builder> --bootstrap   # every node should say "Status: running"
```

If the [`kiln` helper](../cli/kiln) is installed, `kiln nodes` and `kiln doctor` show the same in
one line per node.

## 2. Build a StartOS package

`start-cli s9pk pack` builds each architecture's image with `docker buildx build
--platform=linux/<arch>` on the builder named by `BUILDX_BUILDER`. Point it at the Kiln builder:

```sh
BUILDX_BUILDER=kiln start-cli s9pk pack --arch=aarch64      # the arm64 image only
BUILDX_BUILDER=kiln start-cli s9pk pack                     # every architecture the manifest lists
```

For a package with several architectures in one `.s9pk`, the builder needs a node for **each**
of them: for example a Kiln aarch64 node plus the workstation's own `local` node for x86_64, or
a Kiln node of each architecture. buildx sends each platform to the node that runs it.

Most packages build through a Makefile. Before running it, look for how it chooses a builder:

```sh
grep -nE 'BUILDX_BUILDER|--builder|buildx (use|create)|^BUILDER' Makefile *.mk scripts/* 2>/dev/null
```

- It passes `BUILDX_BUILDER` through, or sets nothing: run `BUILDX_BUILDER=kiln make <target>`.
- It has a variable such as `BUILDER ?= myproject` and sets `BUILDX_BUILDER=$(BUILDER)`: override
  the variable, `make <target> BUILDER=kiln`. A `builder` target that creates an emulation
  builder (`docker buildx create --driver docker-container …`) is then not needed; skip it.
- It runs `docker buildx use <name>` or `create --use`: that changes the workstation's default
  builder for everything. Don't edit the project to change it; ask the person, or build with the
  explicit variable instead.

Do not edit a project's build files to hard-code Kiln unless asked. The override is the whole
change.

## 3. Check that it really built natively

- In the build output, a `RUN` step on a Kiln node runs at native speed and `uname -m` inside it
  prints the node's architecture. A quick check:

  ```sh
  printf 'FROM alpine\nRUN uname -m\n' | docker buildx build --builder kiln --platform linux/arm64 --no-cache -
  ```

  prints `aarch64` in well under a second of `RUN` time.
- The build appears in the Kiln dashboard under **Builds**, attributed to this workstation, with
  its steps and output.
- A Kiln node **never** falls back to emulation. A builder with no node for a requested platform
  fails, typically with `exec /bin/sh: exec format error`. That error means "add a node for this
  architecture" (or build that architecture elsewhere), not a problem with the project.

The first build on a node is cold: it pulls base images and fills the cache. Later builds of the
same project reuse the node's cache and are much faster.

## 4. Run a command natively: `kiln run`

For things that are not image builds (a test suite on arm64, a native compile), the
[`kiln` helper](../cli/kiln) runs a command from the current directory as a one-step build:

```sh
kiln run -p linux/arm64 -i rust:1 -c /usr/local/cargo/registry -- cargo test
kiln run -p linux/arm64 -o dist -- make release      # copies ./dist back to ./kiln-out
```

It exits with the command's own status. `kiln run --help` lists the options (image, cache
directories, secrets, environment, outputs). Use `--secret id=path` for credentials, never `-e`:
environment values are recorded with the build.

## 5. When a build is refused

Kiln answers with a gRPC status and a message starting `kiln:`; buildx prints both.

| Message | Meaning | What to do |
| --- | --- | --- |
| `FailedPrecondition: kiln: this build node is paused by its owner` | The owner paused builds. | Ask the person; do not work around it. |
| `FailedPrecondition: kiln: this build node is busy: other services on it are using the memory builds need` | The server is lending its memory to other work (often a language model). Builds are accepted again on their own once it is free. | Wait and retry later, or ask. Do not change Kiln's settings to force it. |
| `FailedPrecondition: kiln: this build node is paused: its disk is nearly full` | The disk guard is holding builds. | Tell the person; they can free space from the dashboard's **Storage** page. |
| `Unavailable: kiln: the build engine is …, try again shortly` | The engine is starting or restarting. | Retry after a minute. |
| `Unauthenticated: kiln: a client certificate is required` | The builder has no certificate for this node. | The workstation is not enrolled on this node; ask the person to enroll it. |
| `PermissionDenied: kiln: this client certificate is not accepted: …` | The certificate was revoked or has expired. | Ask the person to renew or re-add the client in the dashboard. |
| connection timeout or refused to `tcp://…:8372` | Wrong address, server off, or a `.local` name. | Check the endpoint is an IP (buildx cannot resolve `.local`) and the server is up. |
| `existing instance for "…" but has mismatched driver` | Someone tried to add a Kiln node to a non-`remote` builder. | Use the Kiln builder, or a new builder name. |

Two failures carry no `kiln:` message:

- **`error reading from server: EOF` or a reset connection** as a build starts: Kiln closed the
  connection, either because the disk guard tripped while this connection was already open
  (retry, and expect the refusal above), or because the request named a build or session that
  belongs to another workstation. The owner's dashboard shows the reason under **Activity**.
- **`ping: permission denied` (or "operation not permitted")** in a `RUN` step: build steps have
  no raw sockets on a Kiln node. Do not ping from a build; use `curl` or `nc` to test reachability.

A build can also fail part-way with a message from Kiln's memory guard (a step killed because
another service claimed the memory), or be canceled from the dashboard. Retrying later is right
in both cases.

## 6. Etiquette

- The node is a shared machine. Do not prune its cache, change its settings, or cancel other
  people's builds; those are the owner's controls, in the dashboard.
- Canceling a build from your side (Ctrl-C on `docker buildx build`) is fine and frees the node.
- Everyone enrolled on a node shares its engine and cache, and can see each other's builds and
  build arguments. Pass credentials with `--secret`, never as build arguments or `-e`.
- Large builds (CUDA, Rust, C++) are what Kiln is for, but the first one is cold; say so if you
  are timing anything.

## A snippet for your project's AGENTS.md

```markdown
## Building the aarch64 image

Build the arm64 half natively on a Kiln node (https://github.com/paulscode/kiln) instead of under
emulation: `BUILDX_BUILDER=kiln make <target>` (or `make <target> BUILDER=kiln` where the Makefile
names its builder). Check the builder first with `docker buildx inspect kiln --bootstrap`. If the
build is refused, see https://github.com/paulscode/kiln/blob/main/docs/building-with-kiln.md#5-when-a-build-is-refused.
```
