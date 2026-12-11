<script lang="ts">
  import { api, message } from '$lib/api/client'
  import type { Client, ClientBundle, CreateClientResponse, Enrollment } from '$lib/api/types'
  import { app } from '$lib/app.svelte'
  import CodeBlock from '$lib/components/CodeBlock.svelte'
  import Icon from '$lib/components/Icon.svelte'
  import Segmented from '$lib/components/Segmented.svelte'
  import { confirm } from '$lib/confirm.svelte'
  import { buildxCreate, bundleScript, enrollCommand, hostPort, useCommands, safe } from '$lib/enroll'
  import { clock } from '$lib/format'
  import { router } from '$lib/router.svelte'
  import { download, toasts } from '$lib/toasts.svelte'

  type Phase = 'name' | 'connect' | 'done'

  let phase = $state<Phase>('name')
  let name = $state('')
  let note = $state('')
  let days = $state<number | undefined>(undefined)
  let creating = $state(false)
  let formError = $state<string | null>(null)

  let client = $state<Client | null>(null)
  let enrollment = $state<Enrollment | null>(null)
  let before = $state<string | undefined>(undefined)
  let bundle = $state<ClientBundle | null>(null)
  let bundling = $state(false)
  let method = $state<'command' | 'bundle'>('command')

  let host = $state('')
  let builder = $state('kiln')
  let mode = $state<'create' | 'append'>('create')
  let local = $state(false)
  let explain = $state(false)

  $effect(() => {
    void app.epoch
    if (!app.clientsLoaded) void app.loadClients().catch(() => {})
    void app.loadSettings().catch(() => {})
  })

  const meta = $derived(app.clientMeta)
  const endpoint = $derived(meta?.endpoints.find((e) => `${e.host}:${e.port}` === host) ?? meta?.endpoints.find((e) => e.recommended) ?? meta?.endpoints[0])
  $effect(() => {
    if (!host && endpoint) host = `${endpoint.host}:${endpoint.port}`
  })

  // Resume for an existing client (finish a pending one, or renew): /clients/new?client=<id>
  const resumeId = $derived(router.query.get('client'))
  let resumed = false
  $effect(() => {
    if (!resumeId || resumed || !app.clientsLoaded) return
    const c = app.clients.get(resumeId)
    if (!c) return
    resumed = true
    client = c
    name = c.name
    before = c.fingerprint
    void newCode()
  })

  async function create(e: SubmitEvent) {
    e.preventDefault()
    if (creating || !name.trim()) return
    creating = true
    formError = null
    try {
      const r = await api.post<CreateClientResponse>('/clients', { name: name.trim(), note: note.trim() || undefined, expiresDays: days })
      client = r.client
      enrollment = r.enrollment
      before = undefined
      app.clients.set(r.client.id, r.client)
      phase = 'connect'
      router.navigate(`/clients/new?client=${r.client.id}`, { replace: true })
      resumed = true
    } catch (err) {
      formError = message(err)
    } finally {
      creating = false
    }
  }

  async function newCode() {
    if (!client) return
    try {
      enrollment = await api.post<Enrollment>(`/clients/${client.id}/enrollment`)
      phase = 'connect'
    } catch (e) {
      toasts.error('Could not make an enrollment code', message(e))
    }
  }

  // The workstation enrolling shows up as a change to the client: follow it live, and poll in case an event was missed.
  const current = $derived(client ? (app.clients.get(client.id) ?? client) : null)
  $effect(() => {
    if (phase !== 'connect' || !current) return
    if (current.status === 'active' && current.fingerprint && current.fingerprint !== before) phase = 'done'
  })
  $effect(() => {
    if (phase !== 'connect') return
    const t = setInterval(() => void app.loadClients().catch(() => {}), 5000)
    return () => clearInterval(t)
  })

  const left = $derived(enrollment ? Date.parse(enrollment.expiresAt) - app.clock : 0)
  const command = $derived(endpoint && meta && enrollment ? enrollCommand({ endpoint, pin: meta.ca.pin, code: enrollment.code, builder, node: meta.nodeName, mode, local }) : '')
  const manual = $derived(endpoint && meta ? { endpoint, builder, node: meta.nodeName, platform: meta.platform, serverName: meta.ca.serverName, mode } : null)
  const use = $derived(meta && app.node ? useCommands(builder, meta.platform, app.node.arch) : null)

  async function makeBundle() {
    if (!client) return
    const ok = await confirm({
      title: 'Make the key on this server?',
      message: 'The server will generate the private key and show it to you once. Anyone who sees it can build here as this client, so only do this on a connection and a screen you trust. The one-line command avoids this: there the key never leaves the workstation.',
      confirmLabel: 'Generate the bundle',
    })
    if (!ok) return
    bundling = true
    try {
      bundle = await api.post<ClientBundle>(`/clients/${client.id}/bundle`)
      app.clients.set(bundle.client.id, bundle.client)
      before = bundle.client.fingerprint
    } catch (e) {
      toasts.error('Could not generate the bundle', message(e))
    } finally {
      bundling = false
    }
  }

  const fileBase = $derived((current?.name ?? 'client').replace(/[^A-Za-z0-9._-]/g, '-'))
</script>

<div class="page narrow">
  <a class="back" href="/clients"><Icon name="arrow-left" size={14} /> Clients</a>

  <ol class="stepper" aria-label="Progress">
    <li class:on={phase === 'name'} class:done={phase !== 'name'}><span class="n">{#if phase !== 'name'}<Icon name="check" size={13} />{:else}1{/if}</span> Name it</li>
    <li class:on={phase === 'connect'} class:done={phase === 'done'}><span class="n">{#if phase === 'done'}<Icon name="check" size={13} />{:else}2{/if}</span> Connect it</li>
    <li class:on={phase === 'done'}><span class="n">3</span> Build</li>
  </ol>

  {#if phase === 'name'}
    <section class="card">
      <form class="card-pad form" onsubmit={create}>
        <div>
          <h2>Which workstation is this?</h2>
          <p class="muted lead">It gets its own certificate, so its builds are listed under this name and it can be revoked on its own.</p>
        </div>
        <div>
          <label class="label" for="client-name">Name</label>
          <!-- svelte-ignore a11y_autofocus -->
          <input id="client-name" class="input lgi" bind:value={name} required maxlength="48" placeholder="workbench" autocomplete="off" spellcheck="false" autofocus aria-invalid={!!formError} />
          {#if formError}<p class="err" role="alert"><Icon name="error" size={14} /> {formError}</p>{:else}<p class="hint">The machine's name, or whose it is.</p>{/if}
        </div>
        <div class="two">
          <div>
            <label class="label" for="client-note">Note <span class="faint">(optional)</span></label>
            <input id="client-note" class="input" bind:value={note} maxlength="120" placeholder="x86_64 desktop in the office" autocomplete="off" />
          </div>
          <div>
            <label class="label" for="client-days">Certificate valid for</label>
            <select id="client-days" class="select" bind:value={days}>
              <option value={undefined}>{app.settings ? `${app.settings.clientCertDays} days (default)` : 'Default'}</option>
              <option value={30}>30 days</option>
              <option value={90}>90 days</option>
              <option value={365}>1 year</option>
              <option value={730}>2 years</option>
              <option value={1825}>5 years</option>
            </select>
          </div>
        </div>
        <div class="row">
          <button class="btn primary lg" type="submit" disabled={creating || !name.trim()}>{#if creating}<Icon name="refresh" class="spin" />{/if} Create and continue</button>
          <a class="btn ghost lg" href="/clients">Cancel</a>
        </div>
      </form>
    </section>
  {:else if phase === 'connect' && meta && endpoint}
    <section class="card">
      <div class="card-head">
        <div>
          <h2>Connect {current?.name}</h2>
          <p class="card-sub">Run this on the workstation, as the user who runs <span class="mono">docker</span> there</p>
        </div>
        <Segmented
          label="How to connect"
          bind:value={method}
          size="sm"
          options={[
            { value: 'command', label: 'One command' },
            { value: 'bundle', label: 'Certificate bundle' },
          ]}
        />
      </div>

      {#if method === 'command'}
        <div class="card-pad conn">
          <div class="opts">
            <div>
              <label class="label" for="ep">This server's address</label>
              <select id="ep" class="select" bind:value={host}>
                {#each meta.endpoints as e (`${e.host}:${e.port}`)}<option value={`${e.host}:${e.port}`}>{hostPort(e)}{e.recommended ? '  (recommended)' : e.public ? '  (public)' : ''}</option>{/each}
              </select>
              <p class="hint">{endpoint.caveat ?? 'An IP address, because buildx cannot resolve .local names.'}</p>
            </div>
            <div>
              <label class="label" for="builder">buildx builder name</label>
              <input id="builder" class="input mono" bind:value={builder} maxlength="40" spellcheck="false" autocomplete="off" />
              <p class="hint">Builds choose it with <span class="mono">BUILDX_BUILDER={safe(builder || 'kiln')}</span>.</p>
            </div>
            <fieldset>
              <legend class="label">On that workstation, the builder</legend>
              <label class="radio"><input type="radio" bind:group={mode} value="create" /> <span>does not exist yet: <strong>create it</strong></span></label>
              <label class="radio"><input type="radio" bind:group={mode} value="append" /> <span>already has another Kiln server: <strong>add this one</strong></span></label>
            </fieldset>
            <div>
              <span class="label">Its own architecture</span>
              <label class="radio"><input type="checkbox" bind:checked={local} /> <span>Also build the workstation's own architecture on the workstation, through the same builder</span></label>
            </div>
          </div>

          <div class="cmd" data-enroll-command>
            {#if left > 0 && enrollment}
              <CodeBlock code={command} label="Copy" prompt />
              <div class="status">
                <span class="wait"><Icon name="refresh" size={14} class="spin" /> Waiting for the workstation to run it…</span>
                <span class="grow"></span>
                <span class="exp num" class:soon={left < 120_000}>Code {enrollment.code} expires in {clock(left)}</span>
                <button class="btn ghost sm" onclick={newCode}>New code</button>
              </div>
            {:else}
              <div class="expired">
                <Icon name="clock" size={18} />
                <div class="grow"><strong>The enrollment code has expired</strong><p class="muted">Codes work once and for fifteen minutes.</p></div>
                <button class="btn primary" onclick={newCode}>Make a new code</button>
              </div>
            {/if}
            <p class="needs">Needs <span class="mono">docker</span> with buildx, <span class="mono">curl</span> and <span class="mono">openssl</span> on the workstation (Linux, macOS or WSL).</p>
            <button class="disclose" aria-expanded={explain} onclick={() => (explain = !explain)}><Icon name={explain ? 'chevron-down' : 'chevron-right'} size={14} /> What this command does, and why it is safe to pipe to a shell</button>
            {#if explain}
              <ol class="what">
                <li>It downloads a short script from this server's build port. <span class="mono">--pinnedpubkey</span> makes curl refuse any server whose key is not this one, so <span class="mono">-k</span> (needed because the workstation does not know this server's certificate authority yet) cannot be abused by someone in the middle. To read the script first, run the command without <span class="mono">| sh</span>.</li>
                <li>The script makes a private key with <span class="mono">openssl</span> <strong>on the workstation</strong> and sends only a signing request. The key never leaves that machine.</li>
                <li>This server signs it once, for the code above, and returns the certificate. Files go to <span class="mono">~/.kiln/{meta.nodeName}/</span>, readable only by that user.</li>
                <li>It runs <span class="mono">docker buildx create{mode === 'append' ? ' --append' : ''} --name {builder || 'kiln'} --driver remote …</span> so buildx sends <span class="mono">{meta.platform}</span> builds here{local ? ', and adds the workstation itself for its own architecture' : ''}.</li>
              </ol>
            {/if}
          </div>
        </div>
      {:else}
        <div class="card-pad bundle">
          {#if !bundle}
            <div class="why">
              <Icon name="key" size={20} />
              <div>
                <strong>For workstations where the one-line command cannot run</strong>
                <p class="muted">The server generates the private key and hands you the three files. It is shown once and not kept. Prefer the one-line command when you can: there the key is made on the workstation and never travels.</p>
              </div>
            </div>
            <button class="btn" onclick={makeBundle} disabled={bundling}>{#if bundling}<Icon name="refresh" class="spin" size={14} />{/if} Generate certificate bundle</button>
          {:else if manual}
            <div class="once" role="alert"><Icon name="alert" size={16} /> <span><strong>Shown once.</strong> Download the files or copy the script now; leaving this page discards the private key for good.</span></div>
            <div class="files">
              <button class="btn" onclick={() => download(`${fileBase}-ca.pem`, bundle!.caPem, 'application/x-pem-file')}><Icon name="download" size={14} /> ca.pem</button>
              <button class="btn" onclick={() => download(`${fileBase}-cert.pem`, bundle!.certPem, 'application/x-pem-file')}><Icon name="download" size={14} /> cert.pem</button>
              <button class="btn" onclick={() => download(`${fileBase}-key.pem`, bundle!.keyPem, 'application/x-pem-file')}><Icon name="download" size={14} /> key.pem</button>
              <button class="btn" onclick={() => download(`kiln-setup-${fileBase}.sh`, bundleScript(bundle!, manual), 'text/x-shellscript')}><Icon name="terminal" size={14} /> Setup script with all three</button>
            </div>
            <p class="label" style="margin-top:1rem">Then, with the three files in <span class="mono">~/.kiln/{meta.nodeName}/</span> as <span class="mono">ca.pem</span>, <span class="mono">cert.pem</span> and <span class="mono">key.pem</span>:</p>
            <CodeBlock code={buildxCreate(manual)} wrap={false} />
            <div class="row" style="margin-top:1rem"><button class="btn primary" onclick={() => (phase = 'done')}>I have saved them: continue</button></div>
          {/if}
        </div>
      {/if}
    </section>
  {:else if phase === 'done' && use && meta}
    <section class="card done" data-enrolled>
      <div class="card-pad">
        <div class="hooray">
          <span class="tick"><Icon name="check" size={22} stroke={2.4} /></span>
          <div>
            <h2>{current?.name} can build here</h2>
            <p class="muted">Its certificate is valid {current?.expiresAt ? `until ${new Date(current.expiresAt).toLocaleDateString(undefined, { year: 'numeric', month: 'long', day: 'numeric' })}` : ''}. Builds it sends show up under <a class="link" href="/builds">Builds</a> as they run.</p>
          </div>
        </div>
        <ol class="use">
          <li>
            <h3>Check the connection</h3>
            <CodeBlock code={use.check} prompt />
            <p class="hint">It should list <span class="mono">{meta.nodeName}</span> as running, with <span class="mono">{meta.platform}</span> among its platforms.</p>
          </li>
          <li>
            <h3>Build a StartOS package</h3>
            <CodeBlock code={use.startos} prompt />
            <p class="hint"><span class="mono">start-cli</span> builds through whichever builder <span class="mono">BUILDX_BUILDER</span> names, so the {app.node?.arch} image is compiled here, natively, and streamed back. Nothing in the project changes.</p>
          </li>
          <li>
            <h3>Or any image</h3>
            <CodeBlock code={use.build} prompt />
          </li>
          <li>
            <h3>Make it the default <span class="faint">(optional)</span></h3>
            <CodeBlock code={use.use} prompt />
          </li>
        </ol>
        <div class="row">
          <a class="btn primary" href="/clients">Done</a>
          <a class="btn ghost" href="/clients/new" data-native>Connect another</a>
        </div>
      </div>
    </section>
  {:else if phase === 'connect' && meta && !meta.endpoints.length}
    <section class="card card-pad">
      <h2>The build port has no address</h2>
      <p class="muted">StartOS is not publishing Kiln's build port on any address, so a workstation has nothing to connect to. In StartOS, open Kiln's <strong>Interfaces</strong>, choose <strong>Build Port</strong> and enable at least one LAN address (an IP address works best), then come back to this page.</p>
    </section>
  {:else}
    <div class="loading"><Icon name="refresh" class="spin" /> Loading…</div>
  {/if}
</div>

<style>
  .narrow {
    max-width: 1040px;
  }
  .back {
    display: inline-flex;
    align-items: center;
    gap: 0.35rem;
    align-self: flex-start;
    color: var(--text-2);
    font-size: var(--fs-md);
    font-weight: 550;
  }
  .back:hover {
    color: var(--ember-300);
  }
  .stepper {
    display: flex;
    align-items: center;
    gap: 0.5rem;
    font-size: var(--fs-md);
    color: var(--text-3);
    font-weight: 600;
    flex-wrap: wrap;
  }
  .stepper li {
    display: flex;
    align-items: center;
    gap: 0.5rem;
  }
  .stepper li + li::before {
    content: '';
    width: 2.25rem;
    height: 1px;
    background: var(--border-strong);
    margin-right: 0.25rem;
  }
  .stepper .n {
    display: grid;
    place-items: center;
    width: 1.5rem;
    height: 1.5rem;
    border-radius: 50%;
    border: 1px solid var(--border-strong);
    font-size: var(--fs-sm);
  }
  .stepper .on {
    color: var(--text);
  }
  .stepper .on .n {
    border-color: var(--ember-500);
    background: var(--ember-wash);
    color: var(--ember-300);
  }
  .stepper .done .n {
    border-color: var(--good);
    color: var(--good);
  }
  .form {
    display: flex;
    flex-direction: column;
    gap: 1.25rem;
    max-width: 38rem;
    padding: 1.5rem;
  }
  .lead {
    margin-top: 0.35rem;
    line-height: 1.55;
  }
  .lgi {
    height: 2.625rem;
    font-size: var(--fs-lg);
  }
  .two {
    display: grid;
    grid-template-columns: 1fr 1fr;
    gap: 1rem;
  }
  .err {
    display: flex;
    align-items: center;
    gap: 0.4rem;
    margin-top: 0.4rem;
    color: var(--critical-ink);
    font-size: var(--fs-md);
    font-weight: 550;
  }
  .conn {
    display: grid;
    grid-template-columns: minmax(0, 300px) minmax(0, 1fr);
    gap: 1.75rem;
    align-items: start;
  }
  .opts {
    display: flex;
    flex-direction: column;
    gap: 1.1rem;
  }
  fieldset {
    border: 0;
    padding: 0;
    margin: 0;
    min-width: 0;
  }
  .radio {
    display: flex;
    align-items: flex-start;
    gap: 0.55rem;
    padding: 0.25rem 0;
    font-size: var(--fs-md);
    color: var(--text-2);
    cursor: pointer;
    line-height: 1.45;
  }
  .radio input {
    margin-top: 0.15rem;
  }
  .radio strong {
    color: var(--text);
    font-weight: 600;
  }
  .cmd {
    display: flex;
    flex-direction: column;
    gap: 0.7rem;
    min-width: 0;
  }
  .cmd :global(pre) {
    font-size: var(--fs-md);
    padding-top: 1rem;
    padding-bottom: 1rem;
  }
  .cmd :global(.prompt::before) {
    top: 1rem;
    font-size: var(--fs-md);
  }
  .status {
    display: flex;
    align-items: center;
    gap: 0.6rem;
    flex-wrap: wrap;
    font-size: var(--fs-md);
  }
  .wait {
    display: inline-flex;
    align-items: center;
    gap: 0.45rem;
    color: var(--ember-300);
    font-weight: 600;
  }
  .exp {
    color: var(--text-3);
    font-size: var(--fs-sm);
  }
  .exp.soon {
    color: var(--warning);
  }
  .expired {
    display: flex;
    align-items: center;
    gap: 0.8rem;
    padding: 0.9rem 1rem;
    border: 1px solid rgb(251 179 21 / 0.4);
    border-radius: var(--r-md);
    background: var(--warning-wash);
  }
  .expired > :global(svg) {
    color: var(--warning);
  }
  .needs {
    font-size: var(--fs-sm);
    color: var(--text-3);
  }
  .disclose {
    display: inline-flex;
    align-items: center;
    gap: 0.35rem;
    align-self: flex-start;
    border: 0;
    padding: 0.2rem 0;
    background: none;
    color: var(--text-2);
    font-size: var(--fs-md);
    font-weight: 550;
    text-align: left;
  }
  .disclose:hover {
    color: var(--text);
  }
  .what {
    list-style: decimal;
    padding-left: 1.3rem;
    display: grid;
    gap: 0.55rem;
    color: var(--text-2);
    font-size: var(--fs-md);
    line-height: 1.6;
  }
  .what strong {
    color: var(--text);
    font-weight: 600;
  }
  .bundle {
    display: flex;
    flex-direction: column;
    align-items: flex-start;
    gap: 0.9rem;
  }
  .bundle :global(.code) {
    align-self: stretch;
  }
  .why {
    display: flex;
    gap: 0.8rem;
    max-width: 64ch;
  }
  .why > :global(svg) {
    color: var(--text-3);
    margin-top: 2px;
  }
  .why p {
    margin-top: 0.2rem;
    line-height: 1.55;
  }
  .once {
    display: flex;
    gap: 0.6rem;
    align-self: stretch;
    padding: 0.65rem 0.85rem;
    border: 1px solid rgb(251 179 21 / 0.45);
    border-radius: var(--r-md);
    background: var(--warning-wash);
    font-size: var(--fs-md);
  }
  .once :global(svg) {
    color: var(--warning);
    margin-top: 2px;
  }
  .files {
    display: flex;
    flex-wrap: wrap;
    gap: 0.5rem;
  }
  .done .card-pad {
    display: flex;
    flex-direction: column;
    gap: 1.5rem;
    padding: 1.5rem;
  }
  .hooray {
    display: flex;
    align-items: center;
    gap: 1rem;
  }
  .hooray p {
    margin-top: 0.25rem;
  }
  .tick {
    display: grid;
    place-items: center;
    width: 2.75rem;
    height: 2.75rem;
    border-radius: 50%;
    background: var(--good-wash);
    border: 1px solid var(--good);
    color: var(--good);
    flex: none;
    animation: pop 0.4s var(--ease);
  }
  @keyframes pop {
    from {
      transform: scale(0.6);
      opacity: 0;
    }
  }
  .use {
    display: grid;
    grid-template-columns: 1fr 1fr;
    gap: 1.25rem 1.5rem;
    counter-reset: s;
  }
  .use li {
    min-width: 0;
  }
  .use h3 {
    margin-bottom: 0.45rem;
  }
  .loading {
    display: flex;
    align-items: center;
    justify-content: center;
    gap: 0.5rem;
    height: 30vh;
    color: var(--text-3);
  }
  @media (max-width: 860px) {
    .conn,
    .use,
    .two {
      grid-template-columns: minmax(0, 1fr);
    }
    .form {
      padding: 1.125rem;
    }
    .stepper li + li::before {
      width: 1rem;
    }
  }
</style>
