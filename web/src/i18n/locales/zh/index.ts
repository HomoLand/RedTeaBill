import { zhCommon, zhCommonLists } from './common'
import { zhDashboard, zhDashboardLists } from './dashboard'
import { zhSubscriptions } from './subscriptions'
import { zhOps } from './ops'

export const zhStrings = {
  ...zhCommon,
  ...zhDashboard,
  ...zhSubscriptions,
  ...zhOps,
} as const

export const zhLists = {
  ...zhCommonLists,
  ...zhDashboardLists,
} as const
