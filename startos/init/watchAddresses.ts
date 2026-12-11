import { utils } from '@start9labs/start-sdk'
import {
  addressesJson,
  BuildAddress,
  BuildAddresses,
} from '../fileModels/addresses.json'
import { sdk } from '../sdk'
import { buildHostId, buildPort } from '../utils'

const kindOrder: BuildAddress['kind'][] = [
  'ipv4',
  'mdns',
  'ipv6',
  'domain',
  'onion',
  'other',
]

/** The gateway id of the internal bridge the server's containers share. */
const bridgeGateway = 'lxcbr0'

/** LAN addresses first, IPv4 before names before IPv6: the order a user should try them. */
const rank = (a: BuildAddress) =>
  (a.public ? kindOrder.length : 0) + kindOrder.indexOf(a.kind)

/**
 * Keeps /data/runtime/addresses.json describing how a workstation can reach
 * the build port right now.
 *
 * It lives in init, not in main, on purpose: `.const()` here re-runs this
 * handler alone when the server's addresses change (a new IP, a domain added,
 * an address switched off). The same read in `setupMain` would restart kilnd,
 * and that cancels every running build.
 *
 * The addresses come off the binding itself, never off the exported
 * interface, and only the ones the user has left enabled are listed.
 */
export const watchAddresses = sdk.setupOnInit(async (effects) => {
  const next = await sdk.host
    .getOwn(effects, buildHostId, (host): BuildAddresses => {
      const binding = host?.bindings[buildPort]
      if (!host || !binding) {
        return { hostname: null, buildPort, addresses: [] }
      }

      // What a client off this server can dial: no loopback, no IPv6
      // link-local, no container bridge.
      const reachable = utils.filledAddress(host, {
        hostId: buildHostId,
        internalPort: buildPort,
        username: null,
        scheme: null,
        sslScheme: null,
        suffix: '',
      }).nonLocal.hostnames

      const addresses = reachable
        .flatMap((h): BuildAddress[] => {
          if (h.port === null) return []
          // `nonLocal` drops the bridge's IP addresses but not the name that
          // lives only there (`startos.internal`), which other services on
          // this server use and no workstation can resolve.
          if (
            'gateways' in h.metadata &&
            h.metadata.gateways.length > 0 &&
            h.metadata.gateways.every((g) => g === bridgeGateway)
          ) {
            return []
          }
          const kind: BuildAddress['kind'] =
            h.metadata.kind === 'ipv4' ||
            h.metadata.kind === 'ipv6' ||
            h.metadata.kind === 'mdns'
              ? h.metadata.kind
              : h.metadata.kind === 'private-domain' ||
                  h.metadata.kind === 'public-domain'
                ? 'domain'
                : h.hostname.endsWith('.onion')
                  ? 'onion'
                  : 'other'
          return [{ host: h.hostname, port: h.port, kind, public: h.public }]
        })
        .sort(
          (a, b) =>
            rank(a) - rank(b) ||
            a.host.localeCompare(b.host) ||
            a.port - b.port,
        )

      return {
        // The server's name even when the user has switched the .local address
        // off: it is the default display name, not an address to dial.
        hostname:
          binding.addresses.available.find((a) => a.metadata.kind === 'mdns')
            ?.hostname ?? null,
        buildPort: binding.net.assignedPort ?? buildPort,
        addresses,
      }
    })
    .const()

  await addressesJson.write(effects, next)
})
