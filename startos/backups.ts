import { sdk } from './sdk'

// Volume `main` only: settings, the certificate authority, the list of
// workstations and build history. The `cache` volume is BuildKit's state: it
// can run to hundreds of gigabytes and every byte of it can be rebuilt, so it
// must never be added here. A restored Kiln starts with an empty cache and
// every workstation still trusted.
export const { createBackup, restoreInit } = sdk.setupBackups(
  async ({ effects }) => sdk.Backups.ofVolumes('main'),
)
