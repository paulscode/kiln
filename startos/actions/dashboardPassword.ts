import { storeJson } from '../fileModels/store.json'
import { i18n } from '../i18n'
import { sdk } from '../sdk'

// Shows the dashboard password. Masked and copyable: the copy button works
// without revealing the value, and this password guards the screen that issues
// build certificates, so it stays off the display by default.
export const dashboardPassword = sdk.Action.withoutInput(
  'dashboard-password',

  async ({ effects }) => ({
    name: i18n('Dashboard Password'),
    description: i18n('Show the password for signing in to the Kiln dashboard'),
    warning: null,
    allowedStatuses: 'any',
    group: null,
    visibility: 'enabled',
  }),

  async ({ effects }) => {
    const password = await storeJson.read((s) => s.uiPassword).once()
    if (!password) {
      throw new Error(
        i18n(
          'Kiln has no dashboard password yet. Run Reset Dashboard Password to create one.',
        ),
      )
    }

    return {
      version: '1',
      title: i18n('Dashboard Password'),
      message: i18n(
        'Use this password to sign in to the Kiln dashboard. Anyone who has it can authorize a workstation to run builds on this server, so keep it in a password manager.',
      ),
      result: {
        type: 'single',
        value: password,
        masked: true,
        copyable: true,
        qr: false,
        launchable: false,
      },
    }
  },
)
