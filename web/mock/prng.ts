/** Small seeded PRNG so mock data is stable between runs. */
export class Rng {
  private s: number

  constructor(seed: number) {
    this.s = seed >>> 0 || 1
  }

  /** 0 <= n < 1 */
  next(): number {
    // mulberry32
    this.s = (this.s + 0x6d2b79f5) >>> 0
    let t = this.s
    t = Math.imul(t ^ (t >>> 15), t | 1)
    t ^= t + Math.imul(t ^ (t >>> 7), t | 61)
    return ((t ^ (t >>> 14)) >>> 0) / 4294967296
  }

  float(min: number, max: number): number {
    return min + this.next() * (max - min)
  }

  int(min: number, max: number): number {
    return Math.floor(this.float(min, max + 1))
  }

  chance(p: number): boolean {
    return this.next() < p
  }

  pick<T>(items: readonly T[]): T {
    return items[Math.floor(this.next() * items.length)]!
  }

  weighted<T>(items: readonly T[], weight: (item: T) => number): T {
    const total = items.reduce((sum, it) => sum + weight(it), 0)
    let r = this.next() * total
    for (const it of items) {
      r -= weight(it)
      if (r <= 0) return it
    }
    return items[items.length - 1]!
  }

  /** Roughly log-normal around `median`. */
  skewed(median: number, spread = 0.5): number {
    const u = Math.max(1e-9, this.next())
    const v = this.next()
    const n = Math.sqrt(-2 * Math.log(u)) * Math.cos(2 * Math.PI * v)
    return median * Math.exp(n * spread)
  }

  string(len: number, alphabet: string): string {
    let out = ''
    for (let i = 0; i < len; i++) out += alphabet[Math.floor(this.next() * alphabet.length)]
    return out
  }

  hex(len: number): string {
    return this.string(len, '0123456789abcdef')
  }

  /** BuildKit-style lowercase base32-ish id. */
  ref(len = 25): string {
    return this.string(len, 'abcdefghijklmnopqrstuvwxyz0123456789')
  }
}

/** Deterministic 32-bit hash of a list of numbers/strings; used to derive per-item seeds. */
export function hash(...parts: (string | number)[]): number {
  let h = 2166136261
  for (const p of parts) {
    const s = String(p)
    for (let i = 0; i < s.length; i++) {
      h ^= s.charCodeAt(i)
      h = Math.imul(h, 16777619)
    }
    h ^= 0x9e3779b9
    h = Math.imul(h, 16777619)
  }
  return h >>> 0
}
