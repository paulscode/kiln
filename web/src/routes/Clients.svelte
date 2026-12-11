<script lang="ts">
  import { tick } from 'svelte'
  import { api, message } from '$lib/api/client'
  import type { CaInfo, Client, ClientStatus } from '$lib/api/types'
  import { app } from '$lib/app.svelte'
  import CopyButton from '$lib/components/CopyButton.svelte'
  import Dialog from '$lib/components/Dialog.svelte'
  import EmptyState from '$lib/components/EmptyState.svelte'
  import Icon, { type IconName } from '$lib/components/Icon.svelte'
  import Menu, { type MenuItem } from '$lib/components/Menu.svelte'
  import RelTime from '$lib/components/RelTime.svelte'
  import { confirm } from '$lib/confirm.svelte'
  import { hostPort } from '$lib/enroll'
  import { bytes, day, num, plural, relative } from '$lib/format'
  import { router } from '$lib/router.svelte'
  import { toasts } from '$lib/toasts.svelte'

  let failure = $state<string | null>(null)
  let editing = $state<Client | null>(null)
  let editName = $state('')
  let editNote = $state('')
  let saving = $state(false)
  let open = $state<string | null>(null)

  $effect(() => {
    void app.epoch
    app.loadClients().then(
      () => (failure = null),
      (e) => (failure = message(e)),
    )
  })

  const ORDER: Record<ClientStatus, number> = { active: 0, pending: 1, expired: 2, revoked: 3 }
  const clients = $derived([...app.clients.values()].sort((a, b) => Number(b.connections > 0) - Number(a.connections > 0) || ORDER[a.status] - ORDER[b.status] || a.name.localeCompare(b.name)))
  const meta = $derived(app.clientMeta)
  const focus = $derived(router.query.get('focus'))

  $effect(() => {
    if (!focus || !app.clientsLoaded) return
    open = focus
    void tick().then(() => document.getElementById(`client-${focus}`)?.scrollIntoView({ block: 'center', behavior: 'smooth' }))
  })

  const STATUS: Record<ClientStatus, { label: string; icon: IconName; cls: string }> = {
    active: { label: 'Active', icon: 'ok', cls: 'good' },
    pending: { label: 'Waiting to enroll', icon: 'hourglass', cls: 'wait' },
    revoked: { label: 'Revoked', icon: 'ban', cls: 'off' },
    expired: { label: 'Expired', icon: 'clock', cls: 'warn' },
  }

  const daysLeft = (c: Client) => (c.expiresAt ? Math.ceil((Date.parse(c.expiresAt) - app.clock) / 86_400_000) : undefined)
  const expiring = (c: Client) => c.status === 'active' && (daysLeft(c) ?? 999) <= 30

  function startEdit(c: Client) {
    editing = c
    editName = c.name
    editNote = c.note ?? ''
  }
  async function saveEdit() {
    if (!editing) return
    saving = true
    try {
      const c = await api.patch<Client>(`/clients/${editing.id}`, { name: editName.trim(), note: editNote.trim() })
      app.clients.set(c.id, c)
      editing = null
    } catch (e) {
      toasts.error('Could not save', message(e))
    } finally {
      saving = false
    }
  }

  async function revoke(c: Client) {
    const ok = await confirm({
      title: `Revoke ${c.name}?`,
      message: `Its certificate stops working at once${c.connections ? ` and its ${plural(c.connections, 'open connection')} ${c.connections === 1 ? 'is' : 'are'} dropped, which fails any build it is running` : ''}. To let it build here again later, add it as a new client.`,
      confirmLabel: 'Revoke',
      danger: true,
    })
    if (!ok) return
    try {
      const r = await api.post<Client>(`/clients/${c.id}/revoke`)
      app.clients.set(r.id, r)
      toasts.success(`${c.name} revoked`)
    } catch (e) {
      toasts.error('Could not revoke', message(e))
    }
  }

  async function remove(c: Client) {
    const ok = await confirm({
      title: `Delete ${c.name}?`,
      message: c.status === 'active' ? 'Its certificate is revoked and it disappears from this list. Its past builds stay in the history.' : 'It disappears from this list. Its past builds stay in the history.',
      confirmLabel: 'Delete',
      danger: true,
    })
    if (!ok) return
    try {
      await api.del(`/clients/${c.id}`)
      app.clients.delete(c.id)
      toasts.success(`${c.name} deleted`)
    } catch (e) {
      toasts.error('Could not delete', message(e))
    }
  }

  function menu(c: Client): MenuItem[] {
    const items: MenuItem[] = [{ label: 'Rename or edit note', icon: 'edit', onselect: () => startEdit(c) }]
    if (c.status === 'pending') items.push({ label: 'Show the enrollment command', icon: 'terminal', onselect: () => router.navigate(`/clients/new?client=${c.id}`) })
    // A revoked client stays revoked (the server refuses to re-enroll it); add a new client instead.
    else if (c.status !== 'revoked') items.push({ label: c.status === 'active' ? 'Renew its certificate' : 'Issue a new certificate', icon: 'refresh', onselect: () => router.navigate(`/clients/new?client=${c.id}`) })
    items.push({ label: 'Builds from this client', icon: 'layers', disabled: !c.builds, onselect: () => router.navigate(`/builds?client=${c.id}`) })
    if (c.status === 'active' || c.status === 'pending') items.push({ label: 'Revoke', icon: 'ban', danger: true, onselect: () => void revoke(c) })
    items.push({ label: 'Delete', icon: 'trash', danger: true, onselect: () => void remove(c) })
    return items
  }

  const caDays = (ca: CaInfo) => Math.round((Date.parse(ca.expiresAt) - app.clock) / 86_400_000)
</script>

<div class="page">
  <div class="top">
    <p class="muted intro">Each workstation that may build here holds its own certificate. A certificate is as good as a shell in the build sandbox, so give one only to machines you trust, and revoke it when one goes away.</p>
    <a class="btn primary" href="/clients/new"><Icon name="plus" size={15} /> Connect a workstation</a>
  </div>

  {#if failure && !app.clientsLoaded}
    <div class="card"><EmptyState icon="error" title="Could not load clients">{failure}</EmptyState></div>
  {:else if !app.clientsLoaded}
    <div class="loading"><Icon name="refresh" class="spin" /> Loading clients…</div>
  {:else}
    <div class="layout">
      <section class="card">
        {#if clients.length}
          <ul class="clients">
            {#each clients as c (c.id)}
              {@const s = STATUS[c.status]}
              {@const left = daysLeft(c)}
              <li id="client-{c.id}" class:focus={focus === c.id} class:dimmed={c.status === 'revoked'}>
                <div class="main">
                  <button class="exp" onclick={() => (open = open === c.id ? null : c.id)} aria-expanded={open === c.id} aria-label="{open === c.id ? 'Hide' : 'Show'} details for {c.name}">
                    <Icon name={open === c.id ? 'chevron-down' : 'chevron-right'} size={15} />
                  </button>
                  <div class="who">
                    <div class="nm">
                      {#if c.connections > 0}<span class="live" title="Connected now"></span>{/if}
                      <strong class="truncate">{c.name}</strong>
                      <span class="st {s.cls}"><Icon name={s.icon} size={13} /> {s.label}</span>
                    </div>
                    <div class="sub truncate">
                      {#if c.connections > 0}
                        <span class="on">{plural(c.connections, 'connection')} open</span> from <span class="mono">{c.lastAddr ?? 'unknown'}</span>
                      {:else if c.status === 'pending'}
                        Created <RelTime at={c.createdAt} />. Run the enrollment command on it to finish.
                      {:else if c.lastSeenAt}
                        Last seen <RelTime at={c.lastSeenAt} />{#if c.lastAddr}&nbsp;from <span class="mono">{c.lastAddr}</span>{/if}
                      {:else}
                        Never connected
                      {/if}
                      {#if c.note}<span class="note"> · {c.note}</span>{/if}
                    </div>
                  </div>
                  <dl class="nums">
                    <div><dt>Builds</dt><dd class="num">{num(c.builds)}</dd></div>
                    <div class="hide-s"><dt>Sent / received</dt><dd class="num">{bytes(c.bytesIn)} / {bytes(c.bytesOut)}</dd></div>
                    <div>
                      <dt>Certificate</dt>
                      <dd class:warn={expiring(c)}>
                        {#if c.status === 'pending'}<span class="faint">not issued</span>
                        {:else if c.status === 'revoked'}<span class="faint">revoked {relative(c.revokedAt, app.clock)}</span>
                        {:else if left !== undefined && left <= 0}expired
                        {:else if expiring(c)}<Icon name="alert" size={13} /> {left} days left
                        {:else if c.expiresAt}until {day(c.expiresAt)} {new Date(c.expiresAt).getFullYear()}{/if}
                      </dd>
                    </div>
                  </dl>
                  <div class="acts">
                    {#if c.status === 'pending'}<a class="btn sm" href="/clients/new?client={c.id}">Finish</a>{/if}
                    {#if expiring(c)}<a class="btn sm" href="/clients/new?client={c.id}">Renew</a>{/if}
                    <Menu items={menu(c)} label="Actions for {c.name}" />
                  </div>
                </div>
                {#if open === c.id}
                  <dl class="detail">
                    <div><dt>Created</dt><dd><RelTime at={c.createdAt} /></dd></div>
                    <div><dt>Certificate issued</dt><dd>{#if c.enrolledAt}<RelTime at={c.enrolledAt} />{:else}<span class="faint">–</span>{/if}</dd></div>
                    <div><dt>Private key</dt><dd>{c.status === 'pending' ? '–' : c.serverGeneratedKey ? 'Made on this server and downloaded as a bundle' : 'Made on the workstation; never left it'}</dd></div>
                    <div><dt>Data sent / received</dt><dd class="num">{bytes(c.bytesIn)} / {bytes(c.bytesOut)}</dd></div>
                    <div class="wide"><dt>Certificate fingerprint (SHA-256)</dt><dd class="fp">{#if c.fingerprint}<span class="mono">{c.fingerprint}</span><CopyButton text={c.fingerprint} title="Copy the fingerprint" />{:else}<span class="faint">–</span>{/if}</dd></div>
                  </dl>
                {/if}
              </li>
            {/each}
          </ul>
        {:else}
          <EmptyState icon="laptop" title="No workstations yet">
            Connect one and its builds for {app.node?.platform ?? 'this architecture'} run here natively.
            {#snippet action()}<a class="btn primary" href="/clients/new"><Icon name="plus" size={14} /> Connect a workstation</a>{/snippet}
          </EmptyState>
        {/if}
      </section>

      {#if meta}
        <aside class="side">
          <section class="card">
            <div class="card-head"><h2>Where workstations connect</h2></div>
            <ul class="eps">
              {#each meta.endpoints as e (`${e.host}:${e.port}`)}
                <li>
                  <div class="row between">
                    <span class="mono ep truncate">{hostPort(e)}</span>
                    <span class="row" style="gap:0.25rem">
                      {#if e.recommended}<span class="badge rec">Use this</span>{/if}
                      {#if e.public}<span class="badge pub">Public</span>{/if}
                      <CopyButton text={`tcp://${hostPort(e)}`} title="Copy as a buildx endpoint" />
                    </span>
                  </div>
                  {#if e.caveat}<p class="cav">{e.caveat}</p>{/if}
                </li>
              {/each}
            </ul>
            <p class="foot">Addresses are IPs because buildx cannot resolve <code>.local</code> names. Give this server a fixed address on your router so they stay valid.</p>
          </section>
          <section class="card">
            <div class="card-head"><h2>This server's identity</h2></div>
            <dl class="ident">
              <div><dt>TLS server name</dt><dd class="mono">{meta.ca.serverName}</dd></div>
              <div><dt>buildx node name</dt><dd class="mono">{meta.nodeName}</dd></div>
              <div><dt>Builds for</dt><dd class="mono">{meta.platform}</dd></div>
              <div><dt>Authority valid</dt><dd>{caDays(meta.ca) > 730 ? `${Math.round(caDays(meta.ca) / 365)} more years` : `${caDays(meta.ca)} more days`}</dd></div>
              <div class="wide"><dt>Authority fingerprint (SHA-256)</dt><dd class="fp"><span class="mono">{meta.ca.fingerprint}</span><CopyButton text={meta.ca.fingerprint} title="Copy the fingerprint" /></dd></div>
            </dl>
            <p class="foot">Every client certificate is signed by this authority. To replace it and revoke everyone at once, see <a class="link" href="/settings#danger">Settings</a>.</p>
          </section>
        </aside>
      {/if}
    </div>
  {/if}
</div>

<Dialog open={!!editing} title="Edit client" width={420} onclose={() => (editing = null)}>
  <form
    id="edit-client"
    onsubmit={(e) => {
      e.preventDefault()
      void saveEdit()
    }}
  >
    <label class="label" for="edit-name">Name</label>
    <input id="edit-name" class="input" bind:value={editName} required maxlength="48" autocomplete="off" />
    <label class="label" for="edit-note" style="margin-top:0.9rem">Note <span class="faint">(optional)</span></label>
    <input id="edit-note" class="input" bind:value={editNote} maxlength="120" placeholder="What or whose machine this is" autocomplete="off" />
  </form>
  {#snippet footer()}
    <button class="btn" onclick={() => (editing = null)}>Cancel</button>
    <button class="btn primary" type="submit" form="edit-client" disabled={saving || !editName.trim()}>Save</button>
  {/snippet}
</Dialog>

<style>
  .top {
    display: flex;
    align-items: center;
    justify-content: space-between;
    gap: 1.5rem;
  }
  .intro {
    max-width: 78ch;
    line-height: 1.55;
    font-size: var(--fs-md);
  }
  .layout {
    display: grid;
    grid-template-columns: minmax(0, 1fr) minmax(300px, 380px);
    gap: 1.125rem;
    align-items: start;
  }
  .side {
    display: flex;
    flex-direction: column;
    gap: 1.125rem;
    min-width: 0;
  }
  .clients > li + li {
    border-top: 1px solid var(--border-soft);
  }
  .clients > li.focus {
    background: var(--ember-wash);
  }
  .clients > li.dimmed .who,
  .clients > li.dimmed .nums {
    opacity: 0.62;
  }
  .main {
    display: grid;
    grid-template-columns: auto minmax(0, 1.4fr) minmax(0, 1.5fr) auto;
    align-items: center;
    gap: 0.75rem;
    padding: 0.8rem 1rem 0.8rem 0.6rem;
  }
  .exp {
    display: grid;
    place-items: center;
    width: 1.75rem;
    height: 1.75rem;
    border: 0;
    border-radius: var(--r-sm);
    background: none;
    color: var(--text-3);
  }
  .exp:hover {
    background: var(--surface-3);
    color: var(--text);
  }
  .who {
    min-width: 0;
  }
  .nm {
    display: flex;
    align-items: center;
    gap: 0.55rem;
    min-width: 0;
  }
  .nm strong {
    font-size: var(--fs-lg);
    font-weight: 620;
    letter-spacing: -0.01em;
  }
  .live {
    width: 8px;
    height: 8px;
    border-radius: 50%;
    background: var(--good);
    box-shadow: 0 0 0 3px var(--good-wash);
    flex: none;
  }
  .st {
    display: inline-flex;
    align-items: center;
    gap: 0.3rem;
    font-size: var(--fs-xs);
    font-weight: 650;
    white-space: nowrap;
    color: var(--text-2);
  }
  .st.good :global(svg) {
    color: var(--good);
  }
  .st.wait :global(svg) {
    color: var(--warning);
  }
  .st.warn :global(svg) {
    color: var(--warning);
  }
  .sub {
    margin-top: 0.15rem;
    font-size: var(--fs-sm);
    color: var(--text-2);
  }
  .sub .on {
    color: var(--text);
    font-weight: 600;
  }
  .note {
    color: var(--text-3);
  }
  .nums {
    display: grid;
    grid-template-columns: 4rem minmax(0, 1fr) minmax(0, 1fr);
    gap: 0.75rem;
  }
  .nums dt,
  .detail dt,
  .ident dt {
    font-size: var(--fs-xs);
    color: var(--text-3);
    font-weight: 600;
  }
  .nums dd {
    font-size: var(--fs-md);
    font-weight: 550;
    white-space: nowrap;
    display: flex;
    align-items: center;
    gap: 0.3rem;
  }
  .nums dd.warn {
    color: var(--warning);
    font-weight: 650;
  }
  .acts {
    display: flex;
    align-items: center;
    gap: 0.35rem;
  }
  .detail {
    display: grid;
    grid-template-columns: repeat(4, minmax(0, 1fr));
    gap: 0.8rem 1.5rem;
    padding: 0.2rem 1rem 1rem 3.1rem;
  }
  .detail dd,
  .ident dd {
    font-size: var(--fs-md);
  }
  .wide {
    grid-column: 1 / -1;
  }
  .fp {
    display: flex;
    align-items: flex-start;
    gap: 0.4rem;
  }
  .fp .mono {
    font-size: var(--fs-xs);
    overflow-wrap: anywhere;
    line-height: 1.6;
    color: var(--text-2);
  }
  .eps li {
    padding: 0.65rem 1.125rem;
  }
  .eps li + li {
    border-top: 1px solid var(--border-soft);
  }
  .ep {
    font-size: var(--fs-md);
  }
  .cav {
    margin-top: 0.25rem;
    font-size: var(--fs-sm);
    color: var(--text-3);
    line-height: 1.45;
  }
  .badge.rec {
    border-color: var(--ember-700);
    background: var(--ember-wash);
    color: var(--ember-200);
  }
  .badge.pub {
    border-color: rgb(251 179 21 / 0.5);
    color: var(--warning);
  }
  .foot {
    padding: 0.75rem 1.125rem 0.9rem;
    border-top: 1px solid var(--border-soft);
    font-size: var(--fs-sm);
    color: var(--text-3);
    line-height: 1.5;
  }
  .ident {
    display: grid;
    grid-template-columns: 1fr 1fr;
    gap: 0.75rem 1rem;
    padding: 0.9rem 1.125rem;
  }
  .loading {
    display: flex;
    align-items: center;
    justify-content: center;
    gap: 0.5rem;
    height: 30vh;
    color: var(--text-3);
  }
  @media (max-width: 1180px) {
    .layout {
      grid-template-columns: minmax(0, 1fr);
    }
    .side {
      display: grid;
      grid-template-columns: 1fr 1fr;
    }
  }
  @media (max-width: 860px) {
    .main {
      grid-template-columns: auto minmax(0, 1fr) auto;
    }
    .nums {
      grid-column: 2 / -1;
      grid-row: 2;
      grid-template-columns: auto auto;
      justify-content: start;
      gap: 1.5rem;
    }
    .hide-s {
      display: none;
    }
    .detail {
      grid-template-columns: 1fr 1fr;
      padding-left: 1rem;
    }
    .side {
      grid-template-columns: minmax(0, 1fr);
    }
    .top {
      flex-direction: column;
      align-items: stretch;
      gap: 0.75rem;
    }
    .nm {
      flex-wrap: wrap;
      gap: 0.3rem 0.55rem;
    }
    .sub {
      white-space: normal;
    }
  }
</style>
