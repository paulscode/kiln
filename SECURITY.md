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
  immediate and drops open connections. BuildKit listens only on a local socket.
- **Enrollment cannot be hijacked.** Codes are single-use, expire after 15 minutes, are stored only
  as hashes and are rate-limited per address. The enrollment command pins the server's public key.
  The private key is generated on the workstation and never sent anywhere.
- **Build steps are contained.** They run in their own network namespace that can reach the
  internet but, by default, not private address ranges, other StartOS services, or Kiln's dashboard
  and build port. If those rules cannot be installed, builds do not run. Build steps see only
  Kiln's own volumes, and run under CPU, memory and process limits.
- **The dashboard requires a password** (managed through StartOS actions), uses `HttpOnly`,
  `SameSite=Strict` session cookies, requires a CSRF token for every change, throttles failed
  sign-ins, and sends a strict Content-Security-Policy. Changing the password signs every session
  out.
- **Secrets stay put.** Notification secrets are write-only in the API and are only ever sent to
  the URL they were saved for. Build arguments whose names look like secrets are masked.

## Out of scope

- Anything a build step can do *inside* its own sandbox, including using its internet access.
  Enroll only workstations you trust with code execution on the server.
- Exposure you configure: publishing the build port or dashboard to the internet through StartOS,
  or choosing the "LAN" or "Host" build network.
