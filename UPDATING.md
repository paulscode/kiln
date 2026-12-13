# Updating

How to move Kiln to new versions of what it is built from, and how to cut a release.

## The version

The release version is written in one place: `version` in `startos/versions/current.ts`
(`0.1.0:0` → release folder `builds/0.1.0.0/`, daemon version `0.1.0`). For a new release:

1. Move the current `current.ts` to a file named for its version (for example
   `startos/versions/v0.1.0_0.ts`, export renamed to `v_0_1_0_0`) and add it to `other` in
   `startos/versions/index.ts`.
2. Write a new `current.ts` with the new version, release notes in all five languages, and a
   migration if stored data changed shape.
3. Update the `kiln` helper's `VERSION` in `cli/kiln` if it changed.

## BuildKit

The engine is pinned in the `Dockerfile` by tag and digest (`ARG BUILDKIT=`), and the daemon
imports BuildKit's API from the same version (`daemon/go.mod`). Bump them together:

```sh
gh release view -R moby/buildkit --json tagName -q .tagName       # e.g. v0.36.0
docker buildx imagetools inspect moby/buildkit:v0.36.0             # copy the top-level Digest
cd daemon && go get github.com/moby/buildkit@v0.36.0 && go mod tidy
```

Check that the image index still lists `linux/amd64`, `linux/arm64` and `linux/riscv64`, and that
BuildKit's `go.mod` does not require a newer Go than the `golang` image pin. Then read the
release notes for changes to:

- `buildkitd.toml` keys that `daemon/internal/engine` writes (`worker.oci`, `gcpolicy`,
  `networkMode`, `bridgeName`, `bridgeSubnet`, `platforms`, `defaultCgroupParent`, `binary`);
- the control API Kiln uses (`ListenBuildHistory`, `Status`, `DiskUsage`, `Prune`,
  `ListWorkers`, `Info`, `UpdateBuildHistory`);
- the binaries copied from the image (`buildkitd`, `buildctl`, `buildkit-runc`,
  `buildkit-cni-*`).

## Base images

Alpine and Go are pinned by the digest of their multi-arch index (`ARG ALPINE=`, `ARG GOLANG=`).

```sh
docker buildx imagetools inspect alpine:3.24
docker buildx imagetools inspect golang:1.26-alpine
```

Copy the top-level `Digest:` and confirm the three platforms are listed.

The runtime packages (`apk add` in the Dockerfile) are not pinned: each build takes the current
ones from the pinned Alpine release's repository, which are signed by Alpine. Two builds of the
same commit can therefore differ in those packages; rebuild to pick up their security fixes.

The CI actions in `.github/workflows/ci.yml` are pinned by commit, with the tag in a comment.
To update one, resolve the new tag (`gh api repos/<owner>/<action>/commits/<tag> --jq .sha`).

## SDK and start-cli

`@start9labs/start-sdk` is pinned in `package.json`. After a bump, `make check` must pass, and
read the SDK's changelog for changes to health checks, interfaces and actions. The Makefile
prefers `start-cli-3.0.0` when it is on `PATH`. The manifest sets no `osVersion`, so the SDK
stamps the StartOS version it requires (0.4.3 for start-sdk 5); never add an explicit one lower
than that.

## Dashboard dependencies

Pinned exactly in `web/package.json`. After `npm install <pkg>@<version>`, run `npm run check` and
`npm run build` in `web/`, and look at the result against the mock (`npm run dev`).

## Testing a release

On at least one server of each tested architecture:

```sh
BUILDX_BUILDER=<builder> scripts/dev-install.sh start9@<server>
scripts/smoke.sh start9@<server>
```

then enroll a workstation from the dashboard and run a build through it.

## Cutting a release

Build releases on a builder whose nodes only you use. A Kiln node is shared by everyone enrolled
on it, cache included (see SECURITY.md), so a node others build on is fine for testing and not for
the bytes you sign.

```sh
BUILDX_BUILDER=<builder> make release-builds   # builds/<version>/kiln-040.s9pk + SHA256SUMS
make verify                                    # checks all three architectures are present
```

`release-builds` refuses while files the package is built from have uncommitted changes, so the
package's recorded commit is the code inside it.

Sign `builds/<version>/SHA256SUMS` offline and put `SHA256SUMS.asc` beside it. After that the
Makefile refuses to rebuild that version (`FORCE=1` overrides, and invalidates the signature).
