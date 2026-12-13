<script lang="ts">
  import { onDestroy } from 'svelte'
  import { ApiFailure, api, message, url } from '$lib/api/client'
  import { EventStream } from '$lib/api/events'
  import type { BuildDetail, BuildLogs, BuildStep, BuildSummary, LogChunk } from '$lib/api/types'
  import { app } from '$lib/app.svelte'
  import BuildStatusBadge from '$lib/components/BuildStatusBadge.svelte'
  import CopyButton from '$lib/components/CopyButton.svelte'
  import EmptyState from '$lib/components/EmptyState.svelte'
  import Icon from '$lib/components/Icon.svelte'
  import LogViewer from '$lib/components/LogViewer.svelte'
  import Menu from '$lib/components/Menu.svelte'
  import RelTime from '$lib/components/RelTime.svelte'
  import StepStrip from '$lib/components/StepStrip.svelte'
  import StepTimeline from '$lib/components/StepTimeline.svelte'
  import { confirm } from '$lib/confirm.svelte'
  import { clock, duration, durationCoarse, fullDate, platformLabel, repoPath, shortId, shortRev, splitStep } from '$lib/format'
  import { LogStore } from '$lib/logs.svelte'
  import { router } from '$lib/router.svelte'
  import { copyText, toasts } from '$lib/toasts.svelte'

  let { id }: { id: string } = $props()

  let detail = $state<BuildDetail | null>(null)
  let missing = $state(false)
  let failure = $state<string | null>(null)
  let logsReady = $state(false)
  let truncated = $state(false)
  let selected = $state<string | null>(null)
  const store = new LogStore()
  let stream: EventStream | null = null
  let disposed = false
  /** The next `build` event starts a fresh replay: drop what an earlier connection showed. */
  let replay = true
  /** Whether this connection replayed any steps or output (a finished build's stream does not). */
  let replayed = false

  /** The daemon's order: by start time, steps not yet started last in the order first seen. */
  function byStart(a: BuildStep, b: BuildStep): number {
    const sa = a.startedAt ? Date.parse(a.startedAt) : null
    const sb = b.startedAt ? Date.parse(b.startedAt) : null
    if (sa !== null && sb !== null && sa !== sb) return sa - sb
    if ((sa === null) !== (sb === null)) return sa !== null ? -1 : 1
    return a.index - b.index
  }

  function upsert(step: BuildStep) {
    if (!detail) return
    const i = detail.stepList.findIndex((s) => s.id === step.id)
    const started = i >= 0 && detail.stepList[i]!.startedAt !== step.startedAt
    if (i >= 0) detail.stepList[i] = step
    else detail.stepList.push(step)
    if (i < 0 || started) detail.stepList.sort(byStart)
  }

  /** Cancel is offered only while a connection to cancel is known; that changes with attribution. */
  async function refreshCancelable() {
    try {
      const d = await api.get<BuildDetail>(`/builds/${id}`)
      if (!disposed && detail) detail = { ...detail, cancelable: d.cancelable }
    } catch {
      // Keep what we have.
    }
  }

  function selectFailed() {
    const failed = detail?.stepList.find((s) => s.status === 'error')
    if (failed && selected === null) selected = failed.id
  }

  function onEvent(name: string, data: unknown) {
    if (!detail) return
    if (name === 'build') {
      if (replay) {
        // Each connection replays the steps and output so far, then follows live, so the
        // view is rebuilt from the stream alone: no gaps and no duplicates after a drop.
        replay = false
        replayed = false
        store.clear()
        logsReady = true
      }
      const b = data as BuildSummary
      const attributed = b.clientId !== detail.clientId
      detail = { ...detail, ...b }
      if (attributed && b.status === 'running') void refreshCancelable()
    } else if (name === 'step') {
      replayed = true
      upsert(data as BuildStep)
    } else if (name === 'log') {
      replayed = true
      store.live(data as LogChunk)
    } else if (name === 'end') void finish()
  }

  async function finish() {
    stream?.close()
    stream = null
    try {
      const d = await api.get<BuildDetail>(`/builds/${id}`)
      if (disposed) return
      detail = d
      truncated = d.logTruncated ?? false
      if (!replayed) {
        // The build ended while no stream was connected: a finished build's stream carries no
        // output, so read the stored log instead.
        const logs = await api.get<BuildLogs>(`/builds/${id}/logs`)
        if (disposed) return
        store.clear()
        store.load(logs.chunks)
        truncated = logs.truncated
      }
      selectFailed()
    } catch {
      // Keep what we have.
    }
  }

  /** Stop reconnecting once the build is gone or the session has ended. */
  async function buildStillThere(): Promise<boolean> {
    try {
      await api.get<BuildSummary>(`/builds/${id}`)
      return true
    } catch (e) {
      return !(e instanceof ApiFailure && (e.status === 404 || e.status === 401))
    }
  }

  async function load() {
    try {
      detail = await api.get<BuildDetail>(`/builds/${id}`)
    } catch (e) {
      if (e instanceof ApiFailure && e.status === 404) missing = true
      else failure = message(e)
      return
    }
    if (detail.status === 'running') {
      stream = new EventStream({
        url: url(`/builds/${id}/events`),
        events: ['build', 'step', 'log', 'end'],
        onEvent,
        onReconnect: () => (replay = true),
        shouldRetry: buildStillThere,
      })
      return
    }
    try {
      const logs = await api.get<BuildLogs>(`/builds/${id}/logs`)
      if (disposed) return
      store.load(logs.chunks)
      truncated = logs.truncated
    } catch (e) {
      toasts.error('Could not load the build output', message(e))
    }
    logsReady = true
    selectFailed()
  }

  void load()
  onDestroy(() => {
    disposed = true
    stream?.close()
  })

  const running = $derived(detail?.status === 'running')
  const startedMs = $derived(detail ? Date.parse(detail.startedAt) : 0)
  const elapsed = $derived(detail ? (running ? Math.max(0, app.clock - startedMs) : detail.durationMs) : 0)
  const failedStep = $derived(detail?.stepList.find((s) => s.status === 'error'))
  /** Steps are numbered in the order they appear in the timeline. */
  const stepNames = $derived(new Map((detail?.stepList ?? []).map((s, i) => [s.id, { n: i + 1, name: s.name }])))
  const args = $derived(Object.entries(detail?.buildArgs ?? {}))
  const labels = $derived(Object.entries(detail?.labels ?? {}))

  const versus = $derived.by(() => {
    if (!detail?.typicalDurationMs) return null
    const t = detail.typicalDurationMs
    if (running) {
      const left = t - elapsed
      return left > 45_000 ? `about ${durationCoarse(left)} left, going by the usual ${duration(t)}` : left > -45_000 ? `nearly done, going by the usual ${duration(t)}` : `${durationCoarse(-left)} longer than the usual ${duration(t)}`
    }
    if (detail.status !== 'succeeded') return `usually ${duration(t)}`
    const d = (detail.durationMs - t) / t
    return Math.abs(d) < 0.1 ? `about the usual ${duration(t)}` : d > 0 ? `${Math.round(d * 100)}% slower than the usual ${duration(t)}` : `${Math.round(-d * 100)}% faster than the usual ${duration(t)}`
  })

  async function cancel() {
    if (!detail) return
    const ok = await confirm({ title: 'Cancel this build?', message: `The workstation that started ${detail.project} will see the build fail. Kiln cancels by closing that workstation's connection, so any other build it is running here at the same moment (a bake, or several platforms) stops too. Steps that already finished stay in the cache.`, confirmLabel: 'Cancel the build', cancelLabel: 'Keep building', danger: true })
    if (!ok) return
    try {
      await api.post(`/builds/${id}/cancel`)
      toasts.info('Canceling the build')
    } catch (e) {
      toasts.error('Could not cancel', message(e))
    }
  }

  async function remove() {
    if (!detail) return
    const ok = await confirm({ title: 'Delete this build record?', message: 'Its steps and output are removed from the history. The build cache is not affected.', confirmLabel: 'Delete record', danger: true })
    if (!ok) return
    try {
      await api.del(`/builds/${id}`)
      toasts.success('Build record deleted')
      router.navigate('/builds')
    } catch (e) {
      toasts.error('Could not delete', message(e))
    }
  }
</script>

<div class="page">
  <a class="back" href="/builds"><Icon name="arrow-left" size={14} /> Builds</a>

  {#if missing}
    <div class="card">
      <EmptyState icon="layers" title="This build is not in the history">
        It may have been removed by the retention settings, or deleted.
        {#snippet action()}<a class="btn" href="/builds">Back to builds</a>{/snippet}
      </EmptyState>
    </div>
  {:else if failure}
    <div class="card"><EmptyState icon="error" title="Could not load this build">{failure}</EmptyState></div>
  {:else if detail}
    <header class="head">
      <div class="title">
        <h2 class="truncate">{detail.project}{#if detail.target}<span class="tgt">→ {detail.target}</span>{/if}</h2>
        <BuildStatusBadge status={detail.status} />
        <div class="grow"></div>
        {#if detail.cancelable}<button class="btn danger" onclick={cancel}><Icon name="stop" size={14} /> Cancel build</button>{/if}
        <Menu
          items={[
            { label: 'Copy build ID', icon: 'copy', onselect: () => void copyText(detail!.id).then((ok) => ok && toasts.success('Build ID copied')) },
            { label: 'Builds of this project', icon: 'layers', onselect: () => router.navigate(`/builds?project=${encodeURIComponent(detail!.project)}`) },
            { label: 'Delete record', icon: 'trash', danger: true, disabled: running, onselect: () => void remove() },
          ]}
        />
      </div>
      <dl class="meta">
        <div>
          <dt>Duration</dt>
          <dd><strong class="num">{running ? clock(elapsed) : duration(detail.durationMs)}</strong>{#if versus}<span class="muted"> · {versus}</span>{/if}</dd>
        </div>
        <div>
          <dt>Started</dt>
          <dd title={fullDate(detail.startedAt)}><RelTime at={detail.startedAt} /></dd>
        </div>
        <div>
          <dt>Client</dt>
          <dd>{#if detail.clientId}<a class="link" href="/clients?focus={detail.clientId}">{detail.clientName ?? detail.clientId}</a>{:else}<span class="faint">unknown</span>{/if}</dd>
        </div>
        <div>
          <dt>Platform</dt>
          <dd>{#each detail.platforms as p (p)}<span class="tag">{platformLabel(p)}</span>{/each}</dd>
        </div>
        {#if detail.revision}
          <div>
            <dt>Revision</dt>
            <dd class="row" style="gap:0.25rem"><span class="tag" title={detail.revision}>{shortRev(detail.revision)}{detail.dirty ? '*' : ''}</span><CopyButton text={detail.revision} title="Copy the full commit hash" />{#if detail.dirty}<span class="muted" title="The working tree had uncommitted changes">dirty tree</span>{/if}</dd>
          </div>
        {/if}
        {#if detail.source}
          <div>
            <dt>Source</dt>
            <dd class="mono truncate" title={detail.source}>{repoPath(detail.source)}</dd>
          </div>
        {/if}
        <div>
          <dt>Output</dt>
          <dd>{detail.exporters.join(', ') || '–'}{#if detail.dockerfile}<span class="muted"> · {detail.dockerfile}</span>{/if}</dd>
        </div>
        <div>
          <dt>Build ID</dt>
          <dd class="mono" title={detail.id}>{shortId(detail.id)}</dd>
        </div>
      </dl>
      <div class="prog">
        <StepStrip steps={detail.steps} height={8} frozen={app.engine?.frozen && running} />
        <span class="num pc">{detail.steps.completed}/{detail.steps.total} steps · {detail.steps.cached} from cache{#if detail.warnings}, {detail.warnings} warning{detail.warnings === 1 ? '' : 's'}{/if}</span>
      </div>
    </header>

    {#if detail.status === 'failed'}
      <section class="fail" role="alert">
        <div class="fh">
          <Icon name="error" size={18} />
          <div class="grow">
            <h3>{failedStep ? `Failed at step ${stepNames.get(failedStep.id)?.n ?? ''}` : 'The build failed'}</h3>
            {#if failedStep}<p class="mono truncate" title={failedStep.name}>{splitStep(failedStep.name).rest || failedStep.name}</p>{/if}
          </div>
          {#if failedStep}<button class="btn sm" onclick={() => (selected = failedStep.id)}>Show its output</button>{/if}
        </div>
        <pre>{detail.errorDetail ?? detail.error ?? 'No error text was recorded.'}</pre>
      </section>
    {:else if detail.status === 'canceled'}
      <section class="note"><Icon name="ban" size={16} /> This build was canceled before it finished{detail.error ? ` (${detail.error})` : ''}.</section>
    {/if}

    <div class="panes">
      <div class="left">
        <section class="card">
          <StepTimeline steps={detail.stepList} startedAt={startedMs} totalMs={elapsed} bind:selected frozen={app.engine?.frozen && running} />
        </section>
        {#if args.length || labels.length}
          <section class="card">
            <div class="card-head"><h3>Build arguments{labels.length ? ' and labels' : ''}</h3><span class="card-sub">Values that look like secrets are hidden</span></div>
            <dl class="args">
              {#each args as [k, v] (k)}<div><dt class="mono">{k}</dt><dd class="mono">{v}</dd></div>{/each}
              {#each labels as [k, v] (k)}<div><dt class="mono"><span class="faint">label</span> {k}</dt><dd class="mono">{v}</dd></div>{/each}
            </dl>
          </section>
        {/if}
      </div>
      <section class="card logs">
        {#if logsReady}
          <LogViewer
            {store}
            {stepNames}
            bind:selected
            live={running}
            {truncated}
            filename="kiln-{detail.project}-{shortId(detail.id)}.log"
            startAt={detail.status === 'failed' ? 'bottom' : 'top'}
            emptyText={selected !== null && detail.stepList.find((s) => s.id === selected)?.status === 'cached' ? 'This step was reused from the cache, so nothing ran and there is no output.' : running ? 'Waiting for output…' : selected !== null ? 'This step printed nothing.' : 'This build printed nothing.'}
          />
        {:else}
          <div class="loading"><Icon name="refresh" class="spin" /> Loading output…</div>
        {/if}
      </section>
    </div>
  {:else}
    <div class="loading tall"><Icon name="refresh" class="spin" /> Loading build…</div>
  {/if}
</div>

<style>
  .back {
    display: inline-flex;
    align-items: center;
    gap: 0.35rem;
    align-self: flex-start;
    margin-bottom: -0.4rem;
    color: var(--text-2);
    font-size: var(--fs-md);
    font-weight: 550;
  }
  .back:hover {
    color: var(--ember-300);
  }
  .head {
    display: flex;
    flex-direction: column;
    gap: 0.9rem;
  }
  .title {
    display: flex;
    align-items: center;
    gap: 0.7rem;
    min-width: 0;
  }
  .title h2 {
    font-size: var(--fs-2xl);
    font-weight: 660;
    letter-spacing: -0.02em;
  }
  .tgt {
    margin-left: 0.4em;
    color: var(--text-3);
    font-weight: 500;
  }
  .meta {
    display: flex;
    flex-wrap: wrap;
    gap: 0.75rem 2rem;
  }
  .meta > div {
    min-width: 0;
    max-width: 100%;
  }
  .meta dt {
    font-size: var(--fs-xs);
    font-weight: 600;
    letter-spacing: 0.06em;
    text-transform: uppercase;
    color: var(--text-3);
    margin-bottom: 0.15rem;
  }
  .meta dd {
    font-size: var(--fs-md);
    display: flex;
    align-items: center;
    gap: 0.35rem;
    min-height: 1.5rem;
    flex-wrap: wrap;
  }
  .meta strong {
    font-size: var(--fs-lg);
    font-weight: 650;
  }
  .prog {
    display: flex;
    align-items: center;
    gap: 1rem;
  }
  .pc {
    flex: none;
    font-size: var(--fs-sm);
    color: var(--text-2);
  }
  .fail {
    border: 1px solid rgb(220 60 61 / 0.5);
    border-radius: var(--r-lg);
    background: var(--critical-wash);
    overflow: hidden;
  }
  .fh {
    display: flex;
    align-items: center;
    gap: 0.7rem;
    padding: 0.75rem 1rem;
    min-width: 0;
  }
  .fh > :global(svg) {
    color: var(--critical-ink);
  }
  .fh p {
    color: var(--text-2);
    font-size: var(--fs-sm);
    margin-top: 0.1rem;
  }
  .fail pre {
    margin: 0;
    padding: 0.75rem 1rem;
    border-top: 1px solid rgb(220 60 61 / 0.3);
    background: rgb(12 9 8 / 0.55);
    font-size: var(--fs-sm);
    line-height: 1.55;
    white-space: pre-wrap;
    overflow-wrap: anywhere;
    max-height: 13rem;
    overflow-y: auto;
    color: #f3dcd6;
  }
  .note {
    display: flex;
    align-items: center;
    gap: 0.5rem;
    padding: 0.6rem 0.9rem;
    border: 1px solid var(--border);
    border-radius: var(--r-md);
    background: var(--surface-1);
    color: var(--text-2);
    font-size: var(--fs-md);
  }
  .panes {
    display: grid;
    grid-template-columns: minmax(0, 5fr) minmax(0, 7fr);
    gap: 1.125rem;
    align-items: start;
  }
  .left {
    display: flex;
    flex-direction: column;
    gap: 1.125rem;
    min-width: 0;
  }
  .logs {
    position: sticky;
    top: calc(var(--header-h) + 1rem);
    height: calc(100dvh - var(--header-h) - 2rem);
    min-height: 22rem;
    overflow: hidden;
  }
  .args {
    padding: 0.4rem 0;
  }
  .args > div {
    display: grid;
    grid-template-columns: minmax(0, 2fr) minmax(0, 3fr);
    gap: 1rem;
    padding: 0.35rem 1.125rem;
    font-size: var(--fs-sm);
  }
  .args dt {
    color: var(--text-2);
    overflow-wrap: anywhere;
  }
  .args dd {
    overflow-wrap: anywhere;
  }
  .loading {
    display: flex;
    align-items: center;
    justify-content: center;
    gap: 0.5rem;
    height: 100%;
    color: var(--text-3);
  }
  .loading.tall {
    height: 40vh;
  }
  @media (max-width: 1100px) {
    .panes {
      grid-template-columns: minmax(0, 1fr);
    }
    .logs {
      position: static;
      height: 72dvh;
    }
  }
  @media (max-width: 720px) {
    .title {
      flex-wrap: wrap;
    }
    .title h2 {
      font-size: var(--fs-xl);
    }
    .meta {
      gap: 0.6rem 1.25rem;
    }
    .prog {
      flex-direction: column;
      align-items: stretch;
      gap: 0.4rem;
    }
  }
</style>
