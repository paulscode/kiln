<script lang="ts">
  import type { Snippet } from 'svelte'
  import { app } from '$lib/app.svelte'
  import Icon, { type IconName } from '$lib/components/Icon.svelte'
  import KilnMark from '$lib/components/KilnMark.svelte'
  import { router } from '$lib/router.svelte'
  import { ui } from '$lib/ui.svelte'
  import CommandPalette from './CommandPalette.svelte'
  import EnginePill from './EnginePill.svelte'
  import PauseDialog from './PauseDialog.svelte'

  let { title, children }: { title: string; children: Snippet } = $props()

  const NAV: { href: string; label: string; icon: IconName; match: (p: string) => boolean }[] = [
    { href: '/', label: 'Overview', icon: 'flame', match: (p) => p === '/' },
    { href: '/builds', label: 'Builds', icon: 'layers', match: (p) => p.startsWith('/builds') },
    { href: '/storage', label: 'Storage', icon: 'disk', match: (p) => p.startsWith('/storage') },
    { href: '/clients', label: 'Clients', icon: 'laptop', match: (p) => p.startsWith('/clients') },
    { href: '/settings', label: 'Settings', icon: 'sliders', match: (p) => p.startsWith('/settings') },
    { href: '/activity', label: 'Activity', icon: 'pulse', match: (p) => p.startsWith('/activity') },
  ]

  const mac = typeof navigator !== 'undefined' && /Mac|iPhone|iPad/.test(navigator.platform)
  const node = $derived(app.node ?? app.session?.node)
  const urgent = $derived(app.alerts.filter((a) => a.level === 'error'))
  const running = $derived(app.engine?.activeBuilds ?? 0)
</script>

<div class="shell">
  <a class="skip" href="#main">Skip to content</a>
  <aside class="side">
    <a class="brand" href="/" aria-label="Kiln overview">
      <KilnMark size={30} glow={running > 0 && !app.engine?.frozen} />
      <span class="bt">
        <span class="name">Kiln</span>
        <span class="node truncate">{node?.name ?? ''}{#if node}<span class="arch">&nbsp;·&nbsp;{node.arch}</span>{/if}</span>
      </span>
    </a>
    <nav aria-label="Sections">
      {#each NAV as n (n.href)}
        <a href={n.href} class:on={n.match(router.path)} aria-current={n.match(router.path) ? 'page' : undefined}>
          <Icon name={n.icon} size={17} />
          <span>{n.label}</span>
          {#if n.href === '/builds' && running}<span class="count num">{running}</span>{/if}
          {#if n.href === '/clients' && app.clientCounts.pending}<span class="count quiet num" title="{app.clientCounts.pending} waiting for enrollment">{app.clientCounts.pending}</span>{/if}
        </a>
      {/each}
    </nav>
    <div class="foot">
      <button type="button" class="kbtn" onclick={() => (ui.palette = true)}>
        <Icon name="search" size={15} />
        <span>Search</span>
        <kbd>{mac ? '⌘' : 'Ctrl'} K</kbd>
      </button>
      <div class="meta">
        <span class="faint">v{node?.version ?? ''}{#if node?.demo}&nbsp;· demo data{/if}</span>
        <button type="button" class="out" onclick={() => app.logout()}><Icon name="logout" size={14} /> Sign out</button>
      </div>
    </div>
  </aside>

  <div class="main">
    <header class="top">
      <a class="mbrand" href="/" aria-label="Kiln overview"><KilnMark size={26} /></a>
      <h1 class="truncate">{title}</h1>
      <div class="grow"></div>
      {#if app.conn === 'reconnecting' || app.conn === 'connecting'}
        <span class="conn" role="status"><Icon name="refresh" size={13} class="spin" /> <span class="ct">{app.conn === 'connecting' ? 'Connecting' : 'Reconnecting'}…</span></span>
      {/if}
      <EnginePill />
      <button type="button" class="btn ghost icon msearch" onclick={() => (ui.palette = true)} aria-label="Search and commands"><Icon name="search" /></button>
    </header>
    {#if urgent.length}
      <div class="urgent" role="alert">
        {#each urgent as a (a.id)}
          <div class="u">
            <Icon name="alert" size={16} />
            <span><strong>{a.title}.</strong> {a.message}</span>
            {#if a.href && a.href !== router.path}<a class="btn sm" href={a.href}>Fix it</a>{/if}
          </div>
        {/each}
      </div>
    {/if}
    <main id="main" tabindex="-1">
      {@render children()}
    </main>
  </div>

  <nav class="tabs" aria-label="Sections">
    {#each NAV as n (n.href)}
      <a href={n.href} class:on={n.match(router.path)} aria-current={n.match(router.path) ? 'page' : undefined}>
        <Icon name={n.icon} size={20} />
        <span>{n.label}</span>
      </a>
    {/each}
  </nav>
</div>
<CommandPalette />
<PauseDialog bind:open={ui.pause} />

<style>
  .shell {
    display: grid;
    grid-template-columns: var(--sidebar-w) minmax(0, 1fr);
    min-height: 100dvh;
  }
  .skip {
    position: absolute;
    left: -999px;
    top: 0.5rem;
    z-index: 200;
    padding: 0.5rem 0.75rem;
    background: var(--ember-500);
    color: var(--text-on-ember);
    border-radius: var(--r-md);
    font-weight: 600;
  }
  .skip:focus {
    left: 0.5rem;
  }

  .side {
    position: sticky;
    top: 0;
    height: 100dvh;
    display: flex;
    flex-direction: column;
    gap: 0.5rem;
    padding: 0.875rem 0.75rem;
    border-right: 1px solid var(--border-soft);
    background: linear-gradient(180deg, #16120f, var(--bg) 60%);
  }
  .brand {
    display: flex;
    align-items: center;
    gap: 0.65rem;
    padding: 0.35rem 0.5rem 0.9rem;
    min-width: 0;
  }
  .bt {
    display: flex;
    flex-direction: column;
    line-height: 1.2;
    min-width: 0;
  }
  .name {
    font-size: 1.0625rem;
    font-weight: 700;
    letter-spacing: -0.01em;
  }
  .node {
    font-size: var(--fs-sm);
    color: var(--text-2);
  }
  .arch {
    color: var(--text-3);
  }
  .side nav {
    display: flex;
    flex-direction: column;
    gap: 2px;
  }
  .side nav a {
    display: flex;
    align-items: center;
    gap: 0.7rem;
    height: 2.25rem;
    padding: 0 0.65rem;
    border-radius: var(--r-md);
    color: var(--text-2);
    font-weight: 550;
    transition:
      background 0.12s,
      color 0.12s;
  }
  .side nav a:hover {
    background: var(--surface-2);
    color: var(--text);
  }
  .side nav a.on {
    background: var(--surface-3);
    color: var(--text);
    box-shadow: inset 2px 0 0 var(--ember-500);
  }
  .side nav a.on :global(svg) {
    color: var(--ember-400);
  }
  .count {
    margin-left: auto;
    min-width: 1.25rem;
    height: 1.25rem;
    padding: 0 0.35rem;
    display: grid;
    place-items: center;
    border-radius: 999px;
    background: var(--ember-500);
    color: var(--text-on-ember);
    font-size: var(--fs-xs);
    font-weight: 700;
  }
  .count.quiet {
    background: var(--surface-4);
    color: var(--text-2);
  }
  .foot {
    margin-top: auto;
    display: flex;
    flex-direction: column;
    gap: 0.6rem;
  }
  .kbtn {
    display: flex;
    align-items: center;
    gap: 0.55rem;
    height: 2.125rem;
    padding: 0 0.5rem 0 0.65rem;
    border: 1px solid var(--border);
    border-radius: var(--r-md);
    background: var(--surface-1);
    color: var(--text-3);
    font-size: var(--fs-md);
  }
  .kbtn:hover {
    border-color: var(--border-strong);
    color: var(--text-2);
  }
  .kbtn kbd {
    margin-left: auto;
  }
  .meta {
    display: flex;
    align-items: center;
    justify-content: space-between;
    padding: 0 0.35rem;
    font-size: var(--fs-sm);
  }
  .out {
    display: inline-flex;
    align-items: center;
    gap: 0.35rem;
    border: 0;
    background: none;
    color: var(--text-3);
    padding: 0.2rem 0.3rem;
    border-radius: 4px;
    font-size: var(--fs-sm);
  }
  .out:hover {
    color: var(--text);
  }

  .main {
    min-width: 0;
    display: flex;
    flex-direction: column;
  }
  .top {
    position: sticky;
    top: 0;
    z-index: 30;
    display: flex;
    align-items: center;
    gap: 0.75rem;
    height: var(--header-h);
    padding: 0 1.5rem;
    background: color-mix(in srgb, var(--bg) 86%, transparent);
    backdrop-filter: blur(10px);
    border-bottom: 1px solid var(--border-soft);
  }
  .mbrand,
  .msearch {
    display: none;
  }
  .conn {
    display: inline-flex;
    align-items: center;
    gap: 0.4rem;
    color: var(--warning);
    font-size: var(--fs-sm);
    font-weight: 600;
  }
  .urgent {
    border-bottom: 1px solid rgb(220 60 61 / 0.45);
    background: var(--critical-wash);
  }
  .u {
    display: flex;
    align-items: center;
    gap: 0.65rem;
    padding: 0.6rem 1.5rem;
    font-size: var(--fs-md);
    color: var(--text);
    max-width: 1480px;
    margin: 0 auto;
  }
  .u :global(svg) {
    color: var(--critical-ink);
  }
  .u span {
    flex: 1;
    min-width: 0;
  }
  main {
    flex: 1;
    outline: none;
    min-width: 0;
  }
  .tabs {
    display: none;
  }

  @media (max-width: 900px) {
    .shell {
      grid-template-columns: minmax(0, 1fr);
    }
    .side {
      display: none;
    }
    .mbrand,
    .msearch {
      display: grid;
    }
    .top {
      padding: 0 0.875rem;
      gap: 0.6rem;
    }
    .u {
      padding: 0.6rem 0.875rem;
      align-items: flex-start;
    }
    .ct {
      display: none;
    }
    .tabs {
      position: fixed;
      left: 0;
      right: 0;
      bottom: 0;
      z-index: 40;
      display: grid;
      grid-template-columns: repeat(6, 1fr);
      padding: 0.3rem 0.25rem calc(0.3rem + env(safe-area-inset-bottom));
      background: color-mix(in srgb, #16120f 94%, transparent);
      backdrop-filter: blur(12px);
      border-top: 1px solid var(--border);
    }
    .tabs a {
      display: flex;
      flex-direction: column;
      align-items: center;
      gap: 0.15rem;
      padding: 0.35rem 0;
      border-radius: var(--r-md);
      color: var(--text-3);
      font-size: 0.625rem;
      font-weight: 600;
    }
    .tabs a.on {
      color: var(--text);
    }
    .tabs a.on :global(svg) {
      color: var(--ember-400);
    }
  }
</style>
