/**
 * Global app state: the session, and the live picture of the node that every screen shares.
 *
 * One `/overview` fetch fills it; the `/events` stream keeps it current. When the stream
 * reconnects, `epoch` is bumped and the overview is refetched, so screens that loaded their
 * own data can depend on `epoch` to reload what they may have missed.
 */
import { SvelteMap } from 'svelte/reactivity'
import { ApiFailure, api, setCsrf, setUnauthorizedHandler, url } from './api/client'
import { EventStream, type StreamState } from './api/events'
import type {
  ActivityEvent,
  Alert,
  BuildSummary,
  CacheSummary,
  Client,
  ClientList,
  DayStats,
  DiskInfo,
  EngineStatus,
  GlobalEventName,
  LimitsStatus,
  NodeInfo,
  Overview,
  PruneJob,
  Sample,
  Session,
  Settings,
} from './api/types'

const GLOBAL_EVENTS: readonly GlobalEventName[] = ['hello', 'engine', 'limits', 'sample', 'build', 'build.removed', 'client', 'client.removed', 'cache', 'disk', 'prune', 'activity', 'alerts', 'settings']
const SAMPLE_WINDOW = 150

type Handler = (data: never) => void

class AppState {
  /** False until the first session probe has answered. */
  ready = $state(false)
  session = $state<Session | null>(null)
  /** Set when the very first probe could not reach the server at all. */
  bootError = $state<string | null>(null)

  conn = $state<StreamState>('connecting')
  /** Increments every time the event stream comes back after a drop. */
  epoch = $state(0)
  /** Client clock, ticking once a second; use `clock` for server-aligned time. */
  now = $state(Date.now())
  private skew = $state(0)

  loaded = $state(false)
  node = $state<NodeInfo | null>(null)
  engine = $state<EngineStatus | null>(null)
  limits = $state<LimitsStatus | null>(null)
  disk = $state<DiskInfo | null>(null)
  cache = $state<CacheSummary | null>(null)
  settings = $state<Settings | null>(null)
  alerts = $state<Alert[]>([])
  samples = $state<Sample[]>([])
  today = $state<DayStats | null>(null)
  week = $state<DayStats[]>([])
  clientCounts = $state({ total: 0, active: 0, connected: 0, pending: 0 })
  prune = $state<PruneJob | null>(null)
  /** Live tail of the activity feed, newest first. */
  activity = $state<ActivityEvent[]>([])

  /** Every build heard about this session: the running ones and the recent ones. */
  builds = new SvelteMap<string, BuildSummary>()
  /** Clients, once a screen has loaded them; kept current by events afterwards. */
  clients = new SvelteMap<string, Client>()
  clientsLoaded = $state(false)
  clientMeta = $state<Omit<ClientList, 'items'> | null>(null)

  private stream: EventStream | null = null
  private handlers = new Map<string, Set<Handler>>()
  private ticker: ReturnType<typeof setInterval> | null = null

  constructor() {
    setUnauthorizedHandler(() => this.signedOut())
  }

  /** Server-aligned "now" in ms; use for elapsed timers. */
  get clock(): number {
    return this.now + this.skew
  }

  get authenticated(): boolean {
    return !!this.session?.authenticated
  }

  get activeBuilds(): BuildSummary[] {
    return [...this.builds.values()].filter((b) => b.status === 'running').sort((a, b) => Date.parse(a.startedAt) - Date.parse(b.startedAt))
  }

  get recentBuilds(): BuildSummary[] {
    return [...this.builds.values()]
      .filter((b) => b.status !== 'running')
      .sort((a, b) => Date.parse(b.completedAt ?? b.startedAt) - Date.parse(a.completedAt ?? a.startedAt))
      .slice(0, 8)
  }

  /** Elapsed ms of a build, live for running ones. */
  elapsed(b: BuildSummary): number {
    return b.status === 'running' ? Math.max(0, this.clock - Date.parse(b.startedAt)) : b.durationMs
  }

  // ───────────── session ─────────────

  async boot() {
    if (!this.ticker) this.ticker = setInterval(() => (this.now = Date.now()), 1000)
    try {
      this.apply(await api.get<Session>('/session'))
      this.bootError = null
    } catch (e) {
      this.bootError = e instanceof ApiFailure ? e.message : 'Could not reach the server.'
    }
    this.ready = true
    if (this.authenticated) this.start()
  }

  private apply(s: Session) {
    this.session = s
    setCsrf(s.csrf)
  }

  async login(password: string) {
    this.apply(await api.post<Session>('/session', { password }, { quiet401: true }))
    if (this.authenticated) this.start()
  }

  async logout() {
    try {
      await api.del('/session')
    } catch {
      // Signing out locally is what matters.
    }
    this.signedOut()
  }

  private signedOut() {
    this.stop()
    setCsrf(undefined)
    if (this.session) this.session = { ...this.session, authenticated: false, csrf: undefined }
  }

  // ───────────── live data ─────────────

  private dayTimer: ReturnType<typeof setInterval> | null = null

  private start() {
    this.stop()
    void this.loadOverview()
    // Roll "today" over at local midnight even on a tab where nothing happens.
    this.dayTimer = setInterval(() => {
      if (this.today && localDate(new Date()) !== this.today.date) this.refreshSoon()
    }, 60_000)
    this.stream = new EventStream({
      url: url('/events'),
      events: GLOBAL_EVENTS,
      onEvent: (name, data) => this.onEvent(name as GlobalEventName, data),
      onState: (s) => (this.conn = s),
      onReconnect: () => {
        this.epoch++
        // Anything may have changed while the stream was down.
        this.prune = null
        void this.loadOverview()
        if (this.settings) void this.loadSettings(true).catch(() => {})
        if (this.clientsLoaded) void this.loadClients().catch(() => {})
      },
      shouldRetry: async () => {
        // A dropped stream may mean the session ended; find out before retrying forever.
        try {
          const s = await api.get<Session>('/session')
          if (!s.authenticated) {
            this.signedOut()
            return false
          }
        } catch {
          // Server unreachable: keep trying.
        }
        return true
      },
    })
  }

  private stop() {
    this.stream?.close()
    this.stream = null
    if (this.dayTimer) clearInterval(this.dayTimer)
    this.dayTimer = null
    this.loaded = false
    this.builds.clear()
    this.clients.clear()
    this.clientsLoaded = false
    this.samples = []
    this.activity = []
    this.prune = null
  }

  async loadOverview() {
    let o: Overview
    try {
      // The server cuts days in the viewer's time zone when told it.
      o = await api.get<Overview>(`/overview?tzOffset=${-new Date().getTimezoneOffset()}`)
    } catch {
      return
    }
    this.node = o.node
    this.engine = o.engine
    this.limits = o.limits
    this.disk = o.disk
    this.cache = o.cache
    this.today = o.today
    this.week = o.week
    this.clientCounts = o.clients
    this.alerts = o.alerts
    this.samples = o.samples.slice(-SAMPLE_WINDOW)
    const last = o.samples[o.samples.length - 1]
    if (last) this.skew = last.t - Date.now()
    const keep = new Set<string>()
    for (const b of [...o.activeBuilds, ...o.recentBuilds]) {
      this.builds.set(b.id, b)
      keep.add(b.id)
    }
    // Anything we thought was running but the server no longer lists has finished unseen.
    for (const [id, b] of this.builds) if (b.status === 'running' && !keep.has(id)) this.builds.delete(id)
    this.loaded = true
  }

  /** Load the client list (and the CA / endpoint details that come with it). */
  async loadClients(): Promise<void> {
    const list = await api.get<ClientList>('/clients')
    this.clients.clear()
    for (const c of list.items) this.clients.set(c.id, c)
    this.clientMeta = { ca: list.ca, endpoints: list.endpoints, nodeName: list.nodeName, platform: list.platform }
    this.clientsLoaded = true
  }

  async loadSettings(force = false): Promise<Settings | null> {
    if (this.settings && !force) return this.settings
    this.settings = await api.get<Settings>('/settings')
    return this.settings
  }

  /** Subscribe to a raw stream event. Returns the unsubscribe function. */
  on<T>(name: GlobalEventName, fn: (data: T) => void): () => void {
    let set = this.handlers.get(name)
    if (!set) this.handlers.set(name, (set = new Set()))
    set.add(fn as Handler)
    return () => set!.delete(fn as Handler)
  }

  private onEvent(name: GlobalEventName, data: unknown) {
    switch (name) {
      case 'hello':
        this.node = (data as { node: NodeInfo }).node
        break
      case 'engine':
        this.engine = data as EngineStatus
        break
      case 'limits':
        this.limits = data as LimitsStatus
        break
      case 'sample': {
        const s = data as Sample
        this.skew = s.t - Date.now()
        this.samples.push(s)
        if (this.samples.length > SAMPLE_WINDOW) this.samples.splice(0, this.samples.length - SAMPLE_WINDOW)
        break
      }
      case 'build': {
        const b = data as BuildSummary
        const prev = this.builds.get(b.id)
        this.builds.set(b.id, b)
        if (prev?.status === 'running' && b.status !== 'running') this.bumpDay(b)
        break
      }
      case 'build.removed':
        this.builds.delete((data as { id: string }).id)
        break
      case 'client': {
        const c = data as Client
        if (this.clientsLoaded || this.clients.has(c.id)) this.clients.set(c.id, c)
        this.refreshSoon()
        break
      }
      case 'client.removed':
        this.clients.delete((data as { id: string }).id)
        this.refreshSoon()
        break
      case 'cache':
        this.cache = data as CacheSummary
        break
      case 'disk':
        this.disk = data as DiskInfo
        break
      case 'prune':
        this.prune = data as PruneJob
        break
      case 'activity':
        this.activity.unshift(data as ActivityEvent)
        if (this.activity.length > 60) this.activity.pop()
        break
      case 'alerts':
        this.alerts = data as Alert[]
        break
      case 'settings':
        this.settings = data as Settings
        break
    }
    const set = this.handlers.get(name)
    if (set) for (const fn of set) (fn as (d: unknown) => void)(data)
  }

  private refreshTimer: ReturnType<typeof setTimeout> | null = null

  /** Refetch the overview shortly: for counts the stream does not carry. */
  private refreshSoon() {
    if (this.refreshTimer) return
    this.refreshTimer = setTimeout(() => {
      this.refreshTimer = null
      if (this.stream) void this.loadOverview()
    }, 800)
  }

  /** Keep today's tile honest between overview fetches. The server counts a build on the day it started. */
  private bumpDay(b: BuildSummary) {
    if (!this.today) return
    if (localDate(new Date()) !== this.today.date) {
      // The day rolled over while the tab was open: let the server recount.
      this.refreshSoon()
      return
    }
    if (localDate(new Date(b.startedAt)) !== this.today.date) return
    const t = { ...this.today }
    t.builds++
    if (b.status === 'succeeded') t.succeeded++
    else if (b.status === 'failed') t.failed++
    else t.canceled++
    t.durationMs += b.durationMs
    t.cachedSteps += b.steps.cached
    t.totalSteps += b.steps.total
    this.today = t
    if (this.week.length) this.week = [...this.week.slice(0, -1), t]
  }
}

/** `YYYY-MM-DD` in the viewer's time zone, as the server cuts days when given tzOffset. */
function localDate(d: Date): string {
  return `${d.getFullYear()}-${String(d.getMonth() + 1).padStart(2, '0')}-${String(d.getDate()).padStart(2, '0')}`
}

export const app = new AppState()
