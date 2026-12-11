<script lang="ts">
  import { app } from '$lib/app.svelte'
  import { fullDate, relative } from '$lib/format'

  let { at, prefix = '' }: { at: string | undefined; prefix?: string } = $props()
</script>

{#if at}
  <time datetime={at} title={fullDate(at)}>{prefix}{relative(at, app.clock)}</time>
{:else}
  <span class="faint">–</span>
{/if}
