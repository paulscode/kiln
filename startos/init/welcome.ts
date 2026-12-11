import { dashboardPassword } from '../actions/dashboardPassword'
import { i18n } from '../i18n'
import { sdk } from '../sdk'

// After a fresh install, point the user at the one thing they need to open
// the dashboard. Important, not critical: Kiln runs fine before they look.
// Install only, so running the action clears the task for good.
export const welcome = sdk.setupOnInit(async (effects, kind) => {
  if (kind !== 'install') return

  await sdk.action.createOwnTask(effects, dashboardPassword, 'important', {
    reason: i18n('Get the password you need to sign in to the Kiln dashboard'),
  })
})
