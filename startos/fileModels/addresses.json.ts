import { FileHelper, z } from '@start9labs/start-sdk'
import { sdk } from '../sdk'
import { addressesSubpath, buildPort } from '../utils'

/**
 * How a workstation can reach the build port, as StartOS publishes it.
 *
 * Written here (init/watchAddresses.ts), read by kilnd at
 * /data/runtime/addresses.json to fill in setup commands and its certificate.
 * kilnd re-reads the file when it changes.
 */
const address = z.object({
  /** IP address or hostname; IPv6 without brackets. */
  host: z.string(),
  /** The external port StartOS assigned, which is what a workstation dials. */
  port: z.number(),
  kind: z.enum(['ipv4', 'ipv6', 'mdns', 'domain', 'onion', 'other']),
  /** True for an address reachable from outside the LAN. */
  public: z.boolean(),
})

export type BuildAddress = z.infer<typeof address>

const shape = z.object({
  /** The server's `.local` name, or null when it has none. */
  hostname: z.string().nullable().catch(null),
  buildPort: z.number().catch(buildPort),
  addresses: z.array(address).catch([]),
})

export type BuildAddresses = z.infer<typeof shape>

export const addressesJson = FileHelper.json(
  { base: sdk.volumes.main, subpath: addressesSubpath },
  shape,
)
