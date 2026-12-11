/**
 * Build output, held as plain arrays so 50k+ lines stay cheap; `version` is the only
 * reactive part and is bumped whenever lines change.
 *
 * Output arrives as chunks that can end mid-line and can use carriage returns to redraw a
 * line (progress bars). A step's unterminated line is kept "open" and rewritten in place as
 * more of it arrives.
 */
import { stripAnsi } from './ansi'
import type { LogChunk } from './api/types'

export interface LogLine {
  /** Index of the step this line belongs to. */
  step: number
  /** ms since the build started. */
  t: number
  stream: 1 | 2
  /** One line, escape sequences included. */
  text: string
  /** Visible length, for wrapping. */
  len: number
}

const MAX_LINE = 4000

export class LogStore {
  lines: LogLine[] = []
  version = $state(0)
  bytes = $state(0)
  /** Longest visible line, for sizing the horizontal scroll. */
  maxLen = 0
  private open = new Map<number, { idx: number; raw: string }>()
  private seen = new Map<string, number>()

  private static key(c: LogChunk): string {
    return `${c.step}|${c.t}|${c.data.length}|${c.data.slice(0, 32)}`
  }

  /** Add chunks fetched from `/builds/{id}/logs`. */
  load(chunks: LogChunk[], stepIndex: (id: string) => number) {
    for (const c of chunks) {
      const k = LogStore.key(c)
      this.seen.set(k, (this.seen.get(k) ?? 0) + 1)
      this.push(c, stepIndex(c.step))
    }
    this.version++
  }

  /**
   * Add a chunk from the live stream. A chunk that was already loaded is skipped, so it does
   * not matter whether the stream replays earlier output or overlaps the fetch.
   */
  live(c: LogChunk, step: number) {
    const k = LogStore.key(c)
    const n = this.seen.get(k)
    if (n) {
      if (n === 1) this.seen.delete(k)
      else this.seen.set(k, n - 1)
      return
    }
    this.push(c, step)
    this.version++
  }

  clear() {
    this.lines = []
    this.open.clear()
    this.seen.clear()
    this.bytes = 0
    this.maxLen = 0
    this.version++
  }

  private static cr(s: string): string {
    if (s.endsWith('\r')) s = s.slice(0, -1)
    const i = s.lastIndexOf('\r')
    return i >= 0 ? s.slice(i + 1) : s
  }

  private make(step: number, c: LogChunk, raw: string): LogLine {
    let text = LogStore.cr(raw).replace(/\t/g, '        ')
    if (text.length > MAX_LINE) text = `${text.slice(0, MAX_LINE)} …`
    const len = stripAnsi(text).length
    if (len > this.maxLen) this.maxLen = len
    return { step, t: c.t, stream: c.stream, text, len }
  }

  private push(c: LogChunk, step: number) {
    this.bytes += c.data.length
    const parts = c.data.split('\n')
    for (let i = 0; i < parts.length; i++) {
      const seg = parts[i]!
      const last = i === parts.length - 1
      const o = this.open.get(step)
      if (o) {
        o.raw += seg
        const prev = this.lines[o.idx]!
        this.lines[o.idx] = { ...this.make(step, c, o.raw), t: prev.t }
        if (!last) this.open.delete(step)
        continue
      }
      if (last) {
        if (seg === '') break
        this.open.set(step, { idx: this.lines.length, raw: seg })
      }
      this.lines.push(this.make(step, c, seg))
    }
  }
}
