<script lang="ts">
  import { onMount } from 'svelte'
  import { app } from '$lib/app.svelte'
  import ConfirmHost from '$lib/components/ConfirmHost.svelte'
  import KilnMark from '$lib/components/KilnMark.svelte'
  import Toasts from '$lib/components/Toasts.svelte'
  import { match, router } from '$lib/router.svelte'
  import AppShell from '$lib/shell/AppShell.svelte'
  import Activity from './routes/Activity.svelte'
  import AddClient from './routes/AddClient.svelte'
  import BuildDetail from './routes/BuildDetail.svelte'
  import Builds from './routes/Builds.svelte'
  import Clients from './routes/Clients.svelte'
  import Login from './routes/Login.svelte'
  import NotFound from './routes/NotFound.svelte'
  import Overview from './routes/Overview.svelte'
  import Settings from './routes/Settings.svelte'
  import Storage from './routes/Storage.svelte'

  onMount(() => void app.boot())

  const route = $derived.by(() => {
    const p = router.path.replace(/\/+$/, '') || '/'
    if (p === '/') return { page: 'overview', title: 'Overview' } as const
    if (p === '/builds') return { page: 'builds', title: 'Builds' } as const
    const b = match('/builds/:id', p)
    if (b) return { page: 'build', title: 'Build', id: b.id! } as const
    if (p === '/storage') return { page: 'storage', title: 'Storage' } as const
    if (p === '/clients') return { page: 'clients', title: 'Clients' } as const
    if (p === '/clients/new') return { page: 'add-client', title: 'Connect a workstation' } as const
    if (p === '/settings') return { page: 'settings', title: 'Settings' } as const
    if (p === '/activity') return { page: 'activity', title: 'Activity' } as const
    return { page: 'missing', title: 'Not found' } as const
  })

  const running = $derived(app.engine?.activeBuilds ?? 0)
  const docTitle = $derived(`${running ? `(${running}) ` : ''}${app.authenticated ? `${route.title} · ` : ''}Kiln${app.session?.node.name ? ` · ${app.session.node.name}` : ''}`)
</script>

<svelte:head><title>{docTitle}</title></svelte:head>

{#if !app.ready}
  <div class="splash" role="status" aria-label="Loading"><KilnMark size={52} glow /></div>
{:else if !app.authenticated}
  <Login />
{:else}
  <AppShell title={route.title}>
    {#if route.page === 'overview'}
      <Overview />
    {:else if route.page === 'builds'}
      <Builds />
    {:else if route.page === 'build'}
      {#key route.id}<BuildDetail id={route.id} />{/key}
    {:else if route.page === 'storage'}
      <Storage />
    {:else if route.page === 'clients'}
      <Clients />
    {:else if route.page === 'add-client'}
      <AddClient />
    {:else if route.page === 'settings'}
      <Settings />
    {:else if route.page === 'activity'}
      <Activity />
    {:else}
      <NotFound />
    {/if}
  </AppShell>
{/if}
<Toasts />
<ConfirmHost />

<style>
  .splash {
    min-height: 100dvh;
    display: grid;
    place-items: center;
    animation: breathe 1.6s ease-in-out infinite;
  }
  @keyframes breathe {
    50% {
      opacity: 0.55;
    }
  }
</style>
