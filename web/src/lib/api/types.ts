/**
 * Kiln HTTP API contract (v1).
 *
 * This file is the single source of truth for the JSON the daemon (`kilnd`) serves and the
 * dashboard consumes. The Go structs in `daemon/internal/api` mirror it field for field;
 * change both together.
 *
 * Conventions
 * - Base path: `/api/v1`. All bodies are JSON (UTF-8).
 * - Times are RFC 3339 strings in UTC. Durations are integer milliseconds. Sizes are bytes.
 * - Optional fields are omitted when unknown (never `null` unless the type says so).
 * - Errors: non-2xx with body `ApiError`.
 * - Auth: cookie session (`kiln_session`, HttpOnly). Every non-GET request must carry the
 *   `X-Kiln-CSRF` header with the token from `Session.csrf`.
 */

// ───────────────────────────── Common ─────────────────────────────

export interface ApiError {
  error: {
    /** Stable machine code, e.g. `unauthorized`, `invalid_password`, `rate_limited`, `not_found`, `conflict`, `invalid_request`, `unavailable`. */
    code: string
    /** Human-readable, safe to show. */
    message: string
    /** Seconds to wait, for `rate_limited`. */
    retryAfterSec?: number
  }
}

export type Arch = 'x86_64' | 'aarch64' | 'riscv64'

// ───────────────────────────── Session ─────────────────────────────

/** GET /session · POST /session {password} · DELETE /session */
export interface Session {
  authenticated: boolean
  /** Present when authenticated. Send as `X-Kiln-CSRF` on every non-GET request. */
  csrf?: string
  /** Minimal branding, available before login. */
  node: { name: string; arch: Arch; version: string; demo: boolean }
}

export interface LoginRequest {
  password: string
}

// ───────────────────────────── Node & engine ─────────────────────────────

export interface NodeInfo {
  /** Stable random id for this install, e.g. `k7f3q9`. */
  id: string
  /** Display name. Defaults to the server's hostname without `.local`. */
  name: string
  /** Kiln version, e.g. `0.1.0`. */
  version: string
  /** e.g. `v0.35.2`. Empty until the engine has answered once. */
  buildkitVersion: string
  arch: Arch
  /** Primary native platform, e.g. `linux/arm64`. */
  platform: string
  /** Every platform the engine builds natively, e.g. `["linux/amd64","linux/amd64/v2","linux/386"]`. */
  platforms: string[]
  kernel: string
  cpuModel: string
  cpus: number
  memoryBytes: number
  /** When kilnd started. */
  startedAt: string
  /** True when serving synthetic data (`kilnd --demo`). */
  demo: boolean
}

export type EngineState = 'starting' | 'running' | 'paused' | 'restarting' | 'stopped' | 'error'
export type PauseReason = 'manual' | 'disk' | 'memory'

export interface EngineStatus {
  state: EngineState
  /** Detail for `error` / `restarting` / `paused`. */
  message?: string
  /** When `state` last changed. */
  since: string
  /** Set while paused. `manual` = the user pressed Pause; `disk` = the disk guard tripped. */
  pauseReason?: PauseReason
  /** True while running build steps are frozen (cgroup freezer). */
  frozen: boolean
  /** True when new client connections are being refused. */
  gateClosed: boolean
  /** e.g. `overlayfs`, `fuse-overlayfs`, `native`. */
  snapshotter: string
  /** Effective network mode for build steps. */
  networkMode: NetworkMode
  /** Set when the configured network mode could not be applied and a fallback is in use. */
  networkFallbackReason?: string
  activeBuilds: number
  /** Build steps (containers) executing right now. */
  activeSteps: number
  /** Open client connections on the build port. */
  connections: number
}

/** `isolated`: own bridge, private/LAN ranges blocked. `lan`: own bridge, no blocking. `host`: share the service's network. */
export type NetworkMode = 'isolated' | 'lan' | 'host'

export interface LimitsStatus {
  /** False when cgroup delegation is unavailable; limits and pause-by-freeze then do nothing. */
  available: boolean
  unavailableReason?: string
  cpu: {
    totalCores: number
    /** Effective cap in cores (may be fractional); omitted when unlimited. */
    limitCores?: number
    /** Cores in use by builds over the last sample. */
    usedCores: number
    /** Times the CPU cap throttled builds since start. */
    throttledPeriods: number
  }
  memory: {
    hostTotalBytes: number
    /** Host-wide MemAvailable. */
    hostAvailableBytes: number
    /** Effective cap applied to builds right now; omitted when unlimited. */
    limitBytes?: number
    usedBytes: number
    peakBytes: number
    /** True when the automatic guard is currently holding the cap below the configured maximum. */
    guardActive: boolean
    /** Build processes killed for exceeding the cap since start. */
    oomKills: number
  }
  pids: { current: number; max?: number }
}

// ───────────────────────────── Builds ─────────────────────────────

export type BuildStatus = 'running' | 'succeeded' | 'failed' | 'canceled'

export interface StepCounts {
  total: number
  completed: number
  cached: number
  errored: number
  running: number
}

export interface BuildSummary {
  /** BuildKit build ref. */
  id: string
  status: BuildStatus
  /** Best-effort project name: repo name from the VCS source, else the context/target name, else `unknown`. */
  project: string
  /** e.g. `git@github.com:paulscode/outcrop.git` */
  source?: string
  /** VCS commit, full hash. */
  revision?: string
  /** True when the working tree had uncommitted changes. */
  dirty?: boolean
  target?: string
  dockerfile?: string
  /** Platforms requested, e.g. `["linux/arm64"]`. */
  platforms: string[]
  /** Frontend, e.g. `dockerfile.v0`. */
  frontend?: string
  clientId?: string
  clientName?: string
  startedAt: string
  completedAt?: string
  /** For running builds: elapsed so far at the time of the response. */
  durationMs: number
  steps: StepCounts
  /** First line of the failure, when failed. */
  error?: string
  warnings: number
  /** Exporter types, e.g. `["oci"]`, `["image"]`, `["local"]`. */
  exporters: string[]
  /** Bytes of step output captured. */
  logBytes: number
  /** True when captured output hit the per-build cap and was cut. */
  logTruncated?: boolean
  /** Median duration of the previous successful builds of this project+target+platform, when at least one exists. */
  typicalDurationMs?: number
}

export type StepStatus = 'pending' | 'running' | 'done' | 'cached' | 'error' | 'canceled'

export interface StepProgress {
  id: string
  /** e.g. `sha256:fea5b9… 4.13MB / 4.13MB` or `extracting`. */
  name: string
  current: number
  total: number
  done: boolean
}

export interface BuildStep {
  /** Vertex digest. */
  id: string
  /** Order first seen. */
  index: number
  /** e.g. `[builder 3/7] RUN make -j20`. */
  name: string
  /** Parsed from the name when present: `builder`. */
  stage?: string
  /** Digests of the steps this one depends on. */
  inputs: string[]
  status: StepStatus
  cached: boolean
  startedAt?: string
  completedAt?: string
  durationMs?: number
  error?: string
  /** Sub-progress such as layer downloads; latest state only. */
  progress?: StepProgress[]
  logBytes: number
  /** BuildKit-internal steps (load definition, load metadata, exporting…). */
  internal: boolean
}

export interface BuildDetail extends BuildSummary {
  stepList: BuildStep[]
  /** Build arguments. Values of names that look sensitive are replaced by `••••`. */
  buildArgs: Record<string, string>
  /** Image labels requested. */
  labels: Record<string, string>
  /** Full error text when failed. */
  errorDetail?: string
  /** True when this build can be canceled from the dashboard. */
  cancelable: boolean
}

export interface LogChunk {
  /** Step (vertex) digest this output belongs to. */
  step: string
  /** Milliseconds since the build started. */
  t: number
  /** 1 = stdout, 2 = stderr. */
  stream: 1 | 2
  /** UTF-8 text, may contain ANSI escapes and partial lines. */
  data: string
}

/** GET /builds */
export interface BuildList {
  items: BuildSummary[]
  /** Pass as `cursor` to get the next page. */
  nextCursor?: string
  /** Total matching the filter. */
  total: number
}

/** GET /builds/{id}/logs */
export interface BuildLogs {
  chunks: LogChunk[]
  truncated: boolean
}

export interface ProjectStats {
  project: string
  source?: string
  builds: number
  succeeded: number
  failed: number
  lastBuildAt: string
  lastStatus: BuildStatus
  /** Median over successful builds. */
  medianDurationMs: number
  /** Durations of the most recent builds, oldest first (max 30), for a sparkline. `ok` false = failed/canceled. */
  recent: { id: string; durationMs: number; ok: boolean; at: string }[]
  /** Cached steps / total steps across recent builds, 0..1. */
  cacheHitRate: number
  platforms: string[]
}

// ───────────────────────────── Storage ─────────────────────────────

export interface DiskInfo {
  /** Filesystem totals for the volume the build cache lives on. Shared with every other service on the server. */
  totalBytes: number
  freeBytes: number
  usedBytes: number
  fsType: string
}

export type CacheType =
  | 'regular' // image layers and step results
  | 'exec.cachemount' // RUN --mount=type=cache
  | 'source.local' // uploaded build contexts
  | 'source.git.checkout'
  | 'frontend' // Dockerfile frontend images
  | 'internal'

export interface CacheTypeUsage {
  type: CacheType
  bytes: number
  count: number
  reclaimableBytes: number
}

export interface CacheSummary {
  totalBytes: number
  /** Not referenced by a running build. */
  reclaimableBytes: number
  inUseBytes: number
  count: number
  byType: CacheTypeUsage[]
  /** When usage was last measured. */
  updatedAt: string
}

export interface CacheRecord {
  id: string
  type: CacheType
  /** What produced it, e.g. `[builder 3/7] RUN make -j20` or `cached mount /root/.cargo`. */
  description: string
  sizeBytes: number
  inUse: boolean
  shared: boolean
  mutable: boolean
  createdAt: string
  lastUsedAt?: string
  usageCount: number
  parents: string[]
}

export interface CacheRecordList {
  items: CacheRecord[]
  total: number
}

export interface GcPolicy {
  enabled: boolean
  /** Cache is trimmed back to this once exceeded. */
  maxUsedBytes: number
  /** GC also trims to keep at least this much of the disk free. */
  minFreeBytes: number
  /** Never trimmed below this. */
  reservedBytes: number
  /** Unused entries older than this are removed first. */
  keepDurationHours: number
}

export interface DiskGuardStatus {
  enabled: boolean
  /** New builds are refused while free space is below this. */
  minFreeBytes: number
  /** True while the guard is holding builds. */
  tripped: boolean
  trippedAt?: string
}

export type PruneScope = 'unused' | 'all' | 'older' | 'keep' | 'types'

/** POST /storage/prune */
export interface PruneRequest {
  /**
   * `unused`: everything not needed by the newest builds' cache, except frontend images.
   * `all`: everything not in use right now.
   * `older`: unused entries not used for `olderThanHours`.
   * `keep`: trim down to `keepBytes`.
   * `types`: only entries of `types`.
   */
  scope: PruneScope
  olderThanHours?: number
  keepBytes?: number
  types?: CacheType[]
}

export interface PruneJob {
  id: string
  state: 'running' | 'done' | 'error'
  request: PruneRequest
  startedAt: string
  completedAt?: string
  reclaimedBytes: number
  removedRecords: number
  error?: string
  /** `user`, `gc` (automatic) or `disk-guard`. */
  trigger: 'user' | 'gc' | 'disk-guard'
}

/** GET /storage */
export interface StorageOverview {
  disk: DiskInfo
  cache: CacheSummary
  /** Kiln's own build records and logs. */
  history: { builds: number; bytes: number }
  gc: GcPolicy
  guard: DiskGuardStatus
  lastPrune?: PruneJob
  /** A prune running right now, if any. */
  activePrune?: PruneJob
}

// ───────────────────────────── Clients ─────────────────────────────

export type ClientStatus = 'pending' | 'active' | 'revoked' | 'expired'

export interface Client {
  id: string
  name: string
  note?: string
  status: ClientStatus
  createdAt: string
  /** When its certificate was issued. */
  enrolledAt?: string
  /** Certificate expiry. */
  expiresAt?: string
  revokedAt?: string
  /** SHA-256 of the certificate, hex with colons. */
  fingerprint?: string
  lastSeenAt?: string
  /** Remote address last seen, without port. */
  lastAddr?: string
  /** Open connections right now. */
  connections: number
  builds: number
  bytesIn: number
  bytesOut: number
  /** True when the private key was generated on the server (bundle download) rather than on the client. */
  serverGeneratedKey?: boolean
}

export interface CaInfo {
  /** SHA-256 of the CA certificate, hex with colons. */
  fingerprint: string
  createdAt: string
  expiresAt: string
  /** `sha256//<base64>` public-key pin of the build port's TLS key, for `curl --pinnedpubkey`. */
  pin: string
  /** TLS server name baked into the server certificate; goes in buildx `servername=`. */
  serverName: string
}

export interface Endpoint {
  /** IP or hostname. IPv6 addresses are bare (no brackets). */
  host: string
  port: number
  kind: 'ipv4' | 'ipv6' | 'mdns' | 'domain' | 'onion' | 'other'
  /** True for addresses reachable from outside the LAN. */
  public: boolean
  /** The address the dashboard should preselect (first private IPv4). */
  recommended: boolean
  /** Why this address may not work, e.g. buildx cannot resolve `.local` names. */
  caveat?: string
}

/** GET /clients */
export interface ClientList {
  items: Client[]
  ca: CaInfo
  endpoints: Endpoint[]
  /** Suggested buildx node name for this server, e.g. `asus-ascent-arm64`. */
  nodeName: string
  /** Platform flag value for this node, e.g. `linux/arm64`. */
  platform: string
}

/** POST /clients */
export interface CreateClientRequest {
  name: string
  note?: string
  /** Certificate lifetime in days; omit for the configured default. */
  expiresDays?: number
}

/** One-time enrollment: the client makes its own key and asks the node to sign it. */
export interface Enrollment {
  clientId: string
  /** e.g. `K7QF-2M9X-HD4P`. Single use. */
  code: string
  expiresAt: string
}

export interface CreateClientResponse {
  client: Client
  enrollment: Enrollment
}

/** POST /clients/{id}/bundle — the node generates the key. Shown once; not stored. */
export interface ClientBundle {
  client: Client
  caPem: string
  certPem: string
  keyPem: string
}

// ───────────────────────────── Settings ─────────────────────────────

export type MemoryMode = 'auto' | 'fixed' | 'unlimited'

export interface LimitSettings {
  /** Share of the machine's cores builds may use, 5..100. 100 = unlimited. */
  cpuPercent: number
  /**
   * `auto`: never let builds take the last `memoryReserveBytes` of host memory (and never above `memoryBytes` if > 0).
   * `fixed`: cap at `memoryBytes`.
   * `unlimited`: no cap.
   */
  memoryMode: MemoryMode
  memoryBytes: number
  memoryReserveBytes: number
  /** Build steps that may run at once. 0 = BuildKit default (no limit). Changing it restarts the engine. */
  maxParallelism: number
}

export type NotifyEvent = 'build.failed' | 'build.succeeded' | 'build.slow' | 'guard' | 'cert.expiring'

export interface NotifyTarget {
  id: string
  name: string
  type: 'ntfy' | 'webhook'
  /** ntfy topic URL, or webhook URL. */
  url: string
  enabled: boolean
  events: NotifyEvent[]
  /** For `build.slow` / `build.succeeded`: only builds that ran at least this long. */
  minDurationSec: number
  /** Webhook only: HMAC-SHA256 key for the `X-Kiln-Signature` header. Write-only: reads return `hasSecret`. */
  secret?: string
  hasSecret?: boolean
  /** ntfy only: access token. Write-only. */
  token?: string
  hasToken?: boolean
}

export interface Settings {
  nodeName: string
  limits: LimitSettings
  gc: GcPolicy
  diskGuard: { enabled: boolean; minFreeBytes: number }
  network: { mode: NetworkMode }
  history: {
    /** Oldest records beyond this count are removed. */
    maxBuilds: number
    maxAgeDays: number
    /** Captured output per build is cut at this size. */
    maxLogBytesPerBuild: number
  }
  /** Default lifetime for new client certificates. */
  clientCertDays: number
  notifications: NotifyTarget[]
}

/** PUT /settings takes a deep-partial `Settings`. */
export interface UpdateSettingsResponse {
  settings: Settings
  /** True when a change (parallelism, network mode, GC policy) only takes effect after an engine restart. */
  restartRequired: boolean
  /** Running builds that a restart would cancel. */
  activeBuilds: number
}

// ───────────────────────────── Stats ─────────────────────────────

export interface Sample {
  /** Unix milliseconds. */
  t: number
  /** Cores in use by builds. */
  cpu: number
  /** Bytes of memory in use by builds. */
  mem: number
  /** Host-wide CPU use, 0..1 of all cores. */
  hostCpu: number
  /** Host-wide MemAvailable in bytes. */
  hostMemAvail: number
  /** Build disk I/O in bytes/sec. */
  ioRead: number
  ioWrite: number
  /** Build-port traffic in bytes/sec. */
  netIn: number
  netOut: number
  activeSteps: number
  activeBuilds: number
}

/** GET /stats/samples?range=5m|1h|24h */
export interface SampleSeries {
  /** Seconds between samples in this series. */
  stepSec: number
  samples: Sample[]
}

export interface DayStats {
  /** `YYYY-MM-DD` in the server's local time. */
  date: string
  builds: number
  succeeded: number
  failed: number
  canceled: number
  /** Sum of build durations. */
  durationMs: number
  cachedSteps: number
  totalSteps: number
}

/** GET /stats/summary?days=30 */
export interface StatsSummary {
  days: DayStats[]
  totals: {
    builds: number
    succeeded: number
    failed: number
    durationMs: number
    /** 0..1 */
    cacheHitRate: number
    /** 0..1 */
    successRate: number
  }
  projects: ProjectStats[]
}

// ───────────────────────────── Activity & alerts ─────────────────────────────

export type ActivityKind =
  | 'engine.started'
  | 'engine.stopped'
  | 'engine.paused'
  | 'engine.resumed'
  | 'engine.error'
  | 'client.created'
  | 'client.enrolled'
  | 'client.revoked'
  | 'client.deleted'
  | 'client.connected'
  | 'client.disconnected'
  | 'client.rejected'
  | 'build.started'
  | 'build.finished'
  | 'prune'
  | 'settings.changed'
  | 'guard.memory'
  | 'guard.disk'
  | 'auth.login'
  | 'auth.failed'
  | 'pki.reset'

export interface ActivityEvent {
  id: string
  at: string
  kind: ActivityKind
  level: 'info' | 'warn' | 'error'
  message: string
  buildId?: string
  clientId?: string
}

export interface ActivityList {
  items: ActivityEvent[]
  nextCursor?: string
}

export interface Alert {
  /** Stable per condition, e.g. `disk-guard`, `no-clients`, `cert-expiring:<clientId>`. */
  id: string
  level: 'info' | 'warn' | 'error'
  title: string
  message: string
  /** In-app route to resolve it, e.g. `/storage`. */
  href?: string
}

// ───────────────────────────── Overview ─────────────────────────────

/** GET /overview — everything the home screen needs in one round trip. */
export interface Overview {
  node: NodeInfo
  engine: EngineStatus
  limits: LimitsStatus
  disk: DiskInfo
  cache: CacheSummary
  today: DayStats
  /** Last 7 days including today, oldest first. */
  week: DayStats[]
  activeBuilds: BuildSummary[]
  /** Most recent finished builds, newest first (max 8). */
  recentBuilds: BuildSummary[]
  clients: { total: number; active: number; connected: number; pending: number }
  /** Last 5 minutes at 2 s resolution. */
  samples: Sample[]
  alerts: Alert[]
}

// ───────────────────────────── Engine log ─────────────────────────────

export interface EngineLogLine {
  at: string
  level: 'debug' | 'info' | 'warn' | 'error'
  message: string
}

// ───────────────────────────── Server-sent events ─────────────────────────────

/**
 * GET /events — `text/event-stream`. Each message has an `event:` name and a JSON `data:` payload:
 *
 *   hello     { node: NodeInfo }                 once, on connect
 *   engine    EngineStatus                       on any change
 *   limits    LimitsStatus                       every 2 s while builds run, else every 10 s
 *   sample    Sample                             every 2 s
 *   build     BuildSummary                       created / updated / finished
 *   build.removed { id: string }
 *   client    Client                             created / updated
 *   client.removed { id: string }
 *   cache     CacheSummary                       after builds finish and after prunes
 *   disk      DiskInfo                           every 30 s and after prunes
 *   prune     PruneJob                           progress and completion
 *   activity  ActivityEvent
 *   alerts    Alert[]                            full list, on any change
 *   settings  Settings
 *
 * GET /builds/{id}/events — per-build stream:
 *
 *   build     BuildSummary
 *   step      BuildStep                          created / updated
 *   log       LogChunk
 *   end       { status: BuildStatus }            then the stream closes
 *
 * Both streams send a `: ping` comment every 15 s.
 */
export type GlobalEventName =
  | 'hello'
  | 'engine'
  | 'limits'
  | 'sample'
  | 'build'
  | 'build.removed'
  | 'client'
  | 'client.removed'
  | 'cache'
  | 'disk'
  | 'prune'
  | 'activity'
  | 'alerts'
  | 'settings'

export type BuildEventName = 'build' | 'step' | 'log' | 'end'
