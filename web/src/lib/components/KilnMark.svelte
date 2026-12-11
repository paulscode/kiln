<script lang="ts">
  /**
   * Stand-in logo mark used inside the dashboard: a kiln arch with a fire in it.
   * The final brand mark replaces this at integration; keep the 32×32 viewBox contract.
   */
  let { size = 28, glow = false }: { size?: number; glow?: boolean } = $props()
  const uid = $props.id()
</script>

<svg width={size} height={size} viewBox="0 0 32 32" fill="none" aria-hidden="true" class:glow>
  <defs>
    <linearGradient id="{uid}-brick" x1="16" y1="2" x2="16" y2="30" gradientUnits="userSpaceOnUse">
      <stop stop-color="#d9784a" />
      <stop offset="1" stop-color="#8f4426" />
    </linearGradient>
    <radialGradient id="{uid}-fire" cx="16" cy="24" r="12" gradientUnits="userSpaceOnUse">
      <stop stop-color="#fff0c4" />
      <stop offset="0.35" stop-color="#ffb347" />
      <stop offset="0.75" stop-color="#f9601a" />
      <stop offset="1" stop-color="#b6340e" />
    </radialGradient>
  </defs>
  <path d="M3 29V15C3 7.8 8.8 2 16 2s13 5.800 13 13v14a1 1 0 0 1-1 1H4a1 1 0 0 1-1-1z" fill="url(#{uid}-brick)" />
  <path d="M9 30V17a7 7 0 0 1 14 0v13H9z" fill="#1a0d06" />
  <path d="M16 13.500c.7 2.600 3.800 4 3.800 7.700a3.800 3.800 0 0 1-7.600 0c0-1.300.5-2.300 1.400-3.100.1 1.200.7 1.900 1.400 2 -.300-2.300 0-4.900 1-6.600z" fill="url(#{uid}-fire)" />
  <path d="M9 30h14" stroke="#ff8c2b" stroke-width="1.5" stroke-linecap="round" opacity="0.9" />
</svg>

<style>
  .glow {
    filter: drop-shadow(0 0 10px rgb(249 96 26 / 0.55));
  }
</style>
