export const DEFAULT_LANG = 'en_US'

const dict = {
  // main.ts
  'Starting Kiln': 0,
  Dashboard: 1,
  'The dashboard is ready': 2,
  'The dashboard is not answering': 3,
  'Build Engine': 4,
  'Kiln is not answering': 5,
  'The build engine is running': 6,
  'Builds are paused': 7,
  'Builds are on hold: ${detail}': 8,
  'The build engine is starting': 9,
  'The build engine is not running: ${detail}': 10,
  'The build engine is not running': 11,
  'Build Port': 12,
  'Accepting connections from workstations': 13,
  'The build port is not accepting connections': 14,

  // utils.ts
  'This check has not finished yet': 15,

  // interfaces.ts
  'Watch builds, look through build history, manage storage and connect workstations': 16,
  'Where your workstations send builds with docker buildx. Every connection must present a client certificate issued in the Kiln dashboard. Use an IP address when you set up a workstation: buildx cannot look up .local names.': 17,

  // actions/dashboardPassword.ts
  'Dashboard Password': 18,
  'Show the password for signing in to the Kiln dashboard': 19,
  'Kiln has no dashboard password yet. Run Reset Dashboard Password to create one.': 20,
  'Use this password to sign in to the Kiln dashboard. Anyone who has it can authorize a workstation to run builds on this server, so keep it in a password manager.': 21,

  // actions/resetDashboardPassword.ts
  'Reset Dashboard Password': 22,
  'Replace the dashboard password with a new random one. Running builds and connected workstations are not affected.': 23,
  'The current dashboard password stops working as soon as you confirm.': 24,
  'New Dashboard Password': 25,
  'Sign in to the Kiln dashboard with this password from now on. It is also available later from the Dashboard Password action.': 26,

  // init/welcome.ts
  'Get the password you need to sign in to the Kiln dashboard': 27,
} as const

export type LangDict = { [K in (typeof dict)[keyof typeof dict]]?: string }

export default dict
