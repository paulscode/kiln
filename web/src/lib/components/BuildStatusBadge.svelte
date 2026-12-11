<script lang="ts" module>
  import type { BuildStatus } from '$lib/api/types'
  import type { IconName } from './Icon.svelte'

  export const BUILD_STATUS: Record<BuildStatus, { label: string; icon: IconName; cls: string }> = {
    running: { label: 'Firing', icon: 'flame', cls: 'running' },
    succeeded: { label: 'Succeeded', icon: 'ok', cls: 'good' },
    failed: { label: 'Failed', icon: 'error', cls: 'bad' },
    canceled: { label: 'Canceled', icon: 'ban', cls: 'neutral' },
  }
</script>

<script lang="ts">
  import Icon from './Icon.svelte'

  let { status, compact = false }: { status: BuildStatus; compact?: boolean } = $props()
  const s = $derived(BUILD_STATUS[status])
</script>

<span class="st {s.cls}" class:compact title={compact ? s.label : undefined}>
  <Icon name={s.icon} size={compact ? 16 : 14} />
  {#if compact}<span class="sr-only">{s.label}</span>{:else}{s.label}{/if}
</span>

<style>
  .st {
    display: inline-flex;
    align-items: center;
    gap: 0.35rem;
    height: 1.375rem;
    padding: 0 0.55rem 0 0.4rem;
    border-radius: 999px;
    font-size: var(--fs-xs);
    font-weight: 650;
    white-space: nowrap;
    color: var(--text);
    background: var(--surface-3);
  }
  .compact {
    padding: 0;
    width: 1.375rem;
    justify-content: center;
    background: none !important;
  }
  .st :global(svg) {
    color: var(--text-3);
  }
  .running {
    background: var(--ember-wash);
  }
  .running :global(svg) {
    color: var(--ember-400);
    animation: flick 1.6s ease-in-out infinite;
  }
  .good {
    background: var(--good-wash);
  }
  .good :global(svg) {
    color: var(--good);
  }
  .bad {
    background: var(--critical-wash);
  }
  .bad :global(svg) {
    color: var(--critical-ink);
  }
  @keyframes flick {
    0%,
    100% {
      opacity: 1;
      transform: scale(1);
    }
    50% {
      opacity: 0.7;
      transform: scale(0.9);
    }
  }
</style>
