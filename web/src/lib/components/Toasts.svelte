<script lang="ts">
  import { flip } from 'svelte/animate'
  import { fly } from 'svelte/transition'
  import { toasts } from '$lib/toasts.svelte'
  import Icon from './Icon.svelte'
</script>

<div class="host" aria-live="polite">
  {#each toasts.items as t (t.id)}
    <div class="toast {t.kind}" role={t.kind === 'error' ? 'alert' : 'status'} in:fly={{ y: 14, duration: 180 }} out:fly={{ x: 24, duration: 140 }} animate:flip={{ duration: 160 }}>
      <span class="ic"><Icon name={t.kind === 'error' ? 'error' : t.kind === 'success' ? 'ok' : 'info'} size={18} /></span>
      <div class="grow">
        <div class="title">{t.title}</div>
        {#if t.detail}<div class="detail">{t.detail}</div>{/if}
      </div>
      <button class="btn ghost icon sm" onclick={() => toasts.dismiss(t.id)} aria-label="Dismiss"><Icon name="x" size={14} /></button>
    </div>
  {/each}
</div>

<style>
  .host {
    position: fixed;
    right: 1rem;
    bottom: 1rem;
    z-index: 120;
    display: flex;
    flex-direction: column;
    gap: 0.5rem;
    width: min(380px, calc(100vw - 2rem));
    pointer-events: none;
  }
  .toast {
    pointer-events: auto;
    display: flex;
    align-items: flex-start;
    gap: 0.65rem;
    padding: 0.7rem 0.6rem 0.7rem 0.85rem;
    border-radius: var(--r-md);
    background: var(--surface-3);
    border: 1px solid var(--border-strong);
    box-shadow: var(--shadow-pop);
  }
  .ic {
    margin-top: 1px;
    color: var(--cool-light);
  }
  .success .ic {
    color: var(--good);
  }
  .error .ic {
    color: var(--critical-ink);
  }
  .error {
    border-color: rgb(220 60 61 / 0.5);
  }
  .title {
    font-weight: 600;
    font-size: var(--fs-md);
  }
  .detail {
    margin-top: 0.15rem;
    color: var(--text-2);
    font-size: var(--fs-sm);
    overflow-wrap: anywhere;
  }
  @media (max-width: 720px) {
    .host {
      bottom: 4.75rem;
    }
  }
</style>
