/**
 * The mock node: an in-memory, ticking model of a Kiln server that the mock API reads from.
 *
 * Builds are planned up front (which steps hit the cache, how long each runs, whether one
 * fails) and everything else (step states, counts, log output) is derived from the plan
 * and the elapsed time, so a build "replays" the same way however often it is asked about.
 */
import type {
  ActivityEvent,
  ActivityKind,
  Alert,
  BuildDetail,
  BuildStatus,
  BuildStep,
  BuildSummary,
  CacheRecord,
  CacheSummary,
  CacheType,
  CaInfo,
  Client,
  DayStats,
  DiskInfo,
  Endpoint,
  EngineLogLine,
  EngineStatus,
  Enrollment,
  LimitsStatus,
  LogChunk,
  NodeInfo,
  Overview,
  ProjectStats,
  PruneJob,
  PruneRequest,
  Sample,
  Settings,
  StatsSummary,
  StepCounts,
  StepProgress,
  StepStatus,
  StorageOverview,
} from '../src/lib/api/types'
import { ENGINE_LOG, PROJECTS, failureText, stepLines, type ProjectTpl, type StepTpl } from './fixtures.ts'
import { Rng, hash } from './prng.ts'

export type Scenario = 'idle' | 'busy' | 'empty' | 'paused' | 'lowdisk' | 'guard'
export const SCENARIOS: Scenario[] = ['idle', 'busy', 'empty', 'paused', 'lowdisk', 'guard']

const GiB = 1024 ** 3
const MiB = 1024 ** 2
const DAY = 86_400_000

const iso = (ms: number) => new Date(ms).toISOString()

interface PlannedStep {
  tpl: StepTpl
  index: number
  id: string
  inputs: string[]
  cached: boolean
  /** Offset from build start, ms. */
  start: number
  dur: number
  failed: boolean
}

interface MockBuild {
  id: string
  seed: number
  tpl: ProjectTpl
  clientId: string
  revision: string
  dirty: boolean
  startedMs: number
  plan: PlannedStep[]
  /** Planned length, ms (cut short by a failure or cancel). */
  totalMs: number
  outcome: Exclude<BuildStatus, 'running'>
  /** Absolute end time; unset while running. */
  endMs?: number
  /** Time spent frozen so far. */
  frozenMs: number
  verbose: boolean
  /** Running builds only: output recorded so far, exactly as it was streamed. */
  chunks: LogChunk[]
  emitted: number[]
  lastStatus: StepStatus[]
  typicalMs?: number
}

type Listener = (event: string, data: unknown) => void

export class World {
  scenario: Scenario
  private rng: Rng
  readonly startedMs: number
  node: NodeInfo
  settings: Settings
  clients = new Map<string, Client>()
  enrollments = new Map<string, Enrollment>()
  ca: CaInfo
  builds: MockBuild[] = []
  records: CacheRecord[] = []
  activity: ActivityEvent[] = []
  engineLog: EngineLogLine[] = []
  samples: Sample[] = []
  history: Sample[] = []
  otherDiskBytes: number
  diskTotal: number
  historyBytes = 0
  paused: { reason: 'manual' | 'disk' | 'memory'; frozen: boolean; since: number } | null = null
  frozenSince: number | null = null
  engineSince: number
  engineState: 'running' | 'restarting' = 'running'
  prune: PruneJob | null = null
  lastPrune: PruneJob | null = null
  oomKills = 0
  throttled = 0
  memPeak = 0
  hostMemBase: number
  private listeners = new Set<Listener>()
  private buildListeners = new Map<string, Set<Listener>>()
  private timer: ReturnType<typeof setInterval> | null = null
  private tickCount = 0
  private nextBuildAt = 0
  private lineCache = new Map<string, string[]>()
  private lastAlerts = ''
  private seq = 0

  constructor(scenario: Scenario, now = Date.now()) {
    this.scenario = scenario
    this.rng = new Rng(20261210)
    this.startedMs = now - 6 * DAY - 3 * 3_600_000 - 17 * 60_000
    this.engineSince = this.startedMs + 4_000
    this.diskTotal = 1_920 * 1000 ** 3
    this.otherDiskBytes = 1_052 * 1000 ** 3
    this.hostMemBase = scenario === 'guard' ? 34 * GiB : 71 * GiB
    this.node = {
      id: 'k7f3q9',
      name: 'foundry',
      version: '0.1.0',
      buildkitVersion: 'v0.35.2',
      arch: 'aarch64',
      platform: 'linux/arm64',
      platforms: ['linux/arm64'],
      kernel: '6.12.57+deb13-arm64',
      cpuModel: 'Arm Cortex-X925 / Cortex-A725',
      cpus: 20,
      memoryBytes: 128 * GiB,
      startedAt: iso(this.startedMs),
      demo: true,
    }
    this.settings = {
      nodeName: 'foundry',
      limits: { cpuPercent: 90, memoryMode: 'auto', memoryBytes: 0, memoryReserveBytes: 16 * GiB, maxParallelism: 0 },
      gc: { enabled: true, maxUsedBytes: 200e9, minFreeBytes: 180e9, reservedBytes: 10e9, keepDurationHours: 720 },
      diskGuard: { enabled: true, minFreeBytes: 40e9 },
      network: { mode: 'isolated' },
      history: { maxBuilds: 500, maxAgeDays: 90, maxLogBytesPerBuild: 8 * MiB },
      clientCertDays: 365,
      notifications: [
        { id: 'n-phone', name: 'Phone', type: 'ntfy', url: 'https://ntfy.example.net/kiln-foundry', enabled: true, events: ['build.failed', 'build.slow', 'guard'], minDurationSec: 600, hasToken: true },
      ],
    }
    this.ca = {
      fingerprint: this.fingerprint(),
      createdAt: iso(now - 212 * DAY),
      expiresAt: iso(now - 212 * DAY + 3650 * DAY),
      pin: `sha256//${this.rng.string(43, 'ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789+/')}=`,
      serverName: 'kiln',
    }
    this.seed(now)
  }

  // ───────────────────────── seeding ─────────────────────────

  private fingerprint(): string {
    return Array.from({ length: 32 }, () => this.rng.hex(2).toUpperCase()).join(':')
  }

  private seed(now: number) {
    const empty = this.scenario === 'empty'
    for (const [i, [level, message]] of ENGINE_LOG.entries()) this.engineLog.push({ at: iso(this.startedMs + 800 + i * 140), level, message })
    this.log('engine.started', 'info', 'Build engine started (BuildKit v0.35.2, overlayfs, isolated network)', {}, this.engineSince)
    if (empty) {
      this.otherDiskBytes = 1_052 * 1000 ** 3
      this.pushSamples(now)
      return
    }

    const mk = (id: string, name: string, c: Partial<Client>) => {
      const client: Client = { id, name, status: 'active', createdAt: iso(now - 200 * DAY), connections: 0, builds: 0, bytesIn: 0, bytesOut: 0, ...c }
      if (client.status !== 'pending') client.fingerprint = this.fingerprint()
      this.clients.set(id, client)
    }
    mk('c-workbench', 'workbench', { note: 'Main dev box, x86_64', createdAt: iso(now - 201 * DAY), enrolledAt: iso(now - 201 * DAY + 90_000), expiresAt: iso(now + 164 * DAY), lastAddr: '192.168.1.20' })
    mk('c-laptop', 'laptop', { createdAt: iso(now - 143 * DAY), enrolledAt: iso(now - 143 * DAY + 40_000), expiresAt: iso(now + 222 * DAY), lastAddr: '192.168.1.37' })
    mk('c-studio', 'studio-mac', { note: 'Apple silicon; builds the arm64 half here', createdAt: iso(now - 353 * DAY), enrolledAt: iso(now - 353 * DAY + 70_000), expiresAt: iso(now + 12 * DAY), lastAddr: '192.168.1.42' })
    mk('c-buildbot', 'ci-runner', { note: 'Nightly builds', createdAt: iso(now - 88 * DAY), enrolledAt: iso(now - 88 * DAY), expiresAt: iso(now + 277 * DAY), lastAddr: '192.168.1.61', serverGeneratedKey: true })
    mk('c-old', 'old-thinkpad', { status: 'revoked', createdAt: iso(now - 190 * DAY), enrolledAt: iso(now - 190 * DAY + 55_000), expiresAt: iso(now + 175 * DAY), revokedAt: iso(now - 31 * DAY), lastAddr: '192.168.1.90', lastSeenAt: iso(now - 47 * DAY) })
    mk('c-pending', 'garage-pc', { status: 'pending', createdAt: iso(now - 26 * 3_600_000) })

    // History: about two weeks of builds, denser on weekdays and in the evening.
    const count = 74
    let t = now - 13.6 * DAY
    for (let i = 0; i < count; i++) {
      t += this.rng.skewed((13.2 * DAY * 0.6) / count, 0.9)
      if (t > now - 9 * 60_000) break
      const tpl = this.rng.weighted(PROJECTS, (p) => p.weight)
      const roll = this.rng.next()
      const outcome: MockBuild['outcome'] = roll < 0.105 ? 'failed' : roll < 0.14 ? 'canceled' : 'succeeded'
      const b = this.plan(tpl, t, outcome, { warm: this.rng.chance(0.72) })
      b.endMs = b.startedMs + b.totalMs
      if (b.endMs > now - 4 * 60_000) continue
      this.builds.push(b)
    }
    // One enormous log, to exercise the log viewer.
    const big = this.plan(PROJECTS[0]!, now - 2.2 * DAY, 'succeeded', { warm: false, verbose: true })
    big.endMs = big.startedMs + big.totalMs
    this.builds.push(big)
    this.builds.sort((a, b) => a.startedMs - b.startedMs)
    this.retypical()

    for (const b of this.builds) {
      const c = this.clients.get(b.clientId)!
      c.builds++
      c.bytesIn += Math.round(this.rng.float(2, 60) * MiB)
      c.bytesOut += Math.round(this.rng.float(40, 2600) * MiB)
      if (!c.lastSeenAt || Date.parse(c.lastSeenAt) < b.endMs!) c.lastSeenAt = iso(b.endMs!)
      this.historyBytes += 5_000 + this.logBytes(b, b.totalMs) * 0.22
      if (b.outcome === 'failed') this.log('build.finished', 'warn', `${b.tpl.name} failed after ${fmtDur(b.totalMs)}`, { buildId: b.id, clientId: b.clientId }, b.endMs!)
    }

    this.seedCache(now)
    this.seedActivity(now)

    if (this.scenario === 'busy' || this.scenario === 'paused' || this.scenario === 'guard') {
      const hero = this.plan(PROJECTS[0]!, now - (9 * 60 + 41) * 1000, 'succeeded', { warm: false, client: 'c-workbench', partial: true })
      this.start(hero, now, true)
      const second = this.plan(PROJECTS[2]!, now - 52_000, 'succeeded', { warm: true, client: 'c-laptop' })
      this.start(second, now, true)
      this.nextBuildAt = now + 95_000
    } else {
      this.nextBuildAt = now + 150_000
    }
    if (this.scenario === 'paused') {
      this.paused = { reason: 'manual', frozen: true, since: now - 127_000 }
      this.frozenSince = now
      this.log('engine.paused', 'info', 'Builds paused; 2 running builds frozen', {}, now - 127_000)
    }
    if (this.scenario === 'lowdisk') {
      // Another service filled the disk; the guard closed the gate.
      const cache = this.cacheSummary().totalBytes
      this.otherDiskBytes = this.diskTotal - cache - this.historyBytes - 31.6 * 1000 ** 3
      this.paused = { reason: 'disk', frozen: false, since: now - 14 * 60_000 }
      this.log('guard.disk', 'error', 'Disk guard: 31.6 GB free is below the 40 GB floor. New builds are refused until space is freed.', {}, now - 14 * 60_000)
    }
    this.pushSamples(now)
  }

  private seedCache(now: number) {
    const r = new Rng(77)
    const add = (type: CacheType, description: string, sizeBytes: number, ageH: number, o: Partial<CacheRecord> = {}) => {
      const created = now - ageH * 3_600_000 - r.float(0, 40) * 3_600_000
      this.records.push({
        id: r.ref(),
        type,
        description,
        sizeBytes: Math.round(sizeBytes),
        inUse: false,
        shared: r.chance(0.35),
        mutable: type === 'exec.cachemount' || type === 'source.local',
        createdAt: iso(created),
        lastUsedAt: iso(Math.min(now - 60_000, created + r.float(0.05, 1) * (now - created))),
        usageCount: Math.max(1, Math.round(r.skewed(6, 1))),
        parents: [],
        ...o,
      })
    }
    for (const p of PROJECTS) {
      const scale = p.name === 'llama-engine' ? 1 : p.name === 'ledger-sync' ? 0.35 : 0.2
      for (const s of p.steps) {
        if (s.internal) continue
        const generations = s.cacheP > 0.9 ? 1 : p.name === 'llama-engine' ? 5 : 3
        for (let g = 0; g < generations; g++) {
          const size = s.progress === 'pull' ? r.float(0.4, 7.8) * GiB * (p.name === 'llama-engine' ? 1 : 0.12) : s.kind === 'ninja' ? r.float(1.1, 3.4) * GiB : s.kind === 'cargo-build' ? r.float(0.6, 1.7) * GiB : s.kind === 'apt' ? r.float(180, 900) * MiB * scale * 3 : s.name.includes('COPY') ? r.float(0.2, 380) * MiB * scale : r.float(4, 600) * MiB * scale
          add('regular', s.name, size, g * 60 + r.float(1, 200))
        }
      }
      add('source.local', `local source for context (${p.name})`, r.float(1, 52) * MiB * (p.name === 'llama-engine' ? 6 : 1), r.float(1, 90))
      add('source.local', `local source for dockerfile (${p.name})`, r.float(4, 40) * 1024, r.float(1, 90))
    }
    add('exec.cachemount', 'cached mount /root/.cache/ccache from exec /bin/sh -c cmake --build build -j20 --target llama-server', 11.4 * GiB, 300, { usageCount: 41 })
    add('exec.cachemount', 'cached mount /src/target from exec /bin/sh -c cargo build --release --locked', 6.9 * GiB, 280, { usageCount: 33 })
    add('exec.cachemount', 'cached mount /usr/local/cargo/registry from exec /bin/sh -c cargo fetch --locked', 1.3 * GiB, 280, { usageCount: 36 })
    add('exec.cachemount', 'cached mount /root/.cache/go-build from exec /bin/sh -c go build -trimpath -o /out/photo-vault ./cmd/server', 2.2 * GiB, 240, { usageCount: 52 })
    add('exec.cachemount', 'cached mount /go/pkg/mod from exec /bin/sh -c go mod download', 0.9 * GiB, 240, { usageCount: 57 })
    add('exec.cachemount', 'cached mount /root/.npm from exec /bin/sh -c npm ci', 0.64 * GiB, 200, { usageCount: 29 })
    add('exec.cachemount', 'cached mount /root/.cache/pip from exec /bin/sh -c pip install -r requirements.txt', 0.31 * GiB, 150, { usageCount: 12 })
    add('source.git.checkout', 'git snapshot for https://git.example.net/workshop/llama-engine.git#b6142', 412 * MiB, 500)
    add('source.git.checkout', 'git snapshot for https://git.example.net/workshop/ggml-vendor.git#v0.9.4', 96 * MiB, 620)
    add('frontend', 'pulled from docker.io/docker/dockerfile:1.29.0@sha256:9d0c2f8a3e15', 84 * MiB, 700, { usageCount: 120 })
    add('frontend', 'pulled from docker.io/docker/dockerfile:1.28.1@sha256:31fa0e7c5b22', 82 * MiB, 1400, { usageCount: 64 })
    add('internal', 'buildkit history blobs', 212 * MiB, 800)
    add('internal', 'mount / from exec gateway', 38 * MiB, 320)
    if (this.scenario === 'lowdisk') for (const rec of this.records) if (rec.type === 'regular') rec.sizeBytes = Math.round(rec.sizeBytes * 2.6)
  }

  private seedActivity(now: number) {
    const at = (h: number) => now - h * 3_600_000
    this.log('auth.login', 'info', 'Signed in to the dashboard from 192.168.1.20', {}, at(0.4))
    this.log('client.connected', 'info', 'workbench connected from 192.168.1.20', { clientId: 'c-workbench' }, at(0.42))
    this.log('prune', 'info', 'Automatic cleanup removed 38 entries and freed 14.2 GB', {}, at(7.3))
    this.log('client.created', 'info', 'Client garage-pc created; waiting for enrollment', { clientId: 'c-pending' }, at(26))
    this.log('settings.changed', 'info', 'CPU limit changed from 100% to 90% (18 of 20 cores)', {}, at(31))
    this.log('guard.memory', 'warn', 'Memory guard lowered the build cap to 22.4 GiB while host memory was short', {}, at(52))
    this.log('client.rejected', 'warn', 'Rejected a connection from 192.168.1.90: certificate for old-thinkpad is revoked', { clientId: 'c-old' }, at(96))
    this.log('auth.failed', 'warn', 'Failed sign-in attempt from 192.168.1.37', {}, at(120))
    this.log('client.revoked', 'info', 'Client old-thinkpad revoked', { clientId: 'c-old' }, now - 31 * DAY)
    this.activity.sort((a, b) => Date.parse(b.at) - Date.parse(a.at))
  }

  // ───────────────────────── builds ─────────────────────────

  private plan(tpl: ProjectTpl, startedMs: number, outcome: MockBuild['outcome'], o: { warm: boolean; client?: string; verbose?: boolean; partial?: boolean }): MockBuild {
    const seed = this.rng.int(1, 2 ** 31)
    const r = new Rng(seed)
    const steps: PlannedStep[] = []
    let miss = false
    tpl.steps.forEach((s, index) => {
      // A cache miss invalidates everything that depends on it.
      const depMiss = s.deps.some((d) => !steps[d]!.cached && !steps[d]!.tpl.internal)
      let cached = !s.internal && !depMiss && r.chance(o.warm ? Math.min(0.995, s.cacheP + 0.25) : s.cacheP)
      if (o.partial && !s.internal) cached = s.cacheP > 0.9 && !depMiss
      if (!cached && !s.internal) miss = true
      const start = s.deps.length ? Math.max(...s.deps.map((d) => steps[d]!.start + steps[d]!.dur)) : 0
      const dur = cached ? 0 : Math.round(s.sec * 1000 * r.float(0.86, 1.22))
      steps.push({ tpl: s, index, id: `sha256:${new Rng(hash(seed, index)).hex(64)}`, inputs: [], cached, start, dur, failed: false })
    })
    void miss
    for (const s of steps) s.inputs = s.tpl.deps.map((d) => steps[d]!.id)
    let total = Math.max(...steps.map((s) => s.start + s.dur))
    if (outcome === 'failed') {
      const candidates = steps.filter((s) => !s.cached && ['ninja', 'cargo-build', 'npm-build', 'go-build'].includes(s.tpl.kind))
      const f = candidates.length ? r.pick(candidates) : undefined
      if (f) {
        f.failed = true
        f.dur = Math.round(f.dur * r.float(0.45, 0.82))
        total = f.start + f.dur
      } else outcome = 'succeeded'
    } else if (outcome === 'canceled') {
      total = Math.round(total * r.float(0.2, 0.75))
    }
    return {
      id: r.ref(),
      seed,
      tpl,
      clientId: o.client ?? r.weighted(tpl.clients, (c) => (c === tpl.clients[0] ? 3 : 1)),
      revision: r.hex(40),
      dirty: r.chance(0.18),
      startedMs,
      plan: steps,
      totalMs: Math.max(900, total),
      outcome,
      frozenMs: 0,
      verbose: !!o.verbose,
      chunks: [],
      emitted: steps.map(() => 0),
      lastStatus: steps.map(() => 'pending'),
    }
  }

  private retypical() {
    const byKey = new Map<string, number[]>()
    for (const b of this.builds) {
      const key = `${b.tpl.name}|${b.tpl.target ?? ''}`
      const prior = byKey.get(key) ?? []
      if (prior.length) b.typicalMs = median(prior)
      if (b.outcome === 'succeeded' && b.endMs) byKey.set(key, [...prior, b.totalMs].slice(-12))
    }
  }

  private typicalFor(tpl: ProjectTpl): number | undefined {
    const prior = this.builds.filter((b) => b.tpl === tpl && b.outcome === 'succeeded' && b.endMs).map((b) => b.totalMs).slice(-12)
    return prior.length ? median(prior) : undefined
  }

  /** Put a planned build on the node. With `catchUp`, replay what it has "already" printed. */
  private start(b: MockBuild, now: number, catchUp = false) {
    b.typicalMs = this.typicalFor(b.tpl)
    this.builds.push(b)
    const c = this.clients.get(b.clientId)
    if (c) {
      c.connections = Math.max(c.connections, 0) + 1
      c.lastSeenAt = iso(now)
      c.builds++
    }
    if (catchUp) {
      const elapsed = Math.min(b.totalMs - 1, now - b.startedMs)
      for (let e = 400; e < elapsed; e += 400) this.advance(b, e, false)
      this.advance(b, elapsed, false)
    } else {
      this.log('build.started', 'info', `${b.tpl.name} started by ${c?.name ?? 'unknown'}`, { buildId: b.id, clientId: b.clientId }, now)
      this.emit('build', this.summary(b, now))
    }
    for (const rec of this.records) if (rec.description.includes(b.tpl.name) || b.plan.some((s) => s.cached && s.tpl.name === rec.description)) rec.inUse = true
  }

  elapsed(b: MockBuild, now: number): number {
    if (b.endMs) return b.totalMs
    const frozen = b.frozenMs + (this.frozenSince ? now - this.frozenSince : 0)
    return Math.max(0, Math.min(b.totalMs, now - b.startedMs - frozen))
  }

  private stepStatus(b: MockBuild, s: PlannedStep, e: number): StepStatus {
    const ended = !!b.endMs || e >= b.totalMs
    if (s.cached) return e >= s.start && (s.start < b.totalMs || b.outcome === 'succeeded') ? 'cached' : ended ? 'canceled' : 'pending'
    if (e < s.start || (s.start >= b.totalMs && b.outcome !== 'succeeded')) return ended && b.outcome !== 'succeeded' ? 'canceled' : 'pending'
    if (e < s.start + s.dur) return ended ? (b.outcome === 'succeeded' ? 'done' : 'canceled') : 'running'
    return s.failed ? 'error' : 'done'
  }

  private lines(b: MockBuild, s: PlannedStep): string[] {
    const key = `${b.id}:${s.index}`
    let l = this.lineCache.get(key)
    if (!l) {
      l = s.cached ? [] : stepLines(s.tpl, b.seed, { fail: s.failed, secs: s.dur / 1000, verbose: b.verbose })
      this.lineCache.set(key, l)
      if (this.lineCache.size > 120) this.lineCache.delete(this.lineCache.keys().next().value!)
    }
    return l
  }

  private linesAt(b: MockBuild, s: PlannedStep, e: number): number {
    const all = this.lines(b, s).length
    if (!all || s.cached || e < s.start) return 0
    if (e >= s.start + s.dur) return all
    return Math.floor(all * ((e - s.start) / s.dur))
  }

  private logBytes(b: MockBuild, e: number): number {
    let n = 0
    for (const s of b.plan) {
      if (s.cached || !s.tpl.lines) continue
      const frac = e >= s.start + s.dur ? 1 : e <= s.start ? 0 : (e - s.start) / s.dur
      n += s.tpl.lines * (b.verbose ? 40 : 1) * 78 * frac
    }
    return Math.round(n)
  }

  private counts(b: MockBuild, e: number): StepCounts {
    const c: StepCounts = { total: b.plan.length, completed: 0, cached: 0, errored: 0, running: 0 }
    for (const s of b.plan) {
      const st = this.stepStatus(b, s, e)
      if (st === 'cached') (c.cached++, c.completed++)
      else if (st === 'done') c.completed++
      else if (st === 'error') (c.errored++, c.completed++)
      else if (st === 'running') c.running++
    }
    return c
  }

  summary(b: MockBuild, now: number): BuildSummary {
    const e = this.elapsed(b, now)
    const failed = b.endMs && b.outcome === 'failed' ? b.plan.find((s) => s.failed) : undefined
    const client = this.clients.get(b.clientId)
    return {
      id: b.id,
      status: b.endMs ? b.outcome : 'running',
      project: b.tpl.name,
      source: b.tpl.source,
      revision: b.revision,
      dirty: b.dirty || undefined,
      target: b.tpl.target,
      dockerfile: b.tpl.dockerfile,
      platforms: ['linux/arm64'],
      frontend: 'dockerfile.v0',
      clientId: b.clientId,
      clientName: client?.name,
      startedAt: iso(b.startedMs),
      completedAt: b.endMs ? iso(b.endMs) : undefined,
      durationMs: b.endMs ? b.endMs - b.startedMs : now - b.startedMs,
      steps: this.counts(b, e),
      error: failed ? failureText(failed.tpl).short : b.endMs && b.outcome === 'canceled' ? 'context canceled' : undefined,
      warnings: b.tpl.name === 'llama-engine' ? 2 : 0,
      exporters: b.tpl.exporters,
      logBytes: b.endMs ? this.logBytes(b, b.totalMs) : b.chunks.reduce((n, c) => n + c.data.length, 0),
      logTruncated: b.verbose || undefined,
      typicalDurationMs: b.typicalMs,
    }
  }

  private step(b: MockBuild, s: PlannedStep, e: number): BuildStep {
    const status = this.stepStatus(b, s, e)
    const started = status !== 'pending' && !(status === 'canceled' && e < s.start)
    const done = status === 'done' || status === 'error' || status === 'cached'
    const end = Math.min(s.start + s.dur, b.totalMs)
    let progress: StepProgress[] | undefined
    if (s.tpl.progress && status !== 'pending' && status !== 'cached' && started) {
      const frac = Math.min(1, Math.max(0, (e - s.start) / Math.max(1, s.dur)))
      const r = new Rng(hash(b.seed, s.index, 'p'))
      if (s.tpl.progress === 'pull') {
        const n = r.int(4, 9)
        progress = Array.from({ length: n }, (_, i) => {
          const total = Math.round(r.skewed(120, 1.1) * MiB)
          const f = Math.min(1, Math.max(0, frac * n * 0.9 - i * 0.55))
          return { id: `sha256:${r.hex(12)}`, name: f >= 1 ? 'extracting' : 'downloading', current: Math.round(total * f), total, done: f >= 1 && frac > (i + 1.4) / (n + 0.6) }
        })
      } else if (s.tpl.progress === 'context') {
        const total = Math.round(r.float(0.6, 1.4) * 48 * MiB * (b.tpl.name === 'llama-engine' ? 1 : 0.2))
        progress = [{ id: 'context', name: 'transferring context', current: Math.round(total * frac), total, done: frac >= 1 }]
      } else {
        const parts = ['exporting layers', 'exporting manifest', 'exporting config', 'sending tarball']
        progress = parts.map((name, i) => ({ id: name, name, current: Math.round(Math.min(1, Math.max(0, frac * 4 - i)) * 100), total: 100, done: frac * 4 - i >= 1 }))
      }
    }
    return {
      id: s.id,
      index: s.index,
      name: s.tpl.name,
      stage: s.tpl.stage,
      inputs: s.inputs,
      status,
      cached: s.cached && status === 'cached',
      startedAt: started ? iso(b.startedMs + Math.min(s.start, b.totalMs)) : undefined,
      completedAt: done || (b.endMs && started) ? iso(b.startedMs + end) : undefined,
      durationMs: !started ? undefined : done || b.endMs ? Math.max(0, end - s.start) : Math.max(0, e - s.start),
      error: status === 'error' ? failureText(s.tpl).short : undefined,
      progress,
      logBytes: this.lines(b, s).slice(0, this.linesAt(b, s, e)).reduce((n, l) => n + l.length + 1, 0),
      internal: !!s.tpl.internal,
    }
  }

  detail(b: MockBuild, now: number): BuildDetail {
    const e = this.elapsed(b, now)
    const failed = b.endMs && b.outcome === 'failed' ? b.plan.find((s) => s.failed) : undefined
    return {
      ...this.summary(b, now),
      stepList: b.plan.map((s) => this.step(b, s, e)),
      buildArgs: b.tpl.buildArgs,
      labels: b.tpl.labels,
      errorDetail: failed ? failureText(failed.tpl).detail : undefined,
      cancelable: !b.endMs,
    }
  }

  /** Output of a finished build, rebuilt from the plan. */
  logs(b: MockBuild, now: number, stepId?: string): { chunks: LogChunk[]; truncated: boolean } {
    if (!b.endMs) return { chunks: stepId ? b.chunks.filter((c) => c.step === stepId) : b.chunks, truncated: false }
    void now
    const chunks: LogChunk[] = []
    for (const s of b.plan) {
      if (stepId && s.id !== stepId) continue
      const all = this.lines(b, s)
      const n = this.linesAt(b, s, b.totalMs)
      if (!n) continue
      const per = Math.max(1, Math.ceil(n / Math.max(1, Math.round(Math.min(s.dur, b.totalMs - s.start) / 400))))
      for (let i = 0; i < n; i += per) {
        const slice = all.slice(i, Math.min(n, i + per))
        chunks.push({ step: s.id, t: Math.round(s.start + (i / all.length) * s.dur), stream: slice.some((l) => l.includes('error') || l.includes('warning')) ? 2 : 1, data: slice.join('\n') + '\n' })
      }
    }
    chunks.sort((a, c) => a.t - c.t)
    return { chunks, truncated: b.verbose }
  }

  /** Move a running build to elapsed `e`: record new output and report what changed. */
  private advance(b: MockBuild, e: number, notify: boolean) {
    for (const s of b.plan) {
      const st = this.stepStatus(b, s, e)
      const target = this.linesAt(b, s, e)
      if (target > b.emitted[s.index]!) {
        const slice = this.lines(b, s).slice(b.emitted[s.index]!, target)
        const chunk: LogChunk = { step: s.id, t: Math.round(e), stream: slice.some((l) => l.includes('error') || l.includes('warning')) ? 2 : 1, data: slice.join('\n') + '\n' }
        b.emitted[s.index] = target
        b.chunks.push(chunk)
        if (notify) this.emitBuild(b.id, 'log', chunk)
      }
      const changed = st !== b.lastStatus[s.index]
      if (changed) b.lastStatus[s.index] = st
      if (notify && (changed || (st === 'running' && s.tpl.progress))) this.emitBuild(b.id, 'step', this.step(b, s, e))
    }
  }

  private finish(b: MockBuild, now: number) {
    b.endMs = now
    b.totalMs = Math.min(b.totalMs, this.elapsed({ ...b, endMs: undefined }, now))
    b.frozenMs = 0
    b.startedMs = now - b.totalMs
    const e = b.totalMs
    for (const s of b.plan) this.emitBuild(b.id, 'step', this.step(b, s, e))
    const sum = this.summary(b, now)
    this.emit('build', sum)
    this.emitBuild(b.id, 'build', sum)
    this.emitBuild(b.id, 'end', { status: sum.status })
    const c = this.clients.get(b.clientId)
    if (c) {
      c.connections = Math.max(0, c.connections - 1)
      c.lastSeenAt = iso(now)
      c.bytesOut += Math.round(this.rng.float(60, 1800) * MiB)
      this.emit('client', c)
    }
    this.historyBytes += 5_000 + sum.logBytes * 0.22
    this.log('build.finished', sum.status === 'failed' ? 'warn' : 'info', `${b.tpl.name} ${sum.status === 'succeeded' ? 'finished' : sum.status} in ${fmtDur(b.totalMs)}`, { buildId: b.id, clientId: b.clientId }, now)
    // New layers land in the cache.
    const r = new Rng(b.seed)
    for (const s of b.plan) {
      if (s.cached || s.tpl.internal || this.stepStatus(b, s, e) !== 'done') continue
      this.records.push({ id: r.ref(), type: 'regular', description: s.tpl.name, sizeBytes: Math.round(s.tpl.kind === 'ninja' ? r.float(1.1, 3.2) * GiB : r.float(2, 300) * MiB), inUse: false, shared: false, mutable: false, createdAt: iso(now), lastUsedAt: iso(now), usageCount: 1, parents: [] })
    }
    const stillRunning = this.running()
    for (const rec of this.records) rec.inUse = stillRunning.some((o) => rec.description.includes(o.tpl.name))
    this.emit('cache', this.cacheSummary())
    this.emit('disk', this.disk())
  }

  running(): MockBuild[] {
    return this.builds.filter((b) => !b.endMs)
  }

  find(id: string): MockBuild | undefined {
    return this.builds.find((b) => b.id === id)
  }

  cancel(b: MockBuild, now: number) {
    if (b.endMs) return
    b.outcome = 'canceled'
    b.totalMs = this.elapsed(b, now)
    this.finish(b, now)
  }

  remove(b: MockBuild) {
    this.builds = this.builds.filter((x) => x !== b)
    this.emit('build.removed', { id: b.id })
  }

  // ───────────────────────── live loop ─────────────────────────

  startTicking() {
    if (this.timer) return
    this.timer = setInterval(() => this.tick(Date.now()), 500)
    this.timer.unref?.()
  }

  stop() {
    if (this.timer) clearInterval(this.timer)
    this.timer = null
    this.listeners.clear()
    this.buildListeners.clear()
  }

  private tick(now: number) {
    this.tickCount++
    const frozen = !!this.frozenSince
    if (!frozen) {
      for (const b of this.running()) {
        const e = this.elapsed(b, now)
        this.advance(b, e, true)
        if (e >= b.totalMs) this.finish(b, now)
        else if (this.tickCount % 2 === 0) {
          const sum = this.summary(b, now)
          this.emit('build', sum)
          this.emitBuild(b.id, 'build', sum)
        }
      }
    }
    // Finish a pending prune.
    if (this.prune && this.prune.state === 'running') this.stepPrune(now)
    // New work arrives now and then.
    if (!this.paused && this.clients.size && now >= this.nextBuildAt && this.scenario !== 'empty' && this.scenario !== 'lowdisk') {
      const busy = this.scenario === 'busy' || this.scenario === 'guard'
      if (this.running().length < (busy ? 2 : 1)) {
        const tpl = this.rng.weighted(PROJECTS.slice(1), (p) => p.weight)
        const roll = this.rng.next()
        this.start(this.plan(tpl, now, roll < 0.12 ? 'failed' : 'succeeded', { warm: this.rng.chance(0.6) }), now)
        const c = this.clients.get(this.builds[this.builds.length - 1]!.clientId)
        if (c) this.emit('client', c)
      }
      this.nextBuildAt = now + (busy ? this.rng.float(35_000, 110_000) : this.rng.float(120_000, 420_000))
    }
    if (this.tickCount % 4 === 0) {
      const s = this.sample(now)
      this.samples.push(s)
      if (this.samples.length > 150) this.samples.shift()
      this.emit('sample', s)
      if (this.running().length || this.tickCount % 20 === 0) this.emit('limits', this.limits(now))
    }
    if (this.tickCount % 4 === 0) this.emit('engine', this.engine(now))
    if (this.tickCount % 60 === 0) this.emit('disk', this.disk())
    const alerts = this.alerts(now)
    const sig = JSON.stringify(alerts)
    if (sig !== this.lastAlerts) {
      this.lastAlerts = sig
      this.emit('alerts', alerts)
    }
  }

  on(l: Listener): () => void {
    this.listeners.add(l)
    return () => this.listeners.delete(l)
  }

  onBuild(id: string, l: Listener): () => void {
    let set = this.buildListeners.get(id)
    if (!set) this.buildListeners.set(id, (set = new Set()))
    set.add(l)
    return () => set!.delete(l)
  }

  emit(event: string, data: unknown) {
    for (const l of this.listeners) l(event, data)
  }

  private emitBuild(id: string, event: string, data: unknown) {
    const set = this.buildListeners.get(id)
    if (set) for (const l of set) l(event, data)
  }

  // ───────────────────────── load & limits ─────────────────────────

  /** Cores and memory the running steps are using right now. */
  private load(now: number): { cpu: number; mem: number; steps: number; io: number } {
    let cpu = 0
    let mem = 0
    let steps = 0
    let io = 0
    if (this.frozenSince) {
      for (const b of this.running()) for (const s of b.plan) if (this.stepStatus(b, s, this.elapsed(b, now)) === 'running') (steps++, (mem += (s.tpl.memGb ?? 0.2) * GiB))
      return { cpu: 0, mem, steps, io: 0 }
    }
    for (const b of this.running()) {
      const e = this.elapsed(b, now)
      for (const s of b.plan) {
        if (this.stepStatus(b, s, e) !== 'running') continue
        steps++
        const wobble = 0.9 + 0.1 * Math.sin(now / 3100 + s.index) + 0.06 * Math.sin(now / 700 + s.index * 3)
        cpu += (s.tpl.cores ?? 0.3) * wobble
        const ramp = Math.min(1, (e - s.start) / Math.max(1, Math.min(s.dur, 40_000)))
        mem += (s.tpl.memGb ?? 0.15) * GiB * (0.35 + 0.65 * ramp) * (0.95 + 0.05 * Math.sin(now / 5200 + s.index))
        io += s.tpl.progress ? 90 * MiB : (s.tpl.cores ?? 0) > 4 ? 6 * MiB : 18 * MiB
      }
    }
    const cap = this.cpuCap()
    if (cap && cpu > cap) {
      cpu = cap * (0.985 + 0.015 * Math.sin(now / 900))
      this.throttled += 2
    }
    return { cpu, mem, steps, io }
  }

  private cpuCap(): number | undefined {
    const p = this.settings.limits.cpuPercent
    return p >= 100 ? undefined : Math.max(0.5, (this.node.cpus * p) / 100)
  }

  private hostAvail(now: number, buildMem: number): number {
    const drift = 3.2 * GiB * Math.sin(now / 47_000) + 1.1 * GiB * Math.sin(now / 9_000)
    return Math.max(1.2 * GiB, this.hostMemBase + drift - buildMem)
  }

  private memCap(now: number, buildMem: number): { limit?: number; guard: boolean } {
    const l = this.settings.limits
    if (l.memoryMode === 'unlimited') return { guard: false }
    if (l.memoryMode === 'fixed') return { limit: l.memoryBytes || undefined, guard: false }
    const ceiling = l.memoryBytes > 0 ? l.memoryBytes : this.node.memoryBytes
    const headroom = this.hostAvail(now, buildMem) + buildMem - l.memoryReserveBytes
    const limit = Math.max(1 * GiB, Math.min(ceiling, headroom))
    // "Active" = the guard, not the configured ceiling, is what currently bounds builds, and tightly.
    return { limit, guard: limit < ceiling - 0.5 * GiB && limit < this.node.memoryBytes * 0.25 }
  }

  sample(now: number): Sample {
    const l = this.load(now)
    const cap = this.memCap(now, l.mem)
    const mem = cap.limit ? Math.min(l.mem, cap.limit) : l.mem
    this.memPeak = Math.max(this.memPeak, mem)
    const other = 1.6 + 0.9 * Math.sin(now / 21_000) + 0.4 * Math.sin(now / 4_300) + (this.scenario === 'guard' ? 5.5 : 0)
    return {
      t: now,
      cpu: round(l.cpu, 2),
      mem: Math.round(mem),
      hostCpu: round(Math.min(1, (l.cpu + other) / this.node.cpus), 4),
      hostMemAvail: Math.round(this.hostAvail(now, mem)),
      ioRead: Math.round(l.io * (0.4 + 0.3 * Math.sin(now / 2600))),
      ioWrite: Math.round(l.io * (0.7 + 0.3 * Math.cos(now / 1900))),
      netIn: Math.round(l.steps ? 0.3 * MiB * (1 + Math.sin(now / 1500)) : 0),
      netOut: Math.round(l.steps ? 0.05 * MiB : 0),
      activeSteps: l.steps,
      activeBuilds: this.running().length,
    }
  }

  private pushSamples(now: number) {
    for (let t = now - 298_000; t <= now; t += 2000) this.samples.push(this.sampleAt(t, now))
  }

  /** A believable sample for a past moment (used to fill charts on first load). */
  private sampleAt(t: number, now: number): Sample {
    const real = this.frozenSince
    this.frozenSince = null
    const hold = this.running().map((b) => ({ b, f: b.frozenMs }))
    const s = this.sample(t)
    for (const h of hold) h.b.frozenMs = h.f
    this.frozenSince = real
    if (real && now - t < 127_000) return { ...s, cpu: 0, hostCpu: round(2.1 / this.node.cpus, 4), ioRead: 0, ioWrite: 0, netIn: 0, netOut: 0 }
    return s
  }

  series(range: string, now: number): { stepSec: number; samples: Sample[] } {
    if (range === '5m') return { stepSec: 2, samples: this.samples }
    const [span, step] = range === '24h' ? [DAY, 300_000] : [3_600_000, 15_000]
    const out: Sample[] = []
    for (let t = now - span; t <= now; t += step) {
      // Load from whatever builds were running then.
      let cpu = 0
      let mem = 0
      let steps = 0
      let active = 0
      for (const b of this.builds) {
        const end = b.endMs ?? now
        if (t < b.startedMs || t > end) continue
        active++
        const e = t - b.startedMs
        for (const s of b.plan) {
          if (s.cached || e < s.start || e >= s.start + s.dur || e >= b.totalMs) continue
          steps++
          cpu += (s.tpl.cores ?? 0.3) * (0.92 + 0.08 * Math.sin(t / 60_000 + s.index))
          mem += (s.tpl.memGb ?? 0.15) * GiB
        }
      }
      const cap = this.cpuCap()
      if (cap) cpu = Math.min(cpu, cap)
      const other = 1.4 + 0.8 * Math.sin(t / 2_400_000) + 0.5 * Math.sin(t / 310_000)
      out.push({ t, cpu: round(cpu, 2), mem: Math.round(mem), hostCpu: round(Math.min(1, (cpu + other) / this.node.cpus), 4), hostMemAvail: Math.round(this.hostMemBase + 4 * GiB * Math.sin(t / 5_000_000) - mem), ioRead: steps ? 8 * MiB : 0, ioWrite: steps ? 14 * MiB : 0, netIn: steps ? 0.2 * MiB : 0, netOut: 0, activeSteps: steps, activeBuilds: active })
    }
    return { stepSec: step / 1000, samples: out }
  }

  limits(now: number): LimitsStatus {
    const l = this.load(now)
    const cap = this.memCap(now, l.mem)
    const mem = cap.limit ? Math.min(l.mem, cap.limit) : l.mem
    return {
      available: true,
      cpu: { totalCores: this.node.cpus, limitCores: this.cpuCap(), usedCores: round(l.cpu, 2), throttledPeriods: this.throttled },
      memory: { hostTotalBytes: this.node.memoryBytes, hostAvailableBytes: Math.round(this.hostAvail(now, mem)), limitBytes: cap.limit ? Math.round(cap.limit) : undefined, usedBytes: Math.round(mem), peakBytes: Math.round(Math.max(this.memPeak, mem)), guardActive: cap.guard, oomKills: this.oomKills + (this.scenario === 'guard' ? 1 : 0) },
      pids: { current: l.steps ? 40 + Math.round(l.cpu * 9) : 0, max: 32768 },
    }
  }

  engine(now: number): EngineStatus {
    const l = this.load(now)
    const connections = [...this.clients.values()].reduce((n, c) => n + c.connections, 0)
    const base = { snapshotter: 'overlayfs', networkMode: this.settings.network.mode, activeBuilds: this.running().length, activeSteps: l.steps, connections }
    if (this.engineState === 'restarting') return { state: 'restarting', message: 'Restarting the build engine', since: iso(this.engineSince), frozen: false, gateClosed: true, ...base }
    if (this.paused)
      return {
        state: 'paused',
        message: this.paused.reason === 'disk' ? 'Free disk space is below the guard threshold' : this.paused.frozen ? 'Running builds are frozen' : 'Not accepting new builds; running builds continue',
        since: iso(this.paused.since),
        pauseReason: this.paused.reason,
        frozen: this.paused.frozen,
        gateClosed: true,
        ...base,
      }
    return { state: 'running', since: iso(this.engineSince), frozen: false, gateClosed: false, ...base }
  }

  pause(freeze: boolean, now: number) {
    if (this.paused?.reason === 'manual' && this.paused.frozen === freeze) return
    this.thaw(now)
    this.paused = { reason: 'manual', frozen: freeze, since: now }
    if (freeze) this.frozenSince = now
    const n = this.running().length
    this.log('engine.paused', 'info', freeze ? `Builds paused; ${n} running build${n === 1 ? '' : 's'} frozen` : 'Not accepting new builds; running builds continue', {}, now)
    this.emit('engine', this.engine(now))
  }

  private thaw(now: number) {
    if (this.frozenSince) for (const b of this.running()) b.frozenMs += now - this.frozenSince
    this.frozenSince = null
  }

  resume(now: number) {
    if (!this.paused) return
    this.thaw(now)
    this.paused = null
    this.log('engine.resumed', 'info', 'Builds resumed', {}, now)
    this.emit('engine', this.engine(now))
  }

  restart(now: number) {
    for (const b of this.running()) this.cancel(b, now)
    this.thaw(now)
    this.paused = null
    this.engineState = 'restarting'
    this.engineSince = now
    this.log('engine.stopped', 'info', 'Build engine restarting', {}, now)
    this.emit('engine', this.engine(now))
    setTimeout(() => {
      this.engineState = 'running'
      this.engineSince = Date.now()
      this.engineLog.push(...ENGINE_LOG.map(([level, message], i) => ({ at: iso(Date.now() + i * 90), level, message })))
      this.log('engine.started', 'info', `Build engine started (BuildKit v0.35.2, overlayfs, ${this.settings.network.mode} network)`, {}, Date.now())
      this.emit('engine', this.engine(Date.now()))
    }, 2600).unref?.()
  }

  // ───────────────────────── storage ─────────────────────────

  cacheSummary(): CacheSummary {
    const types: CacheType[] = ['regular', 'exec.cachemount', 'source.local', 'source.git.checkout', 'frontend', 'internal']
    const byType = types.map((type) => ({ type, bytes: 0, count: 0, reclaimableBytes: 0 }))
    let total = 0
    let reclaimable = 0
    for (const r of this.records) {
      const t = byType[types.indexOf(r.type)]!
      t.bytes += r.sizeBytes
      t.count++
      total += r.sizeBytes
      if (!r.inUse) (t.reclaimableBytes += r.sizeBytes), (reclaimable += r.sizeBytes)
    }
    return { totalBytes: total, reclaimableBytes: reclaimable, inUseBytes: total - reclaimable, count: this.records.length, byType: byType.filter((t) => t.count), updatedAt: iso(Date.now()) }
  }

  disk(): DiskInfo {
    const used = Math.min(this.diskTotal, this.otherDiskBytes + this.cacheSummary().totalBytes + this.historyBytes)
    return { totalBytes: this.diskTotal, usedBytes: Math.round(used), freeBytes: Math.round(this.diskTotal - used), fsType: 'btrfs' }
  }

  storage(now: number): StorageOverview {
    const disk = this.disk()
    const tripped = this.settings.diskGuard.enabled && disk.freeBytes < this.settings.diskGuard.minFreeBytes
    return {
      disk,
      cache: this.cacheSummary(),
      history: { builds: this.builds.filter((b) => b.endMs).length, bytes: Math.round(this.historyBytes) },
      gc: this.settings.gc,
      guard: { enabled: this.settings.diskGuard.enabled, minFreeBytes: this.settings.diskGuard.minFreeBytes, tripped, trippedAt: tripped ? iso(this.paused?.since ?? now) : undefined },
      lastPrune: this.lastPrune ?? undefined,
      activePrune: this.prune?.state === 'running' ? this.prune : undefined,
    }
  }

  private pruneQueue: CacheRecord[] = []

  startPrune(req: PruneRequest, now: number, trigger: PruneJob['trigger'] = 'user'): PruneJob {
    const free = this.records.filter((r) => !r.inUse)
    let victims: CacheRecord[]
    if (req.scope === 'all') victims = free
    else if (req.scope === 'unused') victims = free.filter((r) => r.type !== 'frontend' && r.type !== 'internal')
    else if (req.scope === 'older') victims = free.filter((r) => now - Date.parse(r.lastUsedAt ?? r.createdAt) > (req.olderThanHours ?? 0) * 3_600_000)
    else if (req.scope === 'types') victims = free.filter((r) => (req.types ?? []).includes(r.type))
    else {
      let over = this.cacheSummary().totalBytes - (req.keepBytes ?? 0)
      victims = []
      for (const r of [...free].sort((a, b) => Date.parse(a.lastUsedAt ?? a.createdAt) - Date.parse(b.lastUsedAt ?? b.createdAt))) {
        if (over <= 0) break
        victims.push(r)
        over -= r.sizeBytes
      }
    }
    this.pruneQueue = victims
    this.prune = { id: `p-${++this.seq}`, state: 'running', request: req, startedAt: iso(now), reclaimedBytes: 0, removedRecords: 0, trigger }
    this.emit('prune', this.prune)
    return this.prune
  }

  private stepPrune(now: number) {
    const job = this.prune!
    const batch = Math.max(1, Math.ceil(this.pruneQueue.length / 5))
    for (const r of this.pruneQueue.splice(0, batch)) {
      this.records.splice(this.records.indexOf(r), 1)
      job.reclaimedBytes += r.sizeBytes
      job.removedRecords++
    }
    if (!this.pruneQueue.length) {
      job.state = 'done'
      job.completedAt = iso(now)
      this.lastPrune = job
      this.log('prune', 'info', `Cleanup removed ${job.removedRecords} entr${job.removedRecords === 1 ? 'y' : 'ies'} and freed ${fmtBytes(job.reclaimedBytes)}`, {}, now)
      if (this.paused?.reason === 'disk' && this.disk().freeBytes >= this.settings.diskGuard.minFreeBytes) {
        this.paused = null
        this.log('engine.resumed', 'info', 'Disk guard cleared; accepting builds again', {}, now)
      }
    }
    this.emit('prune', { ...job })
    this.emit('cache', this.cacheSummary())
    this.emit('disk', this.disk())
    this.emit('engine', this.engine(now))
  }

  // ───────────────────────── clients ─────────────────────────

  endpoints(): Endpoint[] {
    return [
      { host: '192.168.1.50', port: 8372, kind: 'ipv4', public: false, recommended: true },
      { host: 'fd3a:91c2:7b40:1::50', port: 8372, kind: 'ipv6', public: false, recommended: false },
      { host: 'foundry.local', port: 8372, kind: 'mdns', public: false, recommended: false, caveat: 'buildx cannot resolve .local names. Use the IP address unless your workstation maps this name itself.' },
    ]
  }

  createClient(name: string, note: string | undefined, days: number | undefined, now: number): { client: Client; enrollment: Enrollment } {
    const id = `c-${this.rng.ref(8)}`
    const client: Client = { id, name, note: note || undefined, status: 'pending', createdAt: iso(now), connections: 0, builds: 0, bytesIn: 0, bytesOut: 0 }
    this.clients.set(id, client)
    this.pendingDays.set(id, days ?? this.settings.clientCertDays)
    this.log('client.created', 'info', `Client ${name} created; waiting for enrollment`, { clientId: id }, now)
    this.emit('client', client)
    return { client, enrollment: this.newEnrollment(id, now) }
  }

  private pendingDays = new Map<string, number>()

  newEnrollment(id: string, now: number): Enrollment {
    const a = 'ABCDEFGHJKLMNPQRSTUVWXYZ23456789'
    const e: Enrollment = { clientId: id, code: `${this.rng.string(4, a)}-${this.rng.string(4, a)}-${this.rng.string(4, a)}`, expiresAt: iso(now + 10 * 60_000) }
    this.enrollments.set(id, e)
    // Pretend the workstation runs the command a little later.
    setTimeout(() => {
      if (this.enrollments.get(id) === e && this.clients.get(id)?.status !== 'revoked') this.enroll(id, Date.now(), false, '192.168.1.73')
    }, 14_000).unref?.()
    return e
  }

  enroll(id: string, now: number, serverKey: boolean, addr?: string): Client | undefined {
    const c = this.clients.get(id)
    if (!c) return
    this.enrollments.delete(id)
    c.status = 'active'
    c.enrolledAt = iso(now)
    c.expiresAt = iso(now + (this.pendingDays.get(id) ?? this.settings.clientCertDays) * DAY)
    c.fingerprint = this.fingerprint()
    c.serverGeneratedKey = serverKey || undefined
    c.revokedAt = undefined
    if (addr) (c.lastAddr = addr), (c.lastSeenAt = iso(now))
    this.log('client.enrolled', 'info', `Client ${c.name} enrolled${serverKey ? ' (certificate bundle downloaded)' : addr ? ` from ${addr}` : ''}`, { clientId: id }, now)
    this.emit('client', c)
    return c
  }

  revoke(id: string, now: number): Client | undefined {
    const c = this.clients.get(id)
    if (!c) return
    c.status = 'revoked'
    c.revokedAt = iso(now)
    c.connections = 0
    this.enrollments.delete(id)
    this.log('client.revoked', 'info', `Client ${c.name} revoked`, { clientId: id }, now)
    this.emit('client', c)
    return c
  }

  deleteClient(id: string, now: number) {
    const c = this.clients.get(id)
    if (!c) return
    this.clients.delete(id)
    this.enrollments.delete(id)
    this.log('client.deleted', 'info', `Client ${c.name} deleted`, {}, now)
    this.emit('client.removed', { id })
  }

  resetPki(now: number): CaInfo {
    this.ca = { ...this.ca, fingerprint: this.fingerprint(), createdAt: iso(now), expiresAt: iso(now + 3650 * DAY), pin: `sha256//${this.rng.string(43, 'ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789+/')}=` }
    for (const c of this.clients.values()) {
      if (c.status === 'active' || c.status === 'pending') {
        c.status = 'revoked'
        c.revokedAt = iso(now)
        c.connections = 0
        this.emit('client', c)
      }
    }
    this.log('pki.reset', 'warn', 'Certificate authority replaced; every client was revoked', {}, now)
    return this.ca
  }

  // ───────────────────────── stats, activity, alerts ─────────────────────────

  private day(ms: number): string {
    const d = new Date(ms)
    return `${d.getFullYear()}-${String(d.getMonth() + 1).padStart(2, '0')}-${String(d.getDate()).padStart(2, '0')}`
  }

  days(n: number, now: number): DayStats[] {
    const out = new Map<string, DayStats>()
    for (let i = n - 1; i >= 0; i--) {
      const date = this.day(now - i * DAY)
      out.set(date, { date, builds: 0, succeeded: 0, failed: 0, canceled: 0, durationMs: 0, cachedSteps: 0, totalSteps: 0 })
    }
    for (const b of this.builds) {
      if (!b.endMs) continue
      const d = out.get(this.day(b.startedMs))
      if (!d) continue
      d.builds++
      d[b.outcome]++
      d.durationMs += b.totalMs
      const c = this.counts(b, b.totalMs)
      d.cachedSteps += c.cached
      d.totalSteps += c.completed
    }
    return [...out.values()]
  }

  projects(now: number): ProjectStats[] {
    const out: ProjectStats[] = []
    for (const tpl of PROJECTS) {
      const all = this.builds.filter((b) => b.tpl === tpl)
      const done = all.filter((b) => b.endMs)
      if (!all.length) continue
      const ok = done.filter((b) => b.outcome === 'succeeded')
      const last = all[all.length - 1]!
      let cached = 0
      let total = 0
      for (const b of done.slice(-12)) {
        const c = this.counts(b, b.totalMs)
        cached += c.cached
        total += c.completed
      }
      out.push({
        project: tpl.name,
        source: tpl.source,
        builds: all.length,
        succeeded: ok.length,
        failed: done.filter((b) => b.outcome === 'failed').length,
        lastBuildAt: iso(last.startedMs),
        lastStatus: last.endMs ? last.outcome : 'running',
        medianDurationMs: ok.length ? median(ok.map((b) => b.totalMs)) : 0,
        recent: done.slice(-30).map((b) => ({ id: b.id, durationMs: b.totalMs, ok: b.outcome === 'succeeded', at: iso(b.startedMs) })),
        cacheHitRate: total ? cached / total : 0,
        platforms: ['linux/arm64'],
      })
    }
    void now
    return out.sort((a, b) => Date.parse(b.lastBuildAt) - Date.parse(a.lastBuildAt))
  }

  stats(n: number, now: number): StatsSummary {
    const days = this.days(n, now)
    const builds = days.reduce((s, d) => s + d.builds, 0)
    const succeeded = days.reduce((s, d) => s + d.succeeded, 0)
    const failed = days.reduce((s, d) => s + d.failed, 0)
    const cached = days.reduce((s, d) => s + d.cachedSteps, 0)
    const steps = days.reduce((s, d) => s + d.totalSteps, 0)
    return {
      days,
      totals: { builds, succeeded, failed, durationMs: days.reduce((s, d) => s + d.durationMs, 0), cacheHitRate: steps ? cached / steps : 0, successRate: succeeded + failed ? succeeded / (succeeded + failed) : 0 },
      projects: this.projects(now),
    }
  }

  log(kind: ActivityKind, level: ActivityEvent['level'], message: string, ref: { buildId?: string; clientId?: string }, at: number) {
    const ev: ActivityEvent = { id: `a-${++this.seq}`, at: iso(at), kind, level, message, ...ref }
    this.activity.unshift(ev)
    if (this.activity.length > 400) this.activity.pop()
    if (at > Date.now() - 2000) this.emit('activity', ev)
  }

  alerts(now: number): Alert[] {
    const out: Alert[] = []
    const disk = this.disk()
    if (this.settings.diskGuard.enabled && disk.freeBytes < this.settings.diskGuard.minFreeBytes)
      out.push({ id: 'disk-guard', level: 'error', title: 'Disk guard is holding builds', message: `Only ${fmtBytes(disk.freeBytes)} is free on the server's data disk, below the ${fmtBytes(this.settings.diskGuard.minFreeBytes)} floor. Free space to accept builds again.`, href: '/storage' })
    const lim = this.limits(now)
    if (lim.memory.guardActive)
      out.push({ id: 'memory-guard', level: 'warn', title: 'Memory guard is limiting builds', message: `Host memory is short (${fmtBytes(lim.memory.hostAvailableBytes)} available), so builds are capped at ${fmtBytes(lim.memory.limitBytes ?? 0)} for now.`, href: '/settings#limits' })
    for (const c of this.clients.values()) {
      if (c.status !== 'active' || !c.expiresAt) continue
      const left = Date.parse(c.expiresAt) - now
      if (left < 30 * DAY) out.push({ id: `cert-expiring:${c.id}`, level: 'warn', title: `Certificate for ${c.name} expires in ${Math.max(0, Math.round(left / DAY))} days`, message: 'Issue a new enrollment code for it before then, or it will stop being able to build here.', href: '/clients' })
    }
    if (!this.clients.size) out.push({ id: 'no-clients', level: 'info', title: 'No workstations connected yet', message: 'Connect a workstation to start sending builds to this server.', href: '/clients/new' })
    return out
  }

  overview(now: number): Overview {
    const finished = this.builds.filter((b) => b.endMs)
    const week = this.days(7, now)
    const active = [...this.clients.values()].filter((c) => c.status === 'active')
    return {
      node: this.node,
      engine: this.engine(now),
      limits: this.limits(now),
      disk: this.disk(),
      cache: this.cacheSummary(),
      today: week[week.length - 1]!,
      week,
      activeBuilds: this.running().map((b) => this.summary(b, now)),
      recentBuilds: finished.slice(-8).reverse().map((b) => this.summary(b, now)),
      clients: { total: this.clients.size, active: active.length, connected: active.filter((c) => c.connections > 0).length, pending: [...this.clients.values()].filter((c) => c.status === 'pending').length },
      samples: this.samples,
      alerts: this.alerts(now),
    }
  }
}

function median(xs: number[]): number {
  const s = [...xs].sort((a, b) => a - b)
  const m = Math.floor(s.length / 2)
  return s.length % 2 ? s[m]! : Math.round((s[m - 1]! + s[m]!) / 2)
}

function round(n: number, d: number): number {
  const f = 10 ** d
  return Math.round(n * f) / f
}

function fmtDur(ms: number): string {
  const s = Math.round(ms / 1000)
  if (s < 60) return `${s}s`
  const m = Math.floor(s / 60)
  return m < 60 ? `${m}m ${String(s % 60).padStart(2, '0')}s` : `${Math.floor(m / 60)}h ${String(m % 60).padStart(2, '0')}m`
}

function fmtBytes(n: number): string {
  const units = ['B', 'kB', 'MB', 'GB', 'TB']
  let i = 0
  let v = n
  while (v >= 1000 && i < units.length - 1) (v /= 1000), i++
  return `${v >= 100 || i === 0 ? Math.round(v) : v.toFixed(1)} ${units[i]}`
}
