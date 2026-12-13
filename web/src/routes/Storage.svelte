<script lang="ts">
  import { restartEngine } from '$lib/actions'
  import { api, message } from '$lib/api/client'
  import type { CacheRecord, CacheRecordList, CacheType, GcPolicy, PruneJob, StorageOverview, UpdateSettingsResponse } from '$lib/api/types'
  import { app } from '$lib/app.svelte'
  import ChartFrame, { type LegendItem, type TableView } from '$lib/charts/ChartFrame.svelte'
  import { ACCENT, CACHE_TYPES, CACHE_TYPE_COLOR, CACHE_TYPE_HELP, CACHE_TYPE_LABEL, CACHE_TYPE_SHORT, HEAT, INK_ON_FILL, INK_ON_LIGHT, MUTED } from '$lib/charts/palette'
  import RankedBars from '$lib/charts/RankedBars.svelte'
  import SegmentedBar, { type Part } from '$lib/charts/SegmentedBar.svelte'
  import EmptyState from '$lib/components/EmptyState.svelte'
  import Icon from '$lib/components/Icon.svelte'
  import RelTime from '$lib/components/RelTime.svelte'
  import Toggle from '$lib/components/Toggle.svelte'
  import { bytes, num, pct, plural } from '$lib/format'
  import { router } from '$lib/router.svelte'
  import { toasts } from '$lib/toasts.svelte'
  import PruneDialog from './storage/PruneDialog.svelte'

  let st = $state<StorageOverview | null>(null)
  let failure = $state<string | null>(null)
  let records = $state<CacheRecord[]>([])
  let recordTotal = $state(0)
  let top = $state<CacheRecord[]>([])
  let type = $state<CacheType | ''>('')
  let sort = $state<'size' | 'lastUsed' | 'created'>('size')
  let order = $state<'asc' | 'desc'>('desc')
  let find = $state('')
  let pruning = $state(false)
  let showing = $state(20)
  let printedDisk = $state<string[]>([])
  let printedTypes = $state<string[]>([])
  let reloadTimer: ReturnType<typeof setTimeout> | undefined

  async function loadOverview() {
    try {
      st = await api.get<StorageOverview>('/storage')
      failure = null
      // The server knows whether a prune is running; a stream that dropped may not have said.
      if (st.activePrune) app.prune = st.activePrune
      else if (!app.prune || app.prune.state === 'running') app.prune = st.lastPrune ?? null
      if (!policy || !dirty) resetPolicy()
    } catch (e) {
      failure = message(e)
    }
  }
  async function loadTop() {
    try {
      top = (await api.get<CacheRecordList>('/storage/records', { sort: 'size', order: 'desc', limit: 10 })).items
    } catch {
      // The table below reports the failure.
    }
  }
  async function loadRecords() {
    try {
      const r = await api.get<CacheRecordList>('/storage/records', { type, sort, order, q: find.trim(), limit: 200 })
      records = r.items
      recordTotal = r.total
    } catch (e) {
      failure = message(e)
    }
  }

  $effect(() => {
    void app.epoch
    void loadOverview()
    void loadTop()
  })
  $effect(() => {
    void app.epoch
    void [type, sort, order]
    void loadRecords()
  })
  $effect(() => {
    // The cache changed (a build finished, a cleanup ran): refresh, but not on every tick.
    const off = [app.on('cache', schedule), app.on<PruneJob>('prune', (p) => p.state !== 'running' && schedule())]
    return () => off.forEach((f) => f())
  })
  function schedule() {
    clearTimeout(reloadTimer)
    reloadTimer = setTimeout(() => {
      void loadOverview()
      void loadTop()
      void loadRecords()
    }, 400)
  }
  $effect(() => {
    if (router.query.get('prune') === '1' && st) {
      pruning = true
      router.setQuery({ prune: undefined })
    }
  })

  const disk = $derived(app.disk ?? st?.disk)
  const cache = $derived(app.cache ?? st?.cache)

  const diskParts = $derived.by((): Part[] => {
    if (!disk || !cache || !st) return []
    return [
      { id: 'other', label: 'Everything else on the server', value: Math.max(0, disk.usedBytes - cache.totalBytes - st.history.bytes), color: MUTED, ink: INK_ON_FILL },
      { id: 'inuse', label: 'Kiln cache, in use by running builds', value: cache.inUseBytes, color: HEAT[1], ink: INK_ON_FILL },
      { id: 'free-able', label: 'Kiln cache, can be freed', value: cache.reclaimableBytes, color: HEAT[2], ink: INK_ON_LIGHT },
      { id: 'free', label: 'Free', value: disk.freeBytes, color: 'transparent', hollow: true },
    ]
  })
  const typeParts = $derived.by((): Part[] => (cache ? CACHE_TYPES.flatMap((t) => cache.byType.filter((b) => b.type === t).map((b) => ({ id: t, label: CACHE_TYPE_LABEL[t], value: b.bytes, color: CACHE_TYPE_COLOR[t], ink: INK_ON_FILL }))) : []))
  const typeLegend = $derived<LegendItem[]>(typeParts.map((p) => ({ label: p.label, color: p.color, value: printedTypes.includes(p.id) ? undefined : bytes(p.value) })))
  const typeTable = (): TableView => ({
    columns: ['Kind', 'Entries', 'Size', 'Can be freed'],
    numeric: [1, 2, 3],
    rows: (cache?.byType ?? []).map((b) => [CACHE_TYPE_LABEL[b.type], num(b.count), bytes(b.bytes), bytes(b.reclaimableBytes)]),
  })

  // ── cleanup policy ──
  let policy = $state<GcPolicy | null>(null)
  let guardOn = $state(true)
  let guardGb = $state(40)
  let saving = $state(false)
  let needsRestart = $state(false)
  const GB = 1e9
  function resetPolicy() {
    if (!st) return
    policy = { ...st.gc }
    guardOn = st.guard.enabled
    guardGb = Math.round(st.guard.minFreeBytes / GB)
  }
  const dirty = $derived(!!st && !!policy && (JSON.stringify(policy) !== JSON.stringify(st.gc) || guardOn !== st.guard.enabled || guardGb !== Math.round(st.guard.minFreeBytes / GB)))
  const gb = {
    get max() {
      return policy ? Math.round(policy.maxUsedBytes / GB) : 0
    },
    set max(v: number) {
      if (policy) policy.maxUsedBytes = Math.max(1, v || 0) * GB
    },
    get free() {
      return policy ? Math.round(policy.minFreeBytes / GB) : 0
    },
    set free(v: number) {
      if (policy) policy.minFreeBytes = Math.max(0, v || 0) * GB
    },
    get days() {
      return policy ? Math.round(policy.keepDurationHours / 24) : 0
    },
    set days(v: number) {
      if (policy) policy.keepDurationHours = Math.max(1, v || 0) * 24
    },
  }
  const diskGb = $derived(disk ? Math.floor(disk.totalBytes / GB) : 100)
  const verdict = $derived.by(() => {
    if (!policy || !cache || !disk) return null
    if (!policy.enabled) return { ok: false, text: 'Automatic cleanup is off. The cache grows until you free space by hand or the disk guard stops builds.' }
    const over = cache.totalBytes - policy.maxUsedBytes
    const short = policy.minFreeBytes - disk.freeBytes
    if (over > 0) return { ok: false, text: `The cache is ${bytes(over)} over this limit, so the next cleanup trims it.` }
    if (short > 0) return { ok: false, text: `The disk has ${bytes(short)} less free than this target, so the next cleanup trims the cache to make room.` }
    return { ok: true, text: `Right now the cache is ${bytes(cache.totalBytes)} and ${bytes(disk.freeBytes)} is free: inside both limits, nothing to trim.` }
  })

  async function savePolicy() {
    if (!policy) return
    saving = true
    try {
      // The guard is sent only if it was edited: its stored bytes need not be whole gigabytes.
      const guardChanged = !st || guardOn !== st.guard.enabled || guardGb !== Math.round(st.guard.minFreeBytes / GB)
      const body = guardChanged ? { gc: policy, diskGuard: { enabled: guardOn, minFreeBytes: guardGb * GB } } : { gc: policy }
      const r = await api.put<UpdateSettingsResponse>('/settings', body)
      app.settings = r.settings
      needsRestart = r.restartRequired
      toasts.success('Cleanup policy saved', r.restartRequired ? 'It applies after the engine restarts.' : undefined)
      await loadOverview()
      resetPolicy()
    } catch (e) {
      toasts.error('Could not save the policy', message(e))
    } finally {
      saving = false
    }
  }

  function setSort(s: typeof sort) {
    if (sort === s) order = order === 'desc' ? 'asc' : 'desc'
    else {
      sort = s
      order = 'desc'
    }
  }
  let findTimer: ReturnType<typeof setTimeout> | undefined
  function onfind() {
    clearTimeout(findTimer)
    findTimer = setTimeout(loadRecords, 220)
  }
  const activePrune = $derived(app.prune?.state === 'running' ? app.prune : null)
</script>

<div class="page">
  {#if failure && !st}
    <div class="card"><EmptyState icon="error" title="Could not load storage">{failure}</EmptyState></div>
  {:else if st && disk && cache}
    <section class="card">
      <div class="card-head">
        <div>
          <h2>Server data disk</h2>
          <p class="card-sub">Shared with every other service on this server · {disk.fsType}</p>
        </div>
        <button class="btn primary" onclick={() => (pruning = true)}><Icon name="trash" size={14} /> {activePrune ? 'Freeing space…' : 'Free up space'}</button>
      </div>
      <div class="card-pad diskbox">
        <div class="headline">
          <div><span class="hv">{bytes(disk.freeBytes)}</span><span class="hl">free of {bytes(disk.totalBytes)}</span></div>
          <div class="right"><span class="hv sm">{bytes(cache.totalBytes)}</span><span class="hl">used by Kiln's cache · {bytes(cache.reclaimableBytes)} can be freed</span></div>
        </div>
        <SegmentedBar parts={diskParts} format={bytes} tall ariaLabel="How the server's data disk is used" bind:printed={printedDisk} />
        <ul class="legend">
          {#each diskParts as p (p.id)}
            <li><span class="sw" class:hollow={p.hollow} style:background={p.hollow ? undefined : p.color}></span>{p.label}{#if !printedDisk.includes(p.id)}<span class="lv num">{bytes(p.value)}</span>{/if}</li>
          {/each}
        </ul>
        <ul class="rules">
          <li class:bad={st.guard.tripped}>
            <Icon name={st.guard.tripped ? 'alert' : st.guard.enabled ? 'shield' : 'ban'} size={15} />
            {#if !st.guard.enabled}
              <span>The disk guard is off: builds are never refused for lack of space.</span>
            {:else if st.guard.tripped}
              <span><strong>Disk guard tripped<RelTime at={st.guard.trippedAt} prefix=" " />.</strong> New builds are refused until at least {bytes(st.guard.minFreeBytes)} is free. Free up space, or lower the floor below.</span>
            {:else}
              <span>The disk guard refuses new builds if free space falls below <strong>{bytes(st.guard.minFreeBytes)}</strong>, so a build can never fill the disk the rest of the server depends on.</span>
            {/if}
          </li>
          <li>
            <Icon name="clock" size={15} />
            <span>
              {#if st.lastPrune}Last cleanup <RelTime at={st.lastPrune.completedAt ?? st.lastPrune.startedAt} /> ({st.lastPrune.trigger === 'user' ? 'by hand' : st.lastPrune.trigger === 'gc' ? 'automatic' : 'disk guard'}) freed {bytes(st.lastPrune.reclaimedBytes)} from {plural(st.lastPrune.removedRecords, 'entry', 'entries')}.{:else}No cleanup has run yet.{/if}
              Build history takes {bytes(st.history.bytes)} for {plural(st.history.builds, 'build')}; <a class="link" href="/settings#history">retention</a>.
            </span>
          </li>
        </ul>
      </div>
    </section>

    <div class="two">
      <section class="card">
        <ChartFrame title="What is in the build cache" subtitle="{plural(cache.count, 'entry', 'entries')}, {bytes(cache.totalBytes)}" table={typeTable} legend={typeLegend}>
          {#if typeParts.length}
            <SegmentedBar parts={typeParts} format={bytes} tall ariaLabel="Build cache by kind of entry" bind:printed={printedTypes} />
          {:else}
            <p class="quiet">The cache is empty.</p>
          {/if}
        </ChartFrame>
        <dl class="kinds">
          {#each cache.byType as b (b.type)}
            <div>
              <dt><span class="sw" style:background={CACHE_TYPE_COLOR[b.type]}></span>{CACHE_TYPE_LABEL[b.type]}</dt>
              <dd>{CACHE_TYPE_HELP[b.type]}</dd>
              <dd class="n num">{plural(b.count, 'entry', 'entries')} · {pct(b.bytes ? b.reclaimableBytes / b.bytes : 0)} can be freed</dd>
            </div>
          {/each}
        </dl>
      </section>

      <section class="card">
        <div class="card-head">
          <div>
            <h2>Largest entries</h2>
            <p class="card-sub">The ten biggest things in the cache</p>
          </div>
        </div>
        <div class="card-pad">
          {#if top.length}
            <RankedBars mono rows={top.map((r) => ({ id: r.id, label: r.description, value: r.sizeBytes, color: CACHE_TYPE_COLOR[r.type], tag: CACHE_TYPE_LABEL[r.type] }))} format={bytes} />
          {:else}
            <p class="quiet">Nothing cached yet.</p>
          {/if}
        </div>
      </section>
    </div>

    <section class="card" id="policy">
      <div class="card-head">
        <div>
          <h2>Automatic cleanup</h2>
          <p class="card-sub">What the build engine trims on its own, oldest unused entries first</p>
        </div>
        {#if policy}<Toggle bind:checked={policy.enabled} label="Automatic cleanup" />{/if}
      </div>
      {#if policy}
        <div class="policy" class:off={!policy.enabled}>
          <div class="fields">
            <div class="f">
              <label class="label" for="gc-max">Keep the cache under</label>
              <div class="num-in"><input id="gc-max" class="input num" type="number" min="1" max={diskGb} step="5" bind:value={gb.max} disabled={!policy.enabled} /><span>GB</span></div>
              <input type="range" min="5" max={diskGb} step="5" bind:value={gb.max} disabled={!policy.enabled} style:--fill="{Math.min(100, ((gb.max - 5) / Math.max(1, diskGb - 5)) * 100)}%" aria-label="Maximum cache size" />
              <p class="hint">{pct(policy.maxUsedBytes / disk.totalBytes)} of the disk. Once the cache passes this it is trimmed back.</p>
            </div>
            <div class="f">
              <label class="label" for="gc-free">Always leave free</label>
              <div class="num-in"><input id="gc-free" class="input num" type="number" min="0" max={diskGb} step="5" bind:value={gb.free} disabled={!policy.enabled} /><span>GB</span></div>
              <input type="range" min="0" max={Math.round(diskGb / 2)} step="5" bind:value={gb.free} disabled={!policy.enabled} style:--fill="{Math.min(100, (gb.free / Math.max(1, diskGb / 2)) * 100)}%" aria-label="Free space to keep" />
              <p class="hint">Whatever else fills the disk, the cache is trimmed to keep this much free for the rest of the server.</p>
            </div>
            <div class="f">
              <label class="label" for="gc-days">Remove what is unused for</label>
              <div class="num-in"><input id="gc-days" class="input num" type="number" min="1" max="365" bind:value={gb.days} disabled={!policy.enabled} /><span>days</span></div>
              <p class="hint">Entries no build has touched for this long go first.</p>
            </div>
            <div class="f">
              <label class="label" for="guard-gb">Disk guard floor</label>
              <div class="num-in"><input id="guard-gb" class="input num" type="number" min="1" max={diskGb} bind:value={guardGb} disabled={!guardOn} /><span>GB</span><Toggle bind:checked={guardOn} label="Disk guard" /></div>
              <p class="hint">Below this much free space, new builds are refused outright. A last line of defence; keep it under “always leave free”.</p>
            </div>
          </div>
          <div class="says">
            <p class="eyebrow">In plain words</p>
            {#if policy.enabled}
              <p>Kiln keeps up to <strong>{bytes(policy.maxUsedBytes)}</strong> of build cache, gives space back whenever the disk has less than <strong>{bytes(policy.minFreeBytes)}</strong> free, and drops entries nothing has used for <strong>{gb.days} days</strong> first. It never trims below {bytes(policy.reservedBytes)}.</p>
            {:else}
              <p>Nothing is removed automatically.</p>
            {/if}
            {#if verdict}<p class="verdict" class:warn={!verdict.ok}><Icon name={verdict.ok ? 'ok' : 'alert'} size={15} /> <span>{verdict.text}</span></p>{/if}
            {#if guardOn && policy.enabled && guardGb * GB > policy.minFreeBytes}<p class="verdict warn"><Icon name="alert" size={15} /> <span>The guard floor is above the cleanup target, so builds would be refused before cleanup has a chance to make room.</span></p>{/if}
            {#if needsRestart}
              <p class="verdict warn"><Icon name="refresh" size={15} /> <span>Saved. The engine picks the new policy up when it restarts. <button class="linkbtn" onclick={async () => (await restartEngine()) && (needsRestart = false)}>Restart now</button></span></p>
            {/if}
            <div class="row" style="margin-top:auto">
              <button class="btn primary" onclick={savePolicy} disabled={!dirty || saving}>{#if saving}<Icon name="refresh" class="spin" size={14} />{/if} Save policy</button>
              <button class="btn ghost" onclick={resetPolicy} disabled={!dirty}>Discard changes</button>
            </div>
          </div>
        </div>
      {/if}
    </section>

    <section class="card">
      <div class="card-head wrap">
        <div>
          <h2>Cache entries</h2>
          <p class="card-sub">{records.length < recordTotal ? `Largest ${num(records.length)} of ${num(recordTotal)} shown` : plural(recordTotal, 'entry', 'entries')}</p>
        </div>
        <div class="tfilters">
          <div class="search">
            <Icon name="search" size={14} />
            <input class="input sm" type="search" placeholder="Filter by what made it" aria-label="Filter entries" bind:value={find} oninput={onfind} />
          </div>
          <select class="select sm" aria-label="Kind" bind:value={type}>
            <option value="">Every kind</option>
            {#each cache.byType as b (b.type)}<option value={b.type}>{CACHE_TYPE_LABEL[b.type]}</option>{/each}
          </select>
        </div>
      </div>
      {#if records.length}
        <div class="table-wrap">
          <table class="table recs">
            <thead>
              <tr>
                <th>Kind</th>
                <th>Made by</th>
                <th class="r" aria-sort={sort === 'size' ? (order === 'desc' ? 'descending' : 'ascending') : 'none'}><button class="sortb" onclick={() => setSort('size')}>Size {#if sort === 'size'}<Icon name={order === 'desc' ? 'arrow-down' : 'arrow-up'} size={11} />{/if}</button></th>
                <th class="r hide-s" aria-sort={sort === 'lastUsed' ? (order === 'desc' ? 'descending' : 'ascending') : 'none'}><button class="sortb" onclick={() => setSort('lastUsed')}>Last used {#if sort === 'lastUsed'}<Icon name={order === 'desc' ? 'arrow-down' : 'arrow-up'} size={11} />{/if}</button></th>
                <th class="r hide-m" aria-sort={sort === 'created' ? (order === 'desc' ? 'descending' : 'ascending') : 'none'}><button class="sortb" onclick={() => setSort('created')}>Created {#if sort === 'created'}<Icon name={order === 'desc' ? 'arrow-down' : 'arrow-up'} size={11} />{/if}</button></th>
                <th class="r hide-m">Uses</th>
                <th class="hide-s">State</th>
              </tr>
            </thead>
            <tbody>
              {#each records.slice(0, showing) as r (r.id)}
                <tr>
                  <td class="kind"><span class="sw" style:background={CACHE_TYPE_COLOR[r.type]}></span><span class="hide-s">{CACHE_TYPE_SHORT[r.type]}</span></td>
                  <td class="desc"><span class="mono truncate" title={r.description}>{r.description}</span></td>
                  <td class="r num strong nowrap">{bytes(r.sizeBytes)}</td>
                  <td class="r hide-s muted nowrap"><RelTime at={r.lastUsedAt} /></td>
                  <td class="r hide-m muted nowrap"><RelTime at={r.createdAt} /></td>
                  <td class="r hide-m num muted">{num(r.usageCount)}</td>
                  <td class="hide-s">
                    {#if r.inUse}<span class="badge use">In use</span>{/if}
                    {#if r.shared}<span class="badge" title="Other entries build on this one">Shared</span>{/if}
                    {#if r.mutable}<span class="badge" title="A directory that builds write into">Mutable</span>{/if}
                  </td>
                </tr>
              {/each}
            </tbody>
          </table>
        </div>
        {#if records.length > showing}
          <footer class="morerows"><span class="faint num">Showing {showing} of {num(recordTotal)}</span><button class="btn" onclick={() => (showing += 50)}>Show more</button></footer>
        {/if}
      {:else}
        <EmptyState icon="box" title={find || type ? 'No entries match' : 'The cache is empty'} compact>{find || type ? 'Try another kind or filter text.' : 'It fills up as builds run.'}</EmptyState>
      {/if}
    </section>

    <PruneDialog bind:open={pruning} {cache} ondone={schedule} />
  {:else}
    <div class="loading"><Icon name="refresh" class="spin" /> Loading storage…</div>
  {/if}
</div>

<style>
  .diskbox {
    display: flex;
    flex-direction: column;
    gap: 0.9rem;
  }
  .headline {
    display: flex;
    justify-content: space-between;
    align-items: flex-end;
    gap: 1rem;
    flex-wrap: wrap;
  }
  .hv {
    font-size: var(--fs-3xl);
    font-weight: 640;
    letter-spacing: -0.03em;
    line-height: 1;
  }
  .hv.sm {
    font-size: var(--fs-xl);
  }
  .hl {
    margin-left: 0.55rem;
    color: var(--text-2);
    font-size: var(--fs-md);
  }
  .legend {
    display: flex;
    flex-wrap: wrap;
    gap: 0.3rem 1.25rem;
    font-size: var(--fs-sm);
    color: var(--text-2);
  }
  .legend li {
    display: inline-flex;
    align-items: center;
    gap: 0.45rem;
  }
  .lv {
    color: var(--text);
    font-weight: 600;
  }
  .sw {
    width: 10px;
    height: 10px;
    border-radius: 2px;
    flex: none;
  }
  .sw.hollow {
    box-shadow: inset 0 0 0 1px var(--border-strong);
  }
  .rules {
    display: grid;
    gap: 0.5rem;
    padding-top: 0.85rem;
    border-top: 1px solid var(--border-soft);
    font-size: var(--fs-md);
    color: var(--text-2);
  }
  .rules li {
    display: flex;
    gap: 0.55rem;
    line-height: 1.5;
  }
  .rules :global(svg) {
    margin-top: 3px;
    color: var(--text-3);
  }
  .rules strong {
    color: var(--text);
    font-weight: 600;
  }
  .rules .bad {
    color: var(--text);
  }
  .rules .bad :global(svg) {
    color: var(--critical-ink);
  }
  .two {
    display: grid;
    grid-template-columns: minmax(0, 1fr) minmax(0, 1fr);
    gap: 1.125rem;
    align-items: start;
  }
  .kinds {
    display: grid;
    gap: 0.75rem;
    padding: 0.2rem 1.125rem 1.125rem;
  }
  .kinds dt {
    display: flex;
    align-items: center;
    gap: 0.5rem;
    font-weight: 600;
    font-size: var(--fs-md);
  }
  .kinds dd {
    padding-left: 1.15rem;
    color: var(--text-2);
    font-size: var(--fs-sm);
    line-height: 1.5;
  }
  .kinds dd.n {
    color: var(--text-3);
  }
  .quiet {
    color: var(--text-3);
    font-size: var(--fs-md);
  }
  .policy {
    display: grid;
    grid-template-columns: minmax(0, 3fr) minmax(0, 2fr);
  }
  .fields {
    display: grid;
    grid-template-columns: 1fr 1fr;
    gap: 1.25rem 1.5rem;
    padding: 1.125rem;
  }
  .num-in {
    display: flex;
    align-items: center;
    gap: 0.5rem;
    margin-bottom: 0.35rem;
    color: var(--text-2);
    font-size: var(--fs-md);
  }
  .num-in .input {
    width: 6.5rem;
  }
  .num-in :global(button[role='switch']) {
    margin-left: auto;
  }
  .says {
    display: flex;
    flex-direction: column;
    gap: 0.7rem;
    padding: 1.125rem;
    border-left: 1px solid var(--border-soft);
    background: var(--surface-2);
    border-radius: 0 0 var(--r-lg) 0;
    font-size: var(--fs-md);
    line-height: 1.6;
    color: var(--text-2);
  }
  .says strong {
    color: var(--text);
    font-weight: 600;
  }
  .verdict {
    display: flex;
    gap: 0.5rem;
    color: var(--text-2);
  }
  .verdict :global(svg) {
    flex: none;
    margin-top: 3px;
    color: var(--good);
  }
  .verdict.warn :global(svg) {
    color: var(--warning);
  }
  .linkbtn {
    border: 0;
    padding: 0;
    background: none;
    color: var(--ember-300);
    text-decoration: underline;
    text-underline-offset: 0.18em;
  }
  .card-head.wrap {
    flex-wrap: wrap;
  }
  .tfilters {
    display: flex;
    gap: 0.5rem;
    align-items: center;
  }
  .tfilters .select {
    width: auto;
  }
  .search {
    position: relative;
    color: var(--text-3);
  }
  .search :global(svg) {
    position: absolute;
    left: 0.55rem;
    top: 50%;
    transform: translateY(-50%);
    pointer-events: none;
  }
  .search .input {
    padding-left: 1.8rem;
    width: 15rem;
  }
  .sortb {
    display: inline-flex;
    align-items: center;
    gap: 0.25rem;
    border: 0;
    padding: 0;
    background: none;
    color: inherit;
    font: inherit;
    letter-spacing: inherit;
    text-transform: inherit;
  }
  .sortb:hover {
    color: var(--text);
  }
  .recs .kind {
    white-space: nowrap;
    width: 1%;
  }
  .recs .kind .sw {
    display: inline-block;
    margin-right: 0.5rem;
    vertical-align: -1px;
  }
  .recs .desc {
    max-width: 0;
    width: 50%;
  }
  .recs .desc span {
    display: block;
    font-size: var(--fs-sm);
  }
  .morerows {
    display: flex;
    align-items: center;
    justify-content: space-between;
    padding: 0.7rem 1.125rem;
    border-top: 1px solid var(--border-soft);
    font-size: var(--fs-sm);
  }
  .strong {
    font-weight: 600;
  }
  .nowrap {
    white-space: nowrap;
  }
  .badge.use {
    border-color: var(--ember-700);
    background: var(--ember-wash);
    color: var(--ember-200);
  }
  .recs .badge + .badge {
    margin-left: 0.25rem;
  }
  .loading {
    display: flex;
    align-items: center;
    justify-content: center;
    gap: 0.5rem;
    height: 40vh;
    color: var(--text-3);
  }
  @media (max-width: 1100px) {
    .two,
    .policy {
      grid-template-columns: minmax(0, 1fr);
    }
    .says {
      border-left: 0;
      border-top: 1px solid var(--border-soft);
      border-radius: 0 0 var(--r-lg) var(--r-lg);
    }
    .hide-m {
      display: none;
    }
  }
  @media (max-width: 720px) {
    .hide-s {
      display: none;
    }
    .fields {
      grid-template-columns: 1fr;
    }
    .search .input {
      width: 100%;
    }
    .tfilters {
      width: 100%;
    }
    .search {
      flex: 1;
    }
    .hv {
      font-size: var(--fs-2xl);
    }
    .right .hl {
      display: block;
      margin-left: 0;
    }
    .recs .desc {
      width: auto;
    }
  }
</style>
