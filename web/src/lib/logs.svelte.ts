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
  /** ID (digest) of the step this line belongs to. */
  step: string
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
  private open = new Map<string, { idx: number; raw: string }>()
  private pending = false

  /** Add chunks in order (a fetched log, or a stream's replay and live output). */
  load(chunks: LogChunk[]) {
    for (const c of chunks) this.push(c)
    this.version++
  }

  /** Add one live chunk. Redraws are batched to one per animation frame. */
  live(c: LogChunk) {
    this.push(c)
    if (this.pending) return
    this.pending = true
    const bump = () => {
      this.pending = false
      this.version++
    }
    if (typeof requestAnimationFrame === 'function') requestAnimationFrame(bump)
    else setTimeout(bump, 16)
  }

  clear() {
    this.lines = []
    this.open.clear()
    this.bytes = 0
    this.maxLen = 0
    this.version++
  }

  private static cr(s: string): string {
    if (s.endsWith('\r')) s = s.slice(0, -1)
    const i = s.lastIndexOf('\r')
    return i >= 0 ? s.slice(i + 1) : s
  }

  private make(step: string, c: LogChunk, raw: string): LogLine {
    let text = LogStore.cr(raw).replace(/\t/g, '        ')
    if (text.length > MAX_LINE) text = `${text.slice(0, MAX_LINE)} …`
    const len = stripAnsi(text).length
    if (len > this.maxLen) this.maxLen = len
    return { step, t: c.t, stream: c.stream, text, len }
  }

  private push(c: LogChunk) {
    const step = c.step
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
