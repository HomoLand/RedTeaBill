import type { FluentSelectOption } from '../components/FluentUI'
import { translate, type Lang } from '../i18n'

export const SUPPORTED_CURRENCIES = [
  'CNY',
  'USD',
  'EUR',
  'HKD',
  'GBP',
  'JPY',
  'SGD',
  'AUD',
  'CAD',
  'TWD',
  'RTB',
] as const

export type SupportedCurrency = (typeof SUPPORTED_CURRENCIES)[number]

export function getCurrencyOptions(
  lang: Lang,
  includeRTB = true,
): FluentSelectOption<string>[] {
  const list = includeRTB
    ? SUPPORTED_CURRENCIES
    : SUPPORTED_CURRENCIES.filter((c) => c !== 'RTB')

  return list.map((code) => ({
    value: code,
    label: code === 'RTB' ? translate(lang, 'currency.rtbOption') : code,
  }))
}
