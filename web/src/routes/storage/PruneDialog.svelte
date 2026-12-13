<script lang="ts">
  import { api, message } from '$lib/api/client'
  import type { CacheRecord, CacheRecordList, CacheSummary, CacheType, PruneJob, PruneRequest, PruneScope } from '$lib/api/types'
  import { app } from '$lib/app.svelte'
  import Meter from '$lib/charts/Meter.svelte'
  import { CACHE_TYPES, CACHE_TYPE_COLOR, CACHE_TYPE_LABEL } from '$lib/charts/palette'
  import Dialog from '$lib/components/Dialog.svelte'
  import Icon from '$lib/components/Icon.svelte'
  import { bytes, plural } from '$lib/format'
  import { toasts } from '$lib/toasts.svelte'

  let { open = $bindable(false), cache, ondone }: { open?: boolean; cache: CacheSummary; ondone?: () => void } = $props()

  let scope = $state<PruneScope>('unused')
  let olderDays = $state(30)
  let keepGb = $state(50)
  let types = $state<CacheType[]>(['regular'])
  let records = $state<CacheRecord[] | null>(null)
  let partial = $state(false)
  let job = $state<PruneJob | null>(null)
  let starting = $state(false)
  let estimateAtStart = $state(0)

  // The per-entry estimates need the entries themselves.
  $effect(() => {
    if (!open) return
    job = app.prune?.state === 'running' ? app.prune : null
    api.get<CacheRecordList>('/storage/records', { sort: 'size', order: 'desc', limit: 2000 }).then(
      (r) => {
        records = r.items
        partial = r.total > r.items.length
      },
      () => (records = []),
    )
  })

  $effect(() => {
    // Follow the running job.
    const p = app.prune
    if (job && p && p.id === job.id) {
      job = p
      if (p.state === 'done') ondone?.()
    }
  })

  const present = $derived(CACHE_TYPES.filter((t) => cache.byType.some((b) => b.type === t)))
  const byType = (t: CacheType) => cache.byType.find((b) => b.type === t)

  const estimate = $derived.by((): number => {
    const free = (records ?? []).filter((r) => !r.inUse)
    switch (scope) {
      case 'all':
        return cache.reclaimableBytes
      case 'unused':
        return cache.byType.filter((b) => b.type !== 'frontend' && b.type !== 'internal').reduce((s, b) => s + b.reclaimableBytes, 0)
      case 'older': {
        const cut = app.clock - olderDays * 86_400_000
        return free.filter((r) => Date.parse(r.lastUsedAt ?? r.createdAt) < cut).reduce((s, r) => s + r.sizeBytes, 0)
      }
      case 'keep':
        return Math.max(0, Math.min(cache.reclaimableBytes, cache.totalBytes - keepGb * 1e9))
      case 'types':
        return types.reduce((s, t) => s + (byType(t)?.reclaimableBytes ?? 0), 0)
    }
  })

  const request = $derived.by((): PruneRequest => {
    if (scope === 'older') return { scope, olderThanHours: olderDays * 24 }
    if (scope === 'keep') return { scope, keepBytes: Math.round(keepGb * 1e9) }
    if (scope === 'types') return { scope, types }
    return { scope }
  })

  async function run() {
    starting = true
    estimateAtStart = estimate
    try {
      const started = await api.post<PruneJob>('/storage/prune', request)
      // The stream may already have reported this job further along (even finished).
      if (app.prune?.id === started.id) job = app.prune
      else {
        job = started
        app.prune = started
      }
    } catch (e) {
      toasts.error('Could not start the cleanup', message(e))
    } finally {
      starting = false
    }
  }

  function close() {
    open = false
    if (job?.state !== 'running') job = null
  }

  const OPTIONS: { value: PruneScope; title: string; help: string }[] = [
    { value: 'unused', title: 'Unused build results', help: 'Everything no running build needs, except the small Dockerfile frontend images and BuildKit’s own data. The usual choice.' },
    { value: 'older', title: 'Only what has not been used lately', help: 'Keeps the cache that recent builds rely on and removes what has sat idle.' },
    { value: 'keep', title: 'Trim down to a size', help: 'Removes the least recently used entries until the cache fits.' },
    { value: 'types', title: 'Only certain kinds', help: 'For example, drop compiler cache mounts but keep image layers.' },
    { value: 'all', title: 'Everything not in use right now', help: 'The deepest clean. The next build of every project starts cold.' },
  ]
</script>

<Dialog bind:open title={job ? (job.state === 'running' ? 'Freeing space…' : 'Cleanup finished') : 'Free up space'} width={560} onclose={close}>
  {#if job}
    <div class="prog" role="status">
      {#if job.state === 'error'}
        <p class="big bad"><Icon name="error" size={20} /> The cleanup failed</p>
        <p class="muted">{job.error ?? 'No reason was given.'}</p>
      {:else}
        <p class="big">{#if job.state === 'done'}<span class="ok"><Icon name="ok" size={22} /></span>{/if}<strong class="num">{bytes(job.reclaimedBytes)}</strong> freed</p>
        <p class="muted">{plural(job.removedRecords, 'entry', 'entries')} removed{job.state === 'running' ? ' so far' : ''}.</p>
        {#if job.state === 'running'}<Meter value={job.reclaimedBytes} max={Math.max(estimateAtStart, job.reclaimedBytes, 1)} label="Cleanup progress" height={8} />{/if}
      {/if}
    </div>
  {:else}
    <div class="opts" role="radiogroup" aria-label="What to remove">
      {#each OPTIONS as o (o.value)}
        <label class:on={scope === o.value}>
          <input type="radio" name="prune-scope" value={o.value} bind:group={scope} />
          <span class="grow">
            <strong>{o.title}</strong>
            <span class="muted">{o.help}</span>
            {#if scope === o.value && o.value === 'older'}
              <span class="inline">Not used for
                <select class="select sm" bind:value={olderDays} aria-label="Not used for">
                  <option value={1}>1 day</option>
                  <option value={3}>3 days</option>
                  <option value={7}>7 days</option>
                  <option value={14}>14 days</option>
                  <option value={30}>30 days</option>
                  <option value={90}>90 days</option>
                </select>
              </span>
            {/if}
            {#if scope === o.value && o.value === 'keep'}
              <span class="inline">Keep at most <input class="input sm num" type="number" min="0" step="5" bind:value={keepGb} aria-label="Cache size to keep, in GB" /> GB <span class="faint">(now {bytes(cache.totalBytes)})</span></span>
            {/if}
            {#if scope === o.value && o.value === 'types'}
              <span class="kinds">
                {#each present as t (t)}
                  <label class="kind"><input type="checkbox" value={t} bind:group={types} /><span class="sw" style:background={CACHE_TYPE_COLOR[t]}></span>{CACHE_TYPE_LABEL[t]} <span class="faint num">{bytes(byType(t)?.reclaimableBytes ?? 0)}</span></label>
                {/each}
              </span>
            {/if}
          </span>
        </label>
      {/each}
    </div>
    <div class="est" class:zero={estimate <= 0}>
      <Icon name={estimate > 0 ? 'trash' : 'info'} size={18} />
      <div>
        {#if estimate > 0}
          <strong>Frees about <span class="num">{bytes(estimate)}</span>{partial && scope === 'older' ? ' or more' : ''}</strong>
          <p>Running builds are not affected. Builds that used these entries rebuild them next time.</p>
        {:else}
          <strong>Nothing to free with this choice</strong>
          <p>{cache.reclaimableBytes > 0 ? 'Other choices can free up to ' + bytes(cache.reclaimableBytes) + '.' : 'Everything in the cache is in use by a running build.'}</p>
        {/if}
      </div>
    </div>
  {/if}
  {#snippet footer()}
    {#if job}
      <button class="btn {job.state === 'running' ? '' : 'primary'}" onclick={close}>{job.state === 'running' ? 'Hide' : 'Done'}</button>
    {:else}
      <button class="btn" onclick={close}>Cancel</button>
      <button class="btn primary" onclick={run} disabled={starting || estimate <= 0 || (scope === 'types' && !types.length) || (scope === 'keep' && !(keepGb >= 1))}><Icon name="trash" size={14} /> Free {estimate > 0 ? bytes(estimate) : 'space'}</button>
    {/if}
  {/snippet}
</Dialog>

<style>
  .opts {
    display: grid;
    gap: 0.5rem;
  }
  .opts > label {
    display: flex;
    gap: 0.7rem;
    align-items: flex-start;
    padding: 0.65rem 0.8rem;
    border: 1px solid var(--border);
    border-radius: var(--r-md);
    background: var(--surface-2);
    cursor: pointer;
    transition:
      border-color 0.12s,
      background 0.12s;
  }
  .opts > label:hover {
    border-color: var(--border-strong);
  }
  .opts > label.on {
    border-color: var(--ember-500);
    background: var(--ember-wash);
  }
  .opts > label > input {
    margin-top: 0.2rem;
  }
  strong {
    display: block;
    font-weight: 600;
  }
  .muted {
    display: block;
    font-size: var(--fs-md);
    line-height: 1.45;
  }
  .inline {
    display: flex;
    align-items: center;
    gap: 0.5rem;
    margin-top: 0.55rem;
    font-size: var(--fs-md);
    flex-wrap: wrap;
  }
  .inline .select,
  .inline .input {
    width: auto;
  }
  .inline .input {
    width: 5.5rem;
  }
  .kinds {
    display: grid;
    gap: 0.35rem;
    margin-top: 0.55rem;
  }
  .kind {
    display: flex;
    align-items: center;
    gap: 0.5rem;
    font-size: var(--fs-md);
    cursor: pointer;
  }
  .sw {
    width: 9px;
    height: 9px;
    border-radius: 2px;
  }
  .kind .faint {
    margin-left: auto;
  }
  .est {
    display: flex;
    gap: 0.7rem;
    margin-top: 0.9rem;
    padding: 0.75rem 0.9rem;
    border-radius: var(--r-md);
    background: var(--surface-2);
    border: 1px solid var(--border);
  }
  .est :global(svg) {
    color: var(--ember-300);
    margin-top: 1px;
  }
  .est.zero :global(svg) {
    color: var(--text-3);
  }
  .est p {
    margin-top: 0.15rem;
    color: var(--text-2);
    font-size: var(--fs-md);
  }
  .prog {
    display: flex;
    flex-direction: column;
    gap: 0.5rem;
    padding: 0.5rem 0 0.25rem;
  }
  .big {
    display: flex;
    align-items: center;
    gap: 0.5rem;
    font-size: var(--fs-2xl);
    letter-spacing: -0.02em;
  }
  .big strong {
    display: inline;
    font-weight: 650;
  }
  .big.bad {
    font-size: var(--fs-lg);
    color: var(--critical-ink);
  }
  .ok {
    color: var(--good);
  }
</style>
