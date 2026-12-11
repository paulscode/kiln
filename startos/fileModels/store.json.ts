import { FileHelper, z } from '@start9labs/start-sdk'
import { sdk } from '../sdk'

// The one piece of state both sides share. StartOS owns the dashboard password
// (seeded at install, shown and reset by actions); kilnd reads this file at
// /data/store.json and re-reads it whenever it changes, so a new password takes
// effect without restarting the daemon, which would cancel running builds.
const shape = z.looseObject({
  uiPassword: z.string().optional().catch(undefined),
})

export const storeJson = FileHelper.json(
  { base: sdk.volumes.main, subpath: 'store.json' },
  shape,
)
