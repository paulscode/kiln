<script lang="ts">
  import { copyText, toasts } from '$lib/toasts.svelte'
  import Icon from './Icon.svelte'

  let { text, label = '', size = 'sm', primary = false, title = 'Copy' }: { text: string; label?: string; size?: 'sm' | 'md'; primary?: boolean; title?: string } = $props()
  let done = $state(false)
  let timer: ReturnType<typeof setTimeout> | undefined

  async function copy(e: MouseEvent) {
    e.stopPropagation()
    if (await copyText(text)) {
      done = true
      clearTimeout(timer)
      timer = setTimeout(() => (done = false), 1600)
    } else {
      toasts.error('Could not copy', 'Select the text and copy it by hand.')
    }
  }
</script>

<button type="button" class="btn {size === 'sm' ? 'sm' : ''}" class:primary class:icon={!label} class:ghost={!label && !primary} class:done onclick={copy} aria-label={label ? undefined : title} {title}>
  <Icon name={done ? 'check' : 'copy'} size={size === 'sm' ? 14 : 16} />
  {#if label}<span>{done ? 'Copied' : label}</span>{/if}
</button>

<style>
  .done:not(.primary) {
    color: var(--good);
  }
</style>
