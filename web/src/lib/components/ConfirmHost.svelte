<script lang="ts">
  import { confirmState } from '$lib/confirm.svelte'
  import Dialog from './Dialog.svelte'

  let typed = $state('')
  const c = $derived(confirmState.current)
  const blocked = $derived(!!c?.typeToConfirm && typed.trim() !== c.typeToConfirm)

  $effect(() => {
    if (c) typed = ''
  })
</script>

{#if c}
  <Dialog open title={c.title} width={440} onclose={() => confirmState.answer(false)}>
    <p class="msg">{c.message}</p>
    {#if c.typeToConfirm}
      <label class="label" for="confirm-typed" style="margin-top:1rem">Type <code>{c.typeToConfirm}</code> to confirm</label>
      <input id="confirm-typed" class="input mono" bind:value={typed} autocomplete="off" spellcheck="false" onkeydown={(e) => e.key === 'Enter' && !blocked && confirmState.answer(true)} />
    {/if}
    {#snippet footer()}
      <!-- For a destructive action, Enter must not be enough: focus starts on Cancel. -->
      <button class="btn" data-autofocus={c.danger && !c.typeToConfirm ? '' : undefined} onclick={() => confirmState.answer(false)}>{c.cancelLabel ?? 'Cancel'}</button>
      <button class="btn {c.danger ? 'danger' : 'primary'}" data-autofocus={c.typeToConfirm || c.danger ? undefined : ''} disabled={blocked} onclick={() => confirmState.answer(true)}>{c.confirmLabel ?? 'Confirm'}</button>
    {/snippet}
  </Dialog>
{/if}

<style>
  .msg {
    color: var(--text-2);
    line-height: 1.55;
    white-space: pre-line;
  }
</style>
