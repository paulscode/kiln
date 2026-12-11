<script lang="ts">
  import { fly } from 'svelte/transition'
  import { resumeEngine } from '$lib/actions'
  import { app } from '$lib/app.svelte'
  import Meter from '$lib/charts/Meter.svelte'
  import Icon from '$lib/components/Icon.svelte'
  import RelTime from '$lib/components/RelTime.svelte'
  import { engineView } from '$lib/engine'
  import { mem, pct, plural, sig } from '$lib/format'
  import Kiln from '$lib/kiln/Kiln.svelte'
  import { ui } from '$lib/ui.svelte'

  let explain = $state(false)

  const e = $derived(app.engine)
  const l = $derived(app.limits)
  const v = $derived(engineView(e))
  const allowed = $derived(l ? (l.cpu.limitCores ?? l.cpu.totalCores) : 0)
  const heat = $derived(l && allowed > 0 ? Math.min(1, l.cpu.usedCores / allowed) : 0)
  const frozen = $derived(!!e?.frozen)
  const last = $derived(app.recentBuilds[0])
</script>

<section class="hero card {v.tone}" aria-label="Kiln status">
  <div class="art">
    <Kiln {heat} builds={e?.activeBuilds ?? 0} steps={e?.activeSteps ?? 0} {frozen} gated={!!e?.gateClosed} />
  </div>

  <div class="status">
    <p class="eyebrow">
      {app.node?.name ?? '…'} · {app.node?.arch ?? ''}
      {#if app.node?.buildkitVersion}<span class="bk"> · BuildKit {app.node.buildkitVersion}</span>{/if}
    </p>
    <h2 class="state">
      <span class="ic"><Icon name={v.icon} size={22} class={v.tone === 'busy' ? 'spin' : ''} /></span>
      {v.label}
    </h2>
    <p class="detail">
      {v.detail}
      {#if e?.state === 'paused'}<span class="faint"> Paused <RelTime at={e.since} />.</span>{/if}
      {#if v.tone === 'idle' && last}<span class="faint"> Last fired <RelTime at={last.completedAt ?? last.startedAt} />.</span>{/if}
    </p>

    <div class="figure" aria-label="CPU in use by builds">
      <span class="big">{l ? (l.cpu.usedCores >= 10 ? l.cpu.usedCores.toFixed(1) : sig(l.cpu.usedCores)) : '–'}</span>
      <span class="unit">
        <span>cores in use</span>
        <span class="faint">{l ? `${pct(heat)} of the ${sig(allowed)} allowed` : ''}</span>
      </span>
    </div>
    <div class="heatbar" class:frozen>
      <Meter value={frozen ? 0 : heat} max={1} label="Heat: share of the allowed cores in use" height={6} />
    </div>

    <div class="acts">
      {#if e?.state === 'paused' && e.pauseReason === 'disk'}
        <a class="btn primary" href="/storage?prune=1"><Icon name="trash" size={14} /> Free up space</a>
      {:else if e?.state === 'paused' && e.pauseReason === 'memory'}
        <a class="btn" href="/settings#limits"><Icon name="sliders" size={14} /> Memory settings</a>
      {:else if e?.state === 'paused'}
        <button class="btn primary" onclick={resumeEngine}><Icon name="play" size={14} /> Resume builds</button>
      {:else}
        <button class="btn" onclick={() => (ui.pause = true)} disabled={e?.state !== 'running'}><Icon name="pause" size={14} /> Pause builds</button>
      {/if}
      <div class="why">
        <button class="btn ghost" aria-expanded={explain} onclick={() => (explain = !explain)}><Icon name="help" size={15} /> Reading the kiln</button>
        {#if explain}
          <div class="legend" role="note" transition:fly={{ y: -4, duration: 120 }}>
            <dl>
              <div><dt>Glow and gauge</dt><dd>Cores in use by builds, as a share of the cores they are allowed.</dd></div>
              <div><dt>Vessels on the shelf</dt><dd>One for each build running now.</dd></div>
              <div><dt>Sparks</dt><dd>Rise faster the more build steps are executing.</dd></div>
              <div><dt>Frost</dt><dd>Running builds are frozen in place.</dd></div>
              <div><dt>Bars across the mouth</dt><dd>New builds are being refused.</dd></div>
            </dl>
          </div>
        {/if}
      </div>
    </div>
  </div>

  <dl class="facts">
    <div>
      <dt><Icon name="memory" size={15} /> Memory</dt>
      <dd>
        <strong>{l ? mem(l.memory.usedBytes) : '–'}</strong>
        <span class="faint">{l?.memory.limitBytes ? `of ${mem(l.memory.limitBytes)} allowed` : l ? 'no cap' : ''}</span>
      </dd>
      {#if l?.memory.limitBytes}<Meter value={l.memory.usedBytes} max={l.memory.limitBytes} label="Memory in use by builds against the cap" height={4} tone={l.memory.guardActive ? 'warning' : 'ember'} />{/if}
      {#if l?.memory.guardActive}<span class="note warn"><Icon name="shield" size={13} /> Guard is holding the cap down</span>{/if}
    </div>
    <div>
      <dt><Icon name="layers" size={15} /> In the kiln</dt>
      <dd>
        <strong>{e ? plural(e.activeBuilds, 'build') : '–'}</strong>
        <span class="faint">{e ? `${plural(e.activeSteps, 'step')} running` : ''}</span>
      </dd>
    </div>
    <div>
      <dt><Icon name="laptop" size={15} /> Workstations</dt>
      <dd>
        <strong>{app.clientCounts.connected} connected</strong>
        <span class="faint">of {app.clientCounts.active} enrolled</span>
      </dd>
    </div>
  </dl>
</section>

<style>
  .hero {
    --c: var(--text-2);
    position: relative;
    display: grid;
    grid-template-columns: minmax(240px, 340px) minmax(0, 1.2fr) minmax(210px, 0.8fr);
    align-items: center;
    gap: 0.5rem 2rem;
    padding: 1rem 1.5rem 1rem 1rem;
    border-radius: var(--r-xl);
    background:
      radial-gradient(520px 260px at 170px 78%, color-mix(in srgb, var(--c) 13%, transparent), transparent 70%),
      linear-gradient(180deg, #1e1917, var(--surface-1));
    overflow: visible;
  }
  .firing {
    --c: var(--ember-500);
    border-color: color-mix(in srgb, var(--ember-600) 38%, var(--border));
  }
  .idle {
    --c: var(--cool);
  }
  .frozen {
    --c: var(--cool-light);
    border-color: color-mix(in srgb, var(--cool) 40%, var(--border));
  }
  .held {
    --c: var(--warning);
  }
  .error {
    --c: var(--critical);
  }
  .art {
    align-self: end;
    padding: 0.25rem 0.5rem 0 0.25rem;
  }
  .status {
    min-width: 0;
    padding: 0.5rem 0;
  }
  .bk {
    text-transform: none;
    letter-spacing: 0.02em;
  }
  .state {
    display: flex;
    align-items: center;
    gap: 0.5rem;
    margin-top: 0.45rem;
    font-size: var(--fs-3xl);
    font-weight: 680;
    letter-spacing: -0.03em;
    line-height: 1.05;
  }
  .ic {
    color: var(--c);
    display: grid;
  }
  .firing .ic {
    color: var(--ember-400);
    filter: drop-shadow(0 0 10px var(--ember-glow));
  }
  .detail {
    margin-top: 0.45rem;
    color: var(--text-2);
    max-width: 46ch;
    min-height: 2.9em;
    line-height: 1.45;
  }
  .figure {
    display: flex;
    align-items: flex-end;
    gap: 0.7rem;
    margin-top: 0.6rem;
  }
  .big {
    font-size: 3.25rem;
    font-weight: 640;
    letter-spacing: -0.04em;
    line-height: 0.92;
  }
  .unit {
    display: flex;
    flex-direction: column;
    padding-bottom: 0.15rem;
    font-size: var(--fs-md);
    font-weight: 550;
    line-height: 1.35;
  }
  .unit .faint {
    font-weight: 450;
  }
  .heatbar {
    margin-top: 0.75rem;
    max-width: 26rem;
  }
  .heatbar :global(.fill) {
    background: linear-gradient(90deg, var(--ember-700), var(--ember-500) 55%, var(--ember-300));
    background-size: 26rem 100%;
  }
  .acts {
    display: flex;
    flex-wrap: wrap;
    gap: 0.4rem;
    margin-top: 1rem;
  }
  .why {
    position: relative;
  }
  .legend {
    position: absolute;
    left: 0;
    top: calc(100% + 6px);
    z-index: 20;
    width: min(24rem, calc(100vw - 2rem));
    padding: 0.9rem 1rem;
    border: 1px solid var(--border-strong);
    border-radius: var(--r-lg);
    background: var(--surface-2);
    box-shadow: var(--shadow-pop);
  }
  .legend dl {
    display: grid;
    gap: 0.55rem;
  }
  .legend dt {
    font-weight: 600;
    font-size: var(--fs-md);
  }
  .legend dd {
    color: var(--text-2);
    font-size: var(--fs-md);
  }
  .facts {
    display: flex;
    flex-direction: column;
    gap: 0;
    align-self: stretch;
    justify-content: center;
    border-left: 1px solid var(--border-soft);
    padding-left: 1.5rem;
  }
  .facts > div {
    display: flex;
    flex-direction: column;
    gap: 0.3rem;
    padding: 0.8rem 0;
  }
  .facts > div + div {
    border-top: 1px solid var(--border-soft);
  }
  .facts dt {
    display: flex;
    align-items: center;
    gap: 0.4rem;
    font-size: var(--fs-sm);
    font-weight: 600;
    color: var(--text-2);
  }
  .facts dt :global(svg) {
    color: var(--text-3);
  }
  .facts dd {
    display: flex;
    flex-wrap: wrap;
    align-items: baseline;
    gap: 0.1rem 0.5rem;
  }
  .facts strong {
    font-size: var(--fs-lg);
    font-weight: 620;
    letter-spacing: -0.01em;
  }
  .facts .faint {
    font-size: var(--fs-sm);
  }
  .note {
    display: inline-flex;
    align-items: center;
    gap: 0.35rem;
    font-size: var(--fs-sm);
    font-weight: 600;
  }
  .note.warn {
    color: var(--warning);
  }

  @media (max-width: 1180px) {
    .hero {
      grid-template-columns: minmax(200px, 260px) minmax(0, 1fr);
    }
    .facts {
      grid-column: 1 / -1;
      flex-direction: row;
      border-left: 0;
      border-top: 1px solid var(--border-soft);
      padding: 0.25rem 0.5rem 0;
      gap: 1.5rem;
    }
    .facts > div {
      flex: 1;
      min-width: 0;
    }
    .facts > div + div {
      border-top: 0;
    }
  }
  @media (max-width: 720px) {
    .hero {
      grid-template-columns: 1fr;
      padding: 0.75rem 1rem 0.5rem;
      gap: 0;
    }
    .art {
      width: min(250px, 70%);
      margin: 0 auto;
      padding: 0;
    }
    .state {
      font-size: var(--fs-2xl);
    }
    .detail {
      min-height: 0;
    }
    .big {
      font-size: 2.6rem;
    }
    .facts {
      flex-direction: column;
      gap: 0;
      padding: 0;
      margin-top: 0.75rem;
    }
    .facts > div + div {
      border-top: 1px solid var(--border-soft);
    }
    .facts > div {
      padding: 0.65rem 0;
    }
  }
</style>
