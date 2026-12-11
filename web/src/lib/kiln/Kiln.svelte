<script lang="ts">
  /**
   * The kiln. Every visual quantity is a real number from the node:
   *
   *   glow, flames, dial needle   heat   = cores in use ÷ cores allowed (0..1)
   *   vessels on the shelf        builds = builds running now
   *   sparks                      steps  = build steps executing now
   *   frost                       frozen = running builds are frozen
   *   bars across the mouth       gated  = new builds are being refused
   */
  import { onMount } from 'svelte'
  import { cubicOut } from 'svelte/easing'
  import { Tween } from 'svelte/motion'
  import { Embers } from './embers'

  let { heat, builds, steps, frozen = false, gated = false }: { heat: number; builds: number; steps: number; frozen?: boolean; gated?: boolean } = $props()

  const uid = $props.id()
  const VW = 320
  const VH = 250
  const h = new Tween(0, { duration: 1100, easing: cubicOut })
  $effect(() => {
    h.target = Math.min(1, Math.max(0, heat))
  })
  const lit = $derived(builds > 0 && !frozen)
  /** Glow strength: a lit kiln never looks dead, even at low load. */
  const glow = $derived(lit ? 0.32 + 0.68 * h.current : 0)
  const shownHeat = $derived(frozen ? 0 : h.current)

  let canvas = $state<HTMLCanvasElement>()
  let box = $state<HTMLDivElement>()
  let embers: Embers | undefined
  let reduced = $state(false)

  onMount(() => {
    const mq = window.matchMedia('(prefers-reduced-motion: reduce)')
    reduced = mq.matches
    const onmq = () => (reduced = mq.matches)
    mq.addEventListener('change', onmq)
    embers = new Embers(canvas!, VW, VH, [
      { x: 160, y: 22, spread: 30, weight: 2 },
      { x: 160, y: 124, spread: 60, weight: 1 },
    ])
    const ro = new ResizeObserver(() => box && embers?.resize(box.clientWidth, box.clientHeight))
    ro.observe(box!)
    return () => {
      mq.removeEventListener('change', onmq)
      ro.disconnect()
      embers?.stop()
    }
  })

  $effect(() => {
    if (!embers) return
    embers.heat = h.current
    embers.frozen = frozen
    embers.rate = reduced || !builds || frozen ? 0 : Math.min(26, 2 + steps * 5 + h.current * 8)
    embers.poke()
  })

  const BODY = 'M44 232V152C44 92 98 62 133 54L137 26H183L187 54C222 62 276 92 276 152V232Z'
  const MOUTH = 'M112 232V160A48 48 0 0 1 208 160V232Z'
  const VESSELS = [
    'M-6 0C-10-7-9-16-3-20L-4-27H4L3-20C9-16 10-7 6 0Z',
    'M-7 0L-8-13C-8-19-4-21-3-22V-26H3V-22C4-21 8-19 8-13L7 0Z',
    'M-5 0V-14C-5-18-2-19-2-23V-31H2V-23C2-19 5-18 5-14V0Z',
    'M-9-11C-9-4-5 0 0 0S9-4 9-11ZM-3 0H3V2H-3Z',
    'M-6 0L-7-13H7L6 0ZM7-11C11-11 11-4 6.500-4',
  ]
  const SLOTS = [160, 139, 181, 124, 196]
  const shown = $derived(Math.min(builds, SLOTS.length))
  const flames = [
    { x: 122, s: 0.75, d: 0 },
    { x: 135, s: 1.0, d: 0.35 },
    { x: 148, s: 0.9, d: 0.72 },
    { x: 161, s: 1.15, d: 0.12 },
    { x: 174, s: 0.95, d: 0.5 },
    { x: 187, s: 1.05, d: 0.9 },
    { x: 199, s: 0.75, d: 0.25 },
  ]

  // Brick courses with a little variety, the same every time.
  const rand = (n: number) => {
    const x = Math.sin(n * 127.1 + 311.7) * 43758.5453
    return x - Math.floor(x)
  }
  const bricks: { x: number; y: number; tone: number }[] = []
  for (let row = 0; row < 15; row++) {
    for (let col = -1; col < 10; col++) {
      const tone = rand(row * 31 + col)
      if (tone > 0.72 || tone < 0.2) bricks.push({ x: 44 + col * 26 + (row % 2 ? 13 : 0), y: 36 + row * 13, tone })
    }
  }
  const courses = Array.from({ length: 15 }, (_, i) => 36 + i * 13)

  // Dial: a 270° sweep starting at the lower left.
  const DIAL = { cx: 242, cy: 132, r: 17 }
  const polar = (deg: number, r: number) => {
    const a = (deg * Math.PI) / 180
    return [DIAL.cx + Math.cos(a) * r, DIAL.cy + Math.sin(a) * r] as const
  }
  const arc = (from: number, to: number, r: number) => {
    const [x0, y0] = polar(from, r)
    const [x1, y1] = polar(to, r)
    return `M${x0.toFixed(2)} ${y0.toFixed(2)}A${r} ${r} 0 ${to - from > 180 ? 1 : 0} 1 ${x1.toFixed(2)} ${y1.toFixed(2)}`
  }
  const needle = $derived(135 + 270 * shownHeat)
</script>

<div class="kiln" class:frozen class:lit bind:this={box} style:--glow={glow} style:--heat={h.current}>
  <svg viewBox="0 0 {VW} {VH}" role="img" aria-label={frozen ? 'The kiln, frozen' : lit ? `The kiln, firing ${builds} build${builds === 1 ? '' : 's'} at ${Math.round(heat * 100)} percent heat` : 'The kiln, cool and idle'}>
    <defs>
      <linearGradient id="{uid}-brick" x1="0.1" y1="0" x2="0.9" y2="1">
        <stop offset="0" stop-color="#4a372f" />
        <stop offset="0.5" stop-color="#33261f" />
        <stop offset="1" stop-color="#1f1714" />
      </linearGradient>
      <radialGradient id="{uid}-fire" cx="160" cy="228" r="116" gradientUnits="userSpaceOnUse">
        <stop offset="0" stop-color="#fff8e4" />
        <stop offset="0.16" stop-color="#ffd98a" />
        <stop offset="0.4" stop-color="#ff9132" />
        <stop offset="0.68" stop-color="#d4460f" />
        <stop offset="1" stop-color="#4a1406" />
      </radialGradient>
      <radialGradient id="{uid}-ice" cx="160" cy="214" r="100" gradientUnits="userSpaceOnUse">
        <stop offset="0" stop-color="#e3f0fb" />
        <stop offset="0.4" stop-color="#8fb0cc" />
        <stop offset="1" stop-color="#1b2530" />
      </radialGradient>
      <radialGradient id="{uid}-warm" cx="160" cy="196" r="150" gradientUnits="userSpaceOnUse">
        <stop offset="0.22" stop-color="#ff7a1f" stop-opacity="0.8" />
        <stop offset="1" stop-color="#ff7a1f" stop-opacity="0" />
      </radialGradient>
      <linearGradient id="{uid}-flame" x1="0" y1="1" x2="0" y2="0">
        <stop offset="0" stop-color="#fff6d8" />
        <stop offset="0.45" stop-color="#ffd27a" stop-opacity="0.95" />
        <stop offset="1" stop-color="#ff8c2b" stop-opacity="0" />
      </linearGradient>
      <linearGradient id="{uid}-rim" x1="0" y1="0" x2="1" y2="0.6">
        <stop offset="0" stop-color="#b39a8c" stop-opacity="0.55" />
        <stop offset="0.5" stop-color="#b39a8c" stop-opacity="0.08" />
        <stop offset="1" stop-color="#b39a8c" stop-opacity="0" />
      </linearGradient>
      <clipPath id="{uid}-body"><path d={BODY} /></clipPath>
      <clipPath id="{uid}-mouth"><path d={MOUTH} /></clipPath>
      <filter id="{uid}-blur" x="-60%" y="-60%" width="220%" height="220%"><feGaussianBlur stdDeviation="16" /></filter>
      <filter id="{uid}-soft" x="-50%" y="-50%" width="200%" height="200%"><feGaussianBlur stdDeviation="5" /></filter>
    </defs>

    <!-- light the fire throws on the ground and into the air around the mouth -->
    <ellipse class="spill" cx="160" cy="236" rx="132" ry="11" fill={frozen ? '#8fb0cc' : '#ff7a1f'} filter="url(#{uid}-soft)" />
    <ellipse class="halo" cx="160" cy="172" rx="100" ry="88" fill={frozen ? '#8fb0cc' : '#ff6a1a'} filter="url(#{uid}-blur)" />

    <!-- body -->
    <path d={BODY} fill="url(#{uid}-brick)" />
    <g clip-path="url(#{uid}-body)">
      {#each bricks as b (b.x * 1000 + b.y)}
        <rect x={b.x} y={b.y} width="26" height="13" fill={b.tone > 0.5 ? '#7a5544' : '#0c0807'} opacity={b.tone > 0.5 ? (b.tone - 0.72) * 0.9 : (0.2 - b.tone) * 1.1} />
      {/each}
      {#each courses as y, i (y)}
        <line x1="36" x2="284" y1={y} y2={y} stroke="#140e0c" stroke-opacity="0.6" stroke-width="1" />
        {#each Array.from({ length: 11 }, (_, k) => 44 + k * 26 + (i % 2 ? 13 : 0)) as x (x)}
          <line x1={x} x2={x} y1={y} y2={y + 13} stroke="#140e0c" stroke-opacity="0.42" stroke-width="1" />
        {/each}
      {/each}
      <rect class="warm" x="36" y="20" width="248" height="216" fill="url(#{uid}-warm)" />
      <!-- iron band and plinth -->
      <rect x="36" y="99" width="248" height="7" fill="#17110f" />
      <rect x="36" y="99" width="248" height="1" fill="#5b473d" opacity="0.7" />
      {#each [64, 112, 208, 256] as x (x)}<circle cx={x} cy="102.500" r="1.300" fill="#6b5548" />{/each}
      <rect x="36" y="221" width="248" height="14" fill="#16100e" />
      <rect x="36" y="221" width="248" height="1" fill="#4d3b33" opacity="0.8" />
    </g>
    <path d={BODY} fill="none" stroke="url(#{uid}-rim)" stroke-width="1.5" />
    <!-- chimney lip -->
    <rect x="131" y="19" width="58" height="9" rx="2.500" fill="#3f2f28" />
    <rect x="131" y="19" width="58" height="2" rx="1" fill="#6b5548" />
    <ellipse class="stack-glow" cx="160" cy="19" rx="26" ry="8" fill="#ff8c2b" filter="url(#{uid}-soft)" />

    <!-- mouth: an arch of bricks, then what is inside -->
    <path d="M103.500 232V160A56.500 56.500 0 0 1 216.500 160V232" fill="none" stroke="#5a443a" stroke-width="10" />
    <path d="M103.500 232V160A56.500 56.500 0 0 1 216.500 160V232" fill="none" stroke="#17110f" stroke-width="10" stroke-dasharray="1.500 12.500" />
    <path d="M152 106h16l-2 11h-12z" fill="#6b5145" stroke="#17110f" stroke-width="1" />
    <path d={MOUTH} fill="#0a0706" />
    <g clip-path="url(#{uid}-mouth)">
      <rect class="fire" x="100" y="100" width="120" height="140" fill={frozen ? `url(#${uid}-ice)` : `url(#${uid}-fire)`} />
      {#if lit}
        <g class="flames" class:still={reduced}>
          {#each flames as f (f.x)}
            <path class="flame" d="M0 0C-11-9-7-20-1-34C1-24 10-14 0 0Z" style:--x="{f.x}px" style:--s={f.s} style:--d="{f.d}s" fill="url(#{uid}-flame)" />
          {/each}
        </g>
      {/if}
      <!-- kiln shelf and the ware on it: one vessel per running build -->
      <rect x="112" y="205" width="96" height="3" fill="#0d0806" />
      <rect x="118" y="208" width="4" height="24" fill="#0d0806" />
      <rect x="198" y="208" width="4" height="24" fill="#0d0806" />
      {#each Array.from({ length: shown }, (_, i) => i) as i (i)}
        <path class="vessel" d={VESSELS[i % VESSELS.length]} transform="translate({SLOTS[i]} 205) scale({i === 0 ? 1.15 : 1})" />
      {/each}
      {#if frozen}<rect class="frost" x="100" y="100" width="120" height="140" />{/if}
      <path class="mouth-shade" d={MOUTH} />
    </g>
    {#if frozen}
      <path class="rime" d="M112 232V160A48 48 0 0 1 208 160V232" />
      <g class="crystals">
        <path d="M128 132v-9M124 127.500h8M125 124l6 7M131 124l-6 7" />
        <path d="M190 124v-7M186.500 120.500h7" />
        <path d="M160 108v-8M156 104h8M157.200 101.200l5.600 5.600M162.800 101.200l-5.600 5.600" />
      </g>
    {/if}
    {#if gated && !frozen}
      <g class="gate" clip-path="url(#{uid}-mouth)">
        {#each [124, 142, 160, 178, 196] as x (x)}
          <line x1={x} x2={x} y1="106" y2="234" />
        {/each}
        <line x1="108" x2="212" y1="150" y2="150" />
        <line x1="108" x2="212" y1="196" y2="196" />
      </g>
    {/if}

    <!-- pyrometer dial: the needle is the heat -->
    <circle cx={DIAL.cx} cy={DIAL.cy} r={DIAL.r + 3.5} fill="#17110f" stroke="#5a443a" stroke-width="1.500" />
    <circle cx={DIAL.cx} cy={DIAL.cy} r={DIAL.r} fill="#0c0908" />
    <path d={arc(135, 405, DIAL.r - 4)} fill="none" stroke="#3a2f2b" stroke-width="3" stroke-linecap="round" />
    {#if shownHeat > 0.01}
      <path class="dial-arc" d={arc(135, needle, DIAL.r - 4)} fill="none" stroke-width="3" stroke-linecap="round" />
    {/if}
    {#each [135, 202.5, 270, 337.5, 405] as t (t)}
      <line x1={polar(t, DIAL.r - 0.5)[0]} y1={polar(t, DIAL.r - 0.5)[1]} x2={polar(t, DIAL.r - 2.200)[0]} y2={polar(t, DIAL.r - 2.200)[1]} stroke="#8c7e74" stroke-width="1" />
    {/each}
    <line class="needle" x1={DIAL.cx} y1={DIAL.cy} x2={polar(needle, DIAL.r - 5)[0]} y2={polar(needle, DIAL.r - 5)[1]} />
    <circle cx={DIAL.cx} cy={DIAL.cy} r="2.200" fill="#f5ede6" />

    <!-- ground -->
    <path d="M10 232.500H310" stroke="#3a2f2b" stroke-width="1" />
  </svg>
  <canvas bind:this={canvas} aria-hidden="true"></canvas>
</div>

<style>
  .kiln {
    position: relative;
    width: 100%;
    aspect-ratio: 320 / 250;
  }
  svg {
    width: 100%;
    height: 100%;
    overflow: visible;
  }
  canvas {
    position: absolute;
    inset: 0;
    width: 100%;
    height: 100%;
    pointer-events: none;
  }
  .spill {
    opacity: calc(var(--glow) * 0.5);
  }
  .halo {
    opacity: calc(var(--glow) * 0.5);
    mix-blend-mode: screen;
  }
  .warm {
    opacity: calc(var(--glow) * 0.5);
    mix-blend-mode: screen;
  }
  .stack-glow {
    opacity: calc(var(--glow) * 0.6);
  }
  .fire {
    opacity: var(--glow);
    transition: opacity 0.6s;
  }
  .mouth-shade {
    fill: none;
    stroke: #0a0706;
    stroke-width: 7;
    opacity: 0.55;
    filter: blur(2px);
  }
  .frozen .spill,
  .frozen .halo {
    opacity: 0.16;
  }
  .frozen .warm,
  .frozen .stack-glow {
    opacity: 0;
  }
  .frozen .fire {
    opacity: 0.5;
  }
  .lit .halo {
    animation: breathe 3.4s ease-in-out infinite;
  }
  @keyframes breathe {
    0%,
    100% {
      opacity: calc(var(--glow) * 0.44);
    }
    50% {
      opacity: calc(var(--glow) * 0.58);
    }
  }
  .flame {
    transform-box: view-box;
    transform-origin: 0 0;
    transform: translate(var(--x), 232px) scale(var(--s), calc(var(--s) * (0.45 + var(--heat) * 0.95)));
    opacity: calc(0.25 + var(--heat) * 0.65);
    animation: lick 1.15s ease-in-out infinite;
    animation-delay: calc(var(--d) * -1);
    mix-blend-mode: screen;
  }
  .flames {
    filter: blur(0.6px);
  }
  .flames.still .flame {
    animation: none;
  }
  @keyframes lick {
    0%,
    100% {
      transform: translate(var(--x), 232px) scale(var(--s), calc(var(--s) * (0.45 + var(--heat) * 0.95))) skewX(-5deg);
    }
    50% {
      transform: translate(var(--x), 232px) scale(calc(var(--s) * 0.86), calc(var(--s) * (0.62 + var(--heat) * 1.1))) skewX(6deg);
    }
  }
  .vessel {
    fill: #120a07;
    stroke: rgb(255 190 110 / calc(0.25 + var(--glow) * 0.6));
    stroke-width: 0.9;
    stroke-linejoin: round;
  }
  .frozen .vessel {
    stroke: rgb(200 224 245 / 0.75);
  }
  .frost {
    fill: rgb(170 205 235 / 0.1);
  }
  .rime {
    fill: none;
    stroke: #cfe3f5;
    stroke-width: 1.6;
    stroke-linecap: round;
    stroke-dasharray: 2 5 9 4 1 6;
    opacity: 0.85;
  }
  .crystals path {
    fill: none;
    stroke: #dcecfa;
    stroke-width: 1.1;
    stroke-linecap: round;
    opacity: 0.9;
  }
  .gate line {
    stroke: #070504;
    stroke-width: 4.5;
    stroke-linecap: round;
  }
  .dial-arc {
    stroke: var(--ember-400);
  }
  .frozen .dial-arc {
    stroke: var(--cool-light);
  }
  .needle {
    stroke: #f5ede6;
    stroke-width: 1.6;
    stroke-linecap: round;
  }
</style>
