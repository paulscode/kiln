/** Engine actions shared by the hero, the status pill and the command palette. */
import { api, message } from './api/client'
import type { EngineStatus } from './api/types'
import { app } from './app.svelte'
import { confirm } from './confirm.svelte'
import { plural } from './format'
import { toasts } from './toasts.svelte'

export async function resumeEngine() {
  try {
    app.engine = await api.post<EngineStatus>('/engine/resume')
    toasts.success('Builds resumed')
  } catch (e) {
    toasts.error('Could not resume', message(e))
  }
}

export async function restartEngine(): Promise<boolean> {
  const n = app.engine?.activeBuilds ?? 0
  const ok = await confirm({
    title: 'Restart the build engine?',
    message: n
      ? `This cancels the ${plural(n, 'build')} running right now. The workstations that started them will see the build fail and can simply run it again. The cache is kept.`
      : 'Nothing is building right now, so nothing is lost. The build port is unavailable for a few seconds. The cache is kept.',
    confirmLabel: n ? `Restart and cancel ${plural(n, 'build')}` : 'Restart engine',
    danger: n > 0,
  })
  if (!ok) return false
  try {
    app.engine = await api.post<EngineStatus>('/engine/restart')
    toasts.info('Restarting the build engine')
    return true
  } catch (e) {
    toasts.error('Could not restart', message(e))
    return false
  }
}
