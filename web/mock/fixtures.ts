/**
 * Invented projects, Dockerfile steps and build output for the mock backend.
 * Nothing here refers to a real machine, repository or person.
 */
import { Rng, hash } from './prng.ts'

export type LogKind =
  | 'none'
  | 'apt'
  | 'apk'
  | 'cmake-config'
  | 'ninja'
  | 'cargo-fetch'
  | 'cargo-build'
  | 'npm-ci'
  | 'npm-build'
  | 'go-mod'
  | 'go-build'
  | 'pip'
  | 'strip'

export interface StepTpl {
  name: string
  stage?: string
  internal?: boolean
  /** Seconds it takes when it really runs. */
  sec: number
  /** Chance of a cache hit on an ordinary rebuild. */
  cacheP: number
  /** Indexes of the steps it waits for. */
  deps: number[]
  kind: LogKind
  /** Roughly how many lines it prints. */
  lines?: number
  /** Cores it keeps busy while running. */
  cores?: number
  memGb?: number
  progress?: 'pull' | 'context' | 'export'
}

export interface ProjectTpl {
  name: string
  source: string
  dockerfile: string
  target?: string
  exporters: string[]
  weight: number
  buildArgs: Record<string, string>
  labels: Record<string, string>
  /** Client ids that build this project, most frequent first. */
  clients: string[]
  steps: StepTpl[]
}

const internalHead = (images: string[], contextMb: number): StepTpl[] => [
  { name: '[internal] load build definition from Dockerfile', internal: true, sec: 0.1, cacheP: 0, deps: [], kind: 'none' },
  ...images.map(
    (img): StepTpl => ({ name: `[internal] load metadata for ${img}`, internal: true, sec: 0.9, cacheP: 0, deps: [0], kind: 'none' }),
  ),
  { name: '[internal] load .dockerignore', internal: true, sec: 0.1, cacheP: 0, deps: [0], kind: 'none' },
  {
    name: '[internal] load build context',
    internal: true,
    sec: Math.max(0.4, contextMb / 60),
    cacheP: 0,
    deps: [0],
    kind: 'none',
    progress: 'context',
  },
]

function project(p: Omit<ProjectTpl, 'steps'> & { images: string[]; contextMb: number; body: (o: number) => StepTpl[] }): ProjectTpl {
  const head = internalHead(p.images, p.contextMb)
  const body = p.body(head.length)
  const all = [...head, ...body]
  all.push({
    name: `exporting to ${p.exporters[0] === 'image' ? 'image' : 'oci image format'}`,
    internal: true,
    sec: 6,
    cacheP: 0,
    deps: [all.length - 1],
    kind: 'none',
    progress: 'export',
  })
  const { images: _i, contextMb: _c, body: _b, ...rest } = p
  return { ...rest, steps: all }
}

export const PROJECTS: ProjectTpl[] = [
  project({
    name: 'llama-engine',
    source: 'git@git.example.net:workshop/llama-engine.git',
    dockerfile: 'Dockerfile',
    target: 'runtime',
    exporters: ['oci'],
    weight: 5,
    buildArgs: { ARCH: 'aarch64', CUDA_VERSION: '12.6.3', LLAMA_REF: 'b6142', HF_TOKEN: '••••' },
    labels: { 'org.opencontainers.image.title': 'llama-engine' },
    clients: ['c-workbench', 'c-buildbot'],
    images: ['docker.io/nvidia/cuda:12.6.3-devel-ubuntu24.04', 'docker.io/nvidia/cuda:12.6.3-runtime-ubuntu24.04'],
    contextMb: 48,
    body: (o) => [
      { name: '[builder 1/8] FROM docker.io/nvidia/cuda:12.6.3-devel-ubuntu24.04@sha256:4c7f3d9a1be2', stage: 'builder', sec: 48, cacheP: 0.97, deps: [1], kind: 'none', progress: 'pull' },
      { name: '[builder 2/8] RUN apt-get update && apt-get install -y --no-install-recommends build-essential cmake ninja-build git ccache', stage: 'builder', sec: 41, cacheP: 0.93, deps: [o], kind: 'apt', lines: 190, cores: 1.4, memGb: 0.6 },
      { name: '[builder 3/8] WORKDIR /src', stage: 'builder', sec: 0.2, cacheP: 0.95, deps: [o + 1], kind: 'none' },
      { name: '[builder 4/8] COPY . .', stage: 'builder', sec: 1.6, cacheP: 0.12, deps: [o + 2, 4], kind: 'none' },
      { name: '[builder 5/8] RUN --mount=type=cache,target=/root/.cache/ccache cmake -B build -G Ninja -DGGML_CUDA=ON -DCMAKE_BUILD_TYPE=Release', stage: 'builder', sec: 23, cacheP: 0.12, deps: [o + 3], kind: 'cmake-config', lines: 64, cores: 1.1, memGb: 0.5 },
      { name: '[builder 6/8] RUN --mount=type=cache,target=/root/.cache/ccache cmake --build build -j20 --target llama-server', stage: 'builder', sec: 742, cacheP: 0.1, deps: [o + 4], kind: 'ninja', lines: 1480, cores: 17.2, memGb: 13.5 },
      { name: '[builder 7/8] RUN --mount=type=cache,target=/root/.cache/ccache cmake --build build -j20 --target llama-vision', stage: 'builder', sec: 268, cacheP: 0.1, deps: [o + 5], kind: 'ninja', lines: 520, cores: 16.4, memGb: 11 },
      { name: '[builder 8/8] RUN strip build/bin/llama-server build/bin/llama-vision', stage: 'builder', sec: 2.4, cacheP: 0.1, deps: [o + 6], kind: 'strip', lines: 0, cores: 1 },
      { name: '[runtime 1/4] FROM docker.io/nvidia/cuda:12.6.3-runtime-ubuntu24.04@sha256:9e21b07c5d48', stage: 'runtime', sec: 22, cacheP: 0.97, deps: [2], kind: 'none', progress: 'pull' },
      { name: '[runtime 2/4] RUN apt-get update && apt-get install -y --no-install-recommends libgomp1 ca-certificates', stage: 'runtime', sec: 14, cacheP: 0.94, deps: [o + 8], kind: 'apt', lines: 70, cores: 1.2, memGb: 0.3 },
      { name: '[runtime 3/4] COPY --from=builder /src/build/bin/ /usr/local/bin/', stage: 'runtime', sec: 1.3, cacheP: 0.1, deps: [o + 9, o + 7], kind: 'none' },
      { name: '[runtime 4/4] COPY docker_entrypoint.sh /usr/local/bin/', stage: 'runtime', sec: 0.3, cacheP: 0.4, deps: [o + 10], kind: 'none' },
    ],
  }),
  project({
    name: 'ledger-sync',
    source: 'git@git.example.net:workshop/ledger-sync.git',
    dockerfile: 'Dockerfile',
    exporters: ['oci'],
    weight: 6,
    buildArgs: { ARCH: 'aarch64', RUST_VERSION: '1.98' },
    labels: {},
    clients: ['c-workbench', 'c-laptop'],
    images: ['docker.io/library/rust:1.98-slim-trixie', 'docker.io/library/debian:trixie-slim'],
    contextMb: 6,
    body: (o) => [
      { name: '[build 1/6] FROM docker.io/library/rust:1.98-slim-trixie@sha256:71aa0e3fd6b9', stage: 'build', sec: 19, cacheP: 0.97, deps: [1], kind: 'none', progress: 'pull' },
      { name: '[build 2/6] RUN apt-get update && apt-get install -y --no-install-recommends pkg-config libssl-dev protobuf-compiler', stage: 'build', sec: 17, cacheP: 0.95, deps: [o], kind: 'apt', lines: 96, cores: 1.2, memGb: 0.3 },
      { name: '[build 3/6] COPY Cargo.toml Cargo.lock ./', stage: 'build', sec: 0.2, cacheP: 0.82, deps: [o + 1, 4], kind: 'none' },
      { name: '[build 4/6] RUN --mount=type=cache,target=/usr/local/cargo/registry cargo fetch --locked', stage: 'build', sec: 21, cacheP: 0.82, deps: [o + 2], kind: 'cargo-fetch', lines: 60, cores: 0.8, memGb: 0.4 },
      { name: '[build 5/6] COPY . .', stage: 'build', sec: 0.4, cacheP: 0.08, deps: [o + 3], kind: 'none' },
      { name: '[build 6/6] RUN --mount=type=cache,target=/usr/local/cargo/registry --mount=type=cache,target=/src/target cargo build --release --locked', stage: 'build', sec: 318, cacheP: 0.08, deps: [o + 4], kind: 'cargo-build', lines: 330, cores: 15.5, memGb: 7.5 },
      { name: '[stage-1 1/3] FROM docker.io/library/debian:trixie-slim@sha256:0d3c5f7b22a1', stage: 'stage-1', sec: 6, cacheP: 0.97, deps: [2], kind: 'none', progress: 'pull' },
      { name: '[stage-1 2/3] RUN apt-get update && apt-get install -y --no-install-recommends ca-certificates libssl3', stage: 'stage-1', sec: 9, cacheP: 0.95, deps: [o + 6], kind: 'apt', lines: 48, cores: 1, memGb: 0.2 },
      { name: '[stage-1 3/3] COPY --from=build /src/target/release/ledger-sync /usr/local/bin/', stage: 'stage-1', sec: 0.4, cacheP: 0.08, deps: [o + 7, o + 5], kind: 'none' },
    ],
  }),
  project({
    name: 'photo-vault',
    source: 'git@git.example.net:workshop/photo-vault.git',
    dockerfile: 'Dockerfile',
    exporters: ['oci'],
    weight: 7,
    buildArgs: { ARCH: 'aarch64', NODE_ENV: 'production' },
    labels: { 'org.opencontainers.image.title': 'photo-vault' },
    clients: ['c-laptop', 'c-workbench', 'c-studio'],
    images: ['docker.io/library/node:24-alpine', 'docker.io/library/golang:1.26-alpine', 'docker.io/library/alpine:3.22'],
    contextMb: 22,
    body: (o) => [
      { name: '[web 1/5] FROM docker.io/library/node:24-alpine@sha256:a079cd94016c', stage: 'web', sec: 11, cacheP: 0.97, deps: [1], kind: 'none', progress: 'pull' },
      { name: '[web 2/5] WORKDIR /app', stage: 'web', sec: 0.1, cacheP: 0.97, deps: [o], kind: 'none' },
      { name: '[web 3/5] COPY web/package.json web/package-lock.json ./', stage: 'web', sec: 0.2, cacheP: 0.8, deps: [o + 1, 5], kind: 'none' },
      { name: '[web 4/5] RUN --mount=type=cache,target=/root/.npm npm ci', stage: 'web', sec: 24, cacheP: 0.8, deps: [o + 2], kind: 'npm-ci', lines: 14, cores: 2.6, memGb: 1.1 },
      { name: '[web 5/5] RUN npm run build', stage: 'web', sec: 31, cacheP: 0.25, deps: [o + 3], kind: 'npm-build', lines: 26, cores: 3.4, memGb: 1.8 },
      { name: '[server 1/4] FROM docker.io/library/golang:1.26-alpine@sha256:16312023c2a9', stage: 'server', sec: 14, cacheP: 0.97, deps: [2], kind: 'none', progress: 'pull' },
      { name: '[server 2/4] COPY go.mod go.sum ./', stage: 'server', sec: 0.2, cacheP: 0.85, deps: [o + 5, 5], kind: 'none' },
      { name: '[server 3/4] RUN --mount=type=cache,target=/go/pkg/mod go mod download', stage: 'server', sec: 12, cacheP: 0.85, deps: [o + 6], kind: 'go-mod', lines: 44, cores: 1.5, memGb: 0.5 },
      { name: '[server 4/4] RUN --mount=type=cache,target=/root/.cache/go-build go build -trimpath -o /out/photo-vault ./cmd/server', stage: 'server', sec: 47, cacheP: 0.15, deps: [o + 7], kind: 'go-build', lines: 2, cores: 9.5, memGb: 3.2 },
      { name: '[stage-2 1/4] FROM docker.io/library/alpine:3.22@sha256:49340b346798', stage: 'stage-2', sec: 3, cacheP: 0.98, deps: [3], kind: 'none', progress: 'pull' },
      { name: '[stage-2 2/4] RUN apk add --no-cache ca-certificates vips tzdata', stage: 'stage-2', sec: 7, cacheP: 0.95, deps: [o + 9], kind: 'apk', lines: 22, cores: 1, memGb: 0.2 },
      { name: '[stage-2 3/4] COPY --from=server /out/photo-vault /usr/local/bin/', stage: 'stage-2', sec: 0.3, cacheP: 0.15, deps: [o + 10, o + 8], kind: 'none' },
      { name: '[stage-2 4/4] COPY --from=web /app/dist /srv/www', stage: 'stage-2', sec: 0.3, cacheP: 0.25, deps: [o + 11, o + 4], kind: 'none' },
    ],
  }),
  project({
    name: 'mesh-relay',
    source: 'git@git.example.net:workshop/mesh-relay.git',
    dockerfile: 'Dockerfile',
    exporters: ['oci'],
    weight: 4,
    buildArgs: { ARCH: 'aarch64' },
    labels: {},
    clients: ['c-studio', 'c-laptop'],
    images: ['docker.io/library/golang:1.26-alpine', 'docker.io/library/alpine:3.22'],
    contextMb: 3,
    body: (o) => [
      { name: '[build 1/4] FROM docker.io/library/golang:1.26-alpine@sha256:16312023c2a9', stage: 'build', sec: 14, cacheP: 0.97, deps: [1], kind: 'none', progress: 'pull' },
      { name: '[build 2/4] COPY go.mod go.sum ./', stage: 'build', sec: 0.2, cacheP: 0.85, deps: [o, 4], kind: 'none' },
      { name: '[build 3/4] RUN --mount=type=cache,target=/go/pkg/mod go mod download', stage: 'build', sec: 9, cacheP: 0.85, deps: [o + 1], kind: 'go-mod', lines: 30, cores: 1.3, memGb: 0.4 },
      { name: '[build 4/4] RUN --mount=type=cache,target=/root/.cache/go-build CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o /out/mesh-relay .', stage: 'build', sec: 38, cacheP: 0.12, deps: [o + 2], kind: 'go-build', lines: 1, cores: 8.2, memGb: 2.4 },
      { name: '[stage-1 1/2] FROM docker.io/library/alpine:3.22@sha256:49340b346798', stage: 'stage-1', sec: 3, cacheP: 0.98, deps: [2], kind: 'none', progress: 'pull' },
      { name: '[stage-1 2/2] COPY --from=build /out/mesh-relay /usr/local/bin/', stage: 'stage-1', sec: 0.3, cacheP: 0.12, deps: [o + 4, o + 3], kind: 'none' },
    ],
  }),
  project({
    name: 'tide-notes',
    source: 'git@git.example.net:workshop/tide-notes.git',
    dockerfile: 'Dockerfile',
    exporters: ['oci'],
    weight: 3,
    buildArgs: { ARCH: 'aarch64', PYTHON_VERSION: '3.14' },
    labels: {},
    clients: ['c-laptop'],
    images: ['docker.io/library/python:3.14-slim-trixie'],
    contextMb: 2,
    body: (o) => [
      { name: '[1/5] FROM docker.io/library/python:3.14-slim-trixie@sha256:bb19d43c8e02', sec: 16, cacheP: 0.97, deps: [1], kind: 'none', progress: 'pull' },
      { name: '[2/5] WORKDIR /app', sec: 0.1, cacheP: 0.97, deps: [o], kind: 'none' },
      { name: '[3/5] COPY requirements.txt .', sec: 0.2, cacheP: 0.8, deps: [o + 1, 3], kind: 'none' },
      { name: '[4/5] RUN --mount=type=cache,target=/root/.cache/pip pip install -r requirements.txt', sec: 52, cacheP: 0.8, deps: [o + 2], kind: 'pip', lines: 88, cores: 2.2, memGb: 0.9 },
      { name: '[5/5] COPY . .', sec: 0.3, cacheP: 0.1, deps: [o + 3], kind: 'none' },
    ],
  }),
  project({
    name: 'hello-startos',
    source: 'git@git.example.net:workshop/hello-startos.git',
    dockerfile: 'Dockerfile',
    exporters: ['oci'],
    weight: 3,
    buildArgs: { ARCH: 'aarch64' },
    labels: {},
    clients: ['c-workbench', 'c-studio'],
    images: ['docker.io/library/alpine:3.22'],
    contextMb: 1,
    body: (o) => [
      { name: '[1/3] FROM docker.io/library/alpine:3.22@sha256:49340b346798', sec: 3, cacheP: 0.98, deps: [1], kind: 'none', progress: 'pull' },
      { name: '[2/3] RUN apk add --no-cache curl tini', sec: 6, cacheP: 0.9, deps: [o], kind: 'apk', lines: 16, cores: 1, memGb: 0.1 },
      { name: '[3/3] COPY docker_entrypoint.sh /usr/local/bin/', sec: 0.2, cacheP: 0.3, deps: [o + 1, 3], kind: 'none' },
    ],
  }),
]

// ───────────────────────────── build output ─────────────────────────────

const E = '\x1b['
const R = `${E}0m`
const gcc = (loc: string, kind: 'warning' | 'error' | 'note', msg: string) => {
  const colour = kind === 'error' ? '01;31' : kind === 'warning' ? '01;35' : '01;36'
  return `${E}01m${E}K${loc}:${E}m${E}K ${E}${colour}m${E}K${kind}: ${E}m${E}K${msg}`
}

const CPP_FILES = [
  ['src', 'llama.cpp'], ['src', 'llama-adapter.cpp'], ['src', 'llama-arch.cpp'], ['src', 'llama-batch.cpp'], ['src', 'llama-chat.cpp'],
  ['src', 'llama-context.cpp'], ['src', 'llama-grammar.cpp'], ['src', 'llama-kv-cache.cpp'], ['src', 'llama-memory.cpp'],
  ['src', 'llama-model.cpp'], ['src', 'llama-model-loader.cpp'], ['src', 'llama-quant.cpp'], ['src', 'llama-sampling.cpp'],
  ['src', 'llama-vocab.cpp'], ['src', 'unicode.cpp'], ['src', 'unicode-data.cpp'], ['common', 'arg.cpp'], ['common', 'chat.cpp'],
  ['common', 'common.cpp'], ['common', 'json-schema-to-grammar.cpp'], ['common', 'log.cpp'], ['common', 'sampling.cpp'],
  ['common', 'speculative.cpp'], ['ggml/src', 'ggml.c'], ['ggml/src', 'ggml-alloc.c'], ['ggml/src', 'ggml-backend.cpp'],
  ['ggml/src', 'ggml-opt.cpp'], ['ggml/src', 'ggml-quants.c'], ['ggml/src', 'ggml-threading.cpp'], ['ggml/src', 'gguf.cpp'],
  ['ggml/src/ggml-cpu', 'ggml-cpu.c'], ['ggml/src/ggml-cpu', 'ops.cpp'], ['ggml/src/ggml-cpu', 'vec.cpp'], ['ggml/src/ggml-cpu', 'binary-ops.cpp'],
  ['tools/server', 'server.cpp'], ['tools/server', 'utils.cpp'], ['tools/mtmd', 'clip.cpp'], ['tools/mtmd', 'mtmd.cpp'],
] as const
const CUDA_FILES = ['acc', 'arange', 'argmax', 'argsort', 'binbcast', 'clamp', 'concat', 'conv-transpose-1d', 'convert', 'count-equal', 'cpy', 'cross-entropy-loss', 'diagmask', 'fattn', 'fattn-tile-f16', 'fattn-tile-f32', 'fattn-vec-f16', 'fattn-vec-f32', 'fattn-wmma-f16', 'getrows', 'ggml-cuda', 'gla', 'im2col', 'mmq', 'mmv', 'mmvq', 'norm', 'opt-step-adamw', 'out-prod', 'pad', 'pool2d', 'quantize', 'rope', 'scale', 'softmax', 'sum', 'sumrows', 'tsembd', 'unary', 'upscale', 'wkv']
const QUANTS = ['q4_0', 'q4_1', 'q5_0', 'q5_1', 'q8_0', 'q2_k', 'q3_k', 'q4_k', 'q5_k', 'q6_k', 'iq2_xxs', 'iq2_xs', 'iq3_xxs', 'iq4_nl']

function ninja(rng: Rng, total: number, target: string, fail: boolean): string[] {
  const out: string[] = []
  const objects = Math.max(40, Math.round(total * 0.86))
  const pad = String(objects).length
  for (let i = 1; i <= objects; i++) {
    const n = `[${String(i).padStart(pad, ' ')}/${objects}]`
    const roll = rng.next()
    if (roll < 0.52) {
      const f = rng.next() < 0.7 ? `${rng.pick(CUDA_FILES)}.cu` : `template-instances/fattn-vec-instance-kq${rng.pick([64, 96, 128, 256])}-kv${rng.pick([64, 128, 256])}-${rng.pick(QUANTS)}.cu`
      out.push(`${n} Building CUDA object ggml/src/ggml-cuda/CMakeFiles/ggml-cuda.dir/${f}.o`)
      if (rng.chance(0.035)) {
        const line = rng.int(80, 2400)
        out.push(gcc(`/src/ggml/src/ggml-cuda/${f}:${line}:${rng.int(5, 40)}`, 'warning', `unused variable ‘${rng.pick(['nwarps', 'ncols_y', 'stride', 'kbc', 'ib0', 'tmp'])}’ [${E}01;35m${E}K-Wunused-variable${E}m${E}K]`))
        out.push(` ${String(line).padStart(4)} |     const int ${rng.pick(['nwarps', 'ncols_y', 'stride'])} = ${rng.pick(['warp_size / 8', 'blocks_per_row', 'ne00 / qk'])};`)
        out.push(`      |               ${E}01;35m${E}K^~~~~~${E}m${E}K`)
      }
    } else {
      const [dir, file] = rng.pick(CPP_FILES)
      const lang = file.endsWith('.c') ? 'C' : 'CXX'
      const cm = dir.startsWith('ggml') ? `${dir}/CMakeFiles/ggml-base.dir` : dir === 'common' ? 'common/CMakeFiles/common.dir' : dir.startsWith('tools') ? `${dir}/CMakeFiles/${target}.dir` : 'src/CMakeFiles/llama.dir'
      out.push(`${n} Building ${lang} object ${cm}/${file}.o`)
      if (rng.chance(0.02)) {
        const line = rng.int(100, 3900)
        out.push(`/src/${dir}/${file}: In function ‘${rng.pick(['bool', 'int32_t', 'void', 'size_t'])} ${rng.pick(['llama_decode_impl', 'common_params_parse', 'server_slot::release', 'ggml_graph_compute'])}(${rng.pick(['llama_context&', 'const common_params&', 'int'])})’:`)
        out.push(gcc(`/src/${dir}/${file}:${line}:${rng.int(5, 60)}`, 'warning', `comparison of integer expressions of different signedness: ‘int’ and ‘size_t’ {aka ‘long unsigned int’} [${E}01;35m${E}K-Wsign-compare${E}m${E}K]`))
      }
    }
    if (fail && i === Math.round(objects * 0.71)) {
      out.push(`${E}31mFAILED: ${E}0mtools/server/CMakeFiles/${target}.dir/server.cpp.o`)
      out.push(`/usr/bin/c++ -DGGML_USE_CUDA -DLLAMA_SHARED -I/src/tools/server -I/src/common -I/src/include -I/src/ggml/include -O3 -DNDEBUG -std=gnu++17 -Wall -Wextra -MD -MT tools/server/CMakeFiles/${target}.dir/server.cpp.o -c /src/tools/server/server.cpp`)
      out.push('/src/tools/server/server.cpp: In member function ‘bool server_context::load_model(const common_params&)’:')
      out.push(gcc('/src/tools/server/server.cpp:1482:20', 'error', `‘struct common_params’ has no member named ‘${E}01m${E}Kn_gpu_layers_draft${E}m${E}K’; did you mean ‘${E}01m${E}Kn_gpu_layers${E}m${E}K’?`))
      out.push(' 1482 |         params_dft.n_gpu_layers_draft = params_base.speculative.n_gpu_layers;')
      out.push(`      |                    ${E}01;31m${E}K^~~~~~~~~~~~~~~~~~${E}m${E}K`)
      out.push(`      |                    ${E}32m${E}Kn_gpu_layers${E}m${E}K`)
      for (let k = 0; k < 6; k++) out.push(`[${String(i + k + 1).padStart(pad, ' ')}/${objects}] Building CUDA object ggml/src/ggml-cuda/CMakeFiles/ggml-cuda.dir/${rng.pick(CUDA_FILES)}.cu.o`)
      out.push('ninja: build stopped: subcommand failed.')
      return out
    }
  }
  out.push(`[${objects}/${objects}] Linking CXX executable bin/${target}`)
  return out
}

const CRATES = ['proc-macro2 v1.0.103', 'unicode-ident v1.0.22', 'quote v1.0.42', 'libc v0.2.178', 'cfg-if v1.0.4', 'syn v2.0.111', 'autocfg v1.5.0', 'memchr v2.7.6', 'serde_core v1.0.228', 'once_cell v1.21.3', 'pin-project-lite v0.2.16', 'bytes v1.11.0', 'itoa v1.0.15', 'futures-core v0.3.31', 'smallvec v1.15.1', 'log v0.4.29', 'serde_derive v1.0.228', 'serde v1.0.228', 'parking_lot_core v0.9.12', 'scopeguard v1.2.0', 'lock_api v0.4.14', 'typenum v1.19.0', 'version_check v0.9.5', 'generic-array v0.14.9', 'mio v1.1.1', 'socket2 v0.6.1', 'tokio-macros v2.6.0', 'tokio v1.48.0', 'futures-sink v0.3.31', 'futures-channel v0.3.31', 'futures-task v0.3.31', 'futures-util v0.3.31', 'tracing-core v0.1.35', 'tracing-attributes v0.1.31', 'tracing v0.1.43', 'fnv v1.0.7', 'http v1.4.0', 'http-body v1.0.1', 'httparse v1.10.1', 'hashbrown v0.16.1', 'equivalent v1.0.2', 'indexmap v2.12.1', 'ryu v1.0.20', 'serde_json v1.0.145', 'percent-encoding v2.3.2', 'form_urlencoded v1.2.2', 'tower-service v0.3.3', 'tower-layer v0.3.3', 'h2 v0.4.12', 'hyper v1.8.1', 'hyper-util v0.1.19', 'sync_wrapper v1.0.2', 'tower v0.5.2', 'mime v0.3.17', 'axum-core v0.5.5', 'matchit v0.8.6', 'axum v0.8.7', 'getrandom v0.3.4', 'zerocopy v0.8.31', 'ppv-lite86 v0.2.21', 'rand_core v0.9.3', 'rand_chacha v0.9.0', 'rand v0.9.2', 'cc v1.2.49', 'ring v0.17.14', 'rustls-pki-types v1.13.1', 'untrusted v0.9.0', 'rustls-webpki v0.103.8', 'subtle v2.6.1', 'zeroize v1.8.2', 'rustls v0.23.35', 'tokio-rustls v0.26.4', 'crypto-common v0.1.7', 'block-buffer v0.10.4', 'digest v0.10.7', 'cpufeatures v0.2.17', 'sha2 v0.10.9', 'hmac v0.12.1', 'base64 v0.22.1', 'thiserror-impl v2.0.17', 'thiserror v2.0.17', 'anyhow v1.0.100', 'time-core v0.1.6', 'num-conv v0.1.0', 'deranged v0.5.5', 'time v0.3.44', 'uuid v1.19.0', 'libsqlite3-sys v0.35.0', 'fallible-iterator v0.3.0', 'rusqlite v0.37.0', 'clap_lex v0.7.6', 'anstyle v1.0.13', 'clap_builder v4.5.53', 'clap_derive v4.5.49', 'clap v4.5.53', 'prost-derive v0.14.1', 'prost v0.14.1', 'toml_datetime v0.7.3', 'toml v0.9.8', 'regex-syntax v0.8.8', 'regex-automata v0.4.13', 'regex v1.12.2']

function cargoBuild(rng: Rng, total: number, fail: boolean, secs: number): string[] {
  const out: string[] = []
  const compiling = (c: string) => `${E}1m${E}32m   Compiling${R} ${c}`
  const n = Math.min(CRATES.length, Math.max(20, total - 12))
  for (let i = 0; i < n; i++) {
    out.push(compiling(CRATES[i]!))
    if (rng.chance(0.03)) {
      out.push(`${E}1m${E}33mwarning${R}${E}1m: unused import: \`std::fmt::Debug\`${R}`)
      out.push(`${E}1m${E}34m  --> ${R}crates/proto/src/gen.rs:${rng.int(3, 40)}:5`)
      out.push(`${E}1m${E}34m   |${R}`)
      out.push(`${E}1m${E}34m   = ${R}${E}1mnote${R}: \`#[warn(unused_imports)]\` on by default`)
    }
  }
  out.push(compiling('ledger-proto v0.9.2 (/src/crates/proto)'))
  out.push(compiling('ledger-core v0.9.2 (/src/crates/core)'))
  if (fail) {
    out.push(`${E}1m${E}31merror[E0308]${R}${E}1m: mismatched types${R}`)
    out.push(`${E}1m${E}34m   --> ${R}crates/core/src/reconcile.rs:214:37`)
    out.push(`${E}1m${E}34m    |${R}`)
    out.push(`${E}1m${E}34m214 |${R}             let balance: Amount = entry.amount_msat;`)
    out.push(`${E}1m${E}34m    |${R}                          ${E}1m${E}34m------${R}   ${E}1m${E}31m^^^^^^^^^^^^^^^^^${R} ${E}1m${E}31mexpected \`Amount\`, found \`u64\`${R}`)
    out.push(`${E}1m${E}34m    |${R}                          ${E}1m${E}34m|${R}`)
    out.push(`${E}1m${E}34m    |${R}                          ${E}1m${E}34mexpected due to this${R}`)
    out.push('')
    out.push(`${E}1mFor more information about this error, try \`rustc --explain E0308\`.${R}`)
    out.push(`${E}1m${E}31merror${R}${E}1m: could not compile \`ledger-core\` (lib) due to 1 previous error${R}`)
    out.push(`${E}1m${E}33mwarning${R}${E}1m: build failed, waiting for other jobs to finish...${R}`)
    return out
  }
  out.push(compiling('ledger-sync v0.9.2 (/src)'))
  out.push(`${E}1m${E}32m    Finished${R} \`release\` profile [optimized] target(s) in ${Math.floor(secs / 60)}m ${String(Math.round(secs % 60)).padStart(2, '0')}s`)
  return out
}

function apt(rng: Rng, total: number): string[] {
  const out: string[] = []
  const suites = ['noble', 'noble-updates', 'noble-backports', 'noble-security']
  let n = 1
  for (const s of suites) out.push(`Get:${n++} http://ports.ubuntu.com/ubuntu-ports ${s} InRelease [${rng.int(120, 270)} kB]`)
  for (const s of suites) for (const c of ['main', 'universe', 'restricted']) out.push(`Get:${n++} http://ports.ubuntu.com/ubuntu-ports ${s}/${c} arm64 Packages [${rng.float(0.2, 19).toFixed(1)} MB]`)
  out.push(`Fetched ${rng.float(24, 38).toFixed(1)} MB in ${rng.int(2, 6)}s (${rng.float(6, 14).toFixed(1)} MB/s)`)
  out.push('Reading package lists...', 'Reading package lists...', 'Building dependency tree...', 'Reading state information...')
  const pkgs = ['libc6-dev', 'gcc-13', 'g++-13', 'cpp-13', 'binutils', 'binutils-aarch64-linux-gnu', 'libstdc++-13-dev', 'make', 'cmake', 'cmake-data', 'ninja-build', 'git', 'git-man', 'ccache', 'libcurl4t64', 'libssl3t64', 'libssl-dev', 'pkg-config', 'ca-certificates', 'openssl', 'libgomp1', 'libarchive13t64', 'libjsoncpp25', 'librhash0', 'libuv1t64', 'libxml2', 'libisl23', 'libmpc3', 'libmpfr6', 'libgcc-13-dev', 'libhiredis1.1.0', 'liberror-perl', 'perl', 'perl-modules-5.38', 'libperl5.38t64', 'patch', 'dpkg-dev', 'build-essential', 'protobuf-compiler', 'libprotobuf32t64', 'libprotoc32t64', 'xz-utils', 'libexpat1']
  const count = Math.max(8, Math.min(pkgs.length, Math.round(total / 4.2)))
  const chosen = pkgs.slice(0, count)
  out.push('The following NEW packages will be installed:', `  ${chosen.join(' ')}`)
  out.push(`0 upgraded, ${count} newly installed, 0 to remove and 0 not upgraded.`, `Need to get ${rng.float(18, 92).toFixed(1)} MB of archives.`, `After this operation, ${rng.int(80, 410)} MB of additional disk space will be used.`)
  chosen.forEach((p, i) => out.push(`Get:${i + 1} http://ports.ubuntu.com/ubuntu-ports noble/main arm64 ${p} arm64 ${rng.int(1, 13)}.${rng.int(0, 40)}.${rng.int(0, 9)}-${rng.int(1, 6)}ubuntu${rng.int(1, 4)} [${rng.int(12, 9800)} kB]`))
  out.push(`${E}1;33mdebconf: delaying package configuration, since apt-utils is not installed${R}`)
  out.push(`Fetched ${rng.float(18, 92).toFixed(1)} MB in ${rng.int(1, 5)}s (${rng.float(9, 31).toFixed(1)} MB/s)`)
  chosen.forEach((p) => out.push(`Selecting previously unselected package ${p}.`, `Unpacking ${p} ...`))
  chosen.forEach((p) => out.push(`Setting up ${p} ...`))
  out.push('Processing triggers for libc-bin (2.39-0ubuntu8.6) ...')
  return out
}

function apk(rng: Rng, total: number): string[] {
  const out = ['fetch https://dl-cdn.alpinelinux.org/alpine/v3.22/main/aarch64/APKINDEX.tar.gz', 'fetch https://dl-cdn.alpinelinux.org/alpine/v3.22/community/aarch64/APKINDEX.tar.gz']
  const pkgs = ['ca-certificates', 'brotli-libs', 'c-ares', 'libunistring', 'libidn2', 'nghttp2-libs', 'libpsl', 'zstd-libs', 'libcurl', 'curl', 'tini', 'tzdata', 'glib', 'libexpat', 'libjpeg-turbo', 'libpng', 'libwebp', 'lcms2', 'fftw-double-libs', 'vips']
  const n = Math.max(4, Math.min(pkgs.length, total - 4))
  for (let i = 0; i < n; i++) out.push(`(${i + 1}/${n}) Installing ${pkgs[i]} (${rng.int(1, 9)}.${rng.int(0, 60)}.${rng.int(0, 9)}-r${rng.int(0, 4)})`)
  out.push('Executing busybox-1.37.0-r18.trigger', 'Executing ca-certificates-20250619-r0.trigger', `OK: ${rng.int(11, 64)} MiB in ${16 + n} packages`)
  return out
}

function cmakeConfig(): string[] {
  return [
    '-- The C compiler identification is GNU 13.3.0',
    '-- The CXX compiler identification is GNU 13.3.0',
    '-- Detecting C compiler ABI info',
    '-- Detecting C compiler ABI info - done',
    '-- Check for working C compiler: /usr/bin/cc - skipped',
    '-- Detecting C compile features',
    '-- Detecting C compile features - done',
    '-- Detecting CXX compiler ABI info',
    '-- Detecting CXX compiler ABI info - done',
    '-- Check for working CXX compiler: /usr/bin/c++ - skipped',
    '-- Detecting CXX compile features',
    '-- Detecting CXX compile features - done',
    '-- Found Git: /usr/bin/git (found version "2.43.0")',
    '-- Performing Test CMAKE_HAVE_LIBC_PTHREAD',
    '-- Performing Test CMAKE_HAVE_LIBC_PTHREAD - Success',
    '-- Found Threads: TRUE',
    '-- ccache found, compilation results will be cached. Disable with GGML_CCACHE=OFF.',
    '-- CMAKE_SYSTEM_PROCESSOR: aarch64',
    '-- GGML_SYSTEM_ARCH: ARM',
    '-- Including CPU backend',
    '-- Found OpenMP_C: -fopenmp (found version "4.5")',
    '-- Found OpenMP_CXX: -fopenmp (found version "4.5")',
    '-- Found OpenMP: TRUE (found version "4.5")',
    '-- ARM detected',
    '-- Performing Test GGML_COMPILER_SUPPORTS_FP16_FORMAT_I3E',
    '-- Performing Test GGML_COMPILER_SUPPORTS_FP16_FORMAT_I3E - Failed',
    '-- ARM -mcpu not found, -mcpu=native will be used',
    '-- Performing Test GGML_MACHINE_SUPPORTS_dotprod',
    '-- Performing Test GGML_MACHINE_SUPPORTS_dotprod - Success',
    '-- Performing Test GGML_MACHINE_SUPPORTS_i8mm',
    '-- Performing Test GGML_MACHINE_SUPPORTS_i8mm - Success',
    '-- Performing Test GGML_MACHINE_SUPPORTS_sve',
    '-- Performing Test GGML_MACHINE_SUPPORTS_sve - Success',
    '-- ARM feature DOTPROD enabled',
    '-- ARM feature SVE enabled',
    '-- ARM feature MATMUL_INT8 enabled',
    '-- Adding CPU backend variant ggml-cpu: -mcpu=native+dotprod+i8mm+sve',
    '-- Found CUDAToolkit: /usr/local/cuda/targets/sbsa-linux/include (found version "12.6.85")',
    '-- CUDA Toolkit found',
    '-- Using CUDA architectures: native',
    '-- The CUDA compiler identification is NVIDIA 12.6.85',
    '-- Detecting CUDA compiler ABI info',
    '-- Detecting CUDA compiler ABI info - done',
    '-- Check for working CUDA compiler: /usr/local/cuda/bin/nvcc - skipped',
    '-- Detecting CUDA compile features',
    '-- Detecting CUDA compile features - done',
    '-- CUDA host compiler is GNU 13.3.0',
    '-- Including CUDA backend',
    '-- ggml version: 0.9.4',
    '-- ggml commit:  b6142',
    '-- Found CURL: /usr/lib/aarch64-linux-gnu/libcurl.so (found version "8.5.0")',
    '-- Configuring done (9.4s)',
    '-- Generating done (0.4s)',
    '-- Build files have been written to: /src/build',
  ]
}

function goMod(rng: Rng, total: number): string[] {
  const mods = ['github.com/go-chi/chi/v5 v5.2.3', 'github.com/jackc/pgx/v5 v5.7.6', 'golang.org/x/crypto v0.45.0', 'golang.org/x/sync v0.18.0', 'golang.org/x/sys v0.38.0', 'golang.org/x/text v0.31.0', 'golang.org/x/net v0.47.0', 'golang.org/x/image v0.33.0', 'github.com/google/uuid v1.6.0', 'github.com/klauspost/compress v1.18.2', 'github.com/prometheus/client_golang v1.23.2', 'github.com/prometheus/common v0.67.4', 'github.com/prometheus/procfs v0.19.2', 'google.golang.org/protobuf v1.36.10', 'github.com/rs/zerolog v1.34.0', 'github.com/mattn/go-isatty v0.0.20', 'github.com/mattn/go-colorable v0.1.14', 'github.com/spf13/pflag v1.0.10', 'github.com/spf13/cobra v1.10.2', 'github.com/stretchr/testify v1.11.1', 'gopkg.in/yaml.v3 v3.0.1', 'github.com/davidbyttow/govips/v2 v2.16.0', 'github.com/disintegration/imaging v1.6.2', 'github.com/rwcarlsen/goexif v0.0.0-20190401172101-9e8deecbddbd', 'modernc.org/sqlite v1.40.1', 'modernc.org/libc v1.67.1', 'modernc.org/memory v1.11.0', 'github.com/dustin/go-humanize v1.0.1', 'github.com/quic-go/quic-go v0.57.1', 'github.com/pion/stun/v3 v3.0.2']
  return mods.slice(0, Math.min(mods.length, total)).map((m) => `go: downloading ${m}`).sort(() => rng.next() - 0.5)
}

function pip(rng: Rng, total: number): string[] {
  const pkgs = ['fastapi==0.124.0', 'starlette==0.50.0', 'pydantic==2.12.5', 'pydantic-core==2.41.5', 'uvicorn==0.38.0', 'anyio==4.12.0', 'sqlalchemy==2.0.44', 'alembic==1.17.2', 'httpx==0.28.1', 'jinja2==3.1.6', 'markupsafe==3.0.3', 'python-multipart==0.0.20', 'orjson==3.11.5', 'click==8.3.1', 'h11==0.16.0', 'idna==3.11', 'sniffio==1.3.1', 'typing-extensions==4.15.0', 'markdown-it-py==4.0.0', 'bleach==6.3.0', 'argon2-cffi==25.1.0', 'cryptography==46.0.3']
  const out: string[] = []
  const n = Math.min(pkgs.length, Math.max(6, Math.round(total / 4)))
  for (let i = 0; i < n; i++) {
    const [name, ver] = pkgs[i]!.split('==') as [string, string]
    out.push(`Collecting ${name}==${ver} (from -r requirements.txt (line ${i + 1}))`)
    out.push(`  Downloading ${name.replace(/-/g, '_')}-${ver}-${rng.chance(0.3) ? 'cp314-cp314-manylinux_2_28_aarch64' : 'py3-none-any'}.whl.metadata (${rng.float(1.2, 28).toFixed(1)} kB)`)
  }
  for (let i = 0; i < n; i++) {
    const [name, ver] = pkgs[i]!.split('==') as [string, string]
    out.push(`Downloading ${name.replace(/-/g, '_')}-${ver}-py3-none-any.whl (${rng.int(11, 4200)} kB)`)
    if (rng.chance(0.4)) out.push(`   ${E}38;5;70m━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━${R} ${E}32m${rng.float(0.2, 4.2).toFixed(1)}/${rng.float(0.2, 4.2).toFixed(1)} MB${R} ${E}31m${rng.float(8, 41).toFixed(1)} MB/s${R} eta ${E}36m0:00:00${R}`)
  }
  out.push(`Installing collected packages: ${pkgs.slice(0, n).map((p) => p.split('==')[0]).join(', ')}`)
  out.push(`Successfully installed ${pkgs.slice(0, n).map((p) => p.replace('==', '-')).join(' ')}`)
  out.push(`${E}1m${E}33mWARNING: Running pip as the 'root' user can result in broken permissions and conflicting behaviour with the system package manager.${R}`)
  return out
}

function npmCi(rng: Rng): string[] {
  return [
    'npm warn deprecated inflight@1.0.6: This module is not supported, and leaks memory. Do not use it.',
    'npm warn deprecated glob@7.2.3: Glob versions prior to v9 are no longer supported',
    '',
    `added ${rng.int(380, 460)} packages, and audited ${rng.int(461, 470)} packages in ${rng.int(8, 21)}s`,
    '',
    `${rng.int(80, 110)} packages are looking for funding`,
    '  run `npm fund` for details',
    '',
    'found 0 vulnerabilities',
  ]
}

function npmBuild(rng: Rng, fail: boolean): string[] {
  const out = ['', '> photo-vault-web@2.4.0 build', '> vite build', '', `${E}36mvite v8.4.2 ${E}32mbuilding for production...${R}`, 'transforming...']
  if (fail) {
    out.push(`${E}31m✗${R} Build failed in 1.92s`)
    out.push(`${E}31merror during build:${R}`)
    out.push(`${E}31m[vite:svelte] src/routes/Album.svelte:88:14 \`albumId\` is not defined${R}`)
    out.push('https://svelte.dev/e/reference_error')
    out.push('file: /app/src/routes/Album.svelte:88:14')
    out.push('')
    out.push(' 86 |    $effect(() => {')
    out.push(' 87 |      if (!open) return')
    out.push(` 88 |      load(albumId)`)
    out.push('                   ^')
    out.push(' 89 |    })')
    out.push('npm error Lifecycle script `build` failed with error:')
    out.push('npm error code 1')
    out.push('npm error path /app')
    out.push('npm error command failed')
    out.push('npm error command sh -c vite build')
    return out
  }
  out.push(`${E}32m✓${R} ${rng.int(290, 340)} modules transformed.`, 'rendering chunks...', 'computing gzip size...')
  const rows: [string, number][] = [['dist/index.html', 0.62], [`dist/assets/index-${rng.string(8, 'ABCDEFGHJKLMNPQRSTUVWXYZabcdefghijkmnpqrstuvwxyz23456789')}.css`, rng.float(38, 46)], [`dist/assets/vendor-${rng.string(8, 'ABCDEFGHJKLMNPQRSTUVWXYZabcdefghijkmnpqrstuvwxyz23456789')}.js`, rng.float(88, 104)], [`dist/assets/index-${rng.string(8, 'ABCDEFGHJKLMNPQRSTUVWXYZabcdefghijkmnpqrstuvwxyz23456789')}.js`, rng.float(196, 228)]]
  for (const [f, kb] of rows) out.push(`${E}2m${f.replace(/[^/]+$/, '')}${R}${E}36m${f.replace(/^.*\//, '').padEnd(30)}${R} ${E}1m${E}2m${kb.toFixed(2).padStart(7)} kB${R}${E}2m │ gzip: ${(kb * 0.31).toFixed(2).padStart(6)} kB${R}`)
  out.push(`${E}32m✓ built in ${rng.float(2.4, 4.8).toFixed(2)}s${R}`)
  return out
}

/** Every line a step prints when it actually runs (deterministic for a seed). */
export function stepLines(tpl: StepTpl, seed: number, opts: { fail: boolean; secs: number; verbose?: boolean }): string[] {
  const rng = new Rng(hash(seed, tpl.name))
  const total = (tpl.lines ?? 0) * (opts.verbose ? 40 : 1)
  switch (tpl.kind) {
    case 'apt':
      return apt(rng, total)
    case 'apk':
      return apk(rng, total)
    case 'cmake-config':
      return cmakeConfig()
    case 'ninja':
      return ninja(rng, total, /--target (\S+)/.exec(tpl.name)?.[1] ?? 'app', opts.fail)
    case 'cargo-fetch':
      return CRATES.slice(0, Math.min(CRATES.length, total)).map((c) => `${E}1m${E}32m  Downloaded${R} ${c}`).concat([`${E}1m${E}32m  Downloaded${R} ${Math.min(CRATES.length, total)} crates (${rng.float(18, 31).toFixed(1)} MB) in ${rng.float(3, 9).toFixed(2)}s (largest was \`ring\` at 4.9 MB)`])
    case 'cargo-build':
      return cargoBuild(rng, total, opts.fail, opts.secs)
    case 'npm-ci':
      return npmCi(rng)
    case 'npm-build':
      return npmBuild(rng, opts.fail)
    case 'go-mod':
      return goMod(rng, total)
    case 'go-build':
      return opts.fail
        ? ['# example.net/workshop/photo-vault/internal/thumbs', `internal/thumbs/resize.go:142:27: ${E}31mcannot use opts (variable of type *ResizeOptions) as ResizeOptions value in argument to pipeline.Resize${R}`, 'internal/thumbs/resize.go:155:3: declared and not used: orient']
        : []
    case 'pip':
      return pip(rng, total)
    case 'strip':
    case 'none':
      return []
  }
}

/** The one-line and full error for a failed step. */
export function failureText(tpl: StepTpl): { short: string; detail: string } {
  const cmd = tpl.name.replace(/^\[[^\]]+\]\s+RUN\s+/, '').replace(/--mount=\S+\s+/g, '')
  const code = tpl.kind === 'cargo-build' ? 101 : tpl.kind === 'go-build' ? 1 : 1
  const short = `process "/bin/sh -c ${cmd}" did not complete successfully: exit code: ${code}`
  const where = tpl.kind === 'ninja' ? 'Dockerfile:14' : tpl.kind === 'cargo-build' ? 'Dockerfile:11' : 'Dockerfile:9'
  const detail = `failed to solve: ${short}\n\n${where}\n--------------------\n  ${Number(where.split(':')[1]) - 1} |     \n  ${where.split(':')[1]} | >>> RUN ${cmd}\n  ${Number(where.split(':')[1]) + 1} |     \n--------------------`
  return { short, detail }
}

export const ENGINE_LOG = [
  ['info', 'auto snapshotter: using overlayfs'],
  ['info', 'found worker "o6z6qwl4mlhmbwaa3xg6h88g9", labels=map[org.mobyproject.buildkit.worker.executor:oci org.mobyproject.buildkit.worker.network:cni org.mobyproject.buildkit.worker.oci.process-mode:sandbox org.mobyproject.buildkit.worker.snapshotter:overlayfs], platforms=[linux/arm64]'],
  ['warn', 'skipping containerd worker, as "/run/containerd/containerd.sock" does not exist'],
  ['info', 'found 1 workers, default="o6z6qwl4mlhmbwaa3xg6h88g9"'],
  ['warn', 'currently, only the default worker can be used.'],
  ['info', 'running server on /run/kiln/buildkitd.sock'],
] as const
