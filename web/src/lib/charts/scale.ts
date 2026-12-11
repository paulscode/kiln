/** Round axis maximum and tick step for a 0-based axis: clean numbers, 3–5 ticks. */
export function niceAxis(max: number, target = 4): { max: number; step: number; ticks: number[] } {
  const m = max > 0 ? max : 1
  const raw = m / target
  const mag = 10 ** Math.floor(Math.log10(raw))
  const norm = raw / mag
  const step = (norm <= 1 ? 1 : norm <= 2 ? 2 : norm <= 2.5 ? 2.5 : norm <= 5 ? 5 : 10) * mag
  const top = Math.ceil(m / step - 1e-9) * step
  const ticks: number[] = []
  for (let v = 0; v <= top + step / 2; v += step) ticks.push(Math.round(v * 1e6) / 1e6)
  return { max: top, step, ticks }
}

/** Same, for byte axes. Binary axes step in powers of two (… 8, 16, 32 GiB); decimal ones in 1-2-5. */
export function niceBytesAxis(max: number, base: 1000 | 1024, target = 4): { max: number; step: number; ticks: number[] } {
  if (max <= 0) return niceAxis(1, target)
  if (base === 1024) {
    let step = 1
    while (max / step > target) step *= 2
    const top = Math.ceil(max / step - 1e-9) * step
    const ticks: number[] = []
    for (let v = 0; v <= top; v += step) ticks.push(v)
    return { max: top, step, ticks }
  }
  let unit = 1
  while (max / unit >= base) unit *= base
  const a = niceAxis(max / unit, target)
  return { max: a.max * unit, step: a.step * unit, ticks: a.ticks.map((t) => t * unit) }
}

export const clamp = (v: number, lo: number, hi: number) => Math.min(hi, Math.max(lo, v))

/** Approximate rendered width of a label in the UI font at a given size (px). Good enough to decide "does it fit". */
export function textWidth(s: string, px = 12, mono = false): number {
  if (mono) return s.length * px * 0.6
  let w = 0
  for (const ch of s) w += /[iljtf.,:;'| ]/.test(ch) ? 0.3 : /[mwMW@%]/.test(ch) ? 0.88 : /[A-Z0-9]/.test(ch) ? 0.64 : 0.54
  return w * px
}
