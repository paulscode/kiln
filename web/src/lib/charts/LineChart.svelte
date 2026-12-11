<script lang="ts" module>
  export interface LineSeries {
    id: string
    label: string
    color: string
    values: number[]
    /** Soft wash under the line. Use for the one series the chart is about. */
    area?: boolean
  }
  export interface Threshold {
    value: number
    label: string
  }
</script>

<script lang="ts">
  import { time, timeSec } from '$lib/format'
  import { clamp, niceAxis } from './scale'

  let {
    times,
    series,
    axis: axisOverride,
    format,
    tickFormat,
    thresholds = [],
    height = 150,
    xMode = 'relative',
    ariaLabel,
  }: {
    /** Unix ms, one per value. */
    times: number[]
    series: LineSeries[]
    /** Fixed axis; otherwise a clean one is derived from the data. */
    axis?: { max: number; ticks: number[] }
    format: (v: number) => string
    tickFormat?: (v: number) => string
    /** Limits drawn as labelled dashed rules. */
    thresholds?: Threshold[]
    /** Total height including the x-axis band. */
    height?: number
    xMode?: 'relative' | 'clock'
    ariaLabel: string
  } = $props()

  const uid = $props.id()
  const M = { top: 10, right: 12, bottom: 22, left: 42 }
  let w = $state(0)
  let hover = $state<number | null>(null)
  let wrap = $state<HTMLDivElement>()

  const n = $derived(times.length)
  const plotW = $derived(Math.max(10, w - M.left - M.right))
  const plotH = $derived(height - M.top - M.bottom)
  const axis = $derived.by(() => {
    if (axisOverride) return axisOverride
    let max = 0
    for (const s of series) for (const v of s.values) if (v > max) max = v
    for (const t of thresholds) if (t.value > max) max = t.value
    return niceAxis(max || 1)
  })
  const fmtTick = $derived(tickFormat ?? format)

  const x = (i: number) => M.left + (n <= 1 ? plotW : (i / (n - 1)) * plotW)
  const y = (v: number) => M.top + plotH - (clamp(v, 0, axis.max) / axis.max) * plotH
  const r1 = (v: number) => Math.round(v * 10) / 10

  function line(values: number[]): string {
    let d = ''
    for (let i = 0; i < values.length; i++) d += `${i ? 'L' : 'M'}${r1(x(i))} ${r1(y(values[i]!))}`
    return d
  }
  const area = (values: number[]) => (values.length ? `${line(values)}L${r1(x(values.length - 1))} ${M.top + plotH}L${r1(x(0))} ${M.top + plotH}Z` : '')

  const xTicks = $derived.by(() => {
    if (n < 2) return []
    const first = times[0]!
    const last = times[n - 1]!
    const span = last - first
    return [0, 0.5, 1].map((f) => {
      const t = first + span * f
      let label: string
      if (xMode === 'clock') label = time(t)
      else if (f === 1) label = 'now'
      else {
        const s = Math.round((last - t) / 1000)
        label = s >= 120 ? `−${Math.round((s / 60) * 10) / 10} min` : `−${s} s`
      }
      return { x: M.left + plotW * f, label, anchor: f === 0 ? 'start' : f === 1 ? 'end' : 'middle' }
    })
  })

  function onpointer(e: PointerEvent) {
    if (!wrap || n < 1) return
    const px = e.clientX - wrap.getBoundingClientRect().left
    hover = clamp(Math.round(((px - M.left) / plotW) * (n - 1)), 0, n - 1)
  }

  function onkeydown(e: KeyboardEvent) {
    if (n < 1) return
    const cur = hover ?? n - 1
    if (e.key === 'ArrowLeft') hover = clamp(cur - 1, 0, n - 1)
    else if (e.key === 'ArrowRight') hover = clamp(cur + 1, 0, n - 1)
    else if (e.key === 'Home') hover = 0
    else if (e.key === 'End') hover = n - 1
    else if (e.key === 'Escape') hover = null
    else return
    e.preventDefault()
  }

  const hx = $derived(hover === null ? 0 : x(hover))
  const flip = $derived(hx > M.left + plotW * 0.6)
</script>

<!-- The plot is a focusable reading aid: arrow keys move the crosshair. -->
<!-- svelte-ignore a11y_no_noninteractive_tabindex, a11y_no_noninteractive_element_interactions -->
<div
  class="lc"
  bind:this={wrap}
  bind:clientWidth={w}
  style:height="{height}px"
  role="group"
  aria-label="{ariaLabel}. Use the arrow keys to read values."
  tabindex="0"
  onpointermove={onpointer}
  onpointerleave={() => (hover = null)}
  onblur={() => (hover = null)}
  {onkeydown}
>
  {#if w > 0}
    <svg width={w} {height} role="img" aria-label={ariaLabel}>
      <defs>
        {#each series as s (s.id)}
          {#if s.area}
            <linearGradient id="{uid}-{s.id}" x1="0" y1="0" x2="0" y2="1">
              <stop offset="0" stop-color={s.color} stop-opacity="0.22" />
              <stop offset="1" stop-color={s.color} stop-opacity="0.02" />
            </linearGradient>
          {/if}
        {/each}
      </defs>
      {#each axis.ticks as t (t)}
        <line class={t === 0 ? 'base' : 'grid'} x1={M.left} x2={M.left + plotW} y1={r1(y(t)) + 0.5} y2={r1(y(t)) + 0.5} />
        <text class="tick" x={M.left - 8} y={y(t)} dy="0.32em" text-anchor="end">{fmtTick(t)}</text>
      {/each}
      {#each xTicks as t (t.x)}
        <text class="tick" x={t.x} y={height - 5} text-anchor={t.anchor}>{t.label}</text>
      {/each}
      {#each series as s (s.id)}
        {#if s.area}<path d={area(s.values)} fill="url(#{uid}-{s.id})" />{/if}
      {/each}
      {#each [...series].reverse() as s (s.id)}
        <path d={line(s.values)} fill="none" stroke={s.color} stroke-width="2" stroke-linejoin="round" stroke-linecap="round" />
      {/each}
      {#each thresholds as t (t.label)}
        {#if t.value <= axis.max}
          <line class="limit" x1={M.left} x2={M.left + plotW} y1={r1(y(t.value))} y2={r1(y(t.value))}><title>{t.label}</title></line>
        {/if}
      {/each}
      {#if hover !== null}
        <line class="cross" x1={r1(hx) + 0.5} x2={r1(hx) + 0.5} y1={M.top} y2={M.top + plotH} />
        {#each series as s (s.id)}
          {#if s.values[hover] !== undefined}<circle class="dot" cx={hx} cy={y(s.values[hover]!)} r="4" fill={s.color} />{/if}
        {/each}
      {:else if n > 0 && series[0]}
        <circle class="dot" cx={x(n - 1)} cy={y(series[0].values[n - 1] ?? 0)} r="4" fill={series[0].color} />
      {/if}
    </svg>
    {#if hover !== null}
      <div class="tip" class:flip style:left="{hx}px" style:top="{M.top}px" role="status">
        <div class="when num">{xMode === 'clock' ? time(times[hover]!) : timeSec(times[hover]!)}</div>
        {#each series as s (s.id)}
          <div class="trow">
            <span class="k" style:background={s.color}></span>
            <strong class="num">{format(s.values[hover] ?? 0)}</strong>
            <span class="lbl">{s.label}</span>
          </div>
        {/each}
        {#each thresholds as t (t.label)}
          <div class="trow">
            <span class="k dash"></span>
            <strong class="num">{format(t.value)}</strong>
            <span class="lbl">{t.label}</span>
          </div>
        {/each}
      </div>
    {/if}
  {/if}
</div>

<style>
  .lc {
    position: relative;
    width: 100%;
    touch-action: pan-y;
    outline-offset: 4px;
    cursor: crosshair;
  }
  svg {
    position: absolute;
    inset: 0;
    overflow: visible;
  }
  .grid {
    stroke: var(--chart-grid);
    stroke-width: 1;
  }
  .base {
    stroke: var(--chart-axis);
    stroke-width: 1;
  }
  .tick {
    fill: var(--text-3);
    font-size: 10.5px;
    font-variant-numeric: tabular-nums;
  }
  .limit {
    stroke: var(--text-2);
    stroke-width: 1;
    stroke-dasharray: 5 4;
  }
  .cross {
    stroke: var(--text-3);
    stroke-width: 1;
  }
  .dot {
    stroke: var(--surface-1);
    stroke-width: 2;
  }
  .tip {
    position: absolute;
    z-index: 5;
    transform: translateX(12px);
    min-width: 8.5rem;
    padding: 0.45rem 0.6rem;
    border: 1px solid var(--border-strong);
    border-radius: var(--r-md);
    background: var(--surface-3);
    box-shadow: var(--shadow-pop);
    font-size: var(--fs-sm);
    pointer-events: none;
    white-space: nowrap;
  }
  .tip.flip {
    transform: translateX(calc(-100% - 12px));
  }
  .when {
    color: var(--text-3);
    margin-bottom: 0.2rem;
  }
  .trow {
    display: flex;
    align-items: center;
    gap: 0.45rem;
    line-height: 1.6;
  }
  .k {
    width: 12px;
    height: 2px;
    border-radius: 1px;
    flex: none;
  }
  .k.dash {
    height: 0;
    border-top: 2px dashed var(--text-2);
    border-radius: 0;
  }
  .lbl {
    color: var(--text-2);
  }
</style>
