#!/usr/bin/env node
/**
 * Takes the dashboard screenshots against the mock backend.
 *
 *   npm run build && npm run preview -- --port 4317 &
 *   npx -y -p playwright-core@1.66.0 node scripts/screenshots.mjs --out ../docs/screenshots
 *
 * Options
 *   --base <url>    preview server (default http://127.0.0.1:4317)
 *   --out <dir>     where PNGs go (default ../docs/screenshots)
 *   --scale <n>     device scale factor (default 2)
 *   --full          capture the whole page, not just the viewport
 *   --only a,b      only the named shots
 *   --list          print shot names and exit
 *
 * Uses the system Chrome through playwright-core (not a project dependency: `npx -p` or
 * NODE_PATH supplies it). Everything shown is invented mock data.
 */
import { mkdirSync } from 'node:fs'
import { createRequire } from 'node:module'
import { resolve } from 'node:path'

const require = createRequire(import.meta.url)
const { chromium } = require('playwright-core')

const args = process.argv.slice(2)
const opt = (name, def) => {
  const i = args.indexOf(`--${name}`)
  return i >= 0 ? args[i + 1] : def
}
const BASE = opt('base', 'http://127.0.0.1:4317')
const OUT = resolve(opt('out', '../docs/screenshots'))
const SCALE = Number(opt('scale', '2'))
const FULL = args.includes('--full')
const ONLY = opt('only', '')?.split(',').filter(Boolean)

const DESKTOP = { width: 1440, height: 900 }
const MOBILE = { width: 390, height: 844 }

const settle = (page, ms = 900) => page.waitForTimeout(ms)
const firstBuild = async (page, filter) => {
  await page.goto(`${BASE}/builds${filter}`)
  await page.waitForSelector('[data-build-row]')
  await page.locator('[data-build-row]').first().click()
  await page.waitForSelector('[data-timeline]')
}

/** @type {{name: string, path: string, mobile?: boolean, full?: boolean, run?: (page: import('playwright-core').Page) => Promise<void>, clip?: string}[]} */
const SHOTS = [
  { name: 'login', path: '/?mock=idle', run: async (p) => p.waitForSelector('#pw') },
  { name: 'login-error', path: '/?mock=idle', run: async (p) => { await p.fill('#pw', 'wrong'); await p.click('button[type=submit]'); await p.waitForSelector('#pw-err') } },
  { name: 'overview', path: '/?mock=busy&login=1', run: (p) => settle(p, 2600) },
  { name: 'overview-idle', path: '/?mock=idle&login=1', run: (p) => settle(p, 1600) },
  { name: 'overview-paused', path: '/?mock=paused&login=1', run: (p) => settle(p, 1600) },
  { name: 'overview-empty', path: '/?mock=empty&login=1', run: (p) => settle(p, 1400) },
  { name: 'overview-lowdisk', path: '/?mock=lowdisk&login=1', run: (p) => settle(p, 1400) },
  { name: 'overview-guard', path: '/?mock=guard&login=1', run: (p) => settle(p, 2600) },
  { name: 'pause-dialog', path: '/?mock=busy&login=1', run: async (p) => { await settle(p, 1200); await p.getByRole('button', { name: 'Pause builds' }).first().click(); await settle(p, 400) } },
  { name: 'palette', path: '/?mock=busy&login=1', run: async (p) => { await settle(p, 1200); await p.keyboard.press('Control+k'); await p.keyboard.type('ph'); await settle(p, 300) } },
  { name: 'builds', path: '/builds?mock=busy&login=1', run: (p) => settle(p, 1400) },
  { name: 'builds-projects', path: '/builds?view=projects&mock=busy&login=1', run: (p) => settle(p, 1400) },
  { name: 'build-detail', path: '/?mock=busy&login=1', run: async (p) => { await firstBuild(p, '?project=llama-engine&status=running'); await settle(p, 2200) } },
  { name: 'build-failed', path: '/?mock=busy&login=1', run: async (p) => { await firstBuild(p, '?status=failed'); await settle(p, 1500) } },
  { name: 'build-succeeded', path: '/?mock=busy&login=1', run: async (p) => { await firstBuild(p, '?status=succeeded&project=ledger-sync'); await settle(p, 1500) } },
  { name: 'storage', path: '/storage?mock=busy&login=1', run: (p) => settle(p, 1400) },
  { name: 'storage-prune', path: '/storage?mock=busy&login=1', run: async (p) => { await settle(p, 1000); await p.getByRole('button', { name: /Free up space/ }).first().click(); await settle(p, 500) } },
  { name: 'storage-lowdisk', path: '/storage?mock=lowdisk&login=1', run: (p) => settle(p, 1400) },
  { name: 'clients', path: '/clients?mock=busy&login=1', run: (p) => settle(p, 1200) },
  { name: 'clients-add', path: '/clients/new?mock=busy&login=1', run: async (p) => { await p.fill('#client-name', 'garden-shed-pc'); await p.getByRole('button', { name: /Create/ }).click(); await p.waitForSelector('[data-enroll-command]'); await settle(p, 700) } },
  { name: 'clients-add-done', path: '/clients/new?mock=busy&login=1', run: async (p) => { await p.fill('#client-name', 'garden-shed-pc'); await p.getByRole('button', { name: /Create/ }).click(); await p.waitForSelector('[data-enrolled]', { timeout: 30000 }); await settle(p, 600) } },
  { name: 'settings', path: '/settings?mock=busy&login=1', run: (p) => settle(p, 1400) },
  { name: 'activity', path: '/activity?mock=busy&login=1', run: (p) => settle(p, 1200) },
  { name: 'activity-engine', path: '/activity?tab=engine&mock=busy&login=1', run: (p) => settle(p, 1200) },
  { name: 'overview-mobile', path: '/?mock=busy&login=1', mobile: true, run: (p) => settle(p, 2600) },
  { name: 'builds-mobile', path: '/builds?mock=busy&login=1', mobile: true, run: (p) => settle(p, 1400) },
  { name: 'build-detail-mobile', path: '/?mock=busy&login=1', mobile: true, run: async (p) => { await firstBuild(p, '?project=llama-engine&status=running'); await settle(p, 2000) } },
  { name: 'storage-mobile', path: '/storage?mock=busy&login=1', mobile: true, run: (p) => settle(p, 1400) },
  { name: 'clients-mobile', path: '/clients?mock=busy&login=1', mobile: true, run: (p) => settle(p, 1200) },
  { name: 'clients-add-mobile', path: '/clients/new?mock=busy&login=1', mobile: true, run: async (p) => { await p.fill('#client-name', 'garden-shed-pc'); await p.getByRole('button', { name: /Create/ }).click(); await p.waitForSelector('[data-enroll-command]'); await settle(p, 700) } },
  { name: 'settings-mobile', path: '/settings?mock=busy&login=1', mobile: true, run: (p) => settle(p, 1400) },
  { name: 'activity-mobile', path: '/activity?mock=busy&login=1', mobile: true, run: (p) => settle(p, 1200) },
  { name: 'login-mobile', path: '/?mock=idle', mobile: true, run: async (p) => p.waitForSelector('#pw') },
]

if (args.includes('--list')) {
  for (const s of SHOTS) console.log(s.name)
  process.exit(0)
}

mkdirSync(OUT, { recursive: true })
const browser = await chromium.launch({ channel: 'chrome', headless: true })
let failed = 0
for (const shot of SHOTS) {
  if (ONLY?.length && !ONLY.includes(shot.name)) continue
  const context = await browser.newContext({
    viewport: shot.mobile ? MOBILE : DESKTOP,
    deviceScaleFactor: SCALE,
    isMobile: !!shot.mobile,
    hasTouch: !!shot.mobile,
    colorScheme: 'dark',
    locale: 'en-US',
    timezoneId: 'Europe/London',
  })
  const page = await context.newPage()
  const errors = []
  page.on('pageerror', (e) => errors.push(`pageerror: ${e.message}`))
  page.on('console', (m) => m.type() === 'error' && errors.push(`console: ${m.text()}`))
  try {
    await page.goto(BASE + shot.path)
    await shot.run?.(page)
    await page.screenshot({ path: `${OUT}/${shot.name}.png`, fullPage: FULL || !!shot.full })
    console.log(`✓ ${shot.name}${errors.length ? `  (${errors.length} page errors)` : ''}`)
  } catch (e) {
    failed++
    console.log(`✗ ${shot.name}: ${String(e).split('\n')[0]}`)
    await page.screenshot({ path: `${OUT}/${shot.name}.FAILED.png`, fullPage: true }).catch(() => {})
  }
  for (const e of errors.slice(0, 5)) console.log(`    ${e}`)
  await context.close()
}
await browser.close()
process.exit(failed ? 1 : 0)
