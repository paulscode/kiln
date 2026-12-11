<script lang="ts">
  /** A build's steps as one thin strip: reused from cache, executed, failed, running, still to come. */
  import type { StepCounts } from '$lib/api/types'
  import { MARK } from '$lib/charts/palette'

  let { steps, height = 6, frozen = false }: { steps: StepCounts; height?: number; frozen?: boolean } = $props()

  const parts = $derived.by(() => {
    const executed = Math.max(0, steps.completed - steps.cached - steps.errored)
    const pending = Math.max(0, steps.total - steps.completed - steps.running)
    return [
      { key: 'cached', n: steps.cached, color: MARK.cached },
      { key: 'executed', n: executed, color: MARK.done },
      { key: 'failed', n: steps.errored, color: MARK.failed },
      { key: 'running', n: steps.running, color: MARK.running },
      { key: 'pending', n: pending, color: 'transparent' },
    ].filter((p) => p.n > 0)
  })
  const label = $derived(`${steps.completed} of ${steps.total} steps done: ${steps.cached} from cache, ${Math.max(0, steps.completed - steps.cached - steps.errored)} executed${steps.errored ? `, ${steps.errored} failed` : ''}${steps.running ? `, ${steps.running} running` : ''}`)
</script>

<div class="strip" style:height="{height}px" role="img" aria-label={label} title={label}>
  {#each parts as p (p.key)}
    <span class={p.key} class:frozen style:flex-grow={p.n} style:background={p.color}></span>
  {/each}
</div>

<style>
  .strip {
    display: flex;
    gap: 2px;
    width: 100%;
    border-radius: 999px;
    background: var(--surface-3);
    overflow: hidden;
  }
  span {
    flex-basis: 0;
    min-width: 2px;
    transition: flex-grow 0.5s var(--ease);
  }
  .running {
    background-image: linear-gradient(90deg, transparent, rgb(255 255 255 / 0.45), transparent) !important;
    background-color: var(--ember-400) !important;
    background-size: 200% 100%;
    animation: shimmer 1.6s linear infinite;
  }
  .running.frozen {
    animation: none;
    background-color: var(--cool-light) !important;
    background-image: none !important;
  }
</style>
