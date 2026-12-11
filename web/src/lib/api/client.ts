import type { ApiError } from './types'

const BASE = '/api/v1'

/** A non-2xx answer from the daemon (or a network failure, with status 0). */
export class ApiFailure extends Error {
  constructor(
    readonly status: number,
    readonly code: string,
    message: string,
    readonly retryAfterSec?: number,
  ) {
    super(message)
    this.name = 'ApiFailure'
  }
}

let csrf: string | undefined
let onUnauthorized: (() => void) | undefined

export function setCsrf(token: string | undefined) {
  csrf = token
}

/** Called when any request other than a sign-in comes back 401. */
export function setUnauthorizedHandler(fn: () => void) {
  onUnauthorized = fn
}

type Query = Record<string, string | number | boolean | undefined | null>

export function url(path: string, query?: Query): string {
  if (!query) return BASE + path
  const q = new URLSearchParams()
  for (const [k, v] of Object.entries(query)) if (v !== undefined && v !== null && v !== '') q.set(k, String(v))
  const s = q.toString()
  return BASE + path + (s ? `?${s}` : '')
}

async function request<T>(method: string, path: string, opts: { query?: Query; body?: unknown; signal?: AbortSignal; quiet401?: boolean } = {}): Promise<T> {
  const headers: Record<string, string> = { Accept: 'application/json' }
  if (opts.body !== undefined) headers['Content-Type'] = 'application/json'
  if (method !== 'GET' && csrf) headers['X-Kiln-CSRF'] = csrf
  let res: Response
  try {
    res = await fetch(url(path, opts.query), {
      method,
      headers,
      body: opts.body === undefined ? undefined : JSON.stringify(opts.body),
      credentials: 'same-origin',
      signal: opts.signal,
      cache: 'no-store',
    })
  } catch (e) {
    if (e instanceof DOMException && e.name === 'AbortError') throw e
    throw new ApiFailure(0, 'network', 'Could not reach the server. Check your connection to it.')
  }
  const text = res.status === 204 ? '' : await res.text()
  let data: unknown
  try {
    data = text ? JSON.parse(text) : undefined
  } catch {
    data = undefined
  }
  if (!res.ok) {
    const err = (data as ApiError | undefined)?.error
    if (res.status === 401 && !opts.quiet401) onUnauthorized?.()
    throw new ApiFailure(res.status, err?.code ?? 'http_error', err?.message ?? `The server answered ${res.status}.`, err?.retryAfterSec)
  }
  return data as T
}

export const api = {
  get: <T>(path: string, query?: Query, signal?: AbortSignal) => request<T>('GET', path, { query, signal }),
  post: <T>(path: string, body?: unknown, opts?: { quiet401?: boolean }) => request<T>('POST', path, { body, ...opts }),
  put: <T>(path: string, body?: unknown) => request<T>('PUT', path, { body }),
  patch: <T>(path: string, body?: unknown) => request<T>('PATCH', path, { body }),
  del: <T = void>(path: string) => request<T>('DELETE', path),
}

export const message = (e: unknown): string => (e instanceof Error ? e.message : String(e))
