/**
 * Vite plugin that serves the whole Kiln API (`/api/v1/**`, both SSE streams included) from
 * an in-memory mock node, for `vite dev` and `vite preview`.
 *
 * Scenario switches, read from the query string of any page navigation:
 *   ?mock=idle | busy | empty | paused | lowdisk | guard    reset the node into that state
 *   &login=1                                               also sign the browser in
 * The sign-in password is `kiln`.
 */
import { randomBytes } from 'node:crypto'
import type { IncomingMessage, ServerResponse } from 'node:http'
import type { Connect, Plugin } from 'vite'
import type {
  ActivityList,
  ApiError,
  BuildList,
  BuildLogs,
  CacheRecordList,
  ClientBundle,
  ClientList,
  CreateClientRequest,
  CreateClientResponse,
  EngineLogLine,
  NotifyTarget,
  PruneRequest,
  SampleSeries,
  Session,
  Settings,
  UpdateSettingsResponse,
} from '../src/lib/api/types'
import { Rng } from './prng.ts'
import { SCENARIOS, World, type Scenario } from './world.ts'

const PASSWORD = 'kiln'
const COOKIE = 'kiln_session'

interface Ctx {
  req: IncomingMessage
  res: ServerResponse
  url: URL
  params: Record<string, string>
  body: unknown
  now: number
}

type Handler = (c: Ctx) => unknown | Promise<unknown>

class HttpError extends Error {
  constructor(
    readonly status: number,
    readonly code: string,
    message: string,
    readonly retryAfterSec?: number,
  ) {
    super(message)
  }
}

const notFound = (what = 'Not found') => new HttpError(404, 'not_found', what)

export function kilnMock(): Plugin {
  let world = new World((process.env.KILN_MOCK as Scenario) || 'busy')
  world.startTicking()
  const sessions = new Map<string, string>()
  const failures: number[] = []

  const reset = (scenario: Scenario) => {
    world.stop()
    world = new World(scenario)
    world.startTicking()
  }

  const newSession = (res: ServerResponse): string => {
    const token = randomBytes(18).toString('base64url')
    const csrf = randomBytes(18).toString('base64url')
    sessions.set(token, csrf)
    res.setHeader('Set-Cookie', `${COOKIE}=${token}; Path=/; HttpOnly; SameSite=Strict`)
    return csrf
  }

  const sessionOf = (req: IncomingMessage): { token: string; csrf: string } | null => {
    const m = new RegExp(`(?:^|;\\s*)${COOKIE}=([^;]+)`).exec(req.headers.cookie ?? '')
    const csrf = m && sessions.get(m[1]!)
    return m && csrf ? { token: m[1]!, csrf } : null
  }

  const sessionBody = (authed: { csrf: string } | null): Session => ({
    authenticated: !!authed,
    csrf: authed?.csrf,
    node: { name: world.settings.nodeName, arch: world.node.arch, version: world.node.version, demo: true },
  })

  const routes: [string, RegExp, string[], Handler][] = []
  const route = (method: string, path: string, h: Handler) => {
    const keys: string[] = []
    const re = new RegExp(`^${path.replace(/\{(\w+)\}/g, (_, k: string) => (keys.push(k), '([^/]+)'))}$`)
    routes.push([method, re, keys, h])
  }

  const build = (c: Ctx) => {
    const b = world.find(c.params.id!)
    if (!b) throw notFound('No such build')
    return b
  }
  const client = (c: Ctx) => {
    const x = world.clients.get(c.params.id!)
    if (!x) throw notFound('No such client')
    return x
  }

  // ── session ──
  route('GET', '/session', (c) => sessionBody(sessionOf(c.req)))
  route('POST', '/session', (c) => {
    const recent = failures.filter((t) => c.now - t < 60_000)
    if (recent.length >= 5) throw new HttpError(429, 'rate_limited', 'Too many attempts. Try again shortly.', Math.ceil((60_000 - (c.now - recent[0]!)) / 1000))
    if ((c.body as { password?: string })?.password !== PASSWORD) {
      failures.push(c.now)
      world.log('auth.failed', 'warn', 'Failed sign-in attempt from 192.168.1.20', {}, c.now)
      throw new HttpError(401, 'invalid_password', 'That password is not right.')
    }
    failures.length = 0
    world.log('auth.login', 'info', 'Signed in to the dashboard from 192.168.1.20', {}, c.now)
    return sessionBody({ csrf: newSession(c.res) })
  })
  route('DELETE', '/session', (c) => {
    const s = sessionOf(c.req)
    if (s) sessions.delete(s.token)
    c.res.setHeader('Set-Cookie', `${COOKIE}=; Path=/; Max-Age=0`)
    return null
  })

  // ── node & engine ──
  route('GET', '/overview', (c) => world.overview(c.now))
  route('GET', '/node', () => ({ ...world.node, name: world.settings.nodeName }))
  route('GET', '/engine', (c) => world.engine(c.now))
  route('POST', '/engine/pause', (c) => (world.pause(!!(c.body as { freeze?: boolean })?.freeze, c.now), world.engine(c.now)))
  route('POST', '/engine/resume', (c) => (world.resume(c.now), world.engine(c.now)))
  route('POST', '/engine/restart', (c) => (world.restart(c.now), world.engine(c.now)))
  route('GET', '/engine/logs', (c): { lines: EngineLogLine[] } => {
    const tail = Number(c.url.searchParams.get('tail') ?? 500)
    const extra: EngineLogLine[] = world.activity
      .filter((a) => a.kind.startsWith('build.') || a.kind === 'prune')
      .slice(0, 60)
      .reverse()
      .map((a) => ({ at: a.at, level: a.level === 'error' ? 'error' : a.level === 'warn' ? 'warn' : 'debug', message: a.kind === 'prune' ? 'gc cleaned up build cache' : `session ${a.buildId?.slice(0, 12) ?? ''} ${a.kind === 'build.started' ? 'started' : 'finished'}` }))
    return { lines: [...world.engineLog, ...extra].sort((a, b) => Date.parse(a.at) - Date.parse(b.at)).slice(-tail) }
  })
  route('GET', '/limits', (c) => world.limits(c.now))

  // ── builds ──
  route('GET', '/builds', (c): BuildList => {
    const q = c.url.searchParams
    const text = (q.get('q') ?? '').toLowerCase().trim()
    let items = world.builds.map((b) => world.summary(b, c.now)).reverse()
    items.sort((a, b) => Number(b.status === 'running') - Number(a.status === 'running') || Date.parse(b.startedAt) - Date.parse(a.startedAt))
    if (q.get('status')) items = items.filter((b) => b.status === q.get('status'))
    if (q.get('project')) items = items.filter((b) => b.project === q.get('project'))
    if (q.get('client')) items = items.filter((b) => b.clientId === q.get('client'))
    if (q.get('platform')) items = items.filter((b) => b.platforms.includes(q.get('platform')!))
    if (text) items = items.filter((b) => [b.project, b.id, b.revision, b.target, b.clientName, b.error, b.source].some((f) => f?.toLowerCase().includes(text)))
    const limit = Math.min(200, Number(q.get('limit') ?? 50))
    const offset = Number(q.get('cursor') ?? 0)
    const page = items.slice(offset, offset + limit)
    return { items: page, nextCursor: offset + limit < items.length ? String(offset + limit) : undefined, total: items.length }
  })
  route('GET', '/builds/{id}', (c) => world.detail(build(c), c.now))
  route('GET', '/builds/{id}/logs', (c): BuildLogs => world.logs(build(c), c.now, c.url.searchParams.get('step') ?? undefined))
  route('POST', '/builds/{id}/cancel', (c) => {
    const b = build(c)
    if (b.endMs) throw new HttpError(409, 'conflict', 'This build has already finished.')
    world.cancel(b, c.now)
    c.res.statusCode = 202
    return null
  })
  route('DELETE', '/builds/{id}', (c) => {
    const b = build(c)
    if (!b.endMs) throw new HttpError(409, 'conflict', 'Cancel the build before deleting its record.')
    world.remove(b)
    return null
  })
  route('GET', '/projects', (c) => ({ items: world.projects(c.now) }))

  // ── storage ──
  route('GET', '/storage', (c) => world.storage(c.now))
  route('GET', '/storage/records', (c): CacheRecordList => {
    const q = c.url.searchParams
    const text = (q.get('q') ?? '').toLowerCase()
    let items = world.records.filter((r) => (!q.get('type') || r.type === q.get('type')) && (!text || r.description.toLowerCase().includes(text) || r.id.includes(text)))
    const dir = q.get('order') === 'asc' ? 1 : -1
    const key = q.get('sort') ?? 'size'
    const val = (r: (typeof items)[number]) => (key === 'size' ? r.sizeBytes : key === 'created' ? Date.parse(r.createdAt) : Date.parse(r.lastUsedAt ?? r.createdAt))
    items = [...items].sort((a, b) => (val(a) - val(b)) * dir)
    return { items: items.slice(0, Math.min(2000, Number(q.get('limit') ?? 200))), total: items.length }
  })
  route('POST', '/storage/prune', (c) => {
    if (world.prune?.state === 'running') throw new HttpError(409, 'conflict', 'A cleanup is already running.')
    const req = c.body as PruneRequest
    if (!req?.scope) throw new HttpError(400, 'invalid_request', 'scope is required')
    c.res.statusCode = 202
    return world.startPrune(req, c.now)
  })

  // ── clients ──
  route('GET', '/clients', (): ClientList => ({ items: [...world.clients.values()].sort((a, b) => Date.parse(b.createdAt) - Date.parse(a.createdAt)), ca: world.ca, endpoints: world.endpoints(), nodeName: `${world.settings.nodeName}-arm64`, platform: world.node.platform }))
  route('POST', '/clients', (c): CreateClientResponse => {
    const req = c.body as CreateClientRequest
    const name = req?.name?.trim()
    if (!name) throw new HttpError(400, 'invalid_request', 'Give the client a name.')
    if ([...world.clients.values()].some((x) => x.name === name)) throw new HttpError(409, 'conflict', `A client named “${name}” already exists.`)
    return world.createClient(name, req.note, req.expiresDays, c.now)
  })
  route('PATCH', '/clients/{id}', (c) => {
    const x = client(c)
    const req = c.body as { name?: string; note?: string }
    if (req.name !== undefined) x.name = req.name.trim() || x.name
    if (req.note !== undefined) x.note = req.note.trim() || undefined
    world.emit('client', x)
    return x
  })
  route('POST', '/clients/{id}/enrollment', (c) => world.newEnrollment(client(c).id, c.now))
  route('POST', '/clients/{id}/bundle', (c): ClientBundle => {
    const x = world.enroll(client(c).id, c.now, true)!
    const r = new Rng(c.now)
    const pem = (label: string, lines: number) => `-----BEGIN ${label}-----\n${Array.from({ length: lines }, (_, i) => r.string(i === lines - 1 ? 44 : 64, 'ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789+/')).join('\n')}\n-----END ${label}-----\n`
    return { client: x, caPem: pem('CERTIFICATE', 9), certPem: pem('CERTIFICATE', 9), keyPem: pem('EC PRIVATE KEY', 3) }
  })
  route('POST', '/clients/{id}/revoke', (c) => world.revoke(client(c).id, c.now))
  route('DELETE', '/clients/{id}', (c) => (world.deleteClient(client(c).id, c.now), null))
  route('POST', '/pki/reset', (c) => {
    if ((c.body as { confirm?: string })?.confirm !== 'RESET') throw new HttpError(400, 'invalid_request', 'Type RESET to confirm.')
    return world.resetPki(c.now)
  })

  // ── settings ──
  route('GET', '/settings', () => world.settings)
  route('PUT', '/settings', (c): UpdateSettingsResponse => {
    const patch = (c.body ?? {}) as Partial<Settings>
    const before = world.settings
    const next: Settings = {
      ...before,
      ...patch,
      limits: { ...before.limits, ...patch.limits },
      gc: { ...before.gc, ...patch.gc },
      diskGuard: { ...before.diskGuard, ...patch.diskGuard },
      network: { ...before.network, ...patch.network },
      history: { ...before.history, ...patch.history },
      notifications: (patch.notifications ?? before.notifications).map((t): NotifyTarget => {
        const old = before.notifications.find((o) => o.id === t.id)
        const { secret, token, ...rest } = t
        return { ...rest, id: t.id || `n-${randomBytes(4).toString('hex')}`, hasSecret: secret ? true : (old?.hasSecret ?? t.hasSecret), hasToken: token ? true : (old?.hasToken ?? t.hasToken) }
      }),
    }
    const restartRequired = next.limits.maxParallelism !== before.limits.maxParallelism || next.network.mode !== before.network.mode
    world.settings = next
    if (next.limits.cpuPercent !== before.limits.cpuPercent) world.log('settings.changed', 'info', `CPU limit changed from ${before.limits.cpuPercent}% to ${next.limits.cpuPercent}%`, {}, c.now)
    else world.log('settings.changed', 'info', 'Settings updated', {}, c.now)
    world.emit('settings', next)
    world.emit('limits', world.limits(c.now))
    return { settings: next, restartRequired, activeBuilds: world.running().length }
  })
  route('POST', '/notifications/test', (c) => {
    const t = c.body as NotifyTarget
    if (!/^https?:\/\/[^/]+/.test(t?.url ?? '')) return { ok: false, detail: 'That is not a valid http(s) URL.' }
    return t.url.includes('fail') ? { ok: false, detail: 'The server answered 403 Forbidden.' } : { ok: true, detail: t.type === 'ntfy' ? 'ntfy accepted the test message (HTTP 200).' : 'The webhook answered 204 No Content in 38 ms.' }
  })

  // ── stats & activity ──
  route('GET', '/stats/samples', (c): SampleSeries => world.series(c.url.searchParams.get('range') ?? '5m', c.now))
  route('GET', '/stats/summary', (c) => world.stats(Math.min(90, Number(c.url.searchParams.get('days') ?? 30)), c.now))
  route('GET', '/activity', (c): ActivityList => {
    const limit = Math.min(200, Number(c.url.searchParams.get('limit') ?? 100))
    const offset = Number(c.url.searchParams.get('cursor') ?? 0)
    return { items: world.activity.slice(offset, offset + limit), nextCursor: offset + limit < world.activity.length ? String(offset + limit) : undefined }
  })

  const sse = (req: IncomingMessage, res: ServerResponse, subscribe: (send: (event: string, data: unknown) => void) => () => void) => {
    res.writeHead(200, { 'Content-Type': 'text/event-stream', 'Cache-Control': 'no-store', Connection: 'keep-alive', 'X-Accel-Buffering': 'no' })
    const send = (event: string, data: unknown) => res.write(`event: ${event}\ndata: ${JSON.stringify(data)}\n\n`)
    res.write(': connected\n\n')
    const off = subscribe(send)
    const ping = setInterval(() => res.write(': ping\n\n'), 15_000)
    req.on('close', () => {
      clearInterval(ping)
      off()
    })
  }

  const send = (res: ServerResponse, status: number, body: unknown) => {
    if (body === null || body === undefined) {
      res.statusCode = status === 200 ? 204 : status
      res.end()
      return
    }
    res.statusCode = status
    res.setHeader('Content-Type', 'application/json; charset=utf-8')
    res.setHeader('Cache-Control', 'no-store')
    res.end(JSON.stringify(body))
  }

  const readBody = (req: IncomingMessage) =>
    new Promise<unknown>((resolve) => {
      let raw = ''
      req.on('data', (d: Buffer) => (raw += d.toString('utf8')))
      req.on('end', () => {
        try {
          resolve(raw ? JSON.parse(raw) : undefined)
        } catch {
          resolve(undefined)
        }
      })
    })

  const middleware: Connect.NextHandleFunction = async (req, res, next) => {
    const url = new URL(req.url ?? '/', 'http://kiln.mock')
    const now = Date.now()

    if (!url.pathname.startsWith('/api/')) {
      // Page navigations can switch scenario and sign in.
      const scenario = url.searchParams.get('mock') as Scenario | null
      if (scenario && SCENARIOS.includes(scenario) && (req.headers.accept ?? '').includes('text/html')) {
        reset(scenario)
        if (url.searchParams.get('login') === '1') newSession(res)
      }
      return next()
    }

    const path = url.pathname.replace(/^\/api\/v1/, '')
    const authed = sessionOf(req)
    try {
      if (path !== '/session') {
        if (!authed) throw new HttpError(401, 'unauthorized', 'Sign in to continue.')
        if (req.method !== 'GET' && req.headers['x-kiln-csrf'] !== authed.csrf) throw new HttpError(403, 'forbidden', 'Missing or wrong X-Kiln-CSRF header.')
      } else if (req.method === 'DELETE' && authed && req.headers['x-kiln-csrf'] !== authed.csrf) {
        throw new HttpError(403, 'forbidden', 'Missing or wrong X-Kiln-CSRF header.')
      }

      if (req.method === 'GET' && path === '/events') {
        return sse(req, res, (emit) => {
          emit('hello', { node: { ...world.node, name: world.settings.nodeName } })
          emit('engine', world.engine(Date.now()))
          const w = world
          return w.on(emit)
        })
      }
      const m = /^\/builds\/([^/]+)\/events$/.exec(path)
      if (req.method === 'GET' && m) {
        const b = world.find(m[1]!)
        if (!b) throw notFound('No such build')
        return sse(req, res, (emit) => {
          emit('build', world.summary(b, Date.now()))
          if (b.endMs) {
            emit('end', { status: b.outcome })
            setTimeout(() => res.end(), 50)
            return () => {}
          }
          return world.onBuild(b.id, (event, data) => {
            emit(event, data)
            if (event === 'end') setTimeout(() => res.end(), 50)
          })
        })
      }

      for (const [method, re, keys, handler] of routes) {
        if (method !== req.method) continue
        const hit = re.exec(path)
        if (!hit) continue
        const params = Object.fromEntries(keys.map((k, i) => [k, decodeURIComponent(hit[i + 1]!)]))
        const body = req.method === 'GET' ? undefined : await readBody(req)
        const out = await handler({ req, res, url, params, body, now })
        return send(res, res.statusCode && res.statusCode !== 200 ? res.statusCode : 200, out)
      }
      throw notFound(`No route for ${req.method} ${path}`)
    } catch (e) {
      const err = e instanceof HttpError ? e : new HttpError(500, 'internal', e instanceof Error ? e.message : String(e))
      if (!(e instanceof HttpError)) console.error('[kiln mock]', e)
      const body: ApiError = { error: { code: err.code, message: err.message, retryAfterSec: err.retryAfterSec } }
      send(res, err.status, body)
    }
  }

  return {
    name: 'kiln-mock',
    configureServer(server) {
      server.middlewares.use(middleware)
    },
    configurePreviewServer(server) {
      server.middlewares.use(middleware)
    },
  }
}
