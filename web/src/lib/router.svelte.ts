/** A tiny History-API router: reactive location, link interception, pattern matching. */

class Router {
  path = $state(location.pathname)
  search = $state(location.search)
  hash = $state(location.hash)
  /** True when the last navigation was back/forward (pages may keep scroll position). */
  popped = $state(false)
  private depth = 0

  constructor() {
    window.addEventListener('popstate', () => {
      this.popped = true
      this.depth = Math.max(0, this.depth - 1)
      this.sync()
    })
    document.addEventListener('click', (e) => this.onClick(e))
  }

  private sync() {
    this.path = location.pathname
    this.search = location.search
    this.hash = location.hash
  }

  get query(): URLSearchParams {
    return new URLSearchParams(this.search)
  }

  navigate(to: string, opts: { replace?: boolean; keepScroll?: boolean } = {}) {
    const u = new URL(to, location.href)
    if (u.origin !== location.origin) {
      location.href = to
      return
    }
    if (u.pathname === location.pathname && u.search === location.search && u.hash === location.hash) {
      if (u.hash) this.scrollToHash()
      return
    }
    const samePage = u.pathname === location.pathname
    history[opts.replace ? 'replaceState' : 'pushState'](null, '', u)
    if (!opts.replace) this.depth++
    this.popped = false
    this.sync()
    if (u.hash) this.scrollToHash()
    else if (!opts.keepScroll && !opts.replace && !samePage) window.scrollTo(0, 0)
  }

  /** Bring the element named by the URL fragment into view (pages call this once they have rendered). */
  scrollToHash() {
    const id = decodeURIComponent(location.hash.slice(1))
    if (!id) return
    requestAnimationFrame(() => document.getElementById(id)?.scrollIntoView({ block: 'start', behavior: 'smooth' }))
  }

  /** Merge into the current query string. `undefined` or empty removes a key. */
  setQuery(patch: Record<string, string | undefined>, opts: { replace?: boolean } = { replace: true }) {
    const q = new URLSearchParams(location.search)
    for (const [k, v] of Object.entries(patch)) {
      if (v === undefined || v === '') q.delete(k)
      else q.set(k, v)
    }
    const s = q.toString()
    this.navigate(location.pathname + (s ? `?${s}` : '') + location.hash, { replace: opts.replace, keepScroll: true })
  }

  /** Go back if we navigated here from inside the app; otherwise go to `fallback`. */
  back(fallback: string) {
    if (this.depth > 0) history.back()
    else this.navigate(fallback)
  }

  private onClick(e: MouseEvent) {
    if (e.defaultPrevented || e.button !== 0 || e.metaKey || e.ctrlKey || e.shiftKey || e.altKey) return
    const a = (e.target as Element | null)?.closest?.('a[href]') as HTMLAnchorElement | null
    if (!a || a.target === '_blank' || a.hasAttribute('download') || a.dataset.native !== undefined) return
    const u = new URL(a.href, location.href)
    if (u.origin !== location.origin || u.pathname.startsWith('/api/')) return
    e.preventDefault()
    this.navigate(u.pathname + u.search + u.hash)
  }
}

export const router = new Router()

/** Match `/builds/:id` style patterns. Returns the params, or null. */
export function match(pattern: string, path: string): Record<string, string> | null {
  const p = pattern.split('/').filter(Boolean)
  const s = path.split('/').filter(Boolean)
  if (p.length !== s.length) return null
  const out: Record<string, string> = {}
  for (let i = 0; i < p.length; i++) {
    if (p[i]!.startsWith(':')) out[p[i]!.slice(1)] = decodeURIComponent(s[i]!)
    else if (p[i] !== s[i]) return null
  }
  return out
}
