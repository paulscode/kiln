<script lang="ts">
  import { fade, scale } from 'svelte/transition'
  import { restartEngine, resumeEngine } from '$lib/actions'
  import { app } from '$lib/app.svelte'
  import Icon, { type IconName } from '$lib/components/Icon.svelte'
  import { duration, relative, shortRev } from '$lib/format'
  import { router } from '$lib/router.svelte'
  import { ui } from '$lib/ui.svelte'

  interface Command {
    id: string
    group: string
    label: string
    hint?: string
    icon: IconName
    keywords?: string
    run: () => void
  }

  let query = $state('')
  let index = $state(0)
  let list = $state<HTMLDivElement>()

  const go = (to: string) => () => router.navigate(to)

  const commands = $derived.by((): Command[] => {
    const out: Command[] = [
      { id: 'nav-overview', group: 'Go to', label: 'Overview', icon: 'flame', keywords: 'home dashboard kiln', run: go('/') },
      { id: 'nav-builds', group: 'Go to', label: 'Builds', icon: 'layers', keywords: 'history list', run: go('/builds') },
      { id: 'nav-projects', group: 'Go to', label: 'Projects', icon: 'chart', keywords: 'stats durations', run: go('/builds?view=projects') },
      { id: 'nav-storage', group: 'Go to', label: 'Storage', icon: 'disk', keywords: 'cache disk space prune', run: go('/storage') },
      { id: 'nav-clients', group: 'Go to', label: 'Clients', icon: 'laptop', keywords: 'workstations certificates', run: go('/clients') },
      { id: 'nav-settings', group: 'Go to', label: 'Settings', icon: 'sliders', keywords: 'limits network notifications', run: go('/settings') },
      { id: 'nav-activity', group: 'Go to', label: 'Activity', icon: 'pulse', keywords: 'audit log events', run: go('/activity') },
      { id: 'nav-engine-log', group: 'Go to', label: 'Engine log', icon: 'terminal', keywords: 'buildkit daemon', run: go('/activity?tab=engine') },
      { id: 'act-client', group: 'Actions', label: 'Connect a workstation', icon: 'plus', keywords: 'add client enroll', run: go('/clients/new') },
      { id: 'act-prune', group: 'Actions', label: 'Free up disk space', icon: 'trash', keywords: 'prune clean cache', run: go('/storage?prune=1') },
    ]
    const e = app.engine
    if (e?.state === 'paused' && e.pauseReason === 'disk') out.push({ id: 'act-free', group: 'Actions', label: 'Free up space', icon: 'trash', run: () => router.navigate('/storage?prune=1') })
    // A memory hold lifts by itself; the daemon refuses to resume it.
    else if (e?.state === 'paused' && e.pauseReason !== 'memory') out.push({ id: 'act-resume', group: 'Actions', label: 'Resume builds', icon: 'play', run: () => void resumeEngine() })
    else if (e?.state === 'running') out.push({ id: 'act-pause', group: 'Actions', label: 'Pause builds', icon: 'pause', keywords: 'freeze stop hold', run: () => (ui.pause = true) })
    out.push({ id: 'act-restart', group: 'Actions', label: 'Restart the build engine', icon: 'refresh', keywords: 'buildkit', run: () => void restartEngine() })
    out.push({ id: 'act-logout', group: 'Actions', label: 'Sign out', icon: 'logout', run: () => void app.logout() })
    for (const b of app.activeBuilds) out.push({ id: `b-${b.id}`, group: 'Running builds', label: b.project, hint: `${b.clientName ?? 'unknown'} · ${duration(app.elapsed(b))}`, icon: 'flame', keywords: `${b.id} ${b.revision ?? ''}`, run: go(`/builds/${b.id}`) })
    for (const b of app.recentBuilds) out.push({ id: `b-${b.id}`, group: 'Recent builds', label: `${b.project} ${shortRev(b.revision)}`, hint: `${b.status} · ${relative(b.completedAt ?? b.startedAt, app.clock)}`, icon: b.status === 'succeeded' ? 'ok' : b.status === 'failed' ? 'error' : 'ban', keywords: `${b.id} ${b.clientName ?? ''}`, run: go(`/builds/${b.id}`) })
    for (const c of app.clients.values()) out.push({ id: `c-${c.id}`, group: 'Clients', label: c.name, hint: c.status, icon: 'laptop', keywords: c.note, run: go(`/clients?focus=${c.id}`) })
    return out
  })

  function score(c: Command, q: string): number {
    const hay = `${c.label} ${c.keywords ?? ''} ${c.group}`.toLowerCase()
    const label = c.label.toLowerCase()
    if (label.startsWith(q)) return 100 - label.length * 0.1
    if (label.includes(q)) return 70
    if (hay.includes(q)) return 50
    // subsequence
    let i = 0
    for (const ch of hay) if (ch === q[i]) i++
    return i === q.length ? 20 : 0
  }

  const results = $derived.by(() => {
    const q = query.trim().toLowerCase()
    if (!q) return commands
    return commands
      .map((c) => ({ c, s: score(c, q) }))
      .filter((x) => x.s > 0)
      .sort((a, b) => b.s - a.s)
      .map((x) => x.c)
  })

  $effect(() => {
    void query
    index = 0
  })
  $effect(() => {
    if (ui.palette) query = ''
  })

  function run(c: Command | undefined) {
    if (!c) return
    ui.palette = false
    c.run()
  }

  function onkeydown(e: KeyboardEvent) {
    if (e.key === 'ArrowDown' || e.key === 'ArrowUp') {
      e.preventDefault()
      const n = results.length
      if (!n) return
      index = (index + (e.key === 'ArrowDown' ? 1 : -1) + n) % n
      queueMicrotask(() => list?.querySelector('.on')?.scrollIntoView({ block: 'nearest' }))
    } else if (e.key === 'Enter') {
      e.preventDefault()
      run(results[index])
    } else if (e.key === 'Escape') {
      ui.palette = false
    }
  }

  function focus(node: HTMLInputElement) {
    node.focus()
  }
</script>

<svelte:window
  onkeydown={(e) => {
    if ((e.metaKey || e.ctrlKey) && e.key.toLowerCase() === 'k') {
      e.preventDefault()
      ui.palette = !ui.palette
    }
  }}
/>

{#if ui.palette}
  <!-- svelte-ignore a11y_no_static_element_interactions -->
  <div class="backdrop" transition:fade={{ duration: 100 }} onmousedown={(e) => e.target === e.currentTarget && (ui.palette = false)}>
    <div class="panel" role="dialog" aria-modal="true" aria-label="Command palette" transition:scale={{ duration: 140, start: 0.97 }}>
      <div class="search">
        <Icon name="search" size={17} />
        <input use:focus bind:value={query} {onkeydown} placeholder="Jump to a page, a build, or an action…" role="combobox" aria-expanded="true" aria-controls="palette-list" aria-autocomplete="list" autocomplete="off" spellcheck="false" />
        <kbd>esc</kbd>
      </div>
      <div class="list" id="palette-list" role="listbox" bind:this={list}>
        {#each results as c, i (c.id)}
          {#if i === 0 || results[i - 1]!.group !== c.group}<div class="group">{c.group}</div>{/if}
          <!-- svelte-ignore a11y_click_events_have_key_events -->
          <div class="item" class:on={i === index} role="option" tabindex="-1" aria-selected={i === index} onclick={() => run(c)} onpointermove={() => (index = i)}>
            <Icon name={c.icon} size={16} />
            <span class="lbl truncate">{c.label}</span>
            {#if c.hint}<span class="hint truncate">{c.hint}</span>{/if}
            {#if i === index}<kbd>↵</kbd>{/if}
          </div>
        {:else}
          <div class="none">Nothing matches “{query}”.</div>
        {/each}
      </div>
    </div>
  </div>
{/if}

<style>
  .backdrop {
    position: fixed;
    inset: 0;
    z-index: 100;
    display: flex;
    justify-content: center;
    align-items: flex-start;
    padding: 12vh 1rem 1rem;
    background: rgb(8 5 4 / 0.66);
    backdrop-filter: blur(3px);
  }
  .panel {
    width: min(600px, 100%);
    max-height: min(520px, 76vh);
    display: flex;
    flex-direction: column;
    border: 1px solid var(--border-strong);
    border-radius: var(--r-lg);
    background: var(--surface-1);
    box-shadow: var(--shadow-pop);
    overflow: hidden;
  }
  .search {
    display: flex;
    align-items: center;
    gap: 0.7rem;
    padding: 0 0.9rem;
    border-bottom: 1px solid var(--border);
    color: var(--text-3);
  }
  input {
    flex: 1;
    height: 3.1rem;
    border: 0;
    background: none;
    outline: none;
    font-size: var(--fs-lg);
    color: var(--text);
    min-width: 0;
  }
  input::placeholder {
    color: var(--text-3);
  }
  .list {
    overflow-y: auto;
    padding: 0.35rem;
  }
  .group {
    padding: 0.6rem 0.65rem 0.3rem;
    font-size: var(--fs-xs);
    font-weight: 600;
    letter-spacing: 0.07em;
    text-transform: uppercase;
    color: var(--text-3);
  }
  .item {
    display: flex;
    align-items: center;
    gap: 0.7rem;
    height: 2.35rem;
    padding: 0 0.65rem;
    border-radius: 7px;
    color: var(--text-2);
    cursor: pointer;
  }
  .item.on {
    background: var(--surface-3);
    color: var(--text);
  }
  .item.on :global(svg) {
    color: var(--ember-300);
  }
  .lbl {
    color: var(--text);
    font-weight: 550;
  }
  .hint {
    flex: 1;
    text-align: right;
    font-size: var(--fs-sm);
    color: var(--text-3);
  }
  .item kbd {
    margin-left: auto;
  }
  .hint + kbd {
    margin-left: 0;
  }
  .none {
    padding: 1.6rem;
    text-align: center;
    color: var(--text-3);
  }
</style>
