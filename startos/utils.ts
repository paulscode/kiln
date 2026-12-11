import type { healthFns } from '@start9labs/start-sdk'
import { i18n } from './i18n'

// ── Ports, host ids and paths ──────────────────────────────────────────────
// These are the daemon's runtime contract; kilnd's own defaults match them.

/** The dashboard and its API: plain HTTP, StartOS adds TLS in front. */
export const uiPort = 8371
export const uiHostId = 'ui'
export const uiInterfaceId = 'ui'

/** Where workstations connect to build. kilnd serves its own mutual TLS here. */
export const buildPort = 8372
export const buildHostId = 'build'
export const buildInterfaceId = 'build'

export const imageId = 'main'
/** The name `start-cli package attach kiln -n <name>` takes. */
export const subcontainerName = 'kiln-sub'

/** Volume `main`: settings, certificates, clients, build history. Backed up. */
export const dataMount = '/data'
/** Volume `cache`: BuildKit's state. Large and rebuildable, so never backed up. */
export const cacheMount = '/cache'

/** `store.json` and `addresses.json` as the daemon sees them (volume `main` at /data). */
export const storeFile = `${dataMount}/store.json`
export const addressesSubpath = 'runtime/addresses.json'
export const addressesFile = `${dataMount}/${addressesSubpath}`

export const randomPassword = { charset: 'a-z,A-Z,0-9', len: 32 }

// ── Talking to the daemon ──────────────────────────────────────────────────

export type Probe = { status: number; body: Record<string, unknown> }

/**
 * GET a health endpoint of kilnd on loopback. Resolves `null` when there was no
 * answer within `timeoutMs`; the timer also covers reading the body, so this
 * always settles.
 */
export async function probe(
  path: string,
  timeoutMs = 3_000,
): Promise<Probe | null> {
  const ctrl = new AbortController()
  const timer = setTimeout(() => ctrl.abort(), timeoutMs)
  try {
    const res = await fetch(`http://127.0.0.1:${uiPort}${path}`, {
      signal: ctrl.signal,
    })
    const text = await res.text()
    let body: Record<string, unknown> = {}
    try {
      const parsed: unknown = JSON.parse(text)
      if (parsed && typeof parsed === 'object' && !Array.isArray(parsed)) {
        body = parsed as Record<string, unknown>
      }
    } catch {
      // Not JSON: the status code alone is the answer.
    }
    return { status: res.status, body }
  } catch {
    return null
  } finally {
    clearTimeout(timer)
  }
}

// ── Bounded health checks ──────────────────────────────────────────────────

type Result = healthFns.HealthCheckResult

/**
 * How long one run of a health check may take before it is treated as
 * unanswered. Every check here is one loopback request under its own 3 s
 * timeout, so this runs out only when a call is not coming back at all. It is
 * not a limit on Kiln: nothing is killed.
 */
export const CHECK_TIMEOUT_MS = 30_000

/**
 * How many runs in a row may go unanswered while the check keeps showing its
 * last real result. Anything but `success` holds back whatever `requires` the
 * check, so one slow answer must not do that; a check that stays unanswered
 * must still say so.
 */
export const STALE_REPEATS = 2

/**
 * Wrap a health check's `fn` so a run that never returns cannot wedge it.
 *
 * start-sdk 4.x awaits `fn()` with no limit and only looks at its abort signal
 * once `fn()` returns; when a service stops, every check is waited on before
 * the daemon it requires is signalled. So one `fn()` that never returns freezes
 * its check for the life of the service and later blocks every stop, update
 * and restart, before kilnd is ever told to stop its builds.
 *
 * At most one run is outstanding. If the previous one is still pending when the
 * check fires again, this waits on that run again rather than starting another.
 * A run that finishes after it was given up on keeps its result for the next
 * call, which returns it rather than starting over.
 */
export function bounded(
  fn: () => Result | Promise<Result>,
  onTimeout: () => Result,
  ms: number = CHECK_TIMEOUT_MS,
): () => Promise<Result> {
  let inFlight: Promise<Result> | null = null
  let abandoned: Promise<Result> | null = null
  let late: Result | null = null
  let last: Result | null = null
  let misses = 0

  return async () => {
    if (!inFlight && late) {
      const res = late
      late = null
      misses = 0
      last = res
      return res
    }
    if (!inFlight) {
      const run = Promise.resolve()
        .then(fn)
        .finally(() => {
          if (inFlight === run) inFlight = null
        })
      inFlight = run
      run.then(
        (res) => {
          if (abandoned === run) late = res
        },
        () => {},
      )
    }

    let timer: ReturnType<typeof setTimeout> | undefined
    const timedOut = new Promise<null>((resolve) => {
      timer = setTimeout(() => resolve(null), ms)
    })
    const current = inFlight
    try {
      // The race also handles the run, so if it is abandoned here and rejects
      // later there is no unhandled rejection to take down the runtime.
      const res = await Promise.race([current, timedOut])
      if (res !== null) {
        // Answered here, so it is not kept for the next call as well.
        if (abandoned === current) abandoned = late = null
        misses = 0
        last = res
        return res
      }
    } catch (e) {
      // A thrown fn is the SDK's to report.
      misses = 0
      last = null
      throw e
    } finally {
      clearTimeout(timer)
    }

    abandoned = current
    misses += 1
    console.warn(
      `health check run unanswered after ${ms / 1000}s (${misses} in a row)`,
    )
    if (last && misses <= STALE_REPEATS) return last
    return onTimeout()
  }
}

/**
 * What a health check shows when a run of it has not finished in time:
 * starting, never failure, so a slow answer does not read as a fault.
 */
export const unanswered = (): Result => ({
  result: 'starting',
  message: i18n('This check has not finished yet'),
})
