import { utils } from '@start9labs/start-sdk'
import { storeJson } from '../fileModels/store.json'
import { sdk } from '../sdk'
import { randomPassword } from '../utils'

// Gives the dashboard a strong random password before the daemon first starts,
// so it is never reachable without one. It runs on every init and only writes
// when there is no password: a fresh install, or a restore of a backup that
// somehow lacks one. An existing password is never replaced here.
export const seedStore = sdk.setupOnInit(async (effects) => {
  const password = await storeJson.read((s) => s.uiPassword).once()
  if (!password) {
    await storeJson.merge(effects, {
      uiPassword: utils.getDefaultString(randomPassword),
    })
  }
})
