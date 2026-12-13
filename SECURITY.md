# Security Policy

Kiln runs other people's build code on your server by design, so the boundaries around that code
matter. Reports are welcome.

## Reporting a vulnerability

**Please do not open a public GitHub issue for security vulnerabilities.**

Report privately through one of these channels:

- **GitHub private advisory**: on the repository, go to the **Security** tab and choose
  **Report a vulnerability**. This is preferred.
- **Email**: <paul@paulscode.com>.

Please include the affected version or commit, the StartOS version and architecture, steps to
reproduce, and the impact you observed.

We aim to acknowledge a report within a few days and to keep you updated as we investigate. Please
allow reasonable time for a fix before any public disclosure. Reporters who want credit get it.

## Supported versions

Kiln is pre-1.0. Security fixes target the latest release and `main`.

## Intended security properties

A deviation from any of these is worth reporting.

- **Only enrolled workstations reach the build engine.** The build port requires a client
  certificate signed by the node's own CA, enrolled, unexpired and not revoked. Revocation is
  immediate and drops open connections, as does a certificate's expiry. BuildKit listens only on
  a local socket.
- **One workstation cannot take over another's build.** BuildKit lets any client attach to a
  running build by naming its id, and register a session under any id. Kiln reads every request
  before passing it on, and closes the connection of a client that names a build or session
  another client started. A request it cannot read is refused too.
- **Enrollment cannot be hijacked.** Codes are single-use, expire after 15 minutes, are stored only
  as hashes and are rate-limited per address. The enrollment command pins the server's public key.
  The private key is generated on the workstation and never sent anywhere.
- **Build steps are contained.** They run in their own network namespace that can reach the
  internet but, by default, not private address ranges, other StartOS services, or Kiln's dashboard
  and build port. If those rules cannot be installed, builds do not run. Each step's port on the
  build bridge is isolated from the others' as it appears (Kiln checks four times a second), and
  steps have no raw sockets (no `CAP_NET_RAW`), so one step cannot spoof traffic to another's.
  They see only Kiln's own volumes, and run under CPU, memory and process
  limits.
- **The dashboard requires a password** (managed through StartOS actions), uses `HttpOnly`,
  `SameSite=Strict` session cookies, requires a CSRF token for every change, throttles failed
  sign-ins, and sends a strict Content-Security-Policy. Changing the password signs every session
  out.
- **Secrets stay put.** Notification secrets are write-only in the API and are only ever sent to
  the URL they were saved for. Build arguments whose names look like secrets are masked in the
  dashboard. Pass real secrets with BuildKit's `--secret`, which is never recorded.
- **The build port says nothing about the server to strangers.** Its certificate names only
  `kiln`, never the server's addresses, and the health endpoints give details only to StartOS's
  own probe.

## What an enrolled workstation can do

Kiln decides *whether* a workstation may use the node; it does not divide the node between
workstations. Every enrolled workstation talks to the same BuildKit engine, with the same
rights:

- It can see every build on the node through BuildKit's own API (`docker buildx history`),
  including other workstations' build arguments **unmasked**, their sources, logs and output; it
  can delete their history and prune the cache. (It cannot act inside another's running build or
  session; see above.)
- It shares the node's build cache, including `RUN --mount=type=cache` directories, which are
  keyed by path. A build can therefore place content another workstation's build later reads.
  Build release artifacts you sign on a node that only you (or people you trust with your
  releases) use, or with the cache disabled. Revoking a workstation does not remove what it
  cached; prune the cache from the dashboard if that matters.
- It shares the node's disk and process limit. A build step can fill the disk faster than the
  disk guard (which looks every 5 seconds) can stop it, briefly affecting every service on the
  server, and one step can use up the process limit all builds share.
- A BuildKit session id works as a password for that session (secrets, SSH agent, local files).
  Kiln refuses a session stream, or a `Solve` request's own session fields, naming another
  workstation's session. But BuildKit also accepts a session id inside a build's definition
  (a local source, or options a frontend passes on), which Kiln does not read, and a frontend
  image (`# syntax=...`) talks to BuildKit directly. So a session id is protected only by being
  secret: BuildKit keeps them out of build history and provenance, but anything that passes one
  to another workstation, such as a `local-sessionid:` build option, makes it usable.
- The one-line enrollment runs a script served by the node. A node you no longer trust should
  not enroll or renew workstations; remove it from your builders instead.

Enroll a workstation only if you would trust its owner with code execution on the server and
with every other workstation's builds on it.

## Out of scope

- Anything a build step can do *inside* its own sandbox, including using its internet access, and
  anything one enrolled workstation can do to another through the shared engine (above).
- Exposure you configure: publishing the build port or dashboard to the internet through StartOS,
  or choosing the "LAN" or "Host" build network.
