/**
 * Sparks rising from the kiln, drawn on a canvas laid over the illustration.
 * The spawn rate follows the number of build steps executing; speed and brightness follow heat.
 */
interface Spark {
  x: number
  y: number
  vx: number
  vy: number
  age: number
  life: number
  size: number
  seed: number
}

export interface Emitter {
  /** In illustration units (the SVG viewBox). */
  x: number
  y: number
  spread: number
  weight: number
}

export class Embers {
  private ctx: CanvasRenderingContext2D
  private sparks: Spark[] = []
  private raf = 0
  private last = 0
  private carry = 0
  private scale = 1
  /** Sparks per second. */
  rate = 0
  /** 0..1 */
  heat = 0
  frozen = false

  constructor(
    private canvas: HTMLCanvasElement,
    private viewW: number,
    private viewH: number,
    private emitters: Emitter[],
  ) {
    this.ctx = canvas.getContext('2d')!
  }

  resize(cssW: number, cssH: number) {
    const dpr = Math.min(2, window.devicePixelRatio || 1)
    this.canvas.width = Math.round(cssW * dpr)
    this.canvas.height = Math.round(cssH * dpr)
    this.scale = (cssW / this.viewW) * dpr
    void this.viewH
    if (!this.raf) this.draw()
  }

  start() {
    if (this.raf) return
    this.last = performance.now()
    const loop = (t: number) => {
      const dt = Math.min(0.05, (t - this.last) / 1000)
      this.last = t
      if (!this.frozen) this.step(dt)
      this.draw()
      this.raf = this.sparks.length || this.rate > 0 ? requestAnimationFrame(loop) : 0
    }
    this.raf = requestAnimationFrame(loop)
  }

  stop() {
    cancelAnimationFrame(this.raf)
    this.raf = 0
  }

  /** Call after changing rate/heat/frozen so an idle loop wakes up. */
  poke() {
    if (!this.raf && (this.rate > 0 || this.sparks.length)) this.start()
    else if (!this.raf) this.draw()
  }

  private spawn() {
    const total = this.emitters.reduce((s, e) => s + e.weight, 0)
    let r = Math.random() * total
    let em = this.emitters[0]!
    for (const e of this.emitters) {
      r -= e.weight
      if (r <= 0) {
        em = e
        break
      }
    }
    this.sparks.push({
      x: em.x + (Math.random() - 0.5) * em.spread,
      y: em.y,
      vx: (Math.random() - 0.5) * 14,
      vy: -(22 + Math.random() * 30) * (0.6 + this.heat * 0.9),
      age: 0,
      life: 1.3 + Math.random() * 1.7,
      size: 0.8 + Math.random() * 1.5,
      seed: Math.random() * 6.283,
    })
  }

  private step(dt: number) {
    this.carry += this.rate * dt
    while (this.carry >= 1) {
      this.carry -= 1
      if (this.sparks.length < 90) this.spawn()
    }
    for (const s of this.sparks) {
      s.age += dt
      s.vx += Math.sin(s.age * 3.1 + s.seed) * 26 * dt
      s.vy *= 1 - 0.25 * dt
      s.x += s.vx * dt
      s.y += s.vy * dt
    }
    this.sparks = this.sparks.filter((s) => s.age < s.life && s.y > -10)
  }

  private draw() {
    const { ctx, canvas, scale } = this
    ctx.clearRect(0, 0, canvas.width, canvas.height)
    ctx.globalCompositeOperation = 'lighter'
    for (const s of this.sparks) {
      const p = s.age / s.life
      const alpha = Math.min(1, p * 8) * (1 - p) ** 1.4
      // white-hot → amber → orange → dull red as it cools; pale blue when frozen
      let r: number, g: number, b: number
      if (this.frozen) [r, g, b] = [170, 200, 228]
      else if (p < 0.2) [r, g, b] = [255, 236, 190]
      else if (p < 0.5) [r, g, b] = [255, 179, 71]
      else if (p < 0.8) [r, g, b] = [249, 96, 26]
      else [r, g, b] = [182, 52, 14]
      const size = s.size * scale * (1 - p * 0.4)
      ctx.fillStyle = `rgba(${r},${g},${b},${alpha * 0.28})`
      ctx.beginPath()
      ctx.arc(s.x * scale, s.y * scale, size * 3.2, 0, 6.283)
      ctx.fill()
      ctx.fillStyle = `rgba(${r},${g},${b},${alpha})`
      ctx.beginPath()
      ctx.arc(s.x * scale, s.y * scale, size, 0, 6.283)
      ctx.fill()
    }
    ctx.globalCompositeOperation = 'source-over'
  }
}
