import { sdk } from '../sdk'
import { dashboardPassword } from './dashboardPassword'
import { resetDashboardPassword } from './resetDashboardPassword'

export const actions = sdk.Actions.of()
  .addAction(dashboardPassword)
  .addAction(resetDashboardPassword)
