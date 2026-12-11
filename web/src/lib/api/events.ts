/**
 * Server-sent events with our own reconnect policy.
 *
 * EventSource reconnects by itself, but it gives no hook to resync afterwards and keeps
 * hammering a server that answers 401. This wrapper reconnects with backoff, reports its
 * state, and tells the caller when a connection is re-established so it can refetch.
 */
export type StreamState = 'connecting' | 'live' | 'reconnecting' | 'closed'

export interface StreamOptions {
  url: string
  /** Event names to listen for. */
  events: readonly string[]
  onEvent: (name: string, data: unknown) => void
  onState?: (state: StreamState) => void
  /** Called on every successful (re)connection after the first. */
  onReconnect?: () => void
  /** Return false to stop retrying (for example when the session is gone). */
  shouldRetry?: () => boolean | Promise<boolean>
}

export class EventStream {
  private es: EventSource | null = null
  private timer: ReturnType<typeof setTimeout> | null = null
  private attempts = 0
  private opened = false
  private closed = false

  constructor(private readonly o: StreamOptions) {
    this.connect()
  }

  private connect() {
    if (this.closed) return
    this.o.onState?.(this.opened ? 'reconnecting' : 'connecting')
    const es = new EventSource(this.o.url, { withCredentials: true })
    this.es = es
    es.onopen = () => {
      this.attempts = 0
      this.o.onState?.('live')
      if (this.opened) this.o.onReconnect?.()
      this.opened = true
    }
    es.onerror = () => {
      // Take over from the browser's own retry loop.
      es.close()
      if (this.es === es) this.es = null
      void this.retry()
    }
    for (const name of this.o.events) {
      es.addEventListener(name, (ev) => {
        let data: unknown
        try {
          data = JSON.parse((ev as MessageEvent<string>).data)
        } catch {
          return
        }
        this.o.onEvent(name, data)
      })
    }
  }

  private async retry() {
    if (this.closed) return
    if (this.o.shouldRetry && !(await this.o.shouldRetry())) {
      this.close()
      return
    }
    if (this.closed) return
    this.o.onState?.('reconnecting')
    const delay = Math.min(10_000, 600 * 2 ** this.attempts++) + Math.random() * 300
    this.timer = setTimeout(() => this.connect(), delay)
  }

  close() {
    this.closed = true
    if (this.timer) clearTimeout(this.timer)
    this.es?.close()
    this.es = null
    this.o.onState?.('closed')
  }
}
