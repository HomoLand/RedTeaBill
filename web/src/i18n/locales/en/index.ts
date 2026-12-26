import { enCommon, enCommonLists } from './common'
import { enDashboard, enDashboardLists } from './dashboard'
import { enSubscriptions } from './subscriptions'
import { enOps } from './ops'

export const enStrings = {
  ...enCommon,
  ...enDashboard,
  ...enSubscriptions,
  ...enOps,
} as const

export const enLists = {
  ...enCommonLists,
  ...enDashboardLists,
} as const
