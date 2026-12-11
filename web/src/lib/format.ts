/** Formatting helpers. Disk and traffic use decimal units (GB), memory uses binary (GiB). */

const nf0 = new Intl.NumberFormat('en-US', { maximumFractionDigits: 0 })
const nf1 = new Intl.NumberFormat('en-US', { minimumFractionDigits: 1, maximumFractionDigits: 1 })
const nf2 = new Intl.NumberFormat('en-US', { minimumFractionDigits: 2, maximumFractionDigits: 2 })

export const num = (n: number) => nf0.format(n)

/** Three significant-ish digits: 0.42, 4.2, 42, 420. */
export function sig(n: number): string {
  const a = Math.abs(n)
  if (a === 0) return '0'
  if (a < 10) return nf2.format(n).replace(/\.?0+$/, '') || '0'
  if (a < 100) return nf1.format(n).replace(/\.0$/, '')
  return nf0.format(n)
}

function scaled(n: number, base: number, units: string[]): [string, string] {
  let v = Math.max(0, n)
  let i = 0
  while (v >= base && i < units.length - 1) {
    v /= base
    i++
  }
  const text = i === 0 ? nf0.format(v) : v >= 100 ? nf0.format(v) : v >= 10 ? nf1.format(v) : nf2.format(v)
  return [text, units[i]!]
}

/** Decimal bytes for disk and network: 84.2 GB. */
export function bytes(n: number | undefined): string {
  if (n === undefined || !Number.isFinite(n)) return '–'
  const [v, u] = scaled(n, 1000, ['B', 'kB', 'MB', 'GB', 'TB'])
  return `${v} ${u}`
}
export const bytesParts = (n: number) => scaled(n, 1000, ['B', 'kB', 'MB', 'GB', 'TB'])

/** Binary bytes for memory: 16.0 GiB. */
export function mem(n: number | undefined): string {
  if (n === undefined || !Number.isFinite(n)) return '–'
  const [v, u] = scaled(n, 1024, ['B', 'KiB', 'MiB', 'GiB', 'TiB'])
  return `${v} ${u}`
}
export const memParts = (n: number) => scaled(n, 1024, ['B', 'KiB', 'MiB', 'GiB', 'TiB'])

export const rate = (n: number) => `${bytes(n)}/s`

export function pct(fraction: number | undefined, digits = 0): string {
  if (fraction === undefined || !Number.isFinite(fraction)) return '–'
  return `${(fraction * 100).toFixed(digits)}%`
}

/** 42s · 3m 07s · 1h 04m */
export function duration(ms: number | undefined): string {
  if (ms === undefined || !Number.isFinite(ms)) return '–'
  if (ms < 1000) return ms < 100 ? `${Math.max(0, Math.round(ms))} ms` : `${(ms / 1000).toFixed(1)}s`
  const s = Math.round(ms / 1000)
  if (s < 60) return `${s}s`
  const m = Math.floor(s / 60)
  if (m < 60) return `${m}m ${String(s % 60).padStart(2, '0')}s`
  const h = Math.floor(m / 60)
  if (h < 48) return `${h}h ${String(m % 60).padStart(2, '0')}m`
  return `${Math.floor(h / 24)}d ${h % 24}h`
}

/** Coarse duration for sums and axis ticks: 38 min, 2.4 h. */
export function durationCoarse(ms: number): string {
  const m = ms / 60_000
  if (m < 1) return `${Math.round(ms / 1000)} s`
  if (m < 90) return `${Math.round(m)} min`
  return `${(m / 60).toFixed(1)} h`
}

/** mm:ss or h:mm:ss, for running clocks. */
export function clock(ms: number): string {
  const s = Math.max(0, Math.floor(ms / 1000))
  const h = Math.floor(s / 3600)
  const m = Math.floor((s % 3600) / 60)
  const ss = String(s % 60).padStart(2, '0')
  return h ? `${h}:${String(m).padStart(2, '0')}:${ss}` : `${m}:${ss}`
}

const timeFmt = new Intl.DateTimeFormat(undefined, { hour: '2-digit', minute: '2-digit' })
const timeSecFmt = new Intl.DateTimeFormat(undefined, { hour: '2-digit', minute: '2-digit', second: '2-digit' })
const dayFmt = new Intl.DateTimeFormat(undefined, { month: 'short', day: 'numeric' })
const fullFmt = new Intl.DateTimeFormat(undefined, { year: 'numeric', month: 'short', day: 'numeric', hour: '2-digit', minute: '2-digit', second: '2-digit' })
const weekdayFmt = new Intl.DateTimeFormat(undefined, { weekday: 'short' })

export const time = (iso: string | number) => timeFmt.format(new Date(iso))
export const timeSec = (iso: string | number) => timeSecFmt.format(new Date(iso))
export const day = (iso: string | number) => dayFmt.format(new Date(iso))
export const fullDate = (iso: string | number) => fullFmt.format(new Date(iso))
export const weekday = (isoDate: string) => weekdayFmt.format(new Date(`${isoDate}T12:00:00`))
export const dayTime = (iso: string | number) => `${day(iso)}, ${time(iso)}`

/** "just now", "4 min ago", "3 h ago", "yesterday", "Dec 3". Future times read "in 12 days". */
export function relative(iso: string | undefined, now = Date.now()): string {
  if (!iso) return '–'
  const t = Date.parse(iso)
  const d = now - t
  if (d < 0) {
    const f = -d
    if (f < 60_000) return 'in a moment'
    if (f < 3_600_000) return `in ${Math.round(f / 60_000)} min`
    if (f < 86_400_000) return `in ${Math.round(f / 3_600_000)} h`
    const days = Math.round(f / 86_400_000)
    return days < 60 ? `in ${days} day${days === 1 ? '' : 's'}` : days < 720 ? `in ${Math.round(days / 30)} months` : `in ${(days / 365).toFixed(1)} years`
  }
  if (d < 45_000) return 'just now'
  if (d < 3_600_000) return `${Math.max(1, Math.round(d / 60_000))} min ago`
  if (d < 86_400_000) return `${Math.round(d / 3_600_000)} h ago`
  if (d < 2 * 86_400_000) return 'yesterday'
  if (d < 14 * 86_400_000) return `${Math.round(d / 86_400_000)} days ago`
  return day(t)
}

export const shortRev = (rev: string | undefined) => (rev ? rev.slice(0, 8) : '')
export const shortId = (id: string) => (id.startsWith('sha256:') ? id.slice(7, 19) : id.slice(0, 12))

/** linux/arm64 → arm64, linux/amd64/v3 → amd64/v3 */
export const platformLabel = (p: string) => p.replace(/^linux\//, '')

/** `git@host:group/repo.git` or URL → `group/repo` */
export function repoPath(source: string | undefined): string {
  if (!source) return ''
  return source
    .replace(/^[a-z+]+:\/\/([^@/]+@)?[^/]+\//, '')
    .replace(/^[^@]+@[^:]+:/, '')
    .replace(/\.git$/, '')
}

export function plural(n: number, one: string, many = `${one}s`): string {
  return `${num(n)} ${n === 1 ? one : many}`
}

/** A step name without its `[stage n/m]` prefix, and the prefix parts. */
export function splitStep(name: string): { prefix: string; rest: string; pos?: string } {
  const m = /^\[([^\]]+)\]\s*(.*)$/.exec(name)
  if (!m) return { prefix: '', rest: name }
  const inner = m[1]!
  const pos = /(\d+\/\d+)$/.exec(inner)?.[1]
  return { prefix: inner, rest: m[2]!, pos }
}
