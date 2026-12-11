<script lang="ts">
  import { api } from '$lib/api/client'
  import type { ActivityEvent, ActivityList, BuildDetail, BuildSummary } from '$lib/api/types'
  import { app } from '$lib/app.svelte'
  import ChartFrame, { type LegendItem, type TableView } from '$lib/charts/ChartFrame.svelte'
  import DayColumns from '$lib/charts/DayColumns.svelte'
  import LineChart from '$lib/charts/LineChart.svelte'
  import { ACCENT, MARK, MUTED } from '$lib/charts/palette'
  import { niceBytesAxis } from '$lib/charts/scale'
  import SegmentedBar from '$lib/charts/SegmentedBar.svelte'
  import BuildStatusBadge from '$lib/components/BuildStatusBadge.svelte'
  import EmptyState from '$lib/components/EmptyState.svelte'
  import Icon from '$lib/components/Icon.svelte'
  import RelTime from '$lib/components/RelTime.svelte'
  import StatTile from '$lib/components/StatTile.svelte'
  import StepStrip from '$lib/components/StepStrip.svelte'
  import { bytes, clock, day, duration, durationCoarse, mem, pct, platformLabel, plural, shortRev, sig, splitStep, timeSec } from '$lib/format'
  import Hero from './overview/Hero.svelte'

  // ── running builds: what each one is doing right now ──
  let details = $state<Record<string, BuildDetail>>({})
  // Only a change in *which* builds run restarts polling; progress events alone do not.
  const activeIds = $derived(app.activeBuilds.slice(0, 4).map((b) => b.id).join(','))
  $effect(() => {
    const ids = activeIds ? activeIds.split(',') : []
    for (const k of Object.keys(details)) if (!ids.includes(k)) delete details[k]
    if (!ids.length) return
    let stop = false
    const load = async () => {
      for (const id of ids) {
        try {
          const d = await api.get<BuildDetail>(`/builds/${id}`)
          if (!stop) details[id] = d
        } catch {
          // The build may just have finished; the next overview refresh sorts it out.
        }
      }
    }
    void load()
    const t = setInterval(load, 2500)
    return () => {
      stop = true
      clearInterval(t)
    }
  })

  function nowRunning(b: BuildSummary) {
    return (details[b.id]?.stepList ?? []).filter((s) => s.status === 'running')
  }

  function eta(b: BuildSummary): string | null {
    if (app.engine?.frozen) return 'frozen'
    if (!b.typicalDurationMs) return null
    const left = b.typicalDurationMs - app.elapsed(b)
    if (left > 45_000) return `about ${durationCoarse(left)} left`
    if (left > -45_000) return 'nearly done'
    return `${durationCoarse(-left)} longer than usual`
  }

  // ── activity tail ──
  let fetched = $state<ActivityEvent[]>([])
  $effect(() => {
    void app.epoch
    api.get<ActivityList>('/activity', { limit: 6 }).then((r) => (fetched = r.items), () => {})
    if (!app.clientsLoaded) void app.loadClients().catch(() => {})
  })
  const activity = $derived.by(() => {
    const seen = new Set<string>()
    return [...app.activity, ...fetched].filter((a) => !seen.has(a.id) && seen.add(a.id)).slice(0, 6)
  })

  // ── charts ──
  const times = $derived(app.samples.map((s) => s.t))
  const cores = $derived(app.node?.cpus ?? app.limits?.cpu.totalCores ?? 1)
  const cpuAxis = $derived.by(() => {
    const step = cores <= 4 ? 1 : cores <= 8 ? 2 : cores <= 20 ? 5 : cores <= 48 ? 12 : 32
    const ticks: number[] = []
    for (let v = 0; v < cores; v += step) ticks.push(v)
    ticks.push(cores)
    return { max: cores, ticks }
  })
  const cpuSeries = $derived([
    { id: 'builds', label: 'Builds', color: ACCENT, values: app.samples.map((s) => s.cpu), area: true },
    { id: 'host', label: 'Whole server', color: MUTED, values: app.samples.map((s) => s.hostCpu * cores) },
  ])
  const memTotal = $derived(app.limits?.memory.hostTotalBytes ?? app.node?.memoryBytes ?? 1)
  const memAxis = $derived(niceBytesAxis(memTotal, 1024, 4))
  const memSeries = $derived([
    { id: 'builds', label: 'Builds', color: ACCENT, values: app.samples.map((s) => s.mem), area: true },
    { id: 'host', label: 'Whole server', color: MUTED, values: app.samples.map((s) => Math.max(0, memTotal - s.hostMemAvail)) },
  ])
  const lastSample = $derived(app.samples[app.samples.length - 1])
  const gib = (v: number) => `${sig(v / 1024 ** 3)}`
  const cpuLimit = $derived(app.limits?.cpu.limitCores)
  const memLimit = $derived(app.limits?.memory.limitBytes)
  const cpuLegend = $derived<LegendItem[]>([
    { label: 'Builds', color: ACCENT, kind: 'line', value: lastSample ? lastSample.cpu.toFixed(1) : undefined },
    { label: 'Whole server', color: MUTED, kind: 'line', value: lastSample ? (lastSample.hostCpu * cores).toFixed(1) : undefined },
    ...(cpuLimit ? [{ label: 'Limit for builds', color: 'var(--text-2)', kind: 'dash' as const, value: sig(cpuLimit) }] : []),
  ])
  const memLegend = $derived<LegendItem[]>([
    { label: 'Builds', color: ACCENT, kind: 'line', value: lastSample ? mem(lastSample.mem) : undefined },
    { label: 'Whole server', color: MUTED, kind: 'line', value: lastSample ? mem(memTotal - lastSample.hostMemAvail) : undefined },
    ...(memLimit ? [{ label: 'Limit for builds', color: 'var(--text-2)', kind: 'dash' as const, value: mem(memLimit) }] : []),
  ])

  const cpuTable = (): TableView => ({
    columns: ['Time', 'Builds (cores)', 'Whole server (cores)'],
    numeric: [1, 2],
    rows: app.samples.filter((_, i) => i % 5 === 0).reverse().map((s) => [timeSec(s.t), s.cpu.toFixed(1), (s.hostCpu * cores).toFixed(1)]),
  })
  const memTable = (): TableView => ({
    columns: ['Time', 'Builds', 'Whole server'],
    numeric: [1, 2],
    rows: app.samples.filter((_, i) => i % 5 === 0).reverse().map((s) => [timeSec(s.t), mem(s.mem), mem(memTotal - s.hostMemAvail)]),
  })
  const weekTable = (): TableView => ({
    columns: ['Day', 'Builds', 'Succeeded', 'Failed', 'Canceled', 'Build time'],
    numeric: [1, 2, 3, 4, 5],
    rows: app.week.map((d) => [day(`${d.date}T12:00:00`), d.builds, d.succeeded, d.failed, d.canceled, durationCoarse(d.durationMs)]),
  })

  // ── stats ──
  const week = $derived.by(() => {
    const w = app.week
    const sum = (f: (d: (typeof w)[number]) => number) => w.reduce((s, d) => s + f(d), 0)
    const ok = sum((d) => d.succeeded)
    const bad = sum((d) => d.failed)
    const cached = sum((d) => d.cachedSteps)
    const steps = sum((d) => d.totalSteps)
    return { builds: sum((d) => d.builds), ok, bad, cached, steps, ms: sum((d) => d.durationMs), success: ok + bad ? ok / (ok + bad) : undefined, hits: steps ? cached / steps : undefined }
  })
  const today = $derived(app.today)

  // ── disk ──
  const diskParts = $derived.by(() => {
    const d = app.disk
    const c = app.cache
    if (!d || !c) return []
    return [
      { id: 'other', label: 'Everything else on the server', value: Math.max(0, d.usedBytes - c.totalBytes), color: MUTED },
      { id: 'cache', label: 'Kiln build cache', value: c.totalBytes, color: ACCENT },
      { id: 'free', label: 'Free', value: d.freeBytes, color: 'transparent', hollow: true },
    ]
  })

  // ── alerts ──
  let dismissed = $state<string[]>([])
  const notices = $derived(app.alerts.filter((a) => a.level !== 'error' && a.id !== 'no-clients' && !dismissed.includes(a.id)))
  const fresh = $derived(app.loaded && app.clientCounts.total === 0)
  const connected = $derived([...app.clients.values()].filter((c) => c.connections > 0))
</script>

<div class="page">
  {#each notices as a (a.id)}
    <div class="notice {a.level}" role="status">
      <Icon name={a.level === 'warn' ? 'alert' : 'info'} size={16} />
      <span class="grow"><strong>{a.title}.</strong> {a.message}</span>
      {#if a.href}<a class="btn sm" href={a.href}>Open</a>{/if}
      <button class="btn ghost icon sm" onclick={() => dismissed.push(a.id)} aria-label="Dismiss"><Icon name="x" size={14} /></button>
    </div>
  {/each}

  <Hero />

  {#if fresh}
    <section class="card onboard">
      <div class="ob-text">
        <p class="eyebrow">Getting started</p>
        <h2>Connect your first workstation</h2>
        <p class="muted">Kiln is running and has nothing to fire yet. Give a workstation a certificate and its <code>docker buildx</code> and <code>start-cli s9pk pack</code> builds for <strong>{app.node ? platformLabel(app.node.platform) : 'this architecture'}</strong> run here natively instead of under emulation.</p>
        <a class="btn primary lg" href="/clients/new"><Icon name="plus" /> Connect a workstation</a>
      </div>
      <ol class="steps">
        <li><span class="n">1</span><div><strong>Name it</strong><p>Each workstation gets its own certificate, so you can see who built what and revoke one without touching the others.</p></div></li>
        <li><span class="n">2</span><div><strong>Paste one command there</strong><p>It makes a private key on the workstation, has this server sign it, and adds the server to a buildx builder called <code>kiln</code>.</p></div></li>
        <li><span class="n">3</span><div><strong>Build as usual</strong><p>Set <code>BUILDX_BUILDER=kiln</code>. Nothing else about your project changes.</p></div></li>
      </ol>
    </section>
  {:else}
    <div class="cols">
      <div class="col">
      <section class="card firing">
        <div class="card-head">
          <h2>In the kiln</h2>
          <a class="link-quiet" href="/builds?status=running">{plural(app.activeBuilds.length, 'running build')}</a>
        </div>
        {#if app.activeBuilds.length}
          <ul class="runs">
            {#each app.activeBuilds as b (b.id)}
              {@const steps = nowRunning(b)}
              <li>
                <a class="run" href="/builds/{b.id}">
                  <div class="r1">
                    <span class="proj truncate">{b.project}{#if b.target}<span class="tgt">→ {b.target}</span>{/if}</span>
                    <span class="el num" title="Elapsed">{clock(app.elapsed(b))}</span>
                  </div>
                  <div class="r2">
                    <span class="truncate"><Icon name="laptop" size={13} /> {b.clientName ?? 'unknown client'}</span>
                    {#each b.platforms as p (p)}<span class="tag">{platformLabel(p)}</span>{/each}
                    {#if b.revision}<span class="tag">{shortRev(b.revision)}{b.dirty ? '*' : ''}</span>{/if}
                    <span class="grow"></span>
                    {#if eta(b)}<span class="eta">{eta(b)}</span>{/if}
                  </div>
                  <StepStrip steps={b.steps} frozen={app.engine?.frozen} />
                  <div class="r3">
                    <span class="num">{b.steps.completed}/{b.steps.total} steps</span>
                    <span class="faint">· {b.steps.cached} from cache</span>
                    {#if steps.length}
                      <span class="now truncate mono" title={steps.map((s) => s.name).join('\n')}>
                        {#if splitStep(steps[0]!.name).prefix}<span class="pos">{splitStep(steps[0]!.name).prefix}</span>{/if}
                        {splitStep(steps[0]!.name).rest}
                      </span>
                      {#if steps.length > 1}<span class="faint">+{steps.length - 1}</span>{/if}
                    {/if}
                  </div>
                </a>
              </li>
            {/each}
          </ul>
        {:else}
          <EmptyState icon="flame" title="Nothing is firing" compact>
            {#if app.engine?.gateClosed}New builds are being refused while paused.{:else}Builds sent by your workstations show up here the moment they start.{/if}
          </EmptyState>
        {/if}
      </section>

      <section class="card charts">
        <ChartFrame title="CPU used by builds" subtitle="Cores, last 5 minutes" table={cpuTable} legend={cpuLegend}>
          <LineChart {times} series={cpuSeries} axis={cpuAxis} format={(v) => `${v.toFixed(1)} cores`} tickFormat={(v) => String(v)} thresholds={cpuLimit ? [{ value: cpuLimit, label: 'Limit for builds' }] : []} height={148} ariaLabel="CPU cores used by builds and by the whole server over the last five minutes" />
        </ChartFrame>
        <ChartFrame title="Memory used by builds" subtitle="GiB, last 5 minutes" table={memTable} legend={memLegend}>
          <LineChart {times} series={memSeries} axis={memAxis} format={(v) => mem(v)} tickFormat={gib} thresholds={memLimit ? [{ value: memLimit, label: 'Limit for builds' }] : []} height={148} ariaLabel="Memory used by builds and by the whole server over the last five minutes" />
        </ChartFrame>
      </section>

      <section class="card recent">
        <div class="card-head">
          <h2>Recent builds</h2>
          <a class="link-quiet" href="/builds">All builds <Icon name="arrow-right" size={13} /></a>
        </div>
        {#if app.recentBuilds.length}
          <ul class="list">
            {#each app.recentBuilds as b (b.id)}
              <li>
                <a href="/builds/{b.id}">
                  <BuildStatusBadge status={b.status} compact />
                  <span class="proj truncate">{b.project}{#if b.target}<span class="tgt">→ {b.target}</span>{/if}</span>
                  <span class="tag hide-s">{shortRev(b.revision)}{b.dirty ? '*' : ''}</span>
                  <span class="who truncate hide-s">{b.clientName ?? ''}</span>
                  <span class="dur num">{duration(b.durationMs)}</span>
                  <span class="when"><RelTime at={b.completedAt ?? b.startedAt} /></span>
                </a>
              </li>
            {/each}
          </ul>
        {:else}
          <EmptyState icon="layers" title="No builds yet" compact>Finished builds are listed here.</EmptyState>
        {/if}
      </section>
      </div>

      <div class="col">
      <section class="card stats">
        <div class="tiles">
          <StatTile label="Builds today" value={String(today?.builds ?? 0)} context={today?.builds ? `${today.succeeded} succeeded · ${today.failed} failed${today.canceled ? ` · ${today.canceled} canceled` : ''}` : 'None yet today'} href="/builds" />
          <StatTile label="Success rate, 7 days" value={pct(week.success)} context={week.success === undefined ? 'No finished builds' : `${week.ok} of ${week.ok + week.bad} finished builds`} href="/builds?view=projects" />
          <StatTile label="Cache hits, 7 days" value={pct(week.hits)} context={week.steps ? `${week.cached} of ${week.steps} steps reused` : 'No steps yet'} href="/storage" />
          <StatTile label="Build time, 7 days" value={durationCoarse(week.ms).split(' ')[0]!} unit={durationCoarse(week.ms).split(' ')[1]} context={week.builds ? `${duration(week.ms / week.builds)} per build on average` : 'No builds yet'} />
        </div>
        <div class="week">
          <ChartFrame title="Builds per day" subtitle="Last 7 days" table={weekTable} legend={[{ label: 'Succeeded', color: MARK.done }, { label: 'Failed', color: MARK.failed }, { label: 'Canceled', color: MARK.canceled, kind: 'hollow' }]}>
            <DayColumns days={app.week} height={132} />
          </ChartFrame>
        </div>
      </section>

        <section class="card">
          <div class="card-head">
            <h2>Disk</h2>
            <a class="link-quiet" href="/storage">Manage space <Icon name="arrow-right" size={13} /></a>
          </div>
          <div class="card-pad disk">
            {#if app.disk && app.cache}
              <SegmentedBar parts={diskParts} format={bytes} ariaLabel="How the server's data disk is used" />
              <dl class="kv">
                <div><dt><span class="sw" style:background={ACCENT}></span>Kiln build cache</dt><dd class="num">{bytes(app.cache.totalBytes)}</dd></div>
                <div><dt><span class="sw" style:background={MUTED}></span>Everything else</dt><dd class="num">{bytes(Math.max(0, app.disk.usedBytes - app.cache.totalBytes))}</dd></div>
                <div><dt><span class="sw hollow"></span>Free</dt><dd class="num">{bytes(app.disk.freeBytes)} <span class="faint">of {bytes(app.disk.totalBytes)}</span></dd></div>
              </dl>
              <p class="foot-note"><Icon name="trash" size={13} /> {bytes(app.cache.reclaimableBytes)} of the cache can be freed without affecting running builds.</p>
            {/if}
          </div>
        </section>

        <section class="card">
          <div class="card-head">
            <h2>Workstations</h2>
            <a class="link-quiet" href="/clients">{app.clientCounts.active} enrolled{app.clientCounts.pending ? ` · ${app.clientCounts.pending} pending` : ''} <Icon name="arrow-right" size={13} /></a>
          </div>
          {#if connected.length}
            <ul class="list ws">
              {#each connected as c (c.id)}
                <li>
                  <a href="/clients?focus={c.id}">
                    <span class="live" title="Connected"></span>
                    <span class="proj truncate">{c.name}</span>
                    <span class="who mono">{c.lastAddr ?? ''}</span>
                    <span class="when">{plural(c.connections, 'connection')}</span>
                  </a>
                </li>
              {/each}
            </ul>
          {:else}
            <p class="quiet">No workstation is connected right now.</p>
          {/if}
        </section>

        <section class="card">
          <div class="card-head">
            <h2>Latest activity</h2>
            <a class="link-quiet" href="/activity">Everything <Icon name="arrow-right" size={13} /></a>
          </div>
          <ul class="feed">
            {#each activity as a (a.id)}
              <li class={a.level}>
                <span class="dot"></span>
                <span class="msg">{a.message}</span>
                <span class="when"><RelTime at={a.at} /></span>
              </li>
            {:else}
              <li class="quiet">Nothing has happened yet.</li>
            {/each}
          </ul>
        </section>
      </div>
    </div>
  {/if}
</div>

<style>
  .cols {
    display: grid;
    grid-template-columns: minmax(0, 7fr) minmax(0, 5fr);
    gap: 1.125rem;
    align-items: start;
  }
  .col {
    display: flex;
    flex-direction: column;
    gap: 1.125rem;
    min-width: 0;
  }
  .charts {
    display: grid;
    grid-template-columns: minmax(0, 1fr) minmax(0, 1fr);
  }
  .charts > :global(figure + figure) {
    border-left: 1px solid var(--border-soft);
  }
  .tiles {
    display: grid;
    grid-template-columns: 1fr 1fr;
    border-bottom: 1px solid var(--border-soft);
  }
  .tiles :global(.tile) {
    border-bottom: 1px solid var(--border-soft);
    justify-content: center;
  }
  .tiles :global(.tile:nth-child(odd)) {
    border-right: 1px solid var(--border-soft);
  }
  .tiles :global(.tile:nth-last-child(-n + 2)) {
    border-bottom: 0;
  }
  .link-quiet {
    display: inline-flex;
    align-items: center;
    gap: 0.3rem;
    font-size: var(--fs-sm);
    color: var(--text-2);
    font-weight: 550;
    white-space: nowrap;
  }
  .link-quiet:hover {
    color: var(--ember-300);
  }

  /* notices */
  .notice {
    display: flex;
    align-items: center;
    gap: 0.65rem;
    padding: 0.55rem 0.6rem 0.55rem 0.9rem;
    border-radius: var(--r-md);
    border: 1px solid var(--border);
    background: var(--surface-1);
    font-size: var(--fs-md);
  }
  .notice.warn {
    border-color: rgb(251 179 21 / 0.4);
    background: var(--warning-wash);
  }
  .notice.warn > :global(svg) {
    color: var(--warning);
  }
  .notice.info > :global(svg) {
    color: var(--cool-light);
  }

  /* running builds */
  .runs li + li {
    border-top: 1px solid var(--border-soft);
  }
  .run {
    display: flex;
    flex-direction: column;
    gap: 0.5rem;
    padding: 0.9rem 1.125rem 0.95rem;
    transition: background 0.12s;
  }
  .run:hover {
    background: rgb(255 240 228 / 0.025);
  }
  .r1 {
    display: flex;
    align-items: baseline;
    justify-content: space-between;
    gap: 1rem;
  }
  .proj {
    font-weight: 620;
  }
  .r1 .proj {
    font-size: var(--fs-lg);
    letter-spacing: -0.01em;
  }
  .tgt {
    margin-left: 0.4em;
    color: var(--text-3);
    font-weight: 500;
  }
  .el {
    font-size: var(--fs-lg);
    font-weight: 600;
    color: var(--ember-300);
  }
  .r2 {
    display: flex;
    align-items: center;
    gap: 0.45rem;
    font-size: var(--fs-sm);
    color: var(--text-2);
    min-width: 0;
  }
  .r2 > .truncate {
    display: inline-flex;
    align-items: center;
    gap: 0.35rem;
  }
  .eta {
    color: var(--text-2);
    white-space: nowrap;
  }
  .r3 {
    display: flex;
    align-items: center;
    gap: 0.45rem;
    font-size: var(--fs-sm);
    color: var(--text-2);
    min-width: 0;
  }
  .now {
    flex: 1;
    margin-left: 0.4rem;
    padding-left: 0.75rem;
    border-left: 1px solid var(--border);
    color: var(--text-2);
  }
  .pos {
    color: var(--ember-300);
    margin-right: 0.35rem;
  }

  /* lists */
  .list li + li {
    border-top: 1px solid var(--border-soft);
  }
  .list a {
    display: grid;
    grid-template-columns: auto minmax(0, 1fr) auto minmax(0, 6.5rem) 4.6rem 5.4rem;
    align-items: center;
    gap: 0.7rem;
    padding: 0.55rem 1.125rem;
    font-size: var(--fs-md);
    transition: background 0.12s;
  }
  .list a:hover {
    background: rgb(255 240 228 / 0.025);
  }
  .list.ws a {
    grid-template-columns: auto minmax(0, 1fr) auto auto;
  }
  .who {
    color: var(--text-2);
    font-size: var(--fs-sm);
  }
  .dur {
    text-align: right;
    font-weight: 550;
  }
  .when {
    text-align: right;
    color: var(--text-3);
    font-size: var(--fs-sm);
    white-space: nowrap;
  }
  .live {
    width: 8px;
    height: 8px;
    border-radius: 50%;
    background: var(--good);
    box-shadow: 0 0 0 3px var(--good-wash);
  }
  .quiet {
    padding: 1rem 1.125rem;
    color: var(--text-3);
    font-size: var(--fs-md);
  }

  /* disk */
  .disk {
    display: flex;
    flex-direction: column;
    gap: 0.8rem;
  }
  .kv {
    display: grid;
    gap: 0.35rem;
    font-size: var(--fs-md);
  }
  .kv > div {
    display: flex;
    justify-content: space-between;
    gap: 1rem;
  }
  .kv dt {
    display: flex;
    align-items: center;
    gap: 0.5rem;
    color: var(--text-2);
  }
  .kv dd {
    font-weight: 600;
  }
  .kv dd .faint {
    font-weight: 450;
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
  .foot-note {
    display: flex;
    align-items: center;
    gap: 0.4rem;
    padding-top: 0.7rem;
    border-top: 1px solid var(--border-soft);
    font-size: var(--fs-sm);
    color: var(--text-2);
  }
  .foot-note :global(svg) {
    color: var(--text-3);
  }

  /* feed */
  .feed {
    padding: 0.35rem 0;
  }
  .feed li {
    display: grid;
    grid-template-columns: auto minmax(0, 1fr) auto;
    align-items: baseline;
    gap: 0.6rem;
    padding: 0.4rem 1.125rem;
    font-size: var(--fs-md);
  }
  .feed .dot {
    width: 6px;
    height: 6px;
    border-radius: 50%;
    background: var(--text-3);
    transform: translateY(-1px);
  }
  .feed .warn .dot {
    background: var(--warning);
  }
  .feed .error .dot {
    background: var(--critical);
  }
  .feed .msg {
    color: var(--text-2);
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }

  /* onboarding */
  .onboard {
    display: grid;
    grid-template-columns: minmax(0, 1fr) minmax(0, 1.1fr);
    gap: 2.5rem;
    padding: 2rem;
    align-items: center;
    background:
      radial-gradient(500px 240px at 0% 0%, var(--ember-wash), transparent 70%),
      var(--surface-1);
  }
  .ob-text {
    display: flex;
    flex-direction: column;
    align-items: flex-start;
    gap: 0.8rem;
  }
  .ob-text h2 {
    font-size: var(--fs-2xl);
    letter-spacing: -0.02em;
  }
  .ob-text .muted {
    line-height: 1.6;
    max-width: 52ch;
  }
  .ob-text strong {
    color: var(--text);
    font-weight: 600;
  }
  .steps {
    display: grid;
    gap: 1.1rem;
  }
  .steps li {
    display: grid;
    grid-template-columns: auto 1fr;
    gap: 0.9rem;
  }
  .steps .n {
    display: grid;
    place-items: center;
    width: 1.75rem;
    height: 1.75rem;
    border-radius: 50%;
    border: 1px solid var(--ember-600);
    background: var(--ember-wash);
    color: var(--ember-300);
    font-weight: 700;
    font-size: var(--fs-md);
  }
  .steps p {
    margin-top: 0.15rem;
    color: var(--text-2);
    font-size: var(--fs-md);
    line-height: 1.55;
  }

  @media (max-width: 1100px) {
    .cols,
    .onboard {
      grid-template-columns: minmax(0, 1fr);
    }
    .onboard {
      gap: 1.75rem;
      padding: 1.5rem;
    }
  }
  @media (max-width: 720px) {
    .charts {
      grid-template-columns: minmax(0, 1fr);
    }
    .charts > :global(figure + figure) {
      border-left: 0;
      border-top: 1px solid var(--border-soft);
    }
    .hide-s {
      display: none;
    }
    .list a {
      grid-template-columns: auto minmax(0, 1fr) auto auto;
    }
    .list.ws a {
      grid-template-columns: auto minmax(0, 1fr) auto;
    }
    .list.ws .who {
      display: none;
    }
    .now {
      display: none;
    }
    .onboard {
      padding: 1.125rem;
    }
  }
</style>
