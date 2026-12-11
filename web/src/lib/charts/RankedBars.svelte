<script lang="ts" module>
  export interface RankedRow {
    id: string
    label: string
    /** Small text under the label. */
    sub?: string
    value: number
    color: string
    /** Shown before the label, e.g. a category name the colour stands for. */
    tag?: string
  }
</script>

<script lang="ts">
  /**
   * One bar per row on a shared baseline, largest first. For comparing magnitudes exactly;
   * the name, the bar and the figure sit on one line each, so nothing depends on hovering.
   */
  let { rows, format, onselect, mono = false }: { rows: RankedRow[]; format: (v: number) => string; onselect?: (id: string) => void; mono?: boolean } = $props()
  const max = $derived(Math.max(1, ...rows.map((r) => r.value)))
</script>

{#snippet body(r: RankedRow)}
  <span class="name">
    <span class="swatch" style:background={r.color} title={r.tag}></span>
    <span class="truncate" title={r.label}>{r.label}</span>
  </span>
  <span class="track"><span class="bar" style:width="{Math.max(0.6, (r.value / max) * 100)}%" style:background={r.color}></span></span>
  <span class="val num">{format(r.value)}</span>
  {#if r.sub}<span class="sub truncate">{r.sub}</span>{/if}
{/snippet}

<ol class="rb" class:mono>
  {#each rows as r (r.id)}
    <li>
      {#if onselect}
        <button type="button" class="rrow" onclick={() => onselect(r.id)}>{@render body(r)}</button>
      {:else}
        <div class="rrow">{@render body(r)}</div>
      {/if}
    </li>
  {/each}
</ol>

<style>
  .rb {
    display: flex;
    flex-direction: column;
  }
  .rrow {
    display: grid;
    grid-template-columns: minmax(0, 1.25fr) minmax(60px, 1fr) 4.75rem;
    align-items: center;
    column-gap: 0.875rem;
    width: 100%;
    padding: 0.42rem 0;
    border: 0;
    background: none;
    text-align: left;
    font-size: var(--fs-md);
    border-radius: 4px;
  }
  button.rrow:hover .name,
  button.rrow:hover .val {
    color: var(--ember-200);
  }
  button.rrow:hover .bar {
    filter: brightness(1.15);
  }
  .name {
    display: flex;
    align-items: center;
    gap: 0.5rem;
    min-width: 0;
    color: var(--text);
  }
  .mono .name .truncate {
    font-family: var(--font-mono);
    font-size: var(--fs-sm);
  }
  .swatch {
    width: 8px;
    height: 8px;
    border-radius: 2px;
    flex: none;
  }
  .track {
    display: block;
    height: 10px;
  }
  .bar {
    display: block;
    height: 100%;
    border-radius: 0 4px 4px 0;
    transition: width 0.4s var(--ease);
  }
  .val {
    text-align: right;
    font-weight: 600;
    white-space: nowrap;
  }
  .sub {
    grid-column: 1 / -1;
    padding-left: 1.05rem;
    color: var(--text-3);
    font-size: var(--fs-sm);
  }
  @media (max-width: 560px) {
    .rrow {
      grid-template-columns: minmax(0, 1fr) 4.5rem;
      row-gap: 0.3rem;
    }
    .track {
      grid-column: 1 / -1;
      grid-row: 2;
      height: 6px;
    }
  }
</style>
