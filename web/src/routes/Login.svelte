<script lang="ts">
  import { ApiFailure } from '$lib/api/client'
  import { app } from '$lib/app.svelte'
  import Icon from '$lib/components/Icon.svelte'
  import KilnMark from '$lib/components/KilnMark.svelte'
  import Kiln from '$lib/kiln/Kiln.svelte'

  let password = $state('')
  let show = $state(false)
  let busy = $state(false)
  let error = $state<string | null>(null)
  let lockedUntil = $state(0)
  let input = $state<HTMLInputElement>()

  const wait = $derived(Math.max(0, Math.ceil((lockedUntil - app.now) / 1000)))
  const node = $derived(app.session?.node)
  // A small courtesy: the kiln warms as you type.
  const warmth = $derived(Math.min(1, password.length / 14))

  async function submit(e: SubmitEvent) {
    e.preventDefault()
    if (busy || wait > 0 || !password) return
    busy = true
    error = null
    try {
      await app.login(password)
    } catch (err) {
      if (err instanceof ApiFailure && err.code === 'rate_limited') {
        lockedUntil = Date.now() + (err.retryAfterSec ?? 30) * 1000
        error = null
      } else if (err instanceof ApiFailure && err.status === 401) {
        error = 'That password is not right.'
        password = ''
        input?.focus()
      } else {
        error = err instanceof Error ? err.message : 'Something went wrong.'
      }
    } finally {
      busy = false
    }
  }
</script>

<div class="login">
  <section class="art" aria-hidden="true">
    <div class="kiln"><Kiln heat={warmth} builds={password ? Math.min(3, Math.ceil(password.length / 5)) : 0} steps={password ? 1 : 0} /></div>
    <p class="tagline">Fire your builds on the hardware they are for.</p>
  </section>

  <section class="form">
    <form onsubmit={submit}>
      <div class="brand">
        <KilnMark size={38} />
        <div>
          <h1>Kiln</h1>
          {#if node}<p class="muted">{node.name} · {node.arch}</p>{/if}
        </div>
      </div>

      {#if app.bootError}
        <div class="note bad" role="alert">
          <Icon name="error" size={16} />
          <span>{app.bootError}</span>
        </div>
        <button type="button" class="btn lg" onclick={() => app.boot()}><Icon name="refresh" /> Try again</button>
      {:else}
        <label class="label" for="pw">Dashboard password</label>
        <div class="pw">
          <!-- svelte-ignore a11y_autofocus -->
          <input
            id="pw"
            class="input"
            bind:this={input}
            bind:value={password}
            type={show ? 'text' : 'password'}
            autocomplete="current-password"
            autofocus
            aria-invalid={!!error}
            aria-describedby={error ? 'pw-err' : wait ? 'pw-wait' : 'pw-hint'}
            disabled={wait > 0}
          />
          <button type="button" class="btn ghost icon sm eye" onclick={() => (show = !show)} aria-label={show ? 'Hide password' : 'Show password'} aria-pressed={show}>
            <Icon name="eye" size={16} />
          </button>
        </div>
        {#if error}
          <p class="msg bad" id="pw-err" role="alert"><Icon name="error" size={14} /> {error}</p>
        {:else if wait > 0}
          <p class="msg warn" id="pw-wait" role="status"><Icon name="clock" size={14} /> Too many attempts. Try again in {wait} s.</p>
        {/if}
        <button type="submit" class="btn primary lg" disabled={busy || wait > 0 || !password}>
          {#if busy}<Icon name="refresh" class="spin" />{/if}
          Sign in
        </button>
        <p class="hint" id="pw-hint">
          <Icon name="key" size={14} />
          <span>Find it in StartOS: open the <strong>Kiln</strong> service, then <strong>Actions → Dashboard Password</strong>.</span>
        </p>
      {/if}
    </form>
    {#if node}<p class="ver faint">Kiln {node.version}{node.demo ? ' · demo data' : ''}</p>{/if}
  </section>
</div>

<style>
  .login {
    min-height: 100dvh;
    display: grid;
    grid-template-columns: minmax(0, 1.1fr) minmax(360px, 0.9fr);
  }
  .art {
    display: flex;
    flex-direction: column;
    align-items: center;
    justify-content: center;
    gap: 1.5rem;
    padding: 3rem;
    background:
      radial-gradient(60% 50% at 50% 62%, rgb(249 96 26 / 0.1), transparent 70%),
      linear-gradient(180deg, #17120f, #0d0a09);
    border-right: 1px solid var(--border-soft);
  }
  .kiln {
    width: min(460px, 82%);
  }
  .tagline {
    max-width: 30ch;
    text-align: center;
    font-size: var(--fs-lg);
    color: var(--text-2);
    line-height: 1.5;
  }
  .form {
    display: flex;
    flex-direction: column;
    justify-content: center;
    align-items: center;
    padding: 2rem 1.5rem;
    position: relative;
  }
  form {
    width: min(340px, 100%);
    display: flex;
    flex-direction: column;
  }
  .brand {
    display: flex;
    align-items: center;
    gap: 0.85rem;
    margin-bottom: 2rem;
  }
  .brand h1 {
    font-size: 1.625rem;
    font-weight: 720;
    letter-spacing: -0.02em;
  }
  .pw {
    position: relative;
    margin-bottom: 0.9rem;
  }
  .pw .input {
    height: 2.625rem;
    padding-right: 2.6rem;
    font-size: var(--fs-base);
  }
  .eye {
    position: absolute;
    right: 0.4rem;
    top: 50%;
    transform: translateY(-50%);
  }
  .eye:active:not(:disabled) {
    transform: translateY(-50%);
  }
  .msg {
    display: flex;
    align-items: center;
    gap: 0.4rem;
    margin: -0.35rem 0 0.9rem;
    font-size: var(--fs-md);
    font-weight: 550;
  }
  .msg.bad {
    color: var(--critical-ink);
  }
  .msg.warn {
    color: var(--warning);
  }
  .note {
    display: flex;
    gap: 0.5rem;
    align-items: flex-start;
    padding: 0.75rem 0.85rem;
    margin-bottom: 1rem;
    border-radius: var(--r-md);
    font-size: var(--fs-md);
  }
  .note.bad {
    background: var(--critical-wash);
    border: 1px solid rgb(220 60 61 / 0.45);
  }
  .note :global(svg) {
    color: var(--critical-ink);
    margin-top: 2px;
  }
  .hint {
    display: flex;
    gap: 0.5rem;
    align-items: flex-start;
    margin-top: 1.4rem;
    padding-top: 1.1rem;
    border-top: 1px solid var(--border-soft);
    line-height: 1.5;
  }
  .hint :global(svg) {
    margin-top: 3px;
    color: var(--text-3);
  }
  .hint strong {
    color: var(--text-2);
    font-weight: 600;
  }
  .ver {
    position: absolute;
    bottom: 1.25rem;
    font-size: var(--fs-sm);
  }
  @media (max-width: 820px) {
    .login {
      grid-template-columns: 1fr;
      grid-template-rows: auto 1fr;
    }
    .art {
      padding: 1.5rem 1rem 0.5rem;
      border-right: 0;
      gap: 0.5rem;
      background: radial-gradient(70% 70% at 50% 70%, rgb(249 96 26 / 0.09), transparent 70%);
    }
    .kiln {
      width: min(230px, 62%);
    }
    .tagline {
      display: none;
    }
    .form {
      justify-content: flex-start;
      padding-top: 1.25rem;
    }
    .brand {
      margin-bottom: 1.4rem;
    }
    .ver {
      position: static;
      margin-top: 2rem;
    }
  }
</style>
