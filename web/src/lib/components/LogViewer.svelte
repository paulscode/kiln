<script lang="ts">
  /**
   * Build output: follows live output, renders ANSI colour, searches, wraps, copies and
   * downloads. Only the lines on screen are in the DOM, so very long logs stay responsive.
   */
  import { tick } from 'svelte'
  import { markRanges, parseAnsi, stripAnsi } from '$lib/ansi'
  import { bytes, num } from '$lib/format'
  import type { LogLine, LogStore } from '$lib/logs.svelte'
  import { copyText, download, toasts } from '$lib/toasts.svelte'
  import Icon from './Icon.svelte'

  let {
    store,
    stepNames,
    selected = $bindable(null),
    live = false,
    filename,
    truncated = false,
    startAt = 'top',
    emptyText = 'No output.',
  }: {
    store: LogStore
    /** Step names by step index. */
    /** Display number and name of each step, by step ID. */
    stepNames: Map<string, { n: number; name: string }>
    /** Step index to show, or null for every step interleaved. */
    selected?: string | null
    /** New output may still arrive: follow it. */
    live?: boolean
    filename: string
    truncated?: boolean
    startAt?: 'top' | 'bottom'
    emptyText?: string
  } = $props()

  const LH = 19
  const OVERSCAN = 24

  let viewport = $state<HTMLDivElement>()
  let probe = $state<HTMLSpanElement>()
  let scrollTop = $state(0)
  let height = $state(0)
  let width = $state(0)
  let charW = $state(7.6)
  let wrap = $state(false)
  let follow = $state(false)
  let query = $state('')
  let hitPos = $state(0)
  let searching = $state(false)
  let searchInput = $state<HTMLInputElement>()

  const showStep = $derived(selected === null)
  const gutter = $derived(showStep ? 104 : 62)
  const cols = $derived(Math.max(20, Math.floor((width - gutter - 22) / charW)))

  /** Indexes into store.lines that are shown, or null for "all of them". */
  const view = $derived.by(() => {
    void store.version
    if (selected === null) return null
    const out: number[] = []
    const L = store.lines
    for (let i = 0; i < L.length; i++) if (L[i]!.step === selected) out.push(i)
    return out
  })
  const count = $derived.by(() => {
    void store.version
    return view ? view.length : store.lines.length
  })
  const lineAt = (i: number): LogLine => store.lines[view ? view[i]! : i]!

  /** Row offset of every line when wrapping; null when each line is exactly one row. */
  const offsets = $derived.by(() => {
    if (!wrap) return null
    const o = new Uint32Array(count + 1)
    for (let i = 0; i < count; i++) o[i + 1] = o[i]! + Math.max(1, Math.ceil(lineAt(i).len / cols))
    return o
  })
  const totalRows = $derived(offsets ? offsets[count]! : count)
  const rowOf = (i: number) => (offsets ? offsets[i]! : i)

  function lineAtRow(row: number): number {
    if (!offsets) return Math.min(count, Math.max(0, row))
    let lo = 0
    let hi = count
    while (lo < hi) {
      const mid = (lo + hi) >> 1
      if (offsets[mid + 1]! <= row) lo = mid + 1
      else hi = mid
    }
    return lo
  }

  const first = $derived(Math.max(0, lineAtRow(Math.floor(scrollTop / LH)) - OVERSCAN))
  const last = $derived(Math.min(count, lineAtRow(Math.ceil((scrollTop + height) / LH)) + OVERSCAN))
  const windowed = $derived.by(() => {
    void store.version
    const out: { i: number; line: LogLine; rows: number }[] = []
    for (let i = first; i < last; i++) {
      const line = lineAt(i)
      if (line) out.push({ i, line, rows: offsets ? offsets[i + 1]! - offsets[i]! : 1 })
    }
    return out
  })

  // ── search ──
  const needle = $derived(query.trim().toLowerCase())
  const hits = $derived.by(() => {
    void store.version
    if (needle.length < 2) return []
    const out: number[] = []
    for (let i = 0; i < count && out.length < 5000; i++) if (stripAnsi(lineAt(i).text).toLowerCase().includes(needle)) out.push(i)
    return out
  })
  $effect(() => {
    void needle
    hitPos = 0
  })
  const currentHit = $derived(hits.length ? hits[Math.min(hitPos, hits.length - 1)] : undefined)

  function render(line: LogLine) {
    const spans = parseAnsi(line.text)
    if (needle.length < 2) return spans
    const plain = stripAnsi(line.text).toLowerCase()
    const ranges: [number, number][] = []
    let at = plain.indexOf(needle)
    while (at >= 0 && ranges.length < 50) {
      ranges.push([at, at + needle.length])
      at = plain.indexOf(needle, at + needle.length)
    }
    return markRanges(spans, ranges)
  }

  function scrollToLine(i: number) {
    if (!viewport) return
    follow = false
    viewport.scrollTop = Math.max(0, rowOf(i) * LH - height / 3)
  }

  function step(dir: 1 | -1) {
    if (!hits.length) return
    hitPos = (Math.min(hitPos, hits.length - 1) + dir + hits.length) % hits.length
    scrollToLine(hits[hitPos]!)
  }

  $effect(() => {
    // Jump to the first match when the query changes.
    if (needle.length >= 2 && hits.length && hitPos === 0) scrollToLine(hits[0]!)
  })

  // ── follow ──
  function toBottom() {
    if (viewport) viewport.scrollTop = viewport.scrollHeight
  }
  $effect(() => {
    void store.version
    void count
    if (follow) void tick().then(toBottom)
  })
  let placed = false
  $effect(() => {
    // First paint: live logs start at the end; finished ones where the caller asks.
    if (placed || !viewport || !count) return
    placed = true
    if (live || startAt === 'bottom') {
      follow = live
      void tick().then(toBottom)
    }
  })
  $effect(() => {
    // A different step: start from the top of it (or keep following).
    void selected
    if (!viewport) return
    if (follow) void tick().then(toBottom)
    else viewport.scrollTop = 0
  })

  function onscroll() {
    if (!viewport) return
    scrollTop = viewport.scrollTop
    const atBottom = viewport.scrollHeight - viewport.scrollTop - viewport.clientHeight < 28
    if (live) follow = atBottom
  }

  $effect(() => {
    if (probe) charW = probe.getBoundingClientRect().width / 100 || 7.6
  })

  // ── copy / download ──
  function plainText(): string {
    const out: string[] = []
    for (let i = 0; i < count; i++) out.push(stripAnsi(lineAt(i).text))
    return out.join('\n') + '\n'
  }
  async function copy() {
    if (await copyText(plainText())) toasts.success('Output copied', `${num(count)} lines`)
    else toasts.error('Could not copy the output')
  }

  function stamp(ms: number): string {
    const s = ms / 1000
    return s < 60 ? `${s.toFixed(1)}s` : `${Math.floor(s / 60)}:${(s % 60).toFixed(1).padStart(4, '0')}`
  }

  function onkeydown(e: KeyboardEvent) {
    if ((e.metaKey || e.ctrlKey) && e.key.toLowerCase() === 'f') {
      e.preventDefault()
      searching = true
      void tick().then(() => searchInput?.select())
    }
  }

  const innerWidth = $derived(wrap ? undefined : Math.max(width, gutter + Math.min(store.maxLen, 4000) * charW + 28))
</script>

<!-- svelte-ignore a11y_no_static_element_interactions -->
<div class="lv" {onkeydown}>
  <div class="bar">
    <div class="scope truncate">
      {#if selected !== null}
        <button class="chip" onclick={() => (selected = null)} title="Show the output of every step">
          <span class="truncate mono">{stepNames.get(selected)?.name ?? 'one step'}</span>
          <Icon name="x" size={12} />
        </button>
      {:else}
        <span class="all">Output of all steps</span>
      {/if}
    </div>
    <div class="tools">
      {#if searching}
        <div class="find">
          <Icon name="search" size={13} />
          <input
            bind:this={searchInput}
            bind:value={query}
            placeholder="Find in output"
            aria-label="Find in output"
            spellcheck="false"
            onkeydown={(e) => {
              if (e.key === 'Enter') step(e.shiftKey ? -1 : 1)
              if (e.key === 'Escape') {
                searching = false
                query = ''
              }
            }}
          />
          <span class="n num">{needle.length >= 2 ? (hits.length ? `${Math.min(hitPos, hits.length - 1) + 1}/${hits.length}${hits.length >= 5000 ? '+' : ''}` : '0') : ''}</span>
          <button class="btn ghost icon sm" onclick={() => step(-1)} disabled={!hits.length} aria-label="Previous match"><Icon name="chevron-up" size={14} /></button>
          <button class="btn ghost icon sm" onclick={() => step(1)} disabled={!hits.length} aria-label="Next match"><Icon name="chevron-down" size={14} /></button>
        </div>
      {/if}
      <button class="btn ghost icon sm" class:on={searching} onclick={() => ((searching = !searching), searching ? void tick().then(() => searchInput?.focus()) : (query = ''))} aria-label="Find in output" title="Find (Ctrl+F)" aria-pressed={searching}><Icon name="search" size={15} /></button>
      <button class="btn ghost icon sm" class:on={wrap} onclick={() => (wrap = !wrap)} aria-label="Wrap long lines" title="Wrap long lines" aria-pressed={wrap}><Icon name="wrap" size={15} /></button>
      {#if live}
        <button class="btn ghost icon sm" class:on={follow} onclick={() => ((follow = !follow), follow && toBottom())} aria-label="Follow new output" title="Follow new output" aria-pressed={follow}><Icon name="arrow-down" size={15} /></button>
      {/if}
      <button class="btn ghost icon sm" onclick={copy} disabled={!count} aria-label="Copy the output" title="Copy the output"><Icon name="copy" size={15} /></button>
      <button class="btn ghost icon sm" onclick={() => download(filename, plainText())} disabled={!count} aria-label="Download the output" title="Download as a .log file"><Icon name="download" size={15} /></button>
    </div>
  </div>

  <!-- svelte-ignore a11y_no_noninteractive_tabindex -->
  <div class="view" class:wrap bind:this={viewport} bind:clientHeight={height} bind:clientWidth={width} {onscroll} tabindex="0" role="log" aria-label="Build output" aria-live="off">
    <span class="probe" bind:this={probe} aria-hidden="true">{'M'.repeat(100)}</span>
    {#if count}
      <div class="sizer" style:height="{totalRows * LH}px" style:width={innerWidth ? `${innerWidth}px` : undefined}>
        <div class="slice" style:transform="translateY({rowOf(first) * LH}px)">
          {#each windowed as w (w.i)}
            <div class="ln" class:err={w.line.stream === 2} class:cur={w.i === currentHit} style:height="{w.rows * LH}px">
              <span class="g" style:width="{gutter}px">
                {#if showStep}<button class="sn" onclick={() => (selected = w.line.step)} title={stepNames.get(w.line.step)?.name} tabindex="-1">#{stepNames.get(w.line.step)?.n ?? '?'}</button>{/if}
                <span class="t">{stamp(w.line.t)}</span>
              </span>
              <span class="tx">{#each render(w.line) as s, si (si)}<span class:b={s.bold} class:d={s.dim} class:i={s.italic} class:u={s.underline} class:hit={'hit' in s && s.hit} style:color={s.fg} style:background-color={s.bg}>{s.text}</span>{/each}</span>
            </div>
          {/each}
        </div>
      </div>
    {:else}
      <div class="none">{emptyText}</div>
    {/if}
  </div>

  {#if live && !follow && count}
    <button class="jump" onclick={() => ((follow = true), toBottom())}><Icon name="arrow-down" size={13} /> Latest output</button>
  {/if}

  <div class="foot">
    <span class="num">{num(count)} line{count === 1 ? '' : 's'}</span>
    {#if selected === null}<span class="num">· {bytes(store.bytes)}</span>{/if}
    {#if truncated}<span class="warn"><Icon name="alert" size={12} /> Output was cut at the per-build size limit</span>{/if}
    {#if live}<span class="livetag"><span class="pulse"></span> live</span>{/if}
  </div>
</div>

<style>
  .lv {
    position: relative;
    display: flex;
    flex-direction: column;
    min-height: 0;
    height: 100%;
    background: #0c0908;
    border-radius: inherit;
  }
  .bar {
    display: flex;
    align-items: center;
    justify-content: space-between;
    gap: 0.5rem;
    padding: 0.4rem 0.5rem 0.4rem 0.9rem;
    border-bottom: 1px solid var(--border-soft);
    background: var(--surface-1);
    border-radius: var(--r-lg) var(--r-lg) 0 0;
    min-height: 2.75rem;
  }
  .scope {
    display: flex;
    min-width: 0;
  }
  .all {
    font-weight: 600;
    font-size: var(--fs-md);
  }
  .chip {
    display: inline-flex;
    align-items: center;
    gap: 0.4rem;
    max-width: 100%;
    height: 1.625rem;
    padding: 0 0.45rem 0 0.6rem;
    border: 1px solid var(--ember-700);
    border-radius: 999px;
    background: var(--ember-wash);
    color: var(--text);
    font-size: var(--fs-sm);
  }
  .chip:hover {
    border-color: var(--ember-500);
  }
  .tools {
    display: flex;
    align-items: center;
    gap: 2px;
    flex: none;
  }
  .tools .on {
    color: var(--ember-300);
    background: var(--ember-wash);
  }
  .find {
    display: flex;
    align-items: center;
    gap: 0.3rem;
    height: 1.75rem;
    padding: 0 0.2rem 0 0.5rem;
    margin-right: 0.25rem;
    border: 1px solid var(--border-strong);
    border-radius: var(--r-sm);
    background: var(--bg);
    color: var(--text-3);
  }
  .find input {
    width: 9.5rem;
    border: 0;
    outline: none;
    background: none;
    font-size: var(--fs-sm);
    color: var(--text);
  }
  .find .n {
    min-width: 2.2rem;
    text-align: right;
    font-size: var(--fs-xs);
  }
  .view {
    position: relative;
    flex: 1;
    min-height: 0;
    overflow: auto;
    font-family: var(--font-mono);
    font-size: 12px;
    line-height: 19px;
    font-feature-settings: 'calt' 0;
    color: #d9cfc7;
    outline-offset: -2px;
    overscroll-behavior: contain;
  }
  .probe {
    position: absolute;
    visibility: hidden;
    white-space: pre;
    pointer-events: none;
  }
  .sizer {
    position: relative;
    min-width: 100%;
  }
  .slice {
    position: absolute;
    left: 0;
    right: 0;
    top: 0;
    will-change: transform;
  }
  .ln {
    display: flex;
    white-space: pre;
  }
  .wrap .ln {
    white-space: pre-wrap;
    word-break: break-all;
    overflow: hidden;
  }
  .ln:hover {
    background: rgb(255 240 228 / 0.035);
  }
  .ln.cur {
    background: rgb(255 179 71 / 0.11);
  }
  .g {
    flex: none;
    display: flex;
    justify-content: flex-end;
    gap: 0.5rem;
    padding-right: 0.75rem;
    color: #5f534c;
    user-select: none;
    text-align: right;
    position: sticky;
    left: 0;
    background: #0c0908;
  }
  .ln:hover .g {
    color: var(--text-3);
  }
  .sn {
    border: 0;
    padding: 0;
    background: none;
    color: var(--cool);
    font: inherit;
  }
  .sn:hover {
    color: var(--ember-300);
    text-decoration: underline;
  }
  .tx {
    flex: 1;
    min-width: 0;
    padding-right: 0.75rem;
  }
  .b {
    font-weight: 700;
    color: #f5ede6;
  }
  .d {
    opacity: 0.62;
  }
  .i {
    font-style: italic;
  }
  .u {
    text-decoration: underline;
  }
  .hit {
    background: var(--ember-300) !important;
    color: #1a0d06 !important;
    border-radius: 2px;
  }
  .none {
    display: grid;
    place-items: center;
    height: 100%;
    min-height: 8rem;
    padding: 1.5rem;
    color: var(--text-3);
    font-family: var(--font-ui);
    font-size: var(--fs-md);
    text-align: center;
  }
  .jump {
    position: absolute;
    right: 1.25rem;
    bottom: 2.6rem;
    display: inline-flex;
    align-items: center;
    gap: 0.35rem;
    height: 1.75rem;
    padding: 0 0.7rem;
    border: 1px solid var(--ember-600);
    border-radius: 999px;
    background: var(--ember-500);
    color: var(--text-on-ember);
    font-size: var(--fs-sm);
    font-weight: 650;
    box-shadow: var(--shadow-pop);
  }
  .foot {
    display: flex;
    align-items: center;
    gap: 0.5rem;
    padding: 0.3rem 0.9rem;
    border-top: 1px solid var(--border-soft);
    background: var(--surface-1);
    border-radius: 0 0 var(--r-lg) var(--r-lg);
    font-size: var(--fs-xs);
    color: var(--text-3);
    min-height: 1.75rem;
  }
  .warn {
    display: inline-flex;
    align-items: center;
    gap: 0.3rem;
    color: var(--warning);
  }
  .livetag {
    margin-left: auto;
    display: inline-flex;
    align-items: center;
    gap: 0.35rem;
    color: var(--ember-300);
    font-weight: 600;
  }
  .pulse {
    width: 6px;
    height: 6px;
    border-radius: 50%;
    background: var(--ember-400);
    animation: pulse-dot 1.4s ease-in-out infinite;
  }
  @media (max-width: 720px) {
    .find input {
      width: 6rem;
    }
  }
</style>
