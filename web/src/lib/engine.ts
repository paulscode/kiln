import type { EngineStatus, NetworkMode } from './api/types'
import type { IconName } from './components/Icon.svelte'
import { plural } from './format'

export type EngineTone = 'firing' | 'idle' | 'frozen' | 'held' | 'busy' | 'error'

export interface EngineView {
  tone: EngineTone
  /** One or two words for the status pill. */
  label: string
  icon: IconName
  /** A full sentence for the hero and tooltips. */
  detail: string
}

/** How the engine's state is worded and coloured everywhere in the dashboard. */
export function engineView(e: EngineStatus | null): EngineView {
  if (!e) return { tone: 'busy', label: 'Connecting', icon: 'refresh', detail: 'Waiting for the server.' }
  const work = e.activeBuilds ? `${plural(e.activeBuilds, 'build')}, ${plural(e.activeSteps, 'step')} running` : ''
  switch (e.state) {
    case 'running':
      return e.activeBuilds
        ? { tone: 'firing', label: 'Firing', icon: 'flame', detail: work }
        : { tone: 'idle', label: 'Idle', icon: 'ring', detail: 'Cool and ready for builds.' }
    case 'paused':
      if (e.frozen) return { tone: 'frozen', label: 'Frozen', icon: 'snow', detail: e.activeBuilds ? `${plural(e.activeBuilds, 'running build')} frozen in place. New builds are refused.` : 'Paused. New builds are refused.' }
      if (e.pauseReason === 'disk') return { tone: 'held', label: 'Held: disk', icon: 'alert', detail: 'The disk guard is refusing new builds until space is freed.' }
      if (e.pauseReason === 'memory') return { tone: 'held', label: 'Held: memory', icon: 'alert', detail: 'Other services are using the memory. New builds are refused until it is free, then accepted again on their own.' }
      return { tone: 'held', label: 'Not accepting', icon: 'ban', detail: e.activeBuilds ? `New builds are refused. ${work[0]!.toUpperCase()}${work.slice(1)} to completion.` : 'New builds are refused.' }
    case 'starting':
      return { tone: 'busy', label: 'Starting', icon: 'refresh', detail: e.message ?? 'The build engine is starting.' }
    case 'restarting':
      return { tone: 'busy', label: 'Restarting', icon: 'refresh', detail: e.message ?? 'The build engine is restarting.' }
    case 'stopped':
      return { tone: 'error', label: 'Stopped', icon: 'stop', detail: e.message ?? 'The build engine is not running.' }
    case 'error':
      return { tone: 'error', label: 'Error', icon: 'error', detail: e.message ?? 'The build engine reported an error.' }
  }
}

export const NETWORK_LABEL: Record<NetworkMode, string> = { isolated: 'Isolated', lan: 'LAN allowed', host: 'Shared with service' }
