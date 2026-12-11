<script lang="ts">
  import type { Snippet } from 'svelte'
  import { fade, scale } from 'svelte/transition'
  import Icon from './Icon.svelte'

  let {
    open = $bindable(false),
    title,
    width = 520,
    dismissable = true,
    onclose,
    children,
    footer,
  }: {
    open?: boolean
    title: string
    width?: number
    /** False while something irreversible is in flight. */
    dismissable?: boolean
    onclose?: () => void
    children: Snippet
    footer?: Snippet
  } = $props()

  const uid = $props.id()
  let panel = $state<HTMLDivElement>()
  let returnTo: HTMLElement | null = null

  function close() {
    if (!dismissable) return
    open = false
    onclose?.()
  }

  $effect(() => {
    if (!open) return
    returnTo = document.activeElement as HTMLElement | null
    const prev = document.body.style.overflow
    document.body.style.overflow = 'hidden'
    queueMicrotask(() => {
      const first = panel?.querySelector<HTMLElement>('[data-autofocus], input:not([type=hidden]), select, textarea, button.primary') ?? panel
      first?.focus()
    })
    return () => {
      document.body.style.overflow = prev
      returnTo?.focus?.()
    }
  })

  function onkeydown(e: KeyboardEvent) {
    if (e.key === 'Escape') {
      e.stopPropagation()
      close()
      return
    }
    if (e.key !== 'Tab' || !panel) return
    const items = [...panel.querySelectorAll<HTMLElement>('a[href], button:not(:disabled), input:not(:disabled), select:not(:disabled), textarea:not(:disabled), [tabindex]:not([tabindex="-1"])')].filter((el) => el.offsetParent !== null)
    if (!items.length) return
    const first = items[0]!
    const last = items[items.length - 1]!
    if (e.shiftKey && document.activeElement === first) {
      e.preventDefault()
      last.focus()
    } else if (!e.shiftKey && document.activeElement === last) {
      e.preventDefault()
      first.focus()
    }
  }
</script>

{#if open}
  <!-- svelte-ignore a11y_no_static_element_interactions -->
  <div class="backdrop" transition:fade={{ duration: 120 }} onmousedown={(e) => e.target === e.currentTarget && close()} {onkeydown}>
    <div class="panel" bind:this={panel} role="dialog" aria-modal="true" aria-labelledby="{uid}-title" tabindex="-1" style:max-width="{width}px" transition:scale={{ duration: 160, start: 0.97 }}>
      <header>
        <h2 id="{uid}-title">{title}</h2>
        {#if dismissable}
          <button class="btn ghost icon sm" onclick={close} aria-label="Close"><Icon name="x" /></button>
        {/if}
      </header>
      <div class="body">{@render children()}</div>
      {#if footer}<footer>{@render footer()}</footer>{/if}
    </div>
  </div>
{/if}

<style>
  .backdrop {
    position: fixed;
    inset: 0;
    z-index: 80;
    display: grid;
    place-items: center;
    padding: 1rem;
    background: rgb(8 5 4 / 0.72);
    backdrop-filter: blur(3px);
    overflow-y: auto;
  }
  .panel {
    width: 100%;
    background: var(--surface-1);
    border: 1px solid var(--border-strong);
    border-radius: var(--r-lg);
    box-shadow: var(--shadow-pop);
    outline: none;
    display: flex;
    flex-direction: column;
    max-height: calc(100dvh - 2rem);
  }
  header {
    display: flex;
    align-items: center;
    justify-content: space-between;
    gap: 1rem;
    padding: 0.9rem 1rem 0.9rem 1.25rem;
    border-bottom: 1px solid var(--border-soft);
  }
  .body {
    padding: 1.125rem 1.25rem;
    overflow-y: auto;
  }
  footer {
    display: flex;
    justify-content: flex-end;
    gap: 0.5rem;
    padding: 0.8rem 1.25rem;
    border-top: 1px solid var(--border-soft);
    flex-wrap: wrap;
  }
  @media (max-width: 560px) {
    .backdrop {
      place-items: end center;
      padding: 0;
    }
    .panel {
      max-width: none !important;
      border-radius: var(--r-lg) var(--r-lg) 0 0;
      border-bottom: 0;
      max-height: 92dvh;
    }
  }
</style>
