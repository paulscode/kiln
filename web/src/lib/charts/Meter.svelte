<script lang="ts">
  /**
   * A single ratio against a limit. The fill carries the tone; the track is a faint step of
   * the same hue, so the state reads across the whole bar.
   */
  let {
    value,
    max,
    label,
    tone = 'ember',
    height = 8,
    marks = [],
  }: {
    value: number
    max: number
    /** Accessible description, e.g. "Disk used". */
    label: string
    tone?: 'ember' | 'cool' | 'neutral' | 'warning' | 'critical' | 'good'
    height?: number
    /** Reference points along the bar, in the same unit as `value`. */
    marks?: { at: number; label: string }[]
  } = $props()

  const frac = $derived(max > 0 ? Math.min(1, Math.max(0, value / max)) : 0)
</script>

<div class="meter {tone}" style:height="{height}px" role="meter" aria-label={label} aria-valuemin={0} aria-valuemax={max} aria-valuenow={value}>
  <div class="fill" style:width="{frac * 100}%"></div>
  {#each marks as m (m.label)}
    {#if max > 0 && m.at > 0 && m.at < max}
      <span class="mark" style:left="{(m.at / max) * 100}%" title={m.label}></span>
    {/if}
  {/each}
</div>

<style>
  .meter {
    --c: var(--ember-500);
    position: relative;
    width: 100%;
    border-radius: 999px;
    background: color-mix(in srgb, var(--c) 16%, var(--surface-2));
  }
  .fill {
    height: 100%;
    min-width: 0;
    border-radius: 999px;
    background: var(--c);
    transition: width 0.5s var(--ease);
  }
  .cool {
    --c: var(--cool);
  }
  .neutral {
    --c: var(--chart-muted);
  }
  .warning {
    --c: var(--warning);
  }
  .critical {
    --c: var(--critical);
  }
  .good {
    --c: var(--good);
  }
  .mark {
    position: absolute;
    top: -3px;
    bottom: -3px;
    width: 2px;
    margin-left: -1px;
    border-radius: 1px;
    background: var(--text);
    box-shadow: 0 0 0 2px var(--surface-1);
  }
</style>
