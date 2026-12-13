/** The commands a workstation runs to start building on this node. */
import type { Arch, ClientBundle, Endpoint } from './api/types'

export interface EnrollOptions {
  endpoint: Endpoint
  /** `sha256//…` pin of the build port's TLS key. */
  pin: string
  code: string
  builder: string
  /** buildx node name for this server. */
  node: string
  mode: 'create' | 'append'
  /** Also add the workstation itself for its own architecture. */
  local: boolean
}

/** `host:port`, with brackets around IPv6 literals. */
export function hostPort(e: Endpoint): string {
  return `${e.host.includes(':') ? `[${e.host}]` : e.host}:${e.port}`
}

/** A name the build port accepts: letters, digits, `.`, `_`, `-`, starting with a letter or digit. */
export const safe = (s: string) =>
  s
    .replace(/[^A-Za-z0-9._-]/g, '-')
    .replace(/^[^A-Za-z0-9]+|-+$/g, '')
    .slice(0, 63) || 'kiln'

/**
 * The one-line enrollment: fetch a script from the build port and run it. `-k` is needed
 * because the workstation does not know this server's CA yet; `--pinnedpubkey` still makes
 * curl refuse any server whose key is not this one.
 */
// Values from the server go into a shell command the user pastes. They are checked against
// what the build port itself accepts, so a hostile value can never become shell syntax.
const HOST = /^[A-Za-z0-9.:-]{1,253}$/
const PIN = /^sha256\/\/[A-Za-z0-9+/]{43}=$/
const CODE = /^[A-Za-z0-9-]{4,24}$/
const PLATFORM = /^[a-z0-9]+\/[a-z0-9]+(\/[a-z0-9]+)?$/
const NAME = /^[a-z0-9.-]{1,63}$/

const REFUSED = "echo 'kiln: this page received a value it will not put in a command; reload it' >&2; false"

function sane(e: Endpoint, more: [RegExp, string][]): boolean {
  if (!HOST.test(e.host) || !Number.isInteger(e.port) || e.port < 1 || e.port > 65535) return false
  return more.every(([re, v]) => re.test(v))
}

export function enrollCommand(o: EnrollOptions): string {
  if (!sane(o.endpoint, [[PIN, o.pin], [CODE, o.code]])) return REFUSED
  const q = new URLSearchParams({ builder: safe(o.builder), node: safe(o.node), mode: o.mode })
  if (o.local) q.set('local', '1')
  q.set('host', o.endpoint.host)
  q.set('port', String(o.endpoint.port))
  return `curl -fsSk --pinnedpubkey '${o.pin}' 'https://${hostPort(o.endpoint)}/enroll/${o.code}?${q}' | sh`
}

export interface ManualOptions {
  endpoint: Endpoint
  builder: string
  node: string
  platform: string
  serverName: string
  mode: 'create' | 'append'
}

/** The `docker buildx create` line for certificates already on disk under ~/.kiln/<node>/. */
export function buildxCreate(o: ManualOptions): string {
  if (!sane(o.endpoint, [[PLATFORM, o.platform], [NAME, o.serverName]])) return REFUSED
  const dir = `$HOME/.kiln/${safe(o.node)}`
  return [
    `docker buildx create --name ${safe(o.builder)}${o.mode === 'append' ? ' --append' : ''} --driver remote \\`,
    `  --node ${safe(o.node)} --platform ${o.platform} \\`,
    `  --driver-opt cacert=${dir}/ca.pem,cert=${dir}/cert.pem,key=${dir}/key.pem,servername=${o.serverName} \\`,
    `  tcp://${hostPort(o.endpoint)}`,
  ].join('\n')
}

/** A script that writes a certificate bundle to disk and registers the builder. */
export function bundleScript(b: ClientBundle, o: ManualOptions): string {
  const dir = `$HOME/.kiln/${safe(o.node)}`
  const file = (name: string, pem: string) => `cat > "$d/${name}" <<'KILN_EOF'\n${pem.trim()}\nKILN_EOF`
  return [
    '#!/bin/sh',
    `# Kiln: certificate for "${b.client.name}" and buildx setup. Contains a private key: keep it to yourself.`,
    'set -eu',
    'umask 077',
    `d="${dir}"`,
    'mkdir -p "$d"',
    file('ca.pem', b.caPem),
    file('cert.pem', b.certPem),
    file('key.pem', b.keyPem),
    buildxCreate(o),
    `docker buildx inspect ${safe(o.builder)} --bootstrap`,
    '',
  ].join('\n')
}

/** StartOS's name for an architecture → the docker platform's. */
export const startosArch = (a: Arch) => a

export function useCommands(builder: string, platform: string, arch: Arch) {
  const b = safe(builder)
  return {
    check: `docker buildx inspect ${b} --bootstrap`,
    build: `docker buildx build --builder ${b} --platform ${platform} -t my-image .`,
    startos: `BUILDX_BUILDER=${b} start-cli s9pk pack --arch=${startosArch(arch)}`,
    use: `docker buildx use ${b}`,
  }
}
