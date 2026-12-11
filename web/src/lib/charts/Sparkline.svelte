<script lang="ts">
  /** A trend in the de-emphasis hue with the current value picked out in the accent. No axes: it rides beside a number. */
  import { ACCENT, MUTED } from './palette'

  let { values, width = 96, height = 28, max, label }: { values: number[]; width?: number; height?: number; max?: number; label: string } = $props()

  const P = 4
  const top = $derived(max ?? Math.max(1e-9, ...values))
  const pts = $derived(
    values.map((v, i) => {
      const x = P + (values.length <= 1 ? 0 : (i / (values.length - 1)) * (width - 2 * P))
      const y = height - P - (Math.min(v, top) / top) * (height - 2 * P)
      return [Math.round(x * 10) / 10, Math.round(y * 10) / 10] as const
    }),
  )
  const d = $derived(pts.map(([x, y], i) => `${i ? 'L' : 'M'}${x} ${y}`).join(''))
  const last = $derived(pts[pts.length - 1])
</script>

<svg {width} {height} viewBox="0 0 {width} {height}" role="img" aria-label={label}>
  {#if pts.length > 1}<path {d} fill="none" stroke={MUTED} stroke-width="1.5" stroke-linejoin="round" stroke-linecap="round" />{/if}
  {#if last}<circle cx={last[0]} cy={last[1]} r="3" fill={ACCENT} stroke="var(--surface-1)" stroke-width="1.5" />{/if}
</svg>
