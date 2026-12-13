import { i18n } from './i18n'
import { sdk } from './sdk'
import {
  buildHostId,
  buildInterfaceId,
  buildPort,
  uiHostId,
  uiInterfaceId,
  uiPort,
} from './utils'

export const setInterfaces = sdk.setupInterfaces(async ({ effects }) => {
  // The dashboard: plain HTTP from kilnd, TLS added by StartOS.
  const uiOrigin = await sdk.MultiHost.of(effects, uiHostId).bindPort(uiPort, {
    protocol: 'http',
  })
  const ui = sdk.createInterface(effects, {
    name: i18n('Dashboard'),
    id: uiInterfaceId,
    description: i18n(
      'Watch builds, look through build history, manage storage and connect workstations',
    ),
    type: 'ui',
    masked: false,
    schemeOverride: null,
    username: null,
    path: '',
    query: {},
  })
  const uiReceipt = await uiOrigin.export([ui])

  // The build port: BuildKit's gRPC under kilnd's own mutual TLS. `ssl: false`
  // makes StartOS forward the TCP stream untouched instead of routing on the
  // TLS server name: kilnd's certificate carries one fixed name that clients
  // ask for whatever address they dial, so the certificate never has to follow
  // the server's addresses.
  const buildOrigin = await sdk.MultiHost.of(effects, buildHostId).bindPort(
    buildPort,
    {
      protocol: null,
      addSsl: null,
      preferredExternalPort: buildPort,
      secure: { ssl: false },
      // gRPC and enrollment are TCP only; left unset, StartOS forwards UDP too.
      transport: 'tcp',
    },
  )
  const build = sdk.createInterface(effects, {
    name: i18n('Build Port'),
    id: buildInterfaceId,
    description: i18n(
      'Where your workstations send builds with docker buildx. Every connection must present a client certificate issued in the Kiln dashboard. Use an IP address when you set up a workstation: buildx cannot look up .local names.',
    ),
    type: 'api',
    masked: false,
    schemeOverride: { ssl: 'tcp', noSsl: 'tcp' },
    username: null,
    path: '',
    query: {},
  })
  const buildReceipt = await buildOrigin.export([build])

  return [uiReceipt, buildReceipt]
})
