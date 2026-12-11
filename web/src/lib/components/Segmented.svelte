<script lang="ts" generics="T extends string">
  import Icon, { type IconName } from './Icon.svelte'

  let {
    value = $bindable(),
    options,
    label,
    size = 'md',
    onchange,
  }: {
    value: T
    options: readonly { value: T; label: string; icon?: IconName; count?: number }[]
    label: string
    size?: 'sm' | 'md'
    onchange?: (v: T) => void
  } = $props()

  function pick(v: T) {
    if (v === value) return
    value = v
    onchange?.(v)
  }

  function onkeydown(e: KeyboardEvent) {
    const i = options.findIndex((o) => o.value === value)
    const next = e.key === 'ArrowRight' ? i + 1 : e.key === 'ArrowLeft' ? i - 1 : -1
    if (next < 0 || next >= options.length) return
    e.preventDefault()
    pick(options[next]!.value)
    ;(e.currentTarget as HTMLElement).querySelectorAll<HTMLElement>('button')[next]?.focus()
  }
</script>

<!-- svelte-ignore a11y_interactive_supports_focus -->
<div class="seg {size}" role="radiogroup" aria-label={label} {onkeydown}>
  {#each options as o (o.value)}
    <button type="button" role="radio" aria-checked={o.value === value} tabindex={o.value === value ? 0 : -1} class:on={o.value === value} onclick={() => pick(o.value)}>
      {#if o.icon}<Icon name={o.icon} size={14} />{/if}
      {o.label}
      {#if o.count !== undefined}<span class="count num">{o.count}</span>{/if}
    </button>
  {/each}
</div>

<style>
  .seg {
    display: inline-flex;
    padding: 2px;
    gap: 2px;
    border: 1px solid var(--border);
    border-radius: var(--r-md);
    background: var(--bg);
    max-width: 100%;
    overflow-x: auto;
  }
  button {
    display: inline-flex;
    align-items: center;
    gap: 0.35rem;
    height: 1.75rem;
    padding: 0 0.7rem;
    border: 0;
    border-radius: 6px;
    background: transparent;
    color: var(--text-2);
    font-size: var(--fs-md);
    font-weight: 550;
    white-space: nowrap;
    transition:
      background 0.12s,
      color 0.12s;
  }
  .sm button {
    height: 1.5rem;
    padding: 0 0.55rem;
    font-size: var(--fs-sm);
  }
  button:hover {
    color: var(--text);
  }
  button.on {
    background: var(--surface-3);
    color: var(--text);
    box-shadow: 0 0 0 1px var(--border-strong);
  }
  .count {
    color: var(--text-3);
    font-size: var(--fs-xs);
    font-weight: 600;
  }
</style>
