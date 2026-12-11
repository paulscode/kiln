<script lang="ts">
  import { fly } from 'svelte/transition'
  import { resumeEngine } from '$lib/actions'
  import { app } from '$lib/app.svelte'
  import Icon from '$lib/components/Icon.svelte'
  import RelTime from '$lib/components/RelTime.svelte'
  import { NETWORK_LABEL, engineView } from '$lib/engine'
  import { ui } from '$lib/ui.svelte'

  let open = $state(false)
  let root = $state<HTMLDivElement>()
  const v = $derived(engineView(app.engine))
  const e = $derived(app.engine)
</script>

<svelte:window
  onclick={(ev) => {
    if (open && root && !root.contains(ev.target as Node)) open = false
  }}
  onkeydown={(ev) => ev.key === 'Escape' && (open = false)}
/>

<div class="wrap" bind:this={root}>
  <button type="button" class="pill {v.tone}" aria-haspopup="dialog" aria-expanded={open} onclick={() => (open = !open)} title={v.detail}>
    <span class="ic"><Icon name={v.icon} size={14} class={v.tone === 'busy' ? 'spin' : ''} /></span>
    <span class="lbl">{v.label}</span>
    {#if e?.activeBuilds}<span class="n num" aria-label="{e.activeBuilds} builds running">{e.activeBuilds}</span>{/if}
  </button>
  {#if open && e}
    <div class="pop" role="dialog" aria-label="Build engine" transition:fly={{ y: -4, duration: 120 }}>
      <div class="head {v.tone}">
        <span class="ic big"><Icon name={v.icon} size={18} /></span>
        <div>
          <strong>{v.label}</strong>
          <p>{v.detail}</p>
        </div>
      </div>
      <dl>
        <div><dt>Since</dt><dd><RelTime at={e.since} /></dd></div>
        <div><dt>Builds running</dt><dd class="num">{e.activeBuilds}</dd></div>
        <div><dt>Steps running</dt><dd class="num">{e.activeSteps}</dd></div>
        <div><dt>Connections</dt><dd class="num">{e.connections}</dd></div>
        <div><dt>Build network</dt><dd>{NETWORK_LABEL[e.networkMode]}</dd></div>
        <div><dt>Snapshotter</dt><dd class="mono">{e.snapshotter}</dd></div>
      </dl>
      <div class="acts">
        {#if e.state === 'paused' && e.pauseReason === 'disk'}
          <a class="btn primary sm" href="/storage?prune=1" onclick={() => (open = false)}>Free up space</a>
        {:else if e.state === 'paused' && e.pauseReason === 'memory'}
          <span class="muted">Starts again by itself when memory is free.</span>
        {:else if e.state === 'paused'}
          <button class="btn primary sm" onclick={() => ((open = false), resumeEngine())}><Icon name="play" size={13} /> Resume builds</button>
        {:else if e.state === 'running'}
          <button class="btn sm" onclick={() => ((open = false), (ui.pause = true))}><Icon name="pause" size={13} /> Pause builds</button>
        {/if}
        <a class="btn ghost sm" href="/settings#engine" onclick={() => (open = false)}>Engine settings</a>
      </div>
    </div>
  {/if}
</div>

<style>
  .wrap {
    position: relative;
  }
  .pill {
    --c: var(--text-2);
    display: inline-flex;
    align-items: center;
    gap: 0.4rem;
    height: 1.875rem;
    padding: 0 0.7rem 0 0.55rem;
    border: 1px solid color-mix(in srgb, var(--c) 45%, var(--border));
    border-radius: 999px;
    background: color-mix(in srgb, var(--c) 11%, var(--surface-1));
    color: var(--text);
    font-size: var(--fs-md);
    font-weight: 600;
    white-space: nowrap;
    transition: background 0.15s;
  }
  .pill:hover {
    background: color-mix(in srgb, var(--c) 20%, var(--surface-1));
  }
  .ic {
    color: var(--c);
    display: grid;
  }
  .firing {
    --c: var(--ember-400);
  }
  .firing .ic {
    animation: pulse-dot 1.8s ease-in-out infinite;
  }
  .idle {
    --c: var(--cool);
  }
  .frozen {
    --c: var(--cool-light);
  }
  .held {
    --c: var(--warning);
  }
  .error {
    --c: var(--critical-ink);
  }
  .busy {
    --c: var(--text-2);
  }
  .n {
    display: grid;
    place-items: center;
    min-width: 1.15rem;
    height: 1.15rem;
    padding: 0 0.3rem;
    border-radius: 999px;
    background: var(--c);
    color: var(--text-on-ember);
    font-size: var(--fs-xs);
    font-weight: 700;
  }
  .pop {
    position: absolute;
    right: 0;
    top: calc(100% + 8px);
    z-index: 50;
    width: min(21rem, calc(100vw - 1.5rem));
    border: 1px solid var(--border-strong);
    border-radius: var(--r-lg);
    background: var(--surface-2);
    box-shadow: var(--shadow-pop);
    overflow: hidden;
  }
  .head {
    --c: var(--text-2);
    display: flex;
    gap: 0.7rem;
    padding: 0.9rem 1rem;
    border-bottom: 1px solid var(--border);
    background: color-mix(in srgb, var(--c) 9%, var(--surface-2));
  }
  .head p {
    margin-top: 0.15rem;
    color: var(--text-2);
    font-size: var(--fs-md);
    line-height: 1.45;
  }
  .ic.big {
    margin-top: 1px;
    animation: none;
  }
  dl {
    display: grid;
    grid-template-columns: 1fr 1fr;
    gap: 0.6rem 1rem;
    padding: 0.9rem 1rem;
  }
  dt {
    font-size: var(--fs-xs);
    color: var(--text-3);
    font-weight: 600;
    letter-spacing: 0.04em;
    text-transform: uppercase;
  }
  dd {
    font-size: var(--fs-md);
    font-weight: 550;
  }
  .acts {
    display: flex;
    gap: 0.5rem;
    padding: 0 1rem 0.9rem;
  }
  @media (max-width: 720px) {
    .lbl {
      max-width: 6.5rem;
      overflow: hidden;
      text-overflow: ellipsis;
    }
  }
</style>
