/**
 * Chart colours, by the job they do. Values mirror the custom properties in app.css.
 *
 * None of these were picked by eye: every set below was run through the dataviz palette
 * validator (OKLab ΔE ×100 under simulated protan/deutan vision, plus a normal-vision floor)
 * against the card surface #1b1716 in dark mode. Re-run it if you change a value.
 *
 * CATEGORICAL — cache record types. Six hues in a fixed order, assigned to the entity and
 * never reordered. The order is the best of all 720 orderings of the six candidates:
 *
 *   validate_palette.js "#e76624,#338ced,#e24d8b,#d28e05,#9887ef,#00a888" --mode dark --surface "#1b1716"
 *   → lightness band ✓  chroma ✓  worst adjacent CVD ΔE 14.6 (target ≥ 8) ✓
 *     worst adjacent normal-vision ΔE 22 (floor ≥ 15) ✓  contrast ≥ 3:1 ✓
 *
 *   Green and red are left out on purpose: they are reserved for status.
 *
 * STATES — step and build outcomes drawn as marks (timeline bars, day columns). The obvious
 * choices fail: brand ember vs critical red is only ΔE 9.9 for normal vision, terracotta vs
 * red is ΔE 1.3 under CVD, and status green vs red is ΔE 4.0 under deuteranopia. So marks use:
 *
 *   running  #ff8c2b   done/succeeded  #d7c4b4 (bisque: fired, unglazed)   cached  #6e8ca8
 *   failed   #dc3c3d   canceled        #75685f, always drawn hollow
 *
 *   Worst pair among running/done/cached/failed: CVD ΔE 13.8, normal ΔE 16.2. Canceled vs
 *   failed is separated by shape (hollow vs solid), not hue, and every state also carries an
 *   icon and a label wherever it appears.
 *
 * ORDINAL — heat and "in use → reclaimable": one hue, validated with --ordinal:
 *   #b6340e → #f9601a → #ffb347   (monotone L, ΔL ≥ 0.06, darkest step 2.95:1 on the surface)
 */
import type { BuildStatus, CacheType, StepStatus } from '$lib/api/types'

export const CACHE_TYPES: readonly CacheType[] = ['regular', 'exec.cachemount', 'source.local', 'source.git.checkout', 'frontend', 'internal']

export const CACHE_TYPE_COLOR: Record<CacheType, string> = {
  regular: '#e76624',
  'exec.cachemount': '#338ced',
  'source.local': '#e24d8b',
  'source.git.checkout': '#d28e05',
  frontend: '#9887ef',
  internal: '#00a888',
}

export const CACHE_TYPE_LABEL: Record<CacheType, string> = {
  regular: 'Layers & step results',
  'exec.cachemount': 'Cache mounts',
  'source.local': 'Build contexts',
  'source.git.checkout': 'Git checkouts',
  frontend: 'Frontend images',
  internal: 'Internal',
}

export const CACHE_TYPE_SHORT: Record<CacheType, string> = {
  regular: 'Layer',
  'exec.cachemount': 'Cache mount',
  'source.local': 'Context',
  'source.git.checkout': 'Git',
  frontend: 'Frontend',
  internal: 'Internal',
}

export const CACHE_TYPE_HELP: Record<CacheType, string> = {
  regular: 'Image layers and the results of build steps. Reused when a step and its inputs have not changed.',
  'exec.cachemount': 'Directories kept between builds by RUN --mount=type=cache (compiler and package-manager caches).',
  'source.local': 'Copies of build contexts uploaded by workstations, kept so the next upload only sends changes.',
  'source.git.checkout': 'Git repositories fetched by builds.',
  frontend: 'The Dockerfile frontend images BuildKit pulls to interpret Dockerfiles.',
  internal: "BuildKit's own bookkeeping.",
}

/** Label ink inside a categorical fill: white wins on all six by APCA. */
export const INK_ON_FILL = '#ffffff'
export const INK_ON_LIGHT = '#0b0b0b'

/** Single-series accent, and the grey that context series wear. */
export const ACCENT = '#f9601a'
export const MUTED = '#8f8279'

/** Heat, low → high (ordinal, one hue). */
export const HEAT = ['#b6340e', '#f9601a', '#ffb347'] as const

/** Status: fixed and reserved. Always rendered next to an icon and a label. */
export const STATUS = { good: '#0aac23', warning: '#fbb315', serious: '#f18a59', critical: '#dc3c3d' } as const

/** States as marks. See the header comment for why these and not the brand colours. */
export const MARK = { running: '#ff8c2b', done: '#d7c4b4', cached: '#6e8ca8', failed: '#dc3c3d', canceled: '#75685f', pending: '#3a2f2b' } as const

export const BUILD_MARK: Record<BuildStatus, string> = {
  running: MARK.running,
  succeeded: MARK.done,
  failed: MARK.failed,
  canceled: MARK.canceled,
}

export const STEP_MARK: Record<StepStatus, string> = {
  pending: MARK.pending,
  running: MARK.running,
  done: MARK.done,
  cached: MARK.cached,
  error: MARK.failed,
  canceled: MARK.canceled,
}
