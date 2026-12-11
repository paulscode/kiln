<script lang="ts" module>
  export interface LegendItem {
    label: string
    color: string
    /** How the series is drawn: mirror the mark. */
    kind?: 'line' | 'rect' | 'dash' | 'hollow'
    value?: string
  }
  export interface TableView {
    columns: string[]
    rows: (string | number)[][]
    /** Indexes of right-aligned (numeric) columns. */
    numeric?: number[]
  }
</script>

<script lang="ts">
  import type { Snippet } from 'svelte'
  import Icon from '$lib/components/Icon.svelte'

  let {
    title,
    subtitle,
    legend,
    table,
    headline,
    children,
    flush = false,
  }: {
    title: string
    subtitle?: string
    legend?: LegendItem[]
    /** The table-view twin of the chart: every value, readable without hovering. */
    table?: () => TableView
    headline?: Snippet
    children: Snippet
    flush?: boolean
  } = $props()

  let showTable = $state(false)
  const view = $derived(showTable && table ? table() : null)
</script>

<figure class="chart" class:flush>
  <figcaption>
    <div class="grow">
      <h3>{title}</h3>
      {#if subtitle}<p class="card-sub">{subtitle}</p>{/if}
    </div>
    {#if headline}<div class="headline">{@render headline()}</div>{/if}
    {#if table}
      <button type="button" class="btn ghost icon sm" aria-pressed={showTable} onclick={() => (showTable = !showTable)} title={showTable ? 'Show the chart' : 'Show as a table'} aria-label={showTable ? 'Show the chart' : 'Show as a table'}>
        <Icon name={showTable ? 'chart' : 'table'} size={15} />
      </button>
    {/if}
  </figcaption>
  {#if legend?.length}
    <ul class="legend">
      {#each legend as l (l.label)}
        <li>
          <span class="key {l.kind ?? 'rect'}" style:--c={l.color}></span>
          <span>{l.label}</span>
          {#if l.value}<span class="val num">{l.value}</span>{/if}
        </li>
      {/each}
    </ul>
  {/if}
  {#if view}
    <div class="table-wrap tv">
      <table class="table">
        <thead>
          <tr>{#each view.columns as col, i (col)}<th class:r={view.numeric?.includes(i)}>{col}</th>{/each}</tr>
        </thead>
        <tbody>
          {#each view.rows as row, ri (ri)}
            <tr>{#each row as cell, i (i)}<td class:r={view.numeric?.includes(i)} class:num={view.numeric?.includes(i)}>{cell}</td>{/each}</tr>
          {/each}
        </tbody>
      </table>
    </div>
  {:else}
    {@render children()}
  {/if}
</figure>

<style>
  .chart {
    display: flex;
    flex-direction: column;
    gap: 0.6rem;
    padding: 0.9rem 1.125rem 1rem;
    min-width: 0;
  }
  .chart.flush {
    padding: 0;
  }
  figcaption {
    display: flex;
    align-items: flex-start;
    gap: 0.75rem;
  }
  .headline {
    text-align: right;
    flex: none;
  }
  .legend {
    display: flex;
    flex-wrap: wrap;
    gap: 0.3rem 1rem;
    font-size: var(--fs-sm);
    color: var(--text-2);
  }
  .legend li {
    display: inline-flex;
    align-items: center;
    gap: 0.4rem;
  }
  .val {
    color: var(--text);
    font-weight: 600;
  }
  .key {
    flex: none;
    background: var(--c);
  }
  .key.rect {
    width: 10px;
    height: 10px;
    border-radius: 2px;
  }
  .key.line {
    width: 14px;
    height: 2px;
    border-radius: 1px;
  }
  .key.dash {
    width: 14px;
    height: 0;
    background: none;
    border-top: 2px dashed var(--c);
  }
  .key.hollow {
    width: 10px;
    height: 10px;
    border-radius: 2px;
    background: none;
    box-shadow: inset 0 0 0 1.5px var(--c);
  }
  .tv {
    max-height: 260px;
    overflow: auto;
    border: 1px solid var(--border-soft);
    border-radius: var(--r-md);
  }
  .tv :global(th) {
    position: sticky;
    top: 0;
    background: var(--surface-1);
  }
</style>
