<script lang="ts">
  /**
   * A build's steps as a waterfall: when each started, how long it ran, and how it ended.
   * States differ by shape as well as colour: executed = solid bar, from cache = a diamond
   * (it took no time), running = a moving bar, failed = a bar with a cross, canceled = hollow.
   */
  import type { BuildStep, StepStatus } from '$lib/api/types'
  import { MARK } from '$lib/charts/palette'
  import { bytes, duration, splitStep } from '$lib/format'
  import Icon, { type IconName } from './Icon.svelte'

  let {
    steps,
    startedAt,
    totalMs,
    selected = $bindable(null),
    frozen = false,
  }: {
    steps: BuildStep[]
    /** Build start, ms. */
    startedAt: number
    /** Build length so far, ms: the right edge of the time axis. */
    totalMs: number
    /** Index of the selected step. */
    selected?: number | null
    frozen?: boolean
  } = $props()

  let showInternal = $state(false)

  const ICON: Record<StepStatus, IconName> = { pending: 'ring', running: 'dot', done: 'check', cached: 'skip', error: 'error', canceled: 'ban' }
  const LABEL: Record<StepStatus, string> = { pending: 'Waiting', running: 'Running', done: 'Executed', cached: 'From cache', error: 'Failed', canceled: 'Canceled' }

  const internalCount = $derived(steps.filter((s) => s.internal).length)
  const rows = $derived(steps.filter((s) => showInternal || !s.internal || s.status === 'running' || s.status === 'error'))
  const span = $derived(Math.max(1000, totalMs))

  /** Consecutive steps of the same stage, in build order. */
  const groups = $derived.by(() => {
    const out: { key: string; label: string; steps: BuildStep[] }[] = []
    for (const s of rows) {
      const key = s.internal ? '§internal' : (s.stage ?? '§')
      const last = out[out.length - 1]
      if (last && last.key === key) last.steps.push(s)
      else out.push({ key, label: s.internal ? 'BuildKit' : (s.stage ?? ''), steps: [s] })
    }
    return out
  })
  const staged = $derived(groups.some((g) => g.label && g.key !== '§internal'))

  function pos(s: BuildStep): { left: number; width: number } | null {
    if (!s.startedAt) return null
    const start = Math.max(0, Date.parse(s.startedAt) - startedAt)
    const dur = s.status === 'running' ? Math.max(0, span - start) : (s.durationMs ?? 0)
    return { left: Math.min(100, (start / span) * 100), width: Math.max(0, Math.min(100 - (start / span) * 100, (dur / span) * 100)) }
  }

  function progressText(s: BuildStep): string | null {
    const p = s.progress
    if (!p?.length || s.status !== 'running') return null
    const cur = p.reduce((n, x) => n + x.current, 0)
    const tot = p.reduce((n, x) => n + x.total, 0)
    if (p.length === 1) return `${p[0]!.name} · ${bytes(cur)} of ${bytes(tot)}`
    if (p.every((x) => x.total === 100)) return p.find((x) => !x.done)?.name ?? p[p.length - 1]!.name
    return `${p.filter((x) => x.done).length} of ${p.length} layers · ${bytes(cur)} of ${bytes(tot)}`
  }

  function onkeydown(e: KeyboardEvent) {
    if (e.key !== 'ArrowDown' && e.key !== 'ArrowUp') return
    const els = [...(e.currentTarget as HTMLElement).querySelectorAll<HTMLElement>('button.step')]
    const i = els.indexOf(document.activeElement as HTMLElement)
    if (i < 0) return
    e.preventDefault()
    els[Math.max(0, Math.min(els.length - 1, i + (e.key === 'ArrowDown' ? 1 : -1)))]?.focus()
  }

  const counts = $derived.by(() => {
    const c: Partial<Record<StepStatus, number>> = {}
    for (const s of steps) if (!s.internal) c[s.status] = (c[s.status] ?? 0) + 1
    return c
  })
</script>

<!-- svelte-ignore a11y_no_static_element_interactions -->
<div class="tl" data-timeline {onkeydown}>
  <div class="head">
    <ul class="legend" aria-label="Legend">
      <li><span class="k bar" style:background={MARK.done}></span>Executed{#if counts.done}<span class="n num">{counts.done}</span>{/if}</li>
      <li><span class="k dia" style:background={MARK.cached}></span>From cache{#if counts.cached}<span class="n num">{counts.cached}</span>{/if}</li>
      {#if counts.running}<li><span class="k bar" style:background={MARK.running}></span>Running<span class="n num">{counts.running}</span></li>{/if}
      {#if counts.error}<li><span class="k bar" style:background={MARK.failed}></span>Failed<span class="n num">{counts.error}</span></li>{/if}
      {#if counts.canceled}<li><span class="k hollow" style:--c={MARK.canceled}></span>Canceled<span class="n num">{counts.canceled}</span></li>{/if}
    </ul>
    {#if internalCount}
      <label class="int"><input type="checkbox" bind:checked={showInternal} /> Internal steps <span class="faint num">({internalCount})</span></label>
    {/if}
  </div>

  <div class="axis" aria-hidden="true">
    <span class="scale"><span>0</span><span>{duration(span / 2)}</span><span>{duration(span)}</span></span>
  </div>

  {#each groups as g, gi (gi)}
    {#if staged && g.label}
      <div class="stage"><span class="sname">{g.label}</span><span class="faint">{g.key === '§internal' ? '' : 'stage'}</span></div>
    {/if}
    {#each g.steps as s (s.id)}
      {@const p = pos(s)}
      {@const name = splitStep(s.name)}
      {@const sub = progressText(s)}
      <button type="button" class="step {s.status}" class:sel={selected === s.index} class:internal={s.internal} class:frozen aria-pressed={selected === s.index} onclick={() => (selected = selected === s.index ? null : s.index)} title={s.name}>
        <span class="ic" title={LABEL[s.status]}><Icon name={ICON[s.status]} size={14} /><span class="sr-only">{LABEL[s.status]}:</span></span>
        <span class="nm">
          <span class="l1 truncate mono">{#if name.pos && !s.internal}<span class="pos">{name.pos}</span>{/if}{s.internal ? s.name.replace(/^\[internal\]\s*/, '') : name.rest || s.name}</span>
          {#if sub}<span class="l2 truncate">{sub}</span>{/if}
          {#if s.status === 'error' && s.error}<span class="l2 err truncate">{s.error}</span>{/if}
        </span>
        <span class="track">
          {#if p}
            {#if s.status === 'cached'}
              <span class="dia" style:left="{p.left}%"></span>
            {:else}
              <span class="b" style:left="{p.left}%" style:width="max(3px, {p.width}%)"></span>
            {/if}
          {/if}
        </span>
        <span class="du num">{s.status === 'cached' ? 'cached' : s.status === 'pending' ? '' : s.status === 'running' ? duration(Math.max(0, span - (Date.parse(s.startedAt ?? '') - startedAt || 0))) : duration(s.durationMs)}</span>
      </button>
    {/each}
  {/each}
</div>

<style>
  .tl {
    display: flex;
    flex-direction: column;
    min-width: 0;
    --cols: 1.25rem minmax(0, 1fr) minmax(70px, 24%) 3.9rem;
  }
  .head {
    display: flex;
    align-items: center;
    justify-content: space-between;
    gap: 0.75rem;
    padding: 0.65rem 1rem;
    border-bottom: 1px solid var(--border-soft);
    flex-wrap: wrap;
  }
  .legend {
    display: flex;
    flex-wrap: wrap;
    gap: 0.25rem 0.9rem;
    font-size: var(--fs-sm);
    color: var(--text-2);
  }
  .legend li {
    display: inline-flex;
    align-items: center;
    gap: 0.4rem;
  }
  .legend .n {
    color: var(--text);
    font-weight: 600;
  }
  .k.bar {
    width: 14px;
    height: 6px;
    border-radius: 0 3px 3px 0;
  }
  .k.dia,
  .track .dia {
    width: 7px;
    height: 7px;
    transform: rotate(45deg);
    border-radius: 1px;
  }
  .k.hollow {
    width: 14px;
    height: 6px;
    border-radius: 0 3px 3px 0;
    box-shadow: inset 0 0 0 1.5px var(--c);
  }
  .int {
    display: inline-flex;
    align-items: center;
    gap: 0.4rem;
    font-size: var(--fs-sm);
    color: var(--text-2);
    cursor: pointer;
    white-space: nowrap;
  }
  .axis {
    display: grid;
    grid-template-columns: var(--cols);
    column-gap: 0.6rem;
    padding: 0.45rem 1rem 0.2rem;
    border-left: 2px solid transparent;
    font-size: 10.5px;
    color: var(--text-3);
    font-variant-numeric: tabular-nums;
  }
  .axis .scale {
    grid-column: 3;
    display: flex;
    justify-content: space-between;
  }
  .stage {
    display: flex;
    align-items: baseline;
    gap: 0.4rem;
    padding: 0.7rem 1rem 0.25rem;
    font-size: var(--fs-xs);
    letter-spacing: 0.06em;
    text-transform: uppercase;
  }
  .sname {
    font-weight: 700;
    color: var(--text-2);
  }
  .step {
    --c: var(--chart-muted);
    display: grid;
    grid-template-columns: var(--cols);
    align-items: center;
    column-gap: 0.6rem;
    width: 100%;
    min-height: 2rem;
    padding: 0.3rem 1rem;
    border: 0;
    border-left: 2px solid transparent;
    background: none;
    text-align: left;
    font-size: var(--fs-sm);
    color: var(--text);
  }
  .step:hover {
    background: rgb(255 240 228 / 0.03);
  }
  .step.sel {
    background: var(--ember-wash);
    border-left-color: var(--ember-500);
  }
  .step:focus-visible {
    outline-offset: -2px;
  }
  .ic {
    display: grid;
    place-items: center;
    color: var(--c);
  }
  .nm {
    display: flex;
    flex-direction: column;
    min-width: 0;
  }
  .l1 {
    font-size: 11.5px;
  }
  .pos {
    margin-right: 0.5rem;
    color: var(--text-3);
  }
  .l2 {
    font-size: var(--fs-xs);
    color: var(--text-3);
  }
  .l2.err {
    color: var(--critical-ink);
  }
  .track {
    position: relative;
    height: 8px;
    border-radius: 4px;
    background: linear-gradient(var(--chart-grid), var(--chart-grid)) center / 100% 1px no-repeat;
  }
  .b {
    position: absolute;
    top: 0;
    bottom: 0;
    border-radius: 0 4px 4px 0;
    background: var(--c);
  }
  .track .dia {
    position: absolute;
    top: 0.5px;
    margin-left: -3.5px;
    background: var(--c);
  }
  .du {
    text-align: right;
    color: var(--text-2);
    white-space: nowrap;
  }
  .pending {
    --c: #4b3e38;
    color: var(--text-3);
  }
  .pending .l1 {
    color: var(--text-3);
  }
  .done {
    --c: #d7c4b4;
  }
  .done .ic {
    color: var(--text-2);
  }
  .cached {
    --c: #6e8ca8;
  }
  .cached .du {
    color: var(--cool);
  }
  .running {
    --c: #ff8c2b;
  }
  .running .ic :global(svg) {
    animation: pulse-dot 1.2s ease-in-out infinite;
  }
  .running .b {
    background-image: linear-gradient(90deg, transparent, rgb(255 255 255 / 0.5), transparent);
    background-size: 200% 100%;
    animation: shimmer 1.6s linear infinite;
  }
  .running .du {
    color: var(--ember-300);
    font-weight: 600;
  }
  .running.frozen {
    --c: var(--cool-light);
  }
  .running.frozen .b,
  .running.frozen .ic :global(svg) {
    animation: none;
    background-image: none;
  }
  .error {
    --c: #dc3c3d;
  }
  .error .ic {
    color: var(--critical-ink);
  }
  .error .b::after {
    content: '';
    position: absolute;
    right: -11px;
    top: -1px;
    width: 10px;
    height: 10px;
    background:
      linear-gradient(45deg, transparent 43%, var(--critical-ink) 43% 57%, transparent 57%),
      linear-gradient(-45deg, transparent 43%, var(--critical-ink) 43% 57%, transparent 57%);
  }
  .canceled {
    --c: #75685f;
    color: var(--text-3);
  }
  .canceled .b {
    background: none;
    box-shadow: inset 0 0 0 1.5px var(--c);
  }
  .internal .l1 {
    color: var(--text-2);
    font-family: var(--font-ui);
    font-size: var(--fs-sm);
  }
  @media (max-width: 640px) {
    .tl {
      --cols: 1.25rem minmax(0, 1fr) 3.6rem;
    }
    .step {
      row-gap: 0.3rem;
    }
    .track {
      grid-column: 2 / -1;
      grid-row: 2;
    }
    .du {
      grid-column: 3;
      grid-row: 1;
    }
    .axis {
      display: none;
    }
  }
</style>
