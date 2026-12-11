<script lang="ts">
  import type { Snippet } from 'svelte'
  import Icon, { type IconName } from './Icon.svelte'

  let { icon = 'box', title, children, action, compact = false }: { icon?: IconName; title: string; children?: Snippet; action?: Snippet; compact?: boolean } = $props()
</script>

<div class="empty" class:compact>
  <span class="ic"><Icon name={icon} size={compact ? 18 : 22} /></span>
  <h3>{title}</h3>
  {#if children}<p>{@render children()}</p>{/if}
  {#if action}<div class="act">{@render action()}</div>{/if}
</div>

<style>
  .empty {
    display: flex;
    flex-direction: column;
    align-items: center;
    text-align: center;
    gap: 0.4rem;
    padding: 2.5rem 1.5rem;
  }
  .compact {
    padding: 1.5rem 1rem;
  }
  .ic {
    display: grid;
    place-items: center;
    width: 2.75rem;
    height: 2.75rem;
    border-radius: 50%;
    background: var(--surface-2);
    border: 1px solid var(--border);
    color: var(--text-3);
    margin-bottom: 0.35rem;
  }
  .compact .ic {
    width: 2.25rem;
    height: 2.25rem;
  }
  p {
    color: var(--text-2);
    max-width: 44ch;
    font-size: var(--fs-md);
  }
  .act {
    margin-top: 0.6rem;
  }
</style>
