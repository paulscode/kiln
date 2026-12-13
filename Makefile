# Kiln — build orchestration.
#
# One StartOS 0.4 package comes out of this repo: the startos/ TypeScript tree packed by
# start-cli around one image, built from ./Dockerfile (the kilnd daemon from daemon/, the
# dashboard from web/, and the BuildKit engine). It is universal: one s9pk carries the
# x86_64, aarch64 and riscv64 images.
#
# Releases go to builds/<version>/ (gitignored) with a SHA256SUMS, which is signed offline;
# SHA256SUMS.asc is then copied in beside it.
#
#   make test-builds       fast x86_64-only build -> builds/<version>/
#   make release-builds    universal release build -> builds/<version>/
#   make install HOST=...  sideload the build in builds/<version>/ onto a server
#   make help              every target
#
# The version is written once, in startos/versions/current.ts (scripts/version.sh reads it).
#
# start-cli builds the image with `docker buildx build`, on whichever builder is current.
# That builder must be able to export OCI: a docker-container or remote builder, not the
# plain `docker` driver. Nothing here picks one for you; to use a particular builder:
#
#   BUILDX_BUILDER=<name> make release-builds
#
# Images for architectures other than the builder's own are built under QEMU emulation
# unless that builder has a native node for them (a Kiln node, for instance).
#
# START_CLI defaults to start-cli-3.0.0 when present (start-sdk 5 packages need 3.x); override
# with START_CLI=... to use another.

START_CLI ?= $(shell command -v start-cli-3.0.0 2>/dev/null || echo start-cli)
# Resolved by the shell, which skips non-executables: make execs the first PATH match.
NODE ?= $(shell command -v node)
GO ?= go
# The public half of the developer key releases are signed with (make verify checks it).
TRUSTED_KEY := MCowBQYDK2VwAyEAqmnGEsDpAPlm2/mmxkbl6dE/PRN58tWVGYREBr0c//8=
# The marketplace icon (svg, png, jpg or webp; at most 40 KiB).
ICON ?= icon.svg

PKG_ID := $(shell sed -n "s/^  id: '\([a-z0-9-]*\)',$$/\1/p" startos/manifest/index.ts)
# 0.1.0:0 in startos/versions/current.ts -> 0.1.0.0 (the release folder) and 0.1.0 (kilnd).
PKG_VERSION := $(shell ./scripts/version.sh dir 2>/dev/null)
KILN_VERSION := $(shell ./scripts/version.sh upstream 2>/dev/null)
# Refuse to run with either unresolved: the build targets `rm -rf $(BUILD_DIR)`, and an
# empty version would make that the whole builds/ folder of signed releases.
ifeq ($(PKG_ID),)
$(error could not read the package id from startos/manifest/index.ts)
endif
ifeq ($(shell echo '$(PKG_VERSION)' | grep -Ex '[0-9]+(\.[0-9]+)+'),)
$(error could not read the current version from startos/versions/current.ts (got "$(PKG_VERSION)"))
endif
BUILD_DIR := builds/$(PKG_VERSION)
S9PK_NAME := $(PKG_ID)-040.s9pk
# Everything that ends up in the package: what the Dockerfile copies (see .dockerignore),
# the startos/ tree, and the files start-cli packs beside them.
BUILD_INPUTS := startos daemon web Dockerfile .dockerignore scripts/version.sh \
  package.json package-lock.json tsconfig.json instructions.md README.md LICENSE $(ICON)

# --assets startos/assets: start-cli would otherwise pack ./assets, which here holds brand
# artwork that has no business inside the s9pk. Kiln mounts no StartOS assets, so the
# directory it does pack is all but empty (see startos/assets/README.md).
PACK := $(START_CLI) s9pk pack --icon $(ICON) --assets startos/assets

.DEFAULT_GOAL := help
.DELETE_ON_ERROR:
.PHONY: help bundle check format web daemon test test-builds release-builds guard-universal \
        pack-x86 pack-arm pack-riscv verify install clean guard-signed

help: ## List the targets
	@grep -hE '^[a-zA-Z0-9_-]+:.*## ' $(MAKEFILE_LIST) | \
	  awk 'BEGIN{FS=":.*## "}{printf "  \033[36m%-16s\033[0m %s\n", $$1, $$2}'
	@echo ""
	@echo "  $(PKG_ID) $(PKG_VERSION)  ->  $(BUILD_DIR)/$(S9PK_NAME)   (start-cli: $(START_CLI))"

# ============================================================================
# StartOS wrapper (startos/ TypeScript SDK tree)
# ============================================================================

# Never `npm i`: on a fresh clone package.json can be newer than the lock, and rewriting the
# lock would mark the release's gitHash "-modified". The touch stops a re-run every time.
node_modules: package.json package-lock.json
	npm ci
	@touch node_modules

SDK_DIR := node_modules/@start9labs/start-sdk
PRETTIER_CONFIG := $(SDK_DIR)/prettier.config.json

# ncc-bundle the startos/ tree into the single JS entrypoint start-cli packs, behind the
# SDK's own gate: type check, the SDK's lint rules and a prettier check.
javascript/index.js: $(shell find startos -type f 2>/dev/null) tsconfig.json package.json node_modules
	npx tsc --noEmit
	$(NODE) $(SDK_DIR)/lint.mjs
	npx prettier --config $(PRETTIER_CONFIG) --check startos
	rm -rf javascript && npx ncc build startos/index.ts -o javascript

bundle: javascript/index.js ## Type-check, lint and bundle startos/ into javascript/

check: javascript/index.js ## Same gate as bundle: tsc, SDK lint, prettier --check

format: | node_modules ## Format startos/ with the SDK's prettier config
	npx prettier --config $(PRETTIER_CONFIG) --write startos

# ============================================================================
# Local builds without Docker: quick feedback while developing
# ============================================================================

# The image never uses this copy: the Dockerfile builds the dashboard itself. This is for
# running a locally built kilnd with the real dashboard embedded. The staged bundle is
# gitignored; without it kilnd serves a placeholder page.
web: ## Build the dashboard and stage it where a local `make daemon` embeds it
	cd web && npm ci && npm run build
	find daemon/internal/webui/dist -mindepth 1 ! -name .gitkeep -delete
	cp -R web/dist/. daemon/internal/webui/dist/

daemon: ## Build kilnd for this machine -> daemon/bin/kilnd
	cd daemon && CGO_ENABLED=0 $(GO) build -trimpath \
	  -ldflags "-s -w -X main.version=$(KILN_VERSION)" -o bin/kilnd ./cmd/kilnd
	@daemon/bin/kilnd version

test: ## go vet + go test for the daemon, type check for the dashboard
	cd daemon && $(GO) vet ./... && $(GO) test ./...
	cd web && npm ci && npm run check

# ============================================================================
# Packages -> builds/<version>/
# ============================================================================

# A test build would replace a universal release build waiting to be signed with an
# x86_64-only one under the same name, which could then be signed and published.
guard-universal:
	@if [ -f $(BUILD_DIR)/$(S9PK_NAME) ] && [ -z "$(FORCE)" ] && \
	   [ "$$($(START_CLI) s9pk inspect $(BUILD_DIR)/$(S9PK_NAME) manifest 2>/dev/null | jq '[.images[].arch] | flatten | unique | length')" -gt 1 ]; then \
	  echo "$(BUILD_DIR) holds a universal release build; a test build would replace it with x86_64 only."; \
	  echo "Re-run with FORCE=1 if that is what you want."; \
	  exit 1; \
	fi

# A signature beside SHA256SUMS covers the exact bytes already in that folder. Rebuilding
# replaces them, so the signed release would no longer verify.
guard-signed:
	@for sig in $(BUILD_DIR)/SHA256SUMS.asc $(BUILD_DIR)/SHA256SUMS.sig $(BUILD_DIR)/SHA256SUMS.gpg; do \
	  if [ -e "$$sig" ] && [ -z "$(FORCE)" ]; then \
	    echo "$$sig exists: rebuilding would invalidate that signature."; \
	    echo "Bump the version in startos/versions/current.ts, or re-run with FORCE=1 to rebuild and re-sign."; \
	    exit 1; \
	  fi; \
	done

test-builds: guard-signed guard-universal javascript/index.js ## Fast x86_64-only build -> builds/<version>/
	rm -rf $(BUILD_DIR)
	mkdir -p $(BUILD_DIR)
	$(PACK) --arch=x86_64 -o $(BUILD_DIR)/$(S9PK_NAME)
	cd $(BUILD_DIR) && sha256sum *.s9pk > SHA256SUMS
	@echo ""
	@echo "Test build (x86_64 only):"
	@ls -lh $(BUILD_DIR)/
	@cat $(BUILD_DIR)/SHA256SUMS

# One s9pk carrying the x86_64, aarch64 and riscv64 images: `start-cli s9pk pack` with no
# --arch builds every architecture the manifest declares.
release-builds: guard-signed javascript/index.js ## Universal release build -> builds/<version>/
	@dirty="$$(git status --porcelain -- $(BUILD_INPUTS) 2>/dev/null)"; \
	if [ -n "$$dirty" ]; then \
	  printf '\033[1;31mUncommitted changes in files this package is built from:\033[0m\n%s\n' "$$dirty"; \
	  if [ "$(FORCE)" != 1 ]; then \
	    printf 'A release must be built from a commit. Commit first, or set FORCE=1 to build anyway.\n'; exit 1; \
	  fi; \
	fi
	rm -rf $(BUILD_DIR)
	mkdir -p $(BUILD_DIR)
	$(PACK) -o $(BUILD_DIR)/$(S9PK_NAME)
	cd $(BUILD_DIR) && sha256sum *.s9pk > SHA256SUMS
	@echo ""
	@echo "Release build (universal: x86_64 + aarch64 + riscv64):"
	@ls -lh $(BUILD_DIR)/
	@cat $(BUILD_DIR)/SHA256SUMS
	@echo ""
	@echo "Next: sign $(BUILD_DIR)/SHA256SUMS offline and copy SHA256SUMS.asc in beside it."

# Single-architecture packages in the repo root, for targeted testing. Not releases.
pack-x86: javascript/index.js ## x86_64 only -> ./kiln_x86_64.s9pk
	$(PACK) --arch=x86_64 -o $(PKG_ID)_x86_64.s9pk
pack-arm: javascript/index.js ## aarch64 only -> ./kiln_aarch64.s9pk
	$(PACK) --arch=aarch64 -o $(PKG_ID)_aarch64.s9pk
pack-riscv: javascript/index.js ## riscv64 only -> ./kiln_riscv64.s9pk
	$(PACK) --arch=riscv64 -o $(PKG_ID)_riscv64.s9pk

verify: ## Show what the package in builds/<version>/ declares, and check its checksum
	@$(START_CLI) s9pk inspect $(BUILD_DIR)/$(S9PK_NAME) manifest \
	  | jq '{id, version, osVersion, sdkVersion, gitHash, canMigrateFrom, arches: [.images[].arch] | flatten | unique, volumes, userspaceFilesystems, virtualNetworking, hardwareRequirements}'
	@cd $(BUILD_DIR) && sha256sum -c SHA256SUMS
	@m=$$($(START_CLI) s9pk inspect $(BUILD_DIR)/$(S9PK_NAME) manifest) || exit 1; \
	arches=$$(printf '%s\n' "$$m" | jq -r '[.images[].arch] | flatten | unique | join(" ")'); \
	if [ "$$arches" = "aarch64 riscv64 x86_64" ]; then echo "all three architectures present"; \
	else echo "FAIL: this package carries only: $$arches (a release carries aarch64 riscv64 x86_64)"; exit 1; fi; \
	printf '%s\n' "$$m" | jq -e --arg v "$(PKG_VERSION)" '.id == "$(PKG_ID)" and .osVersion == "0.4.3" and ((.version | gsub(":"; ".")) == $$v)' > /dev/null \
	  || { echo "FAIL: id, version or osVersion is not what this release should carry"; exit 1; }; \
	printf '%s\n' "$$m" | jq -e '.gitHash | test("-modified$$") | not' > /dev/null \
	  || echo "WARNING: built from a tree with uncommitted changes"; \
	python3 -c 'import base64, sys; k = base64.b64decode(sys.argv[2])[-32:]; sys.exit(0 if k in open(sys.argv[1], "rb").read(4096) else 1)' \
	  $(BUILD_DIR)/$(S9PK_NAME) "$(TRUSTED_KEY)" || { echo "FAIL: not signed with the trusted developer key"; exit 1; }; \
	echo "osVersion 0.4.3, version $(PKG_VERSION), signed with the trusted developer key"

# Sideload the build onto a server: make install HOST=https://server.local
# On a server you can SSH into, scripts/dev-install.sh does the same without a login.
install: ## Sideload builds/<version>/ onto a server: make install HOST=https://server.local
	$(START_CLI) $(if $(HOST),-H "$(HOST)") package install --trust -s $(BUILD_DIR)/$(S9PK_NAME)

# Never touches builds/: those are releases, some of them signed.
clean: ## Remove local build outputs (not builds/)
	rm -f $(PKG_ID)_x86_64.s9pk $(PKG_ID)_aarch64.s9pk $(PKG_ID)_riscv64.s9pk
	rm -rf javascript node_modules web/dist web/node_modules daemon/bin
	find daemon/internal/webui/dist -mindepth 1 ! -name .gitkeep -delete
