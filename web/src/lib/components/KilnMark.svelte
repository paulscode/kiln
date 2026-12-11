<script lang="ts">
  /** Kiln's mark (assets/brand/mark.svg): the kiln mouth with a fired cube of layers inside. */
  let { size = 28, glow = false }: { size?: number; glow?: boolean } = $props()
</script>

<svg width={size} height={size} viewBox="0 0 512 512" aria-hidden="true" class:glow>
  <path fill="#C4673F" d="M58 470V226a198 198 0 0 1 396 0V470H394V226a138 138 0 0 0 -276 0V470Z" />
  <path fill="#FF9A2E" d="M256 238L353 294L353 406L256 462L159 406L159 294Z" />
  <path fill="#FFCF70" d="M256 238L353 294L256 350L159 294Z" />
  <path fill="#E8521A" d="M256 350L353 294L353 406L256 462Z" />
</svg>

<style>
  .glow {
    filter: drop-shadow(0 0 10px rgb(249 96 26 / 0.55));
  }
</style>
