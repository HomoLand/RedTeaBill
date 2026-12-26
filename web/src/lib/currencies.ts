import type { FluentSelectOption } from '../components/FluentUI'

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
  lang: 'zh' | 'en',
  includeRTB = true,
): FluentSelectOption<string>[] {
  const list = includeRTB
    ? SUPPORTED_CURRENCIES
    : SUPPORTED_CURRENCIES.filter((c) => c !== 'RTB')

  return list.map((code) => ({
    value: code,
    label:
      code === 'RTB'
        ? lang === 'zh'
          ? 'RTB · 红茶'
          : 'RTB · RedTea'
        : code,
  }))
}
