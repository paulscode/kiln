import { utils } from '@start9labs/start-sdk'
import { storeJson } from '../fileModels/store.json'
import { i18n } from '../i18n'
import { sdk } from '../sdk'
import { randomPassword } from '../utils'

// Replaces the dashboard password with a new random one. kilnd re-reads
// store.json when it changes, so this needs no restart and running builds are
// not interrupted.
export const resetDashboardPassword = sdk.Action.withoutInput(
  'reset-dashboard-password',

  async ({ effects }) => ({
    name: i18n('Reset Dashboard Password'),
    description: i18n(
      'Replace the dashboard password with a new random one. Running builds and connected workstations are not affected.',
    ),
    // A warning makes StartOS ask before running a no-input action.
    warning: i18n(
      'The current dashboard password stops working as soon as you confirm.',
    ),
    allowedStatuses: 'any',
    group: null,
    visibility: 'enabled',
  }),

  async ({ effects }) => {
    const uiPassword = utils.getDefaultString(randomPassword)
    await storeJson.merge(effects, { uiPassword })

    return {
      version: '1',
      title: i18n('New Dashboard Password'),
      message: i18n(
        'Sign in to the Kiln dashboard with this password from now on. It is also available later from the Dashboard Password action.',
      ),
      result: {
        type: 'single',
        value: uiPassword,
        masked: true,
        copyable: true,
        qr: false,
        launchable: false,
      },
    }
  },
)
