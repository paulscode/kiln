<script lang="ts">
  import { api, message } from '$lib/api/client'
  import type { NotifyEvent, NotifyTarget } from '$lib/api/types'
  import Dialog from '$lib/components/Dialog.svelte'
  import Icon from '$lib/components/Icon.svelte'
  import Segmented from '$lib/components/Segmented.svelte'
  import Toggle from '$lib/components/Toggle.svelte'

  let { target, onsave, onclose }: { target: NotifyTarget; onsave: (t: NotifyTarget) => Promise<void>; onclose: () => void } = $props()

  const EVENTS: { value: NotifyEvent; label: string; help: string }[] = [
    { value: 'build.failed', label: 'A build fails', help: '' },
    { value: 'build.slow', label: 'A long build finishes', help: 'Only builds that ran at least the time below.' },
    { value: 'build.succeeded', label: 'Any build succeeds', help: 'Noisy on a busy server.' },
    { value: 'guard', label: 'A guard steps in', help: 'The memory guard killed a build step, or the disk guard is refusing builds.' },
    { value: 'cert.expiring', label: 'A client certificate is about to expire', help: '30 days ahead.' },
  ]

  // A working copy; nothing is sent until Save.
  // svelte-ignore state_referenced_locally
  let t = $state<NotifyTarget>({ ...target, events: [...target.events] })
  let secret = $state('')
  // svelte-ignore state_referenced_locally
  let minutes = $state(Math.round(target.minDurationSec / 60))
  let saving = $state(false)
  let testing = $state(false)
  let result = $state<{ ok: boolean; detail: string } | null>(null)

  const isNew = $derived(!target.id)
  const valid = $derived(t.name.trim() !== '' && /^https?:\/\/\S+$/.test(t.url.trim()) && t.events.length > 0)
  const needsTime = $derived(t.events.includes('build.slow'))

  function payload(): NotifyTarget {
    const out: NotifyTarget = { ...t, name: t.name.trim(), url: t.url.trim(), minDurationSec: Math.max(0, minutes || 0) * 60 }
    // A stored secret belongs to the address it was saved for; a new address needs it again.
    if (out.url !== target.url) {
      out.hasSecret = false
      out.hasToken = false
    }
    if (secret) {
      if (t.type === 'ntfy') out.token = secret
      else out.secret = secret
    }
    return out
  }

  async function test() {
    testing = true
    result = null
    try {
      result = await api.post<{ ok: boolean; detail: string }>('/notifications/test', payload())
    } catch (e) {
      result = { ok: false, detail: message(e) }
    } finally {
      testing = false
    }
  }

  async function save() {
    saving = true
    try {
      await onsave(payload())
    } finally {
      saving = false
    }
  }
</script>

<Dialog open title={isNew ? 'Add a notification' : `Edit ${target.name}`} width={540} {onclose}>
  <div class="form">
    <div class="row between">
      <Segmented
        label="Kind"
        bind:value={t.type}
        options={[
          { value: 'ntfy', label: 'ntfy', icon: 'bell' },
          { value: 'webhook', label: 'Webhook', icon: 'send' },
        ]}
      />
      <label class="row en"><Toggle bind:checked={t.enabled} label="Enabled" /> Enabled</label>
    </div>
    <div>
      <label class="label" for="nt-name">Name</label>
      <input id="nt-name" class="input" bind:value={t.name} maxlength="40" placeholder={t.type === 'ntfy' ? 'Phone' : 'Chat room'} autocomplete="off" />
    </div>
    <div>
      <label class="label" for="nt-url">{t.type === 'ntfy' ? 'Topic URL' : 'URL to POST to'}</label>
      <input id="nt-url" class="input mono" bind:value={t.url} placeholder={t.type === 'ntfy' ? 'https://ntfy.example.net/my-topic' : 'https://example.net/hooks/kiln'} spellcheck="false" autocomplete="off" inputmode="url" />
      <p class="hint">{t.type === 'ntfy' ? 'Your own ntfy server on StartOS works well here. Messages carry the project name, the outcome and the duration.' : 'Kiln sends a JSON body. With a secret set, each request is signed (HMAC-SHA256) in the X-Kiln-Signature header.'}</p>
    </div>
    <div>
      <label class="label" for="nt-secret">{t.type === 'ntfy' ? 'Access token' : 'Signing secret'} <span class="faint">(optional)</span></label>
      <input id="nt-secret" class="input mono" type="password" bind:value={secret} placeholder={(t.type === 'ntfy' ? t.hasToken : t.hasSecret) ? 'Stored. Leave empty to keep it.' : 'None'} autocomplete="new-password" />
    </div>
    <fieldset>
      <legend class="label">Notify when</legend>
      {#each EVENTS as ev (ev.value)}
        <label class="ev">
          <input type="checkbox" value={ev.value} bind:group={t.events} />
          <span><span class="el">{ev.label}</span>{#if ev.help}<span class="eh">{ev.help}</span>{/if}</span>
        </label>
      {/each}
    </fieldset>
    {#if needsTime}
      <div class="row">
        <label class="label" for="nt-min" style="margin:0">“Long” means at least</label>
        <input id="nt-min" class="input num" type="number" min="1" max="600" bind:value={minutes} style="width:5rem" />
        <span class="muted">minutes</span>
      </div>
    {/if}
    {#if result}
      <p class="res" class:ok={result.ok} role="status"><Icon name={result.ok ? 'ok' : 'error'} size={15} /> {result.detail}</p>
    {/if}
  </div>
  {#snippet footer()}
    <button class="btn" onclick={test} disabled={testing || !valid} style="margin-right:auto">{#if testing}<Icon name="refresh" class="spin" size={14} />{:else}<Icon name="send" size={14} />{/if} Send a test</button>
    <button class="btn" onclick={onclose}>Cancel</button>
    <button class="btn primary" onclick={save} disabled={saving || !valid}>{isNew ? 'Add' : 'Save'}</button>
  {/snippet}
</Dialog>

<style>
  .form {
    display: flex;
    flex-direction: column;
    gap: 1rem;
  }
  .en {
    font-size: var(--fs-md);
    color: var(--text-2);
    cursor: pointer;
  }
  fieldset {
    border: 0;
    padding: 0;
    margin: 0;
  }
  .ev {
    display: flex;
    gap: 0.6rem;
    align-items: flex-start;
    padding: 0.3rem 0;
    cursor: pointer;
  }
  .ev input {
    margin-top: 0.15rem;
  }
  .el {
    display: block;
    font-size: var(--fs-md);
  }
  .eh {
    display: block;
    font-size: var(--fs-sm);
    color: var(--text-3);
  }
  .res {
    display: flex;
    align-items: center;
    gap: 0.45rem;
    padding: 0.55rem 0.75rem;
    border-radius: var(--r-md);
    background: var(--critical-wash);
    font-size: var(--fs-md);
  }
  .res :global(svg) {
    color: var(--critical-ink);
  }
  .res.ok {
    background: var(--good-wash);
  }
  .res.ok :global(svg) {
    color: var(--good);
  }
</style>
