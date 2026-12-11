<script lang="ts">
  /** A headline number: label, value (proportional figures), optional context line and trend. */
  import type { Snippet } from 'svelte'

  let {
    label,
    value,
    unit,
    context,
    trend,
    href,
  }: {
    label: string
    value: string
    unit?: string
    /** One line under the value: what it is compared with, or what it is made of. */
    context?: string
    trend?: Snippet
    href?: string
  } = $props()
</script>

<svelte:element this={href ? 'a' : 'div'} class="tile" {href}>
  <div class="lbl">{label}</div>
  <div class="line">
    <div class="val">{value}{#if unit}<span class="unit">{unit}</span>{/if}</div>
    {#if trend}<div class="trend">{@render trend()}</div>{/if}
  </div>
  {#if context}<div class="ctx">{context}</div>{/if}
</svelte:element>

<style>
  .tile {
    display: flex;
    flex-direction: column;
    gap: 0.15rem;
    padding: 0.85rem 1.125rem 0.9rem;
    min-width: 0;
  }
  a.tile {
    transition: background 0.12s;
    border-radius: inherit;
  }
  a.tile:hover {
    background: rgb(255 240 228 / 0.025);
  }
  .lbl {
    font-size: var(--fs-sm);
    color: var(--text-2);
    font-weight: 550;
  }
  .line {
    display: flex;
    align-items: flex-end;
    justify-content: space-between;
    gap: 0.75rem;
  }
  .val {
    font-size: var(--fs-2xl);
    font-weight: 620;
    letter-spacing: -0.02em;
    line-height: 1.15;
    white-space: nowrap;
  }
  .unit {
    margin-left: 0.2em;
    font-size: 0.55em;
    font-weight: 550;
    letter-spacing: 0;
    color: var(--text-2);
  }
  .ctx {
    font-size: var(--fs-sm);
    color: var(--text-3);
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }
  .trend {
    flex: none;
    padding-bottom: 0.2rem;
  }
</style>
