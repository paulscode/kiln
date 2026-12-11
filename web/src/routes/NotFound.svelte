<script lang="ts">
  import EmptyState from '$lib/components/EmptyState.svelte'
  import { router } from '$lib/router.svelte'
</script>

<div class="page">
  <div class="card">
    <EmptyState icon="help" title="There is nothing at this address">
      <span class="mono">{router.path}</span> is not a page of this dashboard.
      {#snippet action()}<a class="btn primary" href="/">Back to the overview</a>{/snippet}
    </EmptyState>
  </div>
</div>
