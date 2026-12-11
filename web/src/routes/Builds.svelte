<script lang="ts">
  import { api, message } from '$lib/api/client'
  import type { BuildList, BuildStatus, BuildSummary, ProjectStats } from '$lib/api/types'
  import { app } from '$lib/app.svelte'
  import SparkBars from '$lib/charts/SparkBars.svelte'
  import BuildStatusBadge from '$lib/components/BuildStatusBadge.svelte'
  import EmptyState from '$lib/components/EmptyState.svelte'
  import Icon from '$lib/components/Icon.svelte'
  import RelTime from '$lib/components/RelTime.svelte'
  import Segmented from '$lib/components/Segmented.svelte'
  import StepStrip from '$lib/components/StepStrip.svelte'
  import { clock, duration, pct, platformLabel, plural, repoPath, shortRev } from '$lib/format'
  import { router } from '$lib/router.svelte'

  const PAGE = 40

  // Filters live in the URL so a filtered list can be linked and survives a reload.
  const q = $derived(router.query)
  const status = $derived((q.get('status') ?? '') as BuildStatus | '')
  const project = $derived(q.get('project') ?? '')
  const client = $derived(q.get('client') ?? '')
  const text = $derived(q.get('q') ?? '')
  const view = $derived(q.get('view') === 'projects' ? 'projects' : 'builds')
  const filtered = $derived(!!(status || project || client || text))

  let items = $state<BuildSummary[]>([])
  let total = $state(0)
  let cursor = $state<string | undefined>()
  let loading = $state(true)
  let more = $state(false)
  let failure = $state<string | null>(null)
  let projects = $state<ProjectStats[]>([])
  let search = $state('')
  let debounce: ReturnType<typeof setTimeout> | undefined

  $effect(() => {
    search = text
  })

  $effect(() => {
    // Refetch when a filter changes, and after the event stream reconnects.
    void app.epoch
    const params = { status, project, client, q: text, limit: PAGE }
    let stale = false
    loading = true
    api.get<BuildList>('/builds', params).then(
      (r) => {
        if (stale) return
        items = r.items
        total = r.total
        cursor = r.nextCursor
        failure = null
        loading = false
      },
      (e) => {
        if (stale) return
        failure = message(e)
        loading = false
      },
    )
    return () => (stale = true)
  })

  $effect(() => {
    void app.epoch
    api.get<{ items: ProjectStats[] }>('/projects').then((r) => (projects = r.items), () => {})
    if (!app.clientsLoaded) void app.loadClients().catch(() => {})
  })

  async function loadMore() {
    if (!cursor || more) return
    more = true
    try {
      const r = await api.get<BuildList>('/builds', { status, project, client, q: text, limit: PAGE, cursor })
      const have = new Set(items.map((b) => b.id))
      items.push(...r.items.filter((b) => !have.has(b.id)))
      cursor = r.nextCursor
      total = r.total
    } catch (e) {
      failure = message(e)
    } finally {
      more = false
    }
  }

  const matches = (b: BuildSummary) => (!status || b.status === status) && (!project || b.project === project) && (!client || b.clientId === client) && !text

  // Keep the visible rows live.
  $effect(() => {
    const offBuild = app.on<BuildSummary>('build', (b) => {
      const i = items.findIndex((x) => x.id === b.id)
      if (i >= 0) {
        if (status && b.status !== status) {
          items.splice(i, 1)
          total = Math.max(0, total - 1)
        } else items[i] = b
      } else if (b.status === 'running' && matches(b)) {
        items.unshift(b)
        total++
      }
    })
    const offGone = app.on<{ id: string }>('build.removed', ({ id }) => {
      const i = items.findIndex((x) => x.id === id)
      if (i >= 0) {
        items.splice(i, 1)
        total = Math.max(0, total - 1)
      }
    })
    return () => {
      offBuild()
      offGone()
    }
  })

  function onsearch() {
    clearTimeout(debounce)
    debounce = setTimeout(() => router.setQuery({ q: search.trim() || undefined }), 220)
  }

  const clientOptions = $derived([...app.clients.values()].filter((c) => c.builds > 0 || c.id === client).sort((a, b) => a.name.localeCompare(b.name)))
  const el = (b: BuildSummary) => (b.status === 'running' ? clock(app.elapsed(b)) : duration(b.durationMs))
</script>

<div class="page">
  <div class="toolbar">
    <Segmented
      label="View"
      value={view}
      options={[
        { value: 'builds', label: 'Builds', icon: 'layers' },
        { value: 'projects', label: 'Projects', icon: 'chart' },
      ]}
      onchange={(v) => router.setQuery({ view: v === 'projects' ? 'projects' : undefined }, { replace: false })}
    />
    {#if view === 'builds'}
      <div class="filters">
        <div class="search">
          <Icon name="search" size={15} />
          <input class="input" type="search" placeholder="Search project, revision, client, error…" aria-label="Search builds" bind:value={search} oninput={onsearch} />
        </div>
        <select class="select" aria-label="Status" value={status} onchange={(e) => router.setQuery({ status: e.currentTarget.value || undefined })}>
          <option value="">Any status</option>
          <option value="running">Running</option>
          <option value="succeeded">Succeeded</option>
          <option value="failed">Failed</option>
          <option value="canceled">Canceled</option>
        </select>
        <select class="select" aria-label="Project" value={project} onchange={(e) => router.setQuery({ project: e.currentTarget.value || undefined })}>
          <option value="">Any project</option>
          {#each projects as p (p.project)}<option value={p.project}>{p.project}</option>{/each}
          {#if project && !projects.some((p) => p.project === project)}<option value={project}>{project}</option>{/if}
        </select>
        <select class="select" aria-label="Client" value={client} onchange={(e) => router.setQuery({ client: e.currentTarget.value || undefined })}>
          <option value="">Any client</option>
          {#each clientOptions as c (c.id)}<option value={c.id}>{c.name}</option>{/each}
        </select>
        {#if filtered}
          <button class="btn ghost" onclick={() => router.setQuery({ status: undefined, project: undefined, client: undefined, q: undefined })}><Icon name="x" size={14} /> Clear</button>
        {/if}
      </div>
    {/if}
  </div>

  {#if view === 'projects'}
    {#if projects.length}
      <div class="projects">
        {#each projects as p (p.project)}
          <article class="card proj">
            <header>
              <div class="grow" style="min-width:0">
                <h2 class="truncate"><a href="/builds?project={encodeURIComponent(p.project)}">{p.project}</a></h2>
                <p class="mono faint truncate" title={p.source}>{repoPath(p.source) || '–'}</p>
              </div>
              <BuildStatusBadge status={p.lastStatus} />
            </header>
            <dl>
              <div><dt>Median build</dt><dd>{p.medianDurationMs ? duration(p.medianDurationMs) : '–'}</dd></div>
              <div><dt>Success</dt><dd>{pct(p.succeeded + p.failed ? p.succeeded / (p.succeeded + p.failed) : undefined)}</dd></div>
              <div><dt>Cache hits</dt><dd>{pct(p.cacheHitRate)}</dd></div>
              <div><dt>Builds</dt><dd class="num">{p.builds}</dd></div>
            </dl>
            <footer>
              <div>
                <p class="eyebrow">Recent durations</p>
                <SparkBars items={p.recent} />
              </div>
              <p class="last">Last built <RelTime at={p.lastBuildAt} /><br /><span class="faint">{p.platforms.map(platformLabel).join(', ')}</span></p>
            </footer>
          </article>
        {/each}
      </div>
      <p class="legend-note faint"><span class="sw" style:background="#d7c4b4"></span> succeeded <span class="sw" style:background="#dc3c3d"></span> did not succeed (also marked underneath). Bar height is build duration; select a bar to open that build.</p>
    {:else}
      <div class="card"><EmptyState icon="chart" title="No projects yet">Projects appear here once builds have run. Kiln names them after the repository a build came from.</EmptyState></div>
    {/if}
  {:else}
    <section class="card" class:dim={loading && items.length > 0}>
      {#if failure}
        <EmptyState icon="error" title="Could not load builds">{failure}</EmptyState>
      {:else if items.length}
        <div class="table-wrap">
          <table class="table">
            <thead>
              <tr>
                <th>Status</th>
                <th>Project</th>
                <th class="hide-m">Revision</th>
                <th class="hide-m">Client</th>
                <th class="steps hide-s">Steps</th>
                <th class="r">Duration</th>
                <th class="r hide-s">Started</th>
              </tr>
            </thead>
            <tbody>
              {#each items as b (b.id)}
                <tr class="clickable" data-build-row onclick={() => router.navigate(`/builds/${b.id}`)}>
                  <td class="st"><BuildStatusBadge status={b.status} /></td>
                  <td class="pj">
                    <a href="/builds/{b.id}" class="truncate" onclick={(e) => e.stopPropagation()}>{b.project}{#if b.target}<span class="tgt">→ {b.target}</span>{/if}</a>
                    {#if b.status === 'failed' && b.error}<span class="err truncate" title={b.error}>{b.error}</span>{/if}
                    <span class="sub show-s"><RelTime at={b.startedAt} /> · {b.clientName ?? 'unknown'}</span>
                  </td>
                  <td class="hide-m"><span class="tag" title={b.revision}>{shortRev(b.revision) || '–'}{b.dirty ? '*' : ''}</span></td>
                  <td class="hide-m muted nowrap">{b.clientName ?? '–'}</td>
                  <td class="steps hide-s">
                    <div class="sc">
                      <StepStrip steps={b.steps} frozen={app.engine?.frozen && b.status === 'running'} />
                      <span class="num faint">{b.steps.completed}/{b.steps.total} · {b.steps.cached} cached</span>
                    </div>
                  </td>
                  <td class="r du">
                    <span class="num" class:live={b.status === 'running'}>{el(b)}</span>
                    {#if b.typicalDurationMs && b.status !== 'canceled'}<span class="typ num faint">usually {duration(b.typicalDurationMs)}</span>{/if}
                  </td>
                  <td class="r hide-s muted nowrap"><RelTime at={b.startedAt} /></td>
                </tr>
              {/each}
            </tbody>
          </table>
        </div>
        <footer class="more">
          <span class="faint num">Showing {items.length} of {plural(total, 'build')}</span>
          {#if cursor}<button class="btn" onclick={loadMore} disabled={more}>{#if more}<Icon name="refresh" class="spin" size={14} />{/if} Show more</button>{/if}
        </footer>
      {:else if loading}
        <div class="loading"><Icon name="refresh" class="spin" /> Loading builds…</div>
      {:else if filtered}
        <EmptyState icon="filter" title="No builds match these filters">
          Try a different status, project or search.
          {#snippet action()}<button class="btn" onclick={() => router.setQuery({ status: undefined, project: undefined, client: undefined, q: undefined })}>Clear filters</button>{/snippet}
        </EmptyState>
      {:else}
        <EmptyState icon="layers" title="No builds yet">
          Builds show up here as soon as a connected workstation starts one.
          {#snippet action()}<a class="btn primary" href="/clients/new"><Icon name="plus" size={14} /> Connect a workstation</a>{/snippet}
        </EmptyState>
      {/if}
    </section>
  {/if}
</div>

<style>
  .toolbar {
    display: flex;
    align-items: center;
    gap: 0.75rem;
    flex-wrap: wrap;
  }
  .filters {
    display: flex;
    align-items: center;
    gap: 0.5rem;
    flex: 1;
    min-width: 0;
    flex-wrap: wrap;
  }
  .search {
    position: relative;
    flex: 1 1 16rem;
    max-width: 26rem;
    min-width: 12rem;
    color: var(--text-3);
  }
  .search :global(svg) {
    position: absolute;
    left: 0.65rem;
    top: 50%;
    transform: translateY(-50%);
    pointer-events: none;
  }
  .search .input {
    padding-left: 2.1rem;
  }
  .filters .select {
    width: auto;
    min-width: 8.5rem;
    flex: 0 1 auto;
  }
  .dim {
    opacity: 0.6;
    transition: opacity 0.15s;
  }
  .st {
    width: 1%;
    white-space: nowrap;
  }
  .pj {
    max-width: 0;
    width: 36%;
  }
  .pj a {
    display: block;
    font-weight: 620;
  }
  .pj a:hover {
    color: var(--ember-200);
  }
  .tgt {
    margin-left: 0.4em;
    color: var(--text-3);
    font-weight: 500;
  }
  .err {
    display: block;
    font-size: var(--fs-sm);
    color: var(--critical-ink);
    font-family: var(--font-mono);
  }
  .sub {
    display: none;
    font-size: var(--fs-sm);
    color: var(--text-3);
  }
  .steps {
    width: 24%;
    min-width: 11rem;
  }
  .sc {
    display: flex;
    flex-direction: column;
    gap: 0.3rem;
    font-size: var(--fs-xs);
  }
  .du {
    white-space: nowrap;
  }
  .du .num:first-child {
    display: block;
    font-weight: 600;
  }
  .du .live {
    color: var(--ember-300);
  }
  .typ {
    display: block;
    font-size: var(--fs-xs);
  }
  .nowrap {
    white-space: nowrap;
  }
  .more {
    display: flex;
    align-items: center;
    justify-content: space-between;
    gap: 1rem;
    padding: 0.7rem 1.125rem;
    border-top: 1px solid var(--border-soft);
    font-size: var(--fs-sm);
  }
  .loading {
    display: flex;
    align-items: center;
    justify-content: center;
    gap: 0.5rem;
    padding: 3rem;
    color: var(--text-3);
  }

  .projects {
    display: grid;
    grid-template-columns: repeat(auto-fill, minmax(330px, 1fr));
    gap: 1.125rem;
  }
  .proj {
    display: flex;
    flex-direction: column;
  }
  .proj header {
    display: flex;
    align-items: flex-start;
    gap: 0.75rem;
    padding: 1rem 1.125rem 0.75rem;
  }
  .proj h2 a:hover {
    color: var(--ember-200);
  }
  .proj header p {
    font-size: var(--fs-sm);
    margin-top: 0.1rem;
  }
  .proj dl {
    display: grid;
    grid-template-columns: repeat(4, auto);
    justify-content: space-between;
    gap: 0.5rem;
    padding: 0.25rem 1.125rem 0.9rem;
  }
  .proj dt {
    font-size: var(--fs-xs);
    color: var(--text-3);
    font-weight: 600;
  }
  .proj dd {
    font-size: var(--fs-lg);
    font-weight: 620;
    letter-spacing: -0.01em;
  }
  .proj footer {
    display: flex;
    align-items: flex-end;
    justify-content: space-between;
    gap: 1rem;
    margin-top: auto;
    padding: 0.8rem 1.125rem 1rem;
    border-top: 1px solid var(--border-soft);
  }
  .proj .eyebrow {
    margin-bottom: 0.4rem;
  }
  .last {
    text-align: right;
    font-size: var(--fs-sm);
    color: var(--text-2);
    line-height: 1.5;
  }
  .legend-note {
    display: flex;
    align-items: center;
    gap: 0.4rem;
    flex-wrap: wrap;
    font-size: var(--fs-sm);
  }
  .legend-note .sw {
    width: 8px;
    height: 8px;
    border-radius: 2px;
    margin-left: 0.4rem;
  }
  .legend-note .sw:first-child {
    margin-left: 0;
  }

  @media (max-width: 1100px) {
    .hide-m {
      display: none;
    }
  }
  @media (max-width: 720px) {
    .hide-s {
      display: none;
    }
    .sub {
      display: block;
    }
    .pj {
      width: auto;
    }
    .filters .select {
      flex: 1 1 30%;
      min-width: 0;
    }
    .search {
      flex-basis: 100%;
      max-width: none;
    }
    .projects {
      grid-template-columns: minmax(0, 1fr);
    }
  }
</style>
