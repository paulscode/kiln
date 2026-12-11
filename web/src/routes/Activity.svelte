<script lang="ts">
  import { tick } from 'svelte'
  import { api, message } from '$lib/api/client'
  import type { ActivityEvent, ActivityKind, ActivityList, EngineLogLine } from '$lib/api/types'
  import { app } from '$lib/app.svelte'
  import EmptyState from '$lib/components/EmptyState.svelte'
  import Icon, { type IconName } from '$lib/components/Icon.svelte'
  import Segmented from '$lib/components/Segmented.svelte'
  import { day, fullDate, relative, time, timeSec } from '$lib/format'
  import { router } from '$lib/router.svelte'
  import { copyText, download, toasts } from '$lib/toasts.svelte'

  const tab = $derived(router.query.get('tab') === 'engine' ? 'engine' : 'events')

  // ───────────── events ─────────────
  type Group = 'all' | 'builds' | 'clients' | 'engine' | 'storage' | 'security'
  const GROUP_OF: Record<ActivityKind, Exclude<Group, 'all'>> = {
    'engine.started': 'engine',
    'engine.stopped': 'engine',
    'engine.paused': 'engine',
    'engine.resumed': 'engine',
    'engine.error': 'engine',
    'client.created': 'clients',
    'client.enrolled': 'clients',
    'client.revoked': 'clients',
    'client.deleted': 'clients',
    'client.connected': 'clients',
    'client.disconnected': 'clients',
    'client.rejected': 'security',
    'build.started': 'builds',
    'build.finished': 'builds',
    prune: 'storage',
    'settings.changed': 'engine',
    'guard.memory': 'engine',
    'guard.disk': 'storage',
    'auth.login': 'security',
    'auth.failed': 'security',
    'pki.reset': 'security',
  }
  const ICON: Record<ActivityKind, IconName> = {
    'engine.started': 'play',
    'engine.stopped': 'stop',
    'engine.paused': 'pause',
    'engine.resumed': 'play',
    'engine.error': 'error',
    'client.created': 'plus',
    'client.enrolled': 'key',
    'client.revoked': 'ban',
    'client.deleted': 'trash',
    'client.connected': 'plug',
    'client.disconnected': 'plug',
    'client.rejected': 'shield',
    'build.started': 'flame',
    'build.finished': 'layers',
    prune: 'trash',
    'settings.changed': 'sliders',
    'guard.memory': 'memory',
    'guard.disk': 'disk',
    'auth.login': 'lock',
    'auth.failed': 'lock',
    'pki.reset': 'key',
  }

  let items = $state<ActivityEvent[]>([])
  let cursor = $state<string | undefined>()
  let loading = $state(true)
  let more = $state(false)
  let failure = $state<string | null>(null)
  let group = $state<Group>('all')
  let onlyProblems = $state(false)

  $effect(() => {
    void app.epoch
    loading = true
    api.get<ActivityList>('/activity', { limit: 100 }).then(
      (r) => {
        items = r.items
        cursor = r.nextCursor
        failure = null
        loading = false
      },
      (e) => {
        failure = message(e)
        loading = false
      },
    )
  })
  $effect(() =>
    app.on<ActivityEvent>('activity', (a) => {
      if (!items.some((x) => x.id === a.id)) items.unshift(a)
    }),
  )

  async function older() {
    if (!cursor) return
    more = true
    try {
      const r = await api.get<ActivityList>('/activity', { limit: 100, cursor })
      const have = new Set(items.map((x) => x.id))
      items.push(...r.items.filter((x) => !have.has(x.id)))
      cursor = r.nextCursor
    } catch (e) {
      toasts.error('Could not load older activity', message(e))
    } finally {
      more = false
    }
  }

  const shown = $derived(items.filter((a) => (group === 'all' || GROUP_OF[a.kind] === group) && (!onlyProblems || a.level !== 'info')))
  const days = $derived.by(() => {
    const out: { key: string; label: string; items: ActivityEvent[] }[] = []
    const today = new Date(app.clock).toDateString()
    const yesterday = new Date(app.clock - 86_400_000).toDateString()
    for (const a of shown) {
      const d = new Date(a.at).toDateString()
      const last = out[out.length - 1]
      if (last && last.key === d) last.items.push(a)
      else out.push({ key: d, label: d === today ? 'Today' : d === yesterday ? 'Yesterday' : day(a.at), items: [a] })
    }
    return out
  })
  const problems = $derived(items.filter((a) => a.level !== 'info').length)

  // ───────────── engine log ─────────────
  let lines = $state<EngineLogLine[]>([])
  let logFailure = $state<string | null>(null)
  let logLoaded = $state(false)
  let auto = $state(true)
  let minLevel = $state<'debug' | 'info' | 'warn'>('info')
  let logBox = $state<HTMLDivElement>()
  const RANK = { debug: 0, info: 1, warn: 2, error: 3 } as const

  async function loadLog() {
    try {
      const atBottom = !logBox || logBox.scrollHeight - logBox.scrollTop - logBox.clientHeight < 40
      lines = (await api.get<{ lines: EngineLogLine[] }>('/engine/logs', { tail: 500 })).lines
      logFailure = null
      if (!logLoaded || atBottom) void tick().then(() => logBox && (logBox.scrollTop = logBox.scrollHeight))
      logLoaded = true
    } catch (e) {
      logFailure = message(e)
    }
  }
  $effect(() => {
    if (tab !== 'engine') return
    void loadLog()
    if (!auto) return
    const t = setInterval(loadLog, 5000)
    return () => clearInterval(t)
  })
  const logShown = $derived(lines.filter((x) => RANK[x.level] >= RANK[minLevel]))
  const logText = () => logShown.map((x) => `${x.at} ${x.level.toUpperCase().padEnd(5)} ${x.message}`).join('\n') + '\n'
</script>

<div class="page">
  <div class="toolbar">
    <Segmented
      label="View"
      value={tab}
      options={[
        { value: 'events', label: 'Events', icon: 'pulse' },
        { value: 'engine', label: 'Engine log', icon: 'terminal' },
      ]}
      onchange={(v) => router.setQuery({ tab: v === 'engine' ? 'engine' : undefined }, { replace: false })}
    />
    {#if tab === 'events'}
      <select class="select" aria-label="Kind of event" bind:value={group}>
        <option value="all">Everything</option>
        <option value="builds">Builds</option>
        <option value="clients">Clients</option>
        <option value="engine">Engine and settings</option>
        <option value="storage">Storage</option>
        <option value="security">Security</option>
      </select>
      <label class="chk"><input type="checkbox" bind:checked={onlyProblems} /> Only warnings and errors {#if problems}<span class="faint num">({problems})</span>{/if}</label>
    {:else}
      <select class="select" aria-label="Minimum level" bind:value={minLevel}>
        <option value="debug">All levels</option>
        <option value="info">Info and above</option>
        <option value="warn">Warnings and errors</option>
      </select>
      <label class="chk"><input type="checkbox" bind:checked={auto} /> Refresh every 5 s</label>
      <div class="grow"></div>
      <button class="btn ghost" onclick={async () => (await copyText(logText())) && toasts.success('Log copied')} disabled={!logShown.length}><Icon name="copy" size={14} /> Copy</button>
      <button class="btn ghost" onclick={() => download('kiln-engine.log', logText())} disabled={!logShown.length}><Icon name="download" size={14} /> Download</button>
    {/if}
  </div>

  {#if tab === 'events'}
    <section class="card">
      {#if failure}
        <EmptyState icon="error" title="Could not load activity">{failure}</EmptyState>
      {:else if days.length}
        {#each days as d (d.key)}
          <h2 class="dayh">{d.label}</h2>
          <ul class="events">
            {#each d.items as a (a.id)}
              <li class={a.level}>
                <span class="ic"><Icon name={a.level === 'error' ? 'error' : a.level === 'warn' ? 'alert' : ICON[a.kind]} size={15} /></span>
                <span class="msg">
                  {a.message}
                  {#if a.buildId}<a class="ref" href="/builds/{a.buildId}">build</a>{/if}
                  {#if a.clientId && app.clients.has(a.clientId)}<a class="ref" href="/clients?focus={a.clientId}">client</a>{/if}
                </span>
                <span class="lvl">{#if a.level !== 'info'}<span class="sr-only">{a.level}</span>{/if}</span>
                <time datetime={a.at} title={fullDate(a.at)}>{time(a.at)} <span class="faint rel">· {relative(a.at, app.clock)}</span></time>
              </li>
            {/each}
          </ul>
        {/each}
        {#if cursor}
          <footer class="more"><button class="btn" onclick={older} disabled={more}>{#if more}<Icon name="refresh" class="spin" size={14} />{/if} Show older</button></footer>
        {/if}
      {:else if loading}
        <div class="loading"><Icon name="refresh" class="spin" /> Loading activity…</div>
      {:else}
        <EmptyState icon="pulse" title={items.length ? 'Nothing matches this filter' : 'Nothing has happened yet'}>{items.length ? 'Try another kind of event.' : 'Sign-ins, client changes, builds and cleanups are recorded here.'}</EmptyState>
      {/if}
    </section>
  {:else}
    <section class="card log">
      {#if logFailure && !logLoaded}
        <EmptyState icon="error" title="Could not load the engine log">{logFailure}</EmptyState>
      {:else if logShown.length}
        <!-- svelte-ignore a11y_no_noninteractive_tabindex -->
        <div class="lines" bind:this={logBox} tabindex="0" role="log" aria-label="Build engine log">
          {#each logShown as x, i (i)}
            <div class="ll {x.level}"><span class="lt">{day(x.at)} {timeSec(x.at)}</span><span class="lv">{x.level}</span><span class="lm">{x.message}</span></div>
          {/each}
        </div>
      {:else if !logLoaded}
        <div class="loading"><Icon name="refresh" class="spin" /> Loading the engine log…</div>
      {:else}
        <EmptyState icon="terminal" title="No log lines at this level" compact>Lower the level to see more.</EmptyState>
      {/if}
    </section>
    <p class="faint note">The last 500 lines the build engine (BuildKit) wrote. For the service's full log, see Logs for Kiln in StartOS.</p>
  {/if}
</div>

<style>
  .toolbar {
    display: flex;
    align-items: center;
    gap: 0.75rem;
    flex-wrap: wrap;
  }
  .toolbar .select {
    width: auto;
    min-width: 11rem;
  }
  .chk {
    display: inline-flex;
    align-items: center;
    gap: 0.45rem;
    font-size: var(--fs-md);
    color: var(--text-2);
    cursor: pointer;
  }
  .dayh {
    padding: 0.9rem 1.125rem 0.35rem;
    font-size: var(--fs-xs);
    font-weight: 600;
    letter-spacing: 0.08em;
    text-transform: uppercase;
    color: var(--text-3);
  }
  .events li {
    display: grid;
    grid-template-columns: auto minmax(0, 1fr) auto auto;
    align-items: baseline;
    gap: 0.7rem;
    padding: 0.5rem 1.125rem;
    font-size: var(--fs-md);
  }
  .events li:hover {
    background: rgb(255 240 228 / 0.02);
  }
  .ic {
    display: grid;
    place-items: center;
    width: 1.6rem;
    height: 1.6rem;
    border-radius: 50%;
    background: var(--surface-2);
    color: var(--text-3);
    align-self: center;
  }
  .warn .ic {
    background: var(--warning-wash);
    color: var(--warning);
  }
  .error .ic {
    background: var(--critical-wash);
    color: var(--critical-ink);
  }
  .msg {
    color: var(--text);
    line-height: 1.5;
  }
  .ref {
    margin-left: 0.35rem;
    padding: 0.05rem 0.4rem;
    border-radius: 4px;
    background: var(--surface-3);
    color: var(--text-2);
    font-size: var(--fs-xs);
    font-weight: 600;
  }
  .ref:hover {
    color: var(--ember-200);
  }
  time {
    color: var(--text-2);
    font-size: var(--fs-sm);
    white-space: nowrap;
    font-variant-numeric: tabular-nums;
  }
  .more {
    display: flex;
    justify-content: center;
    padding: 0.8rem;
    border-top: 1px solid var(--border-soft);
  }
  .loading {
    display: flex;
    align-items: center;
    justify-content: center;
    gap: 0.5rem;
    padding: 3rem;
    color: var(--text-3);
  }
  .log {
    overflow: hidden;
    background: #0c0908;
  }
  .lines {
    max-height: calc(100dvh - var(--header-h) - 11rem);
    min-height: 16rem;
    overflow: auto;
    padding: 0.6rem 0;
    font-family: var(--font-mono);
    font-size: 12px;
    line-height: 1.65;
    outline-offset: -2px;
  }
  .ll {
    display: grid;
    grid-template-columns: 9.5rem 3.2rem minmax(0, 1fr);
    gap: 0.75rem;
    padding: 0 1rem;
  }
  .ll:hover {
    background: rgb(255 240 228 / 0.03);
  }
  .lt {
    color: #6b5f58;
    white-space: nowrap;
  }
  .lv {
    text-transform: uppercase;
    font-size: 10.5px;
    font-weight: 700;
    color: var(--text-3);
  }
  .lm {
    color: #d9cfc7;
    overflow-wrap: anywhere;
    white-space: pre-wrap;
  }
  .ll.debug .lm {
    color: var(--text-3);
  }
  .ll.warn .lv {
    color: var(--warning);
  }
  .ll.error .lv,
  .ll.error .lm {
    color: var(--critical-ink);
  }
  .note {
    font-size: var(--fs-sm);
  }
  @media (max-width: 720px) {
    .rel {
      display: none;
    }
    .ll {
      grid-template-columns: 1fr;
      gap: 0;
      padding-bottom: 0.35rem;
    }
    .lv {
      display: none;
    }
    .toolbar .select {
      flex: 1;
      min-width: 0;
    }
  }
</style>
