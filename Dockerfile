# Kiln's service image: the control daemon (kilnd) and the BuildKit engine it supervises.
#
# One Dockerfile serves linux/amd64, linux/arm64 and linux/riscv64, from a build machine of
# any of the three. The two compile stages run on the build machine's own platform and
# cross-compile, so the only thing that ever runs under emulation is the final stage's one
# `apk add`.
#
# `start-cli s9pk pack` drives it once per architecture, roughly:
#
#   docker buildx build . -f Dockerfile --platform=linux/<arch> --build-arg ARCH=<arch> \
#     --output=type=oci,dest=-
#
# No `# syntax=` line on purpose: the frontend built into BuildKit is enough, and pulling one
# would add a registry round trip (and a moving part) to every build.
#
# Base images are pinned by the digest of their multi-arch index. To bump one:
#
#   docker buildx imagetools inspect <image>:<tag>     # copy the top-level "Digest:"
#
# and check the result still lists linux/amd64, linux/arm64 and linux/riscv64.
ARG ALPINE=alpine:3.24@sha256:f59abe656b692d901e184be3445e084786602108599d2a51d229c0f5a48c71bf
# Go 1.26.8 or newer: BuildKit v0.35.2's go.mod requires it and kilnd imports BuildKit's API.
ARG GOLANG=golang:1.26-alpine@sha256:7092ef53ed1c692a612acc4547cd4f7779deff8936f5e12bd0da12e61fc06b95
# The engine. Bump the tag and the digest together; see UPDATING.md.
ARG BUILDKIT=moby/buildkit:v0.35.2@sha256:806a47f64ca083ba5729962932a9a5221cce2caf09948e20e671161835091f0c

# ── Dashboard: static bundle, identical for every architecture ─────────────────────────────
# Alpine's own Node 24 rather than the node image. This stage runs on the *build* machine.
# Vite's native toolchain has no riscv64 build, so Kiln itself cannot be built on a riscv64
# machine (or a builder whose node for this stage is riscv64); build it from x86_64 or
# aarch64. The riscv64 *image* builds fine from either.
FROM --platform=$BUILDPLATFORM ${ALPINE} AS web
RUN apk add --no-cache nodejs npm
WORKDIR /src/web
COPY web/package.json web/package-lock.json ./
RUN --mount=type=cache,target=/root/.npm npm ci --no-audit --no-fund
COPY web/ ./
RUN npm run build

# ── Daemon: cross-compiled for the target, with the dashboard embedded ──────────────────────
FROM --platform=$BUILDPLATFORM ${GOLANG} AS daemon
WORKDIR /src/daemon
# go.sum is matched by a glob so a daemon without dependencies (no go.sum) still builds.
COPY daemon/go.mod daemon/go.su[m] ./
# No cache mounts for Go in this image: cache mounts are shared by every build on a BuildKit
# node, and Go trusts its module and build caches on read, so another client's build could
# plant code in a release. The downloaded modules are verified against go.sum and cached as
# an ordinary layer instead. (npm's cache is safe to share: npm ci checks every package
# against the lockfile's integrity hashes.)
RUN go mod download && go mod verify
COPY daemon/ ./
COPY --from=web /src/web/dist/ ./internal/webui/dist/
# The version comes from the StartOS version file, the one place it is written.
COPY scripts/version.sh /src/scripts/version.sh
COPY startos/versions/current.ts /src/startos/versions/current.ts
ARG TARGETARCH
RUN version="$(sh /src/scripts/version.sh upstream)" \
 && CGO_ENABLED=0 GOOS=linux GOARCH="$TARGETARCH" \
    go build -trimpath -ldflags "-s -w -X main.version=${version}" -o /out/kilnd ./cmd/kilnd

# ── Engine binaries for the target platform (nothing is executed in this stage) ─────────────
FROM ${BUILDKIT} AS buildkit

# ── Runtime ────────────────────────────────────────────────────────────────────────────────
FROM ${ALPINE}

LABEL org.opencontainers.image.title="Kiln" \
      org.opencontainers.image.description="A native build node for docker buildx, packaged for StartOS" \
      org.opencontainers.image.source="https://github.com/paulscode/kiln" \
      org.opencontainers.image.licenses="MIT"

# The same runtime packages as the upstream BuildKit image, minus the SSH server and openssl:
#   git, openssh-client   BuildKit shells out to them for git and ssh build contexts
#   pigz, xz              layer (de)compression
#   iptables, ip6tables   NAT for the build bridge; Alpine's nft-backed flavour, as upstream
#   fuse3, fuse-overlayfs fallback snapshotter where the kernel refuses overlayfs
# This is the image's only RUN, because it is the only step that executes target-architecture
# code (under emulation when cross-building).
RUN apk add --no-cache \
      ca-certificates fuse-overlayfs fuse3 git ip6tables iptables openssh-client pigz xz \
 && ln -s fusermount3 /usr/bin/fusermount \
 && ln -s kilnd /usr/local/bin/kiln-runc \
 && mkdir -p /data /cache

# buildkitd, buildctl, runc and the CNI plugins bridge networking needs. The upstream image's
# buildkit-qemu-* emulators are deliberately left behind: with them on the PATH the worker
# advertises foreign platforms, and a Kiln node must only ever offer what it builds natively.
COPY --from=buildkit \
     /usr/bin/buildkitd \
     /usr/bin/buildctl \
     /usr/bin/buildkit-runc \
     /usr/bin/buildkit-cni-* \
     /usr/bin/

# kilnd is also the runc shim BuildKit runs in place of runc (/usr/local/bin/kiln-runc, a
# link made above): it drops CAP_NET_RAW and places each build step under Kiln's cgroup.
COPY --from=daemon /out/kilnd /usr/local/bin/kilnd

ENV KILN_DATA_DIR=/data \
    KILN_CACHE_DIR=/cache

ENTRYPOINT ["kilnd"]
CMD ["serve"]
