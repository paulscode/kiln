import type { healthFns, T } from '@start9labs/start-sdk'
import { i18n } from './i18n'
import { sdk } from './sdk'
import {
  addressesFile,
  bounded,
  buildHostId,
  buildPort,
  cacheMount,
  dataMount,
  imageId,
  probe,
  storeFile,
  subcontainerName,
  uiPort,
  unanswered,
} from './utils'

type Result = healthFns.HealthCheckResult

/**
 * Makes this container build natively or not at all.
 *
 * StartOS registers QEMU with the kernel (binfmt_misc, "fix binary" handlers)
 * so that services can run images built for another CPU. Those handlers reach
 * into every container, so BuildKit would find it can run foreign binaries and
 * advertise this node for arm64, riscv64 and the rest, emulated. A build sent
 * here for the wrong architecture would then crawl instead of being refused,
 * which is the one thing a Kiln node exists to prevent.
 *
 * Mounting binfmt_misc from inside the container's user namespace gives that
 * namespace its own, empty handler table (Linux 6.7 and later). The kernel
 * consults it instead of the host's from then on, for every process in this
 * service and for as long as the container lives, even after the mount itself
 * is gone. Nothing outside this service is affected.
 *
 * On a kernel that refuses the mount the node still works; it just goes on
 * advertising the emulated platforms, so the failure is logged, not fatal.
 */
const nativeOnlyScript = `
b=/proc/sys/fs/binfmt_misc
if mount -t binfmt_misc binfmt_misc "$b" 2>/dev/null; then
  umount "$b" 2>/dev/null || true
  echo "native-only: this container no longer runs foreign-architecture binaries"
else
  echo "native-only: could not give this container its own binfmt_misc table; emulated platforms stay available" >&2
fi
exit 0
`

/**
 * The server's `.local` name without the suffix, e.g. `adjective-noun`: the
 * dashboard's default name for this node. Read once, so a later rename does
 * not restart the daemon; the user can rename the node in the dashboard.
 */
async function serverName(effects: T.Effects): Promise<string> {
  const host = await sdk.host.getOwn(effects, buildHostId).once()
  const mdns = host?.bindings[buildPort]?.addresses.available.find(
    (a) => a.metadata.kind === 'mdns',
  )?.hostname
  const name = mdns?.replace(/\.local$/, '').replace(/[^A-Za-z0-9.-]/g, '')
  return name || 'startos'
}

const dashboardCheck = async (): Promise<Result> => {
  const res = await probe('/healthz')
  return res?.status === 200
    ? { result: 'success', message: i18n('The dashboard is ready') }
    : { result: 'failure', message: i18n('The dashboard is not answering') }
}

/** kilnd reports on the BuildKit engine it supervises. */
const engineCheck = async (): Promise<Result> => {
  const res = await probe('/healthz/engine')
  if (!res) {
    return { result: 'failure', message: i18n('Kiln is not answering') }
  }
  const state = typeof res.body.state === 'string' ? res.body.state : ''
  const detail = typeof res.body.message === 'string' ? res.body.message : ''

  if (res.status === 200) {
    if (state !== 'paused') {
      return {
        result: 'success',
        message: i18n('The build engine is running'),
      }
    }
    // Paused by the user is a healthy, chosen state. Held by one of Kiln's
    // guards (low disk, low memory) is worth an amber light and the reason.
    return res.body.pauseReason === 'manual' || !detail
      ? { result: 'success', message: i18n('Builds are paused') }
      : {
          result: 'loading',
          message: i18n('Builds are on hold: ${detail}', { detail }),
        }
  }

  if (state === 'starting' || state === 'restarting') {
    return {
      result: 'starting',
      message: i18n('The build engine is starting'),
    }
  }
  return {
    result: 'failure',
    message: detail
      ? i18n('The build engine is not running: ${detail}', { detail })
      : i18n('The build engine is not running'),
  }
}

const buildPortCheck = async (): Promise<Result> => {
  const res = await probe('/healthz/port')
  return res?.status === 200
    ? {
        result: 'success',
        message: i18n('Accepting connections from workstations'),
      }
    : {
        result: 'failure',
        message: i18n('The build port is not accepting connections'),
      }
}

export const main = sdk.setupMain(async ({ effects }) => {
  console.info(i18n('Starting Kiln'))

  // Nothing here is read with `.const()`. A reactive read would restart kilnd
  // when its value changed, and restarting kilnd stops the build engine and
  // cancels every running build. The two things that do change while Kiln
  // runs, the dashboard password and the server's addresses, reach the daemon
  // through files it re-reads itself (store.json, runtime/addresses.json).
  const nodeName = await serverName(effects)

  const subcontainer = sdk.SubContainer.of(
    effects,
    { imageId },
    sdk.Mounts.of()
      .mountVolume({
        volumeId: 'main',
        subpath: null,
        mountpoint: dataMount,
        readonly: false,
      })
      .mountVolume({
        volumeId: 'cache',
        subpath: null,
        mountpoint: cacheMount,
        readonly: false,
      }),
    subcontainerName,
  )

  // Kiln's checks poll slower than the default 1 s once something is wrong:
  // the answer does not change that fast, and every failed poll logs a line.
  const trigger = sdk.trigger.statusTrigger(30_000, {
    starting: 2_000,
    failure: 10_000,
  })

  return sdk.Daemons.of(effects)
    .addOneshot('native-only', {
      subcontainer,
      exec: { command: ['sh', '-c', nativeOnlyScript], user: 'root' },
      requires: [],
    })
    .addDaemon('kilnd', {
      subcontainer,
      exec: {
        command: ['kilnd', 'serve'],
        // Container root: it creates cgroups, the build bridge and its
        // firewall rules, and runs BuildKit, all inside this service's own
        // user namespace.
        user: 'root',
        // On SIGTERM kilnd closes the build port, then gives BuildKit 20 s to
        // stop its build steps before killing it. Leave room for all of that.
        sigtermTimeout: 60_000,
        env: {
          KILN_DATA_DIR: dataMount,
          KILN_CACHE_DIR: cacheMount,
          KILN_UI_ADDR: `:${uiPort}`,
          // Both address families: StartOS reaches a raw TCP port in the
          // client's own family, so an IPv4-only listener is dead to IPv6.
          KILN_BUILD_ADDR: `[::]:${buildPort}`,
          KILN_STORE_FILE: storeFile,
          KILN_ADDRESSES_FILE: addressesFile,
          KILN_NODE_NAME: nodeName,
        },
      },
      ready: {
        display: i18n('Dashboard'),
        fn: bounded(dashboardCheck, unanswered),
      },
      requires: ['native-only'],
    })
    .addHealthCheck('engine', {
      ready: {
        display: i18n('Build Engine'),
        // The first start creates BuildKit's state and its network bridge
        // before the engine answers.
        gracePeriod: 90_000,
        trigger,
        fn: bounded(engineCheck, unanswered),
      },
      requires: ['kilnd'],
    })
    .addHealthCheck('build-port', {
      ready: {
        display: i18n('Build Port'),
        gracePeriod: 30_000,
        trigger,
        fn: bounded(buildPortCheck, unanswered),
      },
      requires: ['kilnd'],
    })
})
