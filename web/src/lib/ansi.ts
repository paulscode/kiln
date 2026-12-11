/**
 * Just enough of a terminal for build output: SGR colours and weights are kept, every other
 * escape sequence is dropped. Colours are tuned for the Kiln dark surface.
 */

export interface Span {
  text: string
  /** CSS colour, when set. */
  fg?: string
  bg?: string
  bold?: boolean
  dim?: boolean
  italic?: boolean
  underline?: boolean
}

const BASE = ['#6b5f58', '#f0716c', '#7fc77a', '#e9b656', '#7aa7d9', '#d58cc7', '#6cc3bd', '#d9cfc7']
const BRIGHT = ['#8c7e74', '#ff8a80', '#9ee08f', '#ffd27a', '#9cc4f0', '#eaa6dd', '#8fdcd5', '#f5ede6']

function color256(n: number): string {
  if (n < 8) return BASE[n]!
  if (n < 16) return BRIGHT[n - 8]!
  if (n < 232) {
    const c = n - 16
    const v = (x: number) => (x === 0 ? 0 : 55 + x * 40)
    return `rgb(${v(Math.floor(c / 36))},${v(Math.floor((c % 36) / 6))},${v(c % 6)})`
  }
  const g = 8 + (n - 232) * 10
  return `rgb(${g},${g},${g})`
}

// CSI … final byte, OSC … BEL/ST, and two-character escapes.
// eslint-disable-next-line no-control-regex
const ESC = /\x1b(?:\[([0-9;:?]*)([@-~])|\][^\x07\x1b]*(?:\x07|\x1b\\)|[@-Z\\^_])/g

/** Remove every escape sequence. */
export function stripAnsi(s: string): string {
  return s.indexOf('\x1b') < 0 ? s : s.replace(ESC, '')
}

interface Style {
  fg?: string
  bg?: string
  bold?: boolean
  dim?: boolean
  italic?: boolean
  underline?: boolean
}

function applySgr(st: Style, params: string): Style {
  const p = params === '' ? [0] : params.split(/[;:]/).map((x) => (x === '' ? 0 : Number(x)))
  let s: Style = { ...st }
  for (let i = 0; i < p.length; i++) {
    const c = p[i]!
    if (c === 0) s = {}
    else if (c === 1) s.bold = true
    else if (c === 2) s.dim = true
    else if (c === 3) s.italic = true
    else if (c === 4) s.underline = true
    else if (c === 22) (s.bold = false), (s.dim = false)
    else if (c === 23) s.italic = false
    else if (c === 24) s.underline = false
    else if (c >= 30 && c <= 37) s.fg = BASE[c - 30]
    else if (c >= 90 && c <= 97) s.fg = BRIGHT[c - 90]
    else if (c === 39) s.fg = undefined
    else if (c >= 40 && c <= 47) s.bg = BASE[c - 40]
    else if (c >= 100 && c <= 107) s.bg = BRIGHT[c - 100]
    else if (c === 49) s.bg = undefined
    else if (c === 38 || c === 48) {
      let col: string | undefined
      if (p[i + 1] === 5 && p[i + 2] !== undefined) {
        col = color256(p[i + 2]!)
        i += 2
      } else if (p[i + 1] === 2 && p[i + 4] !== undefined) {
        col = `rgb(${p[i + 2]},${p[i + 3]},${p[i + 4]})`
        i += 4
      }
      if (c === 38) s.fg = col
      else s.bg = col
    }
  }
  return s
}

/** Split one line of output into styled spans. */
export function parseAnsi(line: string): Span[] {
  if (line.indexOf('\x1b') < 0) return line ? [{ text: line }] : []
  const out: Span[] = []
  let style: Style = {}
  let last = 0
  ESC.lastIndex = 0
  let m: RegExpExecArray | null
  while ((m = ESC.exec(line))) {
    if (m.index > last) out.push({ text: line.slice(last, m.index), ...style })
    if (m[2] === 'm') style = applySgr(style, m[1] ?? '')
    last = m.index + m[0].length
  }
  if (last < line.length) out.push({ text: line.slice(last), ...style })
  return out
}

/** Cut spans so that the given plain-text ranges become their own spans, flagged `hit`. */
export function markRanges(spans: Span[], ranges: [number, number][]): (Span & { hit?: boolean })[] {
  if (!ranges.length) return spans
  const out: (Span & { hit?: boolean })[] = []
  let offset = 0
  let ri = 0
  for (const s of spans) {
    let pos = 0
    const end = offset + s.text.length
    while (pos < s.text.length) {
      while (ri < ranges.length && ranges[ri]![1] <= offset + pos) ri++
      const r = ranges[ri]
      if (!r || r[0] >= end) {
        out.push({ ...s, text: s.text.slice(pos) })
        break
      }
      const a = Math.max(r[0] - offset, pos)
      if (a > pos) out.push({ ...s, text: s.text.slice(pos, a) })
      const b = Math.min(r[1] - offset, s.text.length)
      out.push({ ...s, text: s.text.slice(a, b), hit: true })
      pos = b
    }
    offset = end
  }
  return out
}
