<script lang="ts" module>
  export interface Part {
    id: string
    label: string
    value: number
    color: string
    /** Label ink inside the fill. */
    ink?: string
    /** Drawn as an outline instead of a fill (e.g. free space). */
    hollow?: boolean
  }
</script>

<script lang="ts">
  import { pct } from '$lib/format'
  import { textWidth } from './scale'

  let {
    parts,
    total,
    format,
    tall = false,
    ariaLabel,
    printed = $bindable([]),
  }: {
    parts: Part[]
    /** The whole. Defaults to the sum of the parts. */
    total?: number
    format: (v: number) => string
    /** 28px blocks with the value printed where it fits; otherwise an 8px strip with no text. */
    tall?: boolean
    ariaLabel: string
    /** Ids of the parts whose value is printed on the bar (so a legend need not repeat it). */
    printed?: string[]
  } = $props()

  let w = $state(0)
  let active = $state<string | null>(null)
  const GAP = 2

  const whole = $derived(total ?? parts.reduce((s, p) => s + p.value, 0))
  const shown = $derived(parts.filter((p) => p.value > 0))
  const layout = $derived.by(() => {
    const avail = Math.max(0, w - GAP * Math.max(0, shown.length - 1))
    let left = 0
    return shown.map((p) => {
      const width = whole > 0 ? (p.value / whole) * avail : 0
      const text = format(p.value)
      const fits = tall && width >= textWidth(text, 12) + 16
      const out = { ...p, left, width, text, fits, share: whole > 0 ? p.value / whole : 0 }
      left += width + GAP
      return out
    })
  })

  $effect(() => {
    printed = layout.filter((p) => p.fits).map((p) => p.id)
  })

  const tip = $derived(layout.find((p) => p.id === active))
</script>

<div class="sb" class:tall bind:clientWidth={w} role="group" aria-label={ariaLabel}>
  {#each layout as p (p.id)}
    <!-- svelte-ignore a11y_no_noninteractive_tabindex -->
    <div
      class="part"
      class:hollow={p.hollow}
      class:on={active === p.id}
      style:left="{p.left}px"
      style:width="{Math.max(p.width, 2)}px"
      style:--c={p.color}
      style:color={p.ink ?? '#fff'}
      role="img"
      tabindex="0"
      aria-label="{p.label}: {p.text}, {pct(p.share, p.share < 0.1 ? 1 : 0)}"
      onpointerenter={() => (active = p.id)}
      onpointerleave={() => (active = null)}
      onfocus={() => (active = p.id)}
      onblur={() => (active = null)}
    >
      {#if p.fits}<span class="num">{p.text}</span>{/if}
    </div>
  {/each}
  {#if tip}
    <div class="tip" style:left="{Math.min(Math.max(tip.left + tip.width / 2, 70), Math.max(70, w - 70))}px" role="status">
      <strong class="num">{tip.text}</strong>
      <span class="num">{pct(tip.share, tip.share < 0.1 ? 1 : 0)}</span>
      <div class="lbl">{tip.label}</div>
    </div>
  {/if}
</div>

<style>
  .sb {
    position: relative;
    width: 100%;
    height: 8px;
  }
  .sb.tall {
    height: 28px;
  }
  .part {
    position: absolute;
    top: 0;
    bottom: 0;
    background: var(--c);
    border-radius: 999px;
    display: flex;
    align-items: center;
    overflow: visible;
    transition: filter 0.12s;
    outline-offset: 2px;
  }
  .tall .part {
    border-radius: 4px;
    padding: 0 8px;
    font-size: 12px;
    font-weight: 650;
  }
  .part.hollow {
    background: transparent;
    box-shadow: inset 0 0 0 1px var(--border-strong);
    color: var(--text-2) !important;
  }
  .part.on {
    filter: brightness(1.14);
  }
  .tip {
    position: absolute;
    bottom: calc(100% + 8px);
    transform: translateX(-50%);
    z-index: 5;
    padding: 0.4rem 0.6rem;
    border: 1px solid var(--border-strong);
    border-radius: var(--r-md);
    background: var(--surface-3);
    box-shadow: var(--shadow-pop);
    font-size: var(--fs-sm);
    white-space: nowrap;
    pointer-events: none;
    text-align: center;
  }
  .tip span {
    color: var(--text-2);
    margin-left: 0.35rem;
  }
  .lbl {
    color: var(--text-2);
  }
</style>
