<script lang="ts">
  /** Recent build durations as a tiny column strip. Failures are red and marked beneath, so not colour alone. */
  import { duration, relative } from '$lib/format'
  import { MARK } from './palette'

  let { items, height = 30, slots = 30 }: { items: { id: string; durationMs: number; ok: boolean; at: string }[]; height?: number; slots?: number } = $props()

  const BAR = 4
  const GAP = 2
  const FOOT = 5
  const shown = $derived(items.slice(-slots))
  const max = $derived(Math.max(1, ...shown.map((i) => i.durationMs)))
  const width = $derived(slots * (BAR + GAP) - GAP)
  const offset = $derived(slots - shown.length)
</script>

<svg {width} {height} viewBox="0 0 {width} {height}" role="group" aria-label="Durations of the last {shown.length} builds">
  {#each shown as it, i (it.id)}
    {@const x = (offset + i) * (BAR + GAP)}
    {@const h = Math.max(2, (it.durationMs / max) * (height - FOOT))}
    <a href="/builds/{it.id}" aria-label="{it.ok ? 'Succeeded' : 'Did not succeed'}, {duration(it.durationMs)}, {relative(it.at)}">
      <title>{it.ok ? '' : 'Failed · '}{duration(it.durationMs)} · {relative(it.at)}</title>
      <rect class="hit" x={x - GAP / 2} y="0" width={BAR + GAP} {height} />
      <path d="M{x} {height - FOOT}v{-(h - 1.5)}a1.5 1.5 0 0 1 1.5 -1.5h{BAR - 3}a1.5 1.5 0 0 1 1.5 1.5v{h - 1.5}z" fill={it.ok ? MARK.done : MARK.failed} />
      {#if !it.ok}<rect x={x} y={height - 3} width={BAR} height="2" rx="1" fill={MARK.failed} />{/if}
    </a>
  {/each}
</svg>

<style>
  svg {
    overflow: visible;
  }
  .hit {
    fill: transparent;
  }
  a:hover path,
  a:focus-visible path {
    filter: brightness(1.25);
  }
  a:focus-visible {
    outline: none;
  }
  a:focus-visible .hit {
    stroke: var(--ember-300);
    stroke-width: 1;
  }
</style>
