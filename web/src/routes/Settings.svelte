<script lang="ts">
  import { onMount, untrack } from 'svelte'
  import { restartEngine } from '$lib/actions'
  import { api, message } from '$lib/api/client'
  import type { CaInfo, MemoryMode, NetworkMode, NotifyTarget, Settings, UpdateSettingsResponse } from '$lib/api/types'
  import { app } from '$lib/app.svelte'
  import Meter from '$lib/charts/Meter.svelte'
  import EmptyState from '$lib/components/EmptyState.svelte'
  import Icon, { type IconName } from '$lib/components/Icon.svelte'
  import RelTime from '$lib/components/RelTime.svelte'
  import Segmented from '$lib/components/Segmented.svelte'
  import Toggle from '$lib/components/Toggle.svelte'
  import { confirm } from '$lib/confirm.svelte'
  import { NETWORK_LABEL, engineView } from '$lib/engine'
  import { mem, num, plural, sig } from '$lib/format'
  import { router } from '$lib/router.svelte'
  import { toasts } from '$lib/toasts.svelte'
  import NotifyDialog from './settings/NotifyDialog.svelte'

  const GiB = 1024 ** 3
  const MiB = 1024 ** 2

  let draft = $state<Settings | null>(null)
  let failure = $state<string | null>(null)
  let saving = $state(false)
  let restartNote = $state<{ builds: number } | null>(null)
  let editingTarget = $state<NotifyTarget | null>(null)

  const core = (s: Settings) => JSON.stringify({ n: s.nodeName, l: s.limits, net: s.network, h: s.history, c: s.clientCertDays })
  const dirty = $derived(!!draft && !!app.settings && core(draft) !== core(app.settings))

  function reset() {
    draft = app.settings ? (JSON.parse(JSON.stringify(app.settings)) as Settings) : null
    baseline = draft ? core(draft) : ''
  }

  onMount(() => {
    app.loadSettings(true).then(
      () => {
        reset()
        router.scrollToHash()
      },
      (e) => (failure = message(e)),
    )
  })
  $effect(() => {
    // Someone else changed the settings (another tab): follow, unless we are mid-edit.
    const incoming = app.settings
    untrack(() => {
      if (incoming && draft && !saving && !pristine()) return
      if (incoming && draft) reset()
    })
  })
  /** True while the draft still equals what it was last reset to. */
  let baseline = ''
  const pristine = () => !!draft && core(draft) === baseline

  async function save() {
    if (!draft) return
    saving = true
    try {
      const r = await api.put<UpdateSettingsResponse>('/settings', { nodeName: draft.nodeName.trim(), limits: draft.limits, network: draft.network, history: draft.history, clientCertDays: draft.clientCertDays })
      app.settings = r.settings
      reset()
      restartNote = r.restartRequired ? { builds: r.activeBuilds } : null
      toasts.success('Settings saved', r.restartRequired ? 'Some changes apply after the engine restarts.' : 'Applied immediately.')
    } catch (e) {
      toasts.error('Could not save settings', message(e))
    } finally {
      saving = false
    }
  }

  // ── limits ──
  const l = $derived(app.limits)
  const cores = $derived(app.node?.cpus ?? l?.cpu.totalCores ?? 1)
  const allowedCores = $derived(draft ? (cores * draft.limits.cpuPercent) / 100 : cores)
  const hostGiB = $derived(Math.round((app.node?.memoryBytes ?? l?.memory.hostTotalBytes ?? 8 * GiB) / GiB))
  const gib = {
    get cap() {
      return draft ? Math.round(draft.limits.memoryBytes / GiB) : 0
    },
    set cap(v: number) {
      if (draft) draft.limits.memoryBytes = Math.max(0, v || 0) * GiB
    },
    get reserve() {
      return draft ? Math.round(draft.limits.memoryReserveBytes / GiB) : 0
    },
    set reserve(v: number) {
      if (draft) draft.limits.memoryReserveBytes = Math.max(0, v || 0) * GiB
    },
    get logMiB() {
      return draft ? Math.round(draft.history.maxLogBytesPerBuild / MiB) : 0
    },
    set logMiB(v: number) {
      if (draft) draft.history.maxLogBytesPerBuild = Math.max(1, v || 0) * MiB
    },
  }
  function setMode(m: MemoryMode) {
    if (!draft) return
    draft.limits.memoryMode = m
    if (m === 'fixed' && !draft.limits.memoryBytes) draft.limits.memoryBytes = Math.round(hostGiB / 2) * GiB
  }

  const NETWORKS: { value: NetworkMode; icon: IconName; title: string; body: string; tag?: string }[] = [
    { value: 'isolated', icon: 'shield', title: 'Isolated', tag: 'Recommended', body: 'Build steps get a network of their own. They can reach the internet, but not your LAN, not the other services on this server, and not Kiln itself.' },
    { value: 'lan', icon: 'network', title: 'LAN allowed', body: 'As isolated, but build steps can also reach devices on your LAN and other services here. For builds that pull from a registry or git server at home.' },
    { value: 'host', icon: 'plug', title: 'Shared with the service', body: 'Build steps use Kiln’s own network, so they can open its local ports and listen on them. The least isolation; for troubleshooting only.' },
  ]

  // ── notifications ──
  const blank = (): NotifyTarget => ({ id: '', name: '', type: 'ntfy', url: '', enabled: true, events: ['build.failed'], minDurationSec: 600 })
  async function saveTargets(list: NotifyTarget[], done: string) {
    try {
      const r = await api.put<UpdateSettingsResponse>('/settings', { notifications: list })
      app.settings = r.settings
      if (draft) draft.notifications = JSON.parse(JSON.stringify(r.settings.notifications)) as NotifyTarget[]
      toasts.success(done)
      editingTarget = null
    } catch (e) {
      toasts.error('Could not save the notification', message(e))
    }
  }
  const targets = $derived(app.settings?.notifications ?? [])
  const upsertTarget = (t: NotifyTarget) => saveTargets(t.id ? targets.map((x) => (x.id === t.id ? t : x)) : [...targets, t], t.id ? 'Notification saved' : 'Notification added')
  async function removeTarget(t: NotifyTarget) {
    if (await confirm({ title: `Remove ${t.name}?`, message: 'Kiln stops sending notifications there.', confirmLabel: 'Remove', danger: true })) await saveTargets(targets.filter((x) => x.id !== t.id), 'Notification removed')
  }
  const EVENT_LABEL: Record<string, string> = { 'build.failed': 'failures', 'build.succeeded': 'successes', 'build.slow': 'long builds', guard: 'guards', 'cert.expiring': 'expiring certificates' }

  // ── danger ──
  async function resetPki() {
    const n = app.clientCounts.active + app.clientCounts.pending
    const ok = await confirm({
      title: 'Replace the certificate authority?',
      message: `Kiln makes a new authority and a new key for the build port. Every client certificate stops working at once${n ? ` (${plural(n, 'client')})` : ''}, and every workstation has to be connected again from scratch. Only do this if the authority's key may have leaked.`,
      confirmLabel: 'Replace it and revoke everyone',
      danger: true,
      typeToConfirm: 'RESET',
    })
    if (!ok) return
    try {
      await api.post<CaInfo>('/pki/reset', { confirm: 'RESET' })
      toasts.success('Certificate authority replaced', 'Every client was revoked.')
      void app.loadClients().catch(() => {})
      void app.loadOverview()
    } catch (e) {
      toasts.error('Could not reset', message(e))
    }
  }

  const SECTIONS = [
    ['limits', 'Resource limits'],
    ['network', 'Build network'],
    ['history', 'History'],
    ['certs', 'Certificates'],
    ['notifications', 'Notifications'],
    ['node', 'This server'],
    ['engine', 'Build engine'],
    ['danger', 'Danger zone'],
  ] as const
  const ev = $derived(engineView(app.engine))
</script>

<div class="page">
  {#if failure}
    <div class="card"><EmptyState icon="error" title="Could not load settings">{failure}</EmptyState></div>
  {:else if draft}
    <div class="layout">
      <nav class="toc" aria-label="Settings sections">
        {#each SECTIONS as [id, label] (id)}<a href="#{id}" class:on={router.hash === `#${id}`}>{label}</a>{/each}
      </nav>

      <div class="sections">
        {#if restartNote}
          <div class="banner" role="status">
            <Icon name="refresh" size={16} />
            <span class="grow"><strong>Saved.</strong> Parallelism and network changes take effect when the build engine restarts{restartNote.builds ? `, which cancels the ${plural(restartNote.builds, 'build')} running now` : ''}.</span>
            <button class="btn sm" onclick={async () => (await restartEngine()) && (restartNote = null)}>Restart engine</button>
            <button class="btn ghost icon sm" onclick={() => (restartNote = null)} aria-label="Dismiss"><Icon name="x" size={14} /></button>
          </div>
        {/if}

        <section class="card" id="limits">
          <div class="card-head"><div><h2>Resource limits</h2><p class="card-sub">How much of this server builds may take. Changes to CPU and memory apply at once, to running builds too.</p></div></div>
          {#if l && !l.available}
            <div class="warnrow"><Icon name="alert" size={16} /> <span>Limits cannot be enforced on this system{l.unavailableReason ? `: ${l.unavailableReason}` : '.'} The values below are saved but have no effect.</span></div>
          {/if}
          <div class="split">
            <div class="fields">
              <div class="f">
                <div class="row between"><label class="label" for="cpu" style="margin:0">CPU</label><span class="val"><strong class="num">{draft.limits.cpuPercent >= 100 ? `All ${cores} cores` : `${sig(allowedCores)} of ${cores} cores`}</strong> <span class="faint num">{draft.limits.cpuPercent}%</span></span></div>
                <input id="cpu" type="range" min="5" max="100" step="5" bind:value={draft.limits.cpuPercent} style:--fill="{((draft.limits.cpuPercent - 5) / 95) * 100}%" />
                <p class="hint">{draft.limits.cpuPercent >= 100 ? 'No CPU limit: a big compile will use every core.' : `Builds share ${sig(allowedCores)} cores' worth of CPU time between them, however many steps run. The other ${sig(cores - allowedCores)} stay free for the rest of the server.`}</p>
              </div>

              <div class="f">
                <span class="label">Memory</span>
                <Segmented
                  label="Memory limit"
                  value={draft.limits.memoryMode}
                  onchange={setMode}
                  options={[
                    { value: 'auto', label: 'Automatic guard' },
                    { value: 'fixed', label: 'Fixed cap' },
                    { value: 'unlimited', label: 'No cap' },
                  ]}
                />
                {#if draft.limits.memoryMode === 'auto'}
                  <p class="hint">Builds and the server's other heavy work (a language model, a node syncing) take turns with the memory. Nothing is set aside: while nothing else needs it, builds may use all of it but a small safety margin. When something else claims it, builds give way, and a build step is stopped before anything else is. While the memory is taken, new builds are refused with the reason and start again on their own once it is free.</p>
                  <div class="inline">
                    <label for="reserve">Safety margin</label>
                    <input id="reserve" class="input num" type="number" min="1" max={hostGiB} bind:value={gib.reserve} />
                    <span>GiB of the server's {hostGiB} GiB that builds never take, for the system itself</span>
                  </div>
                  <div class="inline">
                    <label for="ceil">And never more than</label>
                    <input id="ceil" class="input num" type="number" min="0" max={hostGiB} bind:value={gib.cap} />
                    <span>GiB for builds <span class="faint">(0 = no ceiling)</span></span>
                  </div>
                {:else if draft.limits.memoryMode === 'fixed'}
                  <p class="hint">Builds together may use up to this much. A step that pushes past it is killed; the rest of the server is not affected.</p>
                  <div class="inline">
                    <label for="cap">Cap builds at</label>
                    <input id="cap" class="input num" type="number" min="1" max={hostGiB} bind:value={gib.cap} />
                    <span>GiB of {hostGiB} GiB</span>
                  </div>
                {:else}
                  <p class="hint warn"><Icon name="alert" size={14} /> With no cap, a build that runs out of memory can take other services on this server down with it.</p>
                {/if}
              </div>

              <div class="f">
                <label class="label" for="par">Build steps at once</label>
                <div class="inline" style="margin-top:0">
                  <input id="par" class="input num" type="number" min="0" max="256" bind:value={draft.limits.maxParallelism} />
                  <span>{draft.limits.maxParallelism ? 'steps in parallel, across all builds' : 'no limit (BuildKit decides)'}</span>
                </div>
                <p class="hint">0 means no limit. Lower it if many simultaneous compile steps thrash this machine. <span class="rs">Needs an engine restart.</span></p>
              </div>
            </div>

            <aside class="now">
              <p class="eyebrow">Right now</p>
              {#if l}
                <div class="m">
                  <div class="row between"><span>CPU in use by builds</span><strong class="num">{l.cpu.usedCores.toFixed(1)}{l.cpu.limitCores ? ` / ${sig(l.cpu.limitCores)}` : ''} cores</strong></div>
                  <Meter value={l.cpu.usedCores} max={l.cpu.limitCores ?? l.cpu.totalCores} label="CPU in use by builds" height={6} />
                </div>
                <div class="m">
                  <div class="row between"><span>Memory in use by builds</span><strong class="num">{mem(l.memory.usedBytes)}{l.memory.limitBytes ? ` / ${mem(l.memory.limitBytes)}` : ''}</strong></div>
                  <Meter value={l.memory.usedBytes} max={l.memory.limitBytes ?? l.memory.hostTotalBytes} label="Memory in use by builds" height={6} tone={l.memory.guardActive ? 'warning' : 'ember'} />
                </div>
                <dl>
                  <div><dt>Free on the server</dt><dd class="num">{mem(l.memory.hostAvailableBytes)}</dd></div>
                  <div><dt>Peak build memory</dt><dd class="num">{mem(l.memory.peakBytes)}</dd></div>
                  <div><dt>Steps killed for memory</dt><dd class="num">{num(l.memory.oomKills)}</dd></div>
                  <div><dt>Times CPU was throttled</dt><dd class="num">{num(l.cpu.throttledPeriods)}</dd></div>
                </dl>
                {#if l.memory.guardActive}<p class="guard"><Icon name="shield" size={14} /> The guard is holding the cap down: the server has little memory to spare.</p>{/if}
              {/if}
            </aside>
          </div>
        </section>

        <section class="card" id="network">
          <div class="card-head"><div><h2>Build network</h2><p class="card-sub">What build steps can reach. A build runs code you did not write (every dependency's install script), so the default keeps it away from your network.</p></div></div>
          <div class="nets" role="radiogroup" aria-label="Build network">
            {#each NETWORKS as n (n.value)}
              <label class="net" class:on={draft.network.mode === n.value}>
                <input type="radio" name="net" value={n.value} bind:group={draft.network.mode} />
                <span class="nh"><Icon name={n.icon} size={18} /> <strong>{n.title}</strong>{#if n.tag}<span class="badge rec">{n.tag}</span>{/if}</span>
                <span class="nb">{n.body}</span>
              </label>
            {/each}
          </div>
          <p class="foot">
            In effect now: <strong>{app.engine ? NETWORK_LABEL[app.engine.networkMode] : '…'}</strong>.
            {#if app.engine?.networkFallbackReason}<span class="warn-t"><Icon name="alert" size={13} /> {app.engine.networkFallbackReason}</span>{/if}
            <span class="rs">Changing it needs an engine restart.</span>
          </p>
        </section>

        <section class="card" id="history">
          <div class="card-head"><div><h2>History</h2><p class="card-sub">How long build records and their output are kept. This is Kiln's own record, separate from the build cache.</p></div></div>
          <div class="grid3">
            <div>
              <label class="label" for="h-n">Keep at most</label>
              <div class="inline" style="margin-top:0"><input id="h-n" class="input num" type="number" min="10" max="10000" step="10" bind:value={draft.history.maxBuilds} /> <span>builds</span></div>
            </div>
            <div>
              <label class="label" for="h-d">and for no longer than</label>
              <div class="inline" style="margin-top:0"><input id="h-d" class="input num" type="number" min="1" max="3650" bind:value={draft.history.maxAgeDays} /> <span>days</span></div>
            </div>
            <div>
              <label class="label" for="h-l">Output kept per build</label>
              <div class="inline" style="margin-top:0"><input id="h-l" class="input num" type="number" min="1" max="1024" bind:value={gib.logMiB} /> <span>MiB</span></div>
            </div>
          </div>
          <p class="foot">Whichever limit is reached first removes the oldest records. Output beyond the per-build size is cut and marked as cut.</p>
        </section>

        <section class="card" id="certs">
          <div class="card-head"><div><h2>Certificates</h2><p class="card-sub">Defaults for new client certificates</p></div></div>
          <div class="grid3">
            <div>
              <label class="label" for="c-d">New certificates are valid for</label>
              <div class="inline" style="margin-top:0"><input id="c-d" class="input num" type="number" min="1" max="3650" bind:value={draft.clientCertDays} /> <span>days</span></div>
            </div>
          </div>
          <p class="foot">Kiln warns 30 days before a client's certificate expires. Renewing is one command on the workstation. Manage individual clients under <a class="link" href="/clients">Clients</a>.</p>
        </section>

        <section class="card" id="notifications">
          <div class="card-head">
            <div><h2>Notifications</h2><p class="card-sub">Be told when a long build finishes or something needs you</p></div>
            <button class="btn" onclick={() => (editingTarget = blank())}><Icon name="plus" size={14} /> Add</button>
          </div>
          {#if targets.length}
            <ul class="targets">
              {#each targets as t (t.id)}
                <li>
                  <span class="ti"><Icon name={t.type === 'ntfy' ? 'bell' : 'send'} size={16} /></span>
                  <div class="grow" style="min-width:0">
                    <div class="row"><strong>{t.name}</strong><span class="tag">{t.type}</span>{#if !t.enabled}<span class="badge">Off</span>{/if}</div>
                    <div class="mono faint truncate tu">{t.url}</div>
                    <div class="muted te">On {t.events.map((e) => EVENT_LABEL[e] ?? e).join(', ')}{t.events.includes('build.slow') ? ` (${Math.round(t.minDurationSec / 60)} min or longer)` : ''}</div>
                  </div>
                  <Toggle checked={t.enabled} label="Enabled" onchange={(v) => saveTargets(targets.map((x) => (x.id === t.id ? { ...x, enabled: v } : x)), v ? 'Notification on' : 'Notification off')} />
                  <button class="btn ghost sm" onclick={() => (editingTarget = t)}>Edit</button>
                  <button class="btn ghost icon sm" onclick={() => removeTarget(t)} aria-label="Remove {t.name}"><Icon name="trash" size={15} /></button>
                </li>
              {/each}
            </ul>
          {:else}
            <EmptyState icon="bell" title="No notifications yet" compact>Add an ntfy topic or a webhook to hear about failed and long builds.</EmptyState>
          {/if}
        </section>

        <section class="card" id="node">
          <div class="card-head"><div><h2>This server</h2><p class="card-sub">How it is named here and in buildx</p></div></div>
          <div class="grid3">
            <div>
              <label class="label" for="n-name">Display name</label>
              <input id="n-name" class="input" bind:value={draft.nodeName} maxlength="40" spellcheck="false" autocomplete="off" />
            </div>
          </div>
          {#if app.node}
            <dl class="facts">
              <div><dt>Architecture</dt><dd>{app.node.arch}</dd></div>
              <div><dt>Builds natively for</dt><dd class="mono">{app.node.platforms.join(', ')}</dd></div>
              <div><dt>Processor</dt><dd>{app.node.cpuModel} · {app.node.cpus} cores</dd></div>
              <div><dt>Memory</dt><dd>{mem(app.node.memoryBytes)}</dd></div>
              <div><dt>Kernel</dt><dd class="mono">{app.node.kernel}</dd></div>
              <div><dt>Kiln</dt><dd>{app.node.version}{app.node.demo ? ' (demo data)' : ''}</dd></div>
              <div><dt>BuildKit</dt><dd>{app.node.buildkitVersion || '–'}</dd></div>
              <div><dt>Running since</dt><dd><RelTime at={app.node.startedAt} /></dd></div>
            </dl>
          {/if}
        </section>

        <section class="card" id="engine">
          <div class="card-head"><div><h2>Build engine</h2><p class="card-sub">BuildKit, supervised by Kiln</p></div></div>
          <div class="engine">
            <div class="grow">
              <p><strong>{ev.label}.</strong> <span class="muted">{ev.detail}</span></p>
              <p class="muted small">Restarting keeps the cache and every setting. It cancels running builds, and the build port is unavailable for a few seconds.</p>
            </div>
            <a class="btn" href="/activity?tab=engine"><Icon name="terminal" size={14} /> Engine log</a>
            <button class="btn" onclick={() => restartEngine()}><Icon name="refresh" size={14} /> Restart engine</button>
          </div>
        </section>

        <section class="card danger" id="danger">
          <div class="card-head"><div><h2>Danger zone</h2></div></div>
          <div class="engine">
            <div class="grow">
              <p><strong>Replace the certificate authority</strong></p>
              <p class="muted small">Makes a new authority and a new key for the build port, and revokes every client. Every workstation must be connected again. For when the authority's key may have been exposed.</p>
            </div>
            <button class="btn danger" onclick={resetPki}>Replace and revoke everyone</button>
          </div>
        </section>
      </div>
    </div>

    {#if dirty}
      <div class="savebar" role="region" aria-label="Unsaved changes">
        <span><Icon name="edit" size={15} /> You have unsaved changes</span>
        <button class="btn ghost" onclick={reset}>Discard</button>
        <button class="btn primary" onclick={save} disabled={saving || !draft.nodeName.trim()}>{#if saving}<Icon name="refresh" class="spin" size={14} />{/if} Save changes</button>
      </div>
    {/if}
  {:else}
    <div class="loading"><Icon name="refresh" class="spin" /> Loading settings…</div>
  {/if}
</div>

{#if editingTarget}
  {#key editingTarget.id}<NotifyDialog target={editingTarget} onsave={upsertTarget} onclose={() => (editingTarget = null)} />{/key}
{/if}

<style>
  .layout {
    display: grid;
    grid-template-columns: 11.5rem minmax(0, 1fr);
    gap: 1.5rem;
    align-items: start;
  }
  .toc {
    position: sticky;
    top: calc(var(--header-h) + 1.25rem);
    display: flex;
    flex-direction: column;
    gap: 1px;
  }
  .toc a {
    padding: 0.4rem 0.7rem;
    border-left: 2px solid var(--border);
    color: var(--text-2);
    font-size: var(--fs-md);
    font-weight: 550;
  }
  .toc a:hover {
    color: var(--text);
    border-left-color: var(--border-strong);
  }
  .toc a.on {
    color: var(--text);
    border-left-color: var(--ember-500);
  }
  .sections {
    display: flex;
    flex-direction: column;
    gap: 1.125rem;
    min-width: 0;
    max-width: 1080px;
    padding-bottom: 4rem;
  }
  .sections > section {
    scroll-margin-top: calc(var(--header-h) + 1rem);
  }
  .card-head .card-sub {
    max-width: 78ch;
    margin-top: 0.1rem;
    line-height: 1.45;
  }
  .banner,
  .warnrow {
    display: flex;
    align-items: center;
    gap: 0.6rem;
    padding: 0.6rem 0.75rem 0.6rem 0.9rem;
    border: 1px solid rgb(251 179 21 / 0.4);
    border-radius: var(--r-md);
    background: var(--warning-wash);
    font-size: var(--fs-md);
  }
  .banner > :global(svg),
  .warnrow > :global(svg) {
    color: var(--warning);
    flex: none;
  }
  .warnrow {
    margin: 1rem 1.125rem 0;
  }
  .split {
    display: grid;
    grid-template-columns: minmax(0, 1fr) minmax(250px, 320px);
  }
  .fields {
    display: flex;
    flex-direction: column;
    gap: 1.6rem;
    padding: 1.125rem;
    min-width: 0;
  }
  .f {
    display: flex;
    flex-direction: column;
    gap: 0.45rem;
    min-width: 0;
  }
  .val strong {
    font-weight: 650;
  }
  .hint {
    margin: 0;
    max-width: 68ch;
  }
  .hint.warn {
    display: flex;
    gap: 0.4rem;
    color: var(--warning);
  }
  .hint.warn :global(svg) {
    flex: none;
    margin-top: 2px;
  }
  .rs {
    color: var(--text-2);
    font-weight: 550;
    white-space: nowrap;
  }
  .inline {
    display: flex;
    align-items: center;
    gap: 0.55rem;
    margin-top: 0.35rem;
    font-size: var(--fs-md);
    color: var(--text-2);
    flex-wrap: wrap;
  }
  .inline label {
    min-width: 9.5rem;
    color: var(--text);
  }
  .inline .input {
    width: 5.5rem;
  }
  .now {
    display: flex;
    flex-direction: column;
    gap: 0.9rem;
    padding: 1.125rem;
    border-left: 1px solid var(--border-soft);
    background: var(--surface-2);
    font-size: var(--fs-md);
  }
  .m {
    display: flex;
    flex-direction: column;
    gap: 0.4rem;
    color: var(--text-2);
  }
  .m strong {
    color: var(--text);
    font-weight: 600;
  }
  .now dl {
    display: grid;
    gap: 0.35rem;
    padding-top: 0.75rem;
    border-top: 1px solid var(--border);
  }
  .now dl > div {
    display: flex;
    justify-content: space-between;
    gap: 1rem;
  }
  .now dt {
    color: var(--text-2);
  }
  .now dd {
    font-weight: 600;
  }
  .guard {
    display: flex;
    gap: 0.45rem;
    color: var(--warning);
    font-size: var(--fs-sm);
    font-weight: 550;
    line-height: 1.45;
  }
  .guard :global(svg) {
    flex: none;
    margin-top: 1px;
  }
  .nets {
    display: grid;
    grid-template-columns: repeat(3, minmax(0, 1fr));
    gap: 0.75rem;
    padding: 1.125rem;
  }
  .net {
    position: relative;
    display: flex;
    flex-direction: column;
    gap: 0.45rem;
    padding: 0.9rem 1rem;
    border: 1px solid var(--border);
    border-radius: var(--r-md);
    background: var(--surface-2);
    cursor: pointer;
    transition:
      border-color 0.12s,
      background 0.12s;
  }
  .net:hover {
    border-color: var(--border-strong);
  }
  .net.on {
    border-color: var(--ember-500);
    background: var(--ember-wash);
  }
  .net input {
    position: absolute;
    top: 0.95rem;
    right: 0.9rem;
  }
  .nh {
    display: flex;
    align-items: center;
    gap: 0.5rem;
    padding-right: 1.5rem;
    flex-wrap: wrap;
  }
  .nh :global(svg) {
    color: var(--text-2);
  }
  .net.on .nh :global(svg) {
    color: var(--ember-300);
  }
  .nb {
    color: var(--text-2);
    font-size: var(--fs-md);
    line-height: 1.5;
  }
  .badge.rec {
    border-color: var(--ember-700);
    background: var(--ember-wash);
    color: var(--ember-200);
  }
  .foot {
    padding: 0.8rem 1.125rem 0.95rem;
    border-top: 1px solid var(--border-soft);
    color: var(--text-3);
    font-size: var(--fs-sm);
    line-height: 1.55;
  }
  .foot strong {
    color: var(--text-2);
    font-weight: 600;
  }
  .warn-t {
    display: inline-flex;
    align-items: center;
    gap: 0.3rem;
    color: var(--warning);
  }
  .grid3 {
    display: grid;
    grid-template-columns: repeat(3, minmax(0, 1fr));
    gap: 1.25rem;
    padding: 1.125rem;
  }
  .grid3 .input {
    max-width: 16rem;
  }
  .facts {
    display: grid;
    grid-template-columns: repeat(4, minmax(0, 1fr));
    gap: 0.9rem 1.25rem;
    padding: 1rem 1.125rem 1.125rem;
    border-top: 1px solid var(--border-soft);
  }
  .facts dt {
    font-size: var(--fs-xs);
    color: var(--text-3);
    font-weight: 600;
  }
  .facts dd {
    font-size: var(--fs-md);
    overflow-wrap: anywhere;
  }
  .targets li {
    display: flex;
    align-items: center;
    gap: 0.75rem;
    padding: 0.8rem 1.125rem;
  }
  .targets li + li {
    border-top: 1px solid var(--border-soft);
  }
  .ti {
    display: grid;
    place-items: center;
    width: 2.1rem;
    height: 2.1rem;
    border-radius: 50%;
    background: var(--surface-2);
    border: 1px solid var(--border);
    color: var(--text-2);
    flex: none;
  }
  .tu,
  .te {
    font-size: var(--fs-sm);
  }
  .engine {
    display: flex;
    align-items: center;
    gap: 0.75rem;
    padding: 1rem 1.125rem;
    flex-wrap: wrap;
  }
  .engine .grow {
    min-width: 16rem;
  }
  .small {
    font-size: var(--fs-md);
    margin-top: 0.25rem;
    max-width: 70ch;
    line-height: 1.5;
  }
  .danger {
    border-color: rgb(220 60 61 / 0.35);
  }
  .danger h2 {
    color: var(--critical-ink);
  }
  .savebar {
    position: sticky;
    bottom: 1rem;
    z-index: 20;
    display: flex;
    align-items: center;
    gap: 0.6rem;
    align-self: center;
    margin-top: -3rem;
    padding: 0.55rem 0.6rem 0.55rem 1rem;
    border: 1px solid var(--ember-600);
    border-radius: 999px;
    background: var(--surface-3);
    box-shadow: var(--shadow-pop);
    font-size: var(--fs-md);
    font-weight: 550;
  }
  .savebar span {
    display: inline-flex;
    align-items: center;
    gap: 0.45rem;
    margin-right: 0.75rem;
  }
  .savebar :global(.btn) {
    border-radius: 999px;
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
    .layout {
      grid-template-columns: minmax(0, 1fr);
      gap: 0.875rem;
    }
    .toc {
      position: static;
      flex-direction: row;
      overflow-x: auto;
      gap: 0.35rem;
      padding-bottom: 0.25rem;
    }
    .toc a {
      border-left: 0;
      border: 1px solid var(--border);
      border-radius: 999px;
      white-space: nowrap;
      padding: 0.3rem 0.7rem;
    }
    .toc a.on {
      border-color: var(--ember-500);
    }
    .split {
      grid-template-columns: minmax(0, 1fr);
    }
    .now {
      border-left: 0;
      border-top: 1px solid var(--border-soft);
      border-radius: 0 0 var(--r-lg) var(--r-lg);
    }
    .facts {
      grid-template-columns: repeat(2, minmax(0, 1fr));
    }
  }
  @media (max-width: 720px) {
    .nets,
    .grid3 {
      grid-template-columns: minmax(0, 1fr);
    }
    .inline label {
      min-width: 0;
      flex-basis: 100%;
    }
    .targets li {
      flex-wrap: wrap;
    }
    .savebar {
      bottom: 4.75rem;
      border-radius: var(--r-lg);
      flex-wrap: wrap;
      justify-content: flex-end;
    }
    .savebar span {
      flex-basis: 100%;
    }
  }
</style>
