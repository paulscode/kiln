<script lang="ts">
  import { api, message } from '$lib/api/client'
  import type { EngineStatus } from '$lib/api/types'
  import { app } from '$lib/app.svelte'
  import Dialog from '$lib/components/Dialog.svelte'
  import Icon from '$lib/components/Icon.svelte'
  import { plural } from '$lib/format'
  import { toasts } from '$lib/toasts.svelte'

  let { open = $bindable(false) }: { open?: boolean } = $props()
  let mode = $state<'freeze' | 'drain'>('freeze')
  let busy = $state(false)
  const running = $derived(app.engine?.activeBuilds ?? 0)

  async function pause() {
    busy = true
    try {
      app.engine = await api.post<EngineStatus>('/engine/pause', { freeze: mode === 'freeze' })
      open = false
      toasts.success(mode === 'freeze' ? 'Builds frozen' : 'Not accepting new builds')
    } catch (e) {
      toasts.error('Could not pause', message(e))
    } finally {
      busy = false
    }
  }
</script>

<Dialog bind:open title="Pause builds" width={500}>
  <p class="lead muted">Pausing closes the build port to new connections. Choose what happens to {running ? `the ${plural(running, 'build')} running now` : 'builds that are running at the time'}.</p>
  <div class="opts" role="radiogroup" aria-label="What happens to running builds">
    <label class:on={mode === 'freeze'}>
      <input type="radio" name="pause-mode" value="freeze" bind:group={mode} />
      <span class="ic cool"><Icon name="snow" size={20} /></span>
      <span>
        <strong>Freeze them in place</strong>
        <span class="muted">Every build step stops mid-instruction and frees its CPU at once. Resume later and they carry on where they left off. Memory stays allocated.</span>
      </span>
    </label>
    <label class:on={mode === 'drain'}>
      <input type="radio" name="pause-mode" value="drain" bind:group={mode} />
      <span class="ic"><Icon name="hourglass" size={20} /></span>
      <span>
        <strong>Let them finish</strong>
        <span class="muted">Running builds continue to completion. The server goes quiet once they are done.</span>
      </span>
    </label>
  </div>
  {#snippet footer()}
    <button class="btn" onclick={() => (open = false)}>Cancel</button>
    <button class="btn primary" onclick={pause} disabled={busy}><Icon name="pause" size={14} /> Pause builds</button>
  {/snippet}
</Dialog>

<style>
  .lead {
    margin-bottom: 0.9rem;
    line-height: 1.55;
  }
  .opts {
    display: grid;
    gap: 0.6rem;
  }
  label {
    display: grid;
    grid-template-columns: auto auto 1fr;
    gap: 0.75rem;
    align-items: start;
    padding: 0.8rem 0.9rem;
    border: 1px solid var(--border);
    border-radius: var(--r-md);
    background: var(--surface-2);
    cursor: pointer;
    transition:
      border-color 0.12s,
      background 0.12s;
  }
  label:hover {
    border-color: var(--border-strong);
  }
  label.on {
    border-color: var(--ember-500);
    background: var(--ember-wash);
  }
  input {
    margin-top: 0.2rem;
  }
  .ic {
    color: var(--ember-300);
  }
  .ic.cool {
    color: var(--cool-light);
  }
  strong {
    display: block;
    font-weight: 600;
    margin-bottom: 0.15rem;
  }
  .muted {
    font-size: var(--fs-md);
    line-height: 1.5;
  }
</style>
