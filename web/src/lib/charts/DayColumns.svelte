<script lang="ts">
  /**
   * Builds per day as stacked columns: succeeded on the baseline, failed above it, canceled
   * as a hollow cap. Failed vs canceled differ by shape, not just hue (see palette.ts).
   */
  import type { DayStats } from '$lib/api/types'
  import { day, durationCoarse, weekday } from '$lib/format'
  import { MARK } from './palette'
  import { niceAxis } from './scale'

  let { days, height = 150 }: { days: DayStats[]; height?: number } = $props()

  const M = { top: 10, right: 6, bottom: 22, left: 26 }
  const GAP = 2
  let w = $state(0)
  let active = $state<number | null>(null)

  const plotW = $derived(Math.max(10, w - M.left - M.right))
  const plotH = $derived(height - M.top - M.bottom)
  const axis = $derived(niceAxis(Math.max(4, ...days.map((d) => d.builds)), 3))
  const band = $derived(plotW / Math.max(1, days.length))
  const barW = $derived(Math.min(24, Math.max(6, band * 0.5)))
  const h = (v: number) => (v / axis.max) * plotH

  const cols = $derived(
    days.map((d, i) => {
      const cx = M.left + band * (i + 0.5)
      const segs: { key: string; y: number; h: number; color: string; hollow: boolean }[] = []
      let y = M.top + plotH
      for (const [key, v, color, hollow] of [
        ['succeeded', d.succeeded, MARK.done, false],
        ['failed', d.failed, MARK.failed, false],
        ['canceled', d.canceled, MARK.canceled, true],
      ] as const) {
        if (!v) continue
        const full = h(v)
        const hh = Math.max(2, full - (segs.length ? GAP : 0))
        y -= full
        segs.push({ key, y, h: hh, color, hollow })
      }
      return { d, i, cx, segs }
    }),
  )

  const top = (seg: { y: number; h: number }, last: boolean, x: number) => {
    // Rounded data-end on the topmost segment only; square at the baseline.
    const r = last ? Math.min(4, seg.h, barW / 2) : 0
    const x0 = x - barW / 2
    return `M${x0} ${seg.y + seg.h}V${seg.y + r}a${r} ${r} 0 0 1 ${r} ${-r}H${x0 + barW - r}a${r} ${r} 0 0 1 ${r} ${r}V${seg.y + seg.h}Z`
  }

  const tip = $derived(active === null ? null : cols[active])
</script>

<div class="dc" bind:clientWidth={w} style:height="{height}px">
  {#if w > 0}
    <svg width={w} {height} role="img" aria-label="Builds per day for the last {days.length} days">
      {#each axis.ticks as t (t)}
        <line class={t === 0 ? 'base' : 'grid'} x1={M.left} x2={M.left + plotW} y1={Math.round(M.top + plotH - h(t)) + 0.5} y2={Math.round(M.top + plotH - h(t)) + 0.5} />
        <text class="tick" x={M.left - 7} y={M.top + plotH - h(t)} dy="0.32em" text-anchor="end">{t}</text>
      {/each}
      {#each cols as c (c.d.date)}
        <!-- svelte-ignore a11y_no_noninteractive_tabindex -->
        <g
          class="col"
          class:on={active === c.i}
          tabindex="0"
          role="img"
          aria-label="{day(`${c.d.date}T12:00:00`)}: {c.d.builds} builds, {c.d.succeeded} succeeded, {c.d.failed} failed, {c.d.canceled} canceled"
          onpointerenter={() => (active = c.i)}
          onpointerleave={() => (active = null)}
          onfocus={() => (active = c.i)}
          onblur={() => (active = null)}
        >
          <rect class="hit" x={c.cx - band / 2} y={M.top} width={band} height={plotH + M.bottom} />
          {#each c.segs as s, si (s.key)}
            <path d={top(s, si === c.segs.length - 1, c.cx)} fill={s.hollow ? 'none' : s.color} stroke={s.hollow ? s.color : 'none'} stroke-width={s.hollow ? 1.5 : 0} />
          {/each}
          <text class="tick x" class:today={c.i === days.length - 1} x={c.cx} y={height - 5} text-anchor="middle">{c.i === days.length - 1 ? 'Today' : weekday(c.d.date)}</text>
        </g>
      {/each}
    </svg>
    {#if tip}
      <div class="tip" style:left="{Math.min(Math.max(tip.cx, 80), w - 80)}px" role="status">
        <div class="when">{day(`${tip.d.date}T12:00:00`)}</div>
        <div><strong class="num">{tip.d.builds}</strong> <span>build{tip.d.builds === 1 ? '' : 's'}</span></div>
        {#if tip.d.builds}
          <div class="trow"><span class="k" style:background={MARK.done}></span><strong class="num">{tip.d.succeeded}</strong><span>succeeded</span></div>
          <div class="trow"><span class="k" style:background={MARK.failed}></span><strong class="num">{tip.d.failed}</strong><span>failed</span></div>
          <div class="trow"><span class="k hollow" style:--c={MARK.canceled}></span><strong class="num">{tip.d.canceled}</strong><span>canceled</span></div>
          <div class="trow"><span class="k none"></span><strong class="num">{durationCoarse(tip.d.durationMs)}</strong><span>of build time</span></div>
        {/if}
      </div>
    {/if}
  {/if}
</div>

<style>
  .dc {
    position: relative;
    width: 100%;
  }
  svg {
    position: absolute;
    inset: 0;
    overflow: visible;
  }
  .grid {
    stroke: var(--chart-grid);
  }
  .base {
    stroke: var(--chart-axis);
  }
  .tick {
    fill: var(--text-3);
    font-size: 10.5px;
    font-variant-numeric: tabular-nums;
  }
  .tick.today {
    fill: var(--text);
    font-weight: 600;
  }
  .hit {
    fill: transparent;
  }
  .col {
    outline: none;
    cursor: default;
  }
  .col.on .hit {
    fill: rgb(255 240 228 / 0.04);
  }
  .col:focus-visible .hit {
    stroke: var(--ember-300);
    stroke-width: 1.5;
  }
  .col.on path {
    filter: brightness(1.12);
  }
  .tip {
    position: absolute;
    top: 0;
    transform: translate(-50%, -100%);
    z-index: 5;
    min-width: 9rem;
    padding: 0.45rem 0.6rem;
    border: 1px solid var(--border-strong);
    border-radius: var(--r-md);
    background: var(--surface-3);
    box-shadow: var(--shadow-pop);
    font-size: var(--fs-sm);
    pointer-events: none;
    white-space: nowrap;
  }
  .tip span {
    color: var(--text-2);
  }
  .when {
    color: var(--text-3);
  }
  .trow {
    display: flex;
    align-items: center;
    gap: 0.45rem;
    line-height: 1.6;
  }
  .k {
    width: 8px;
    height: 8px;
    border-radius: 2px;
    flex: none;
  }
  .k.hollow {
    background: none;
    box-shadow: inset 0 0 0 1.5px var(--c);
  }
  .k.none {
    visibility: hidden;
  }
</style>
