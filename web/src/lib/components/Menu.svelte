<script lang="ts" module>
  import type { IconName } from './Icon.svelte'

  export interface MenuItem {
    label: string
    icon?: IconName
    danger?: boolean
    disabled?: boolean
    onselect: () => void
  }
</script>

<script lang="ts">
  import type { Snippet } from 'svelte'
  import { fly } from 'svelte/transition'
  import Icon from './Icon.svelte'

  let { items, label = 'More actions', align = 'right', trigger }: { items: MenuItem[]; label?: string; align?: 'left' | 'right'; trigger?: Snippet } = $props()
  let open = $state(false)
  let root = $state<HTMLDivElement>()

  function onWindowClick(e: MouseEvent) {
    if (open && root && !root.contains(e.target as Node)) open = false
  }

  function onkeydown(e: KeyboardEvent) {
    if (!open) return
    if (e.key === 'Escape') {
      open = false
      root?.querySelector<HTMLElement>('button')?.focus()
      return
    }
    if (e.key !== 'ArrowDown' && e.key !== 'ArrowUp') return
    e.preventDefault()
    const els = [...(root?.querySelectorAll<HTMLElement>('[role=menuitem]:not(:disabled)') ?? [])]
    const i = els.indexOf(document.activeElement as HTMLElement)
    els[(i + (e.key === 'ArrowDown' ? 1 : -1) + els.length) % els.length]?.focus()
  }
</script>

<svelte:window onclick={onWindowClick} />

<!-- svelte-ignore a11y_no_static_element_interactions -->
<div class="menu" bind:this={root} {onkeydown}>
  <button
    type="button"
    class="btn ghost sm"
    class:icon={!trigger}
    aria-haspopup="menu"
    aria-expanded={open}
    aria-label={trigger ? undefined : label}
    onclick={(e) => {
      e.stopPropagation()
      open = !open
    }}
  >
    {#if trigger}{@render trigger()}{:else}<Icon name="more" />{/if}
  </button>
  {#if open}
    <div class="pop {align}" role="menu" transition:fly={{ y: -4, duration: 110 }}>
      {#each items as it (it.label)}
        <button
          type="button"
          role="menuitem"
          class:danger={it.danger}
          disabled={it.disabled}
          onclick={(e) => {
            e.stopPropagation()
            open = false
            it.onselect()
          }}
        >
          {#if it.icon}<Icon name={it.icon} size={15} />{/if}
          {it.label}
        </button>
      {/each}
    </div>
  {/if}
</div>

<style>
  .menu {
    position: relative;
    display: inline-block;
  }
  .pop {
    position: absolute;
    top: calc(100% + 4px);
    z-index: 40;
    min-width: 12rem;
    padding: 4px;
    border: 1px solid var(--border-strong);
    border-radius: var(--r-md);
    background: var(--surface-2);
    box-shadow: var(--shadow-pop);
  }
  .pop.right {
    right: 0;
  }
  .pop.left {
    left: 0;
  }
  [role='menuitem'] {
    display: flex;
    align-items: center;
    gap: 0.55rem;
    width: 100%;
    padding: 0.45rem 0.6rem;
    border: 0;
    border-radius: 5px;
    background: transparent;
    color: var(--text);
    font-size: var(--fs-md);
    text-align: left;
    white-space: nowrap;
  }
  [role='menuitem']:hover:not(:disabled),
  [role='menuitem']:focus-visible {
    background: var(--surface-4);
    outline: none;
  }
  [role='menuitem'].danger {
    color: var(--critical-ink);
  }
  [role='menuitem']:disabled {
    opacity: 0.45;
  }
</style>
