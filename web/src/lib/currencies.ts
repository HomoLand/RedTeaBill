import type { FluentSelectOption } from '../components/FluentUI'
import { getIntlLocale, translate, type Lang } from '../i18n'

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
  'KRW',
  'VND',
  'MYR',
  'THB',
  'IDR',
  'PHP',
  'NZD',
  'MOP',
  'CHF',
  'INR',
  'RUB',
  'TRY',
  'BRL',
  'MXN',
  'PLN',
  'SEK',
  'NOK',
  'DKK',
  'AED',
  'SAR',
  'ZAR',
  'ARS',
  'NGN',
  'UAH',
  'RTB',
] as const

export type SupportedCurrency = (typeof SUPPORTED_CURRENCIES)[number]

function getCurrencyDisplayName(code: string, lang: Lang): string | undefined {
  if (!code || code === 'RTB') return undefined
  try {
    const names = new Intl.DisplayNames([getIntlLocale(lang)], { type: 'currency' })
    const name = names.of(code)
    return name && name !== code ? name : undefined
  } catch {
    return undefined
  }
}

export function getCurrencyOptions(
  lang: Lang,
  includeRTB = true,
  extraCode?: string,
): FluentSelectOption<string>[] {
  const baseList: string[] = includeRTB
    ? [...SUPPORTED_CURRENCIES]
    : SUPPORTED_CURRENCIES.filter((c) => c !== 'RTB')

  const extra = String(extraCode || '').trim().toUpperCase()
  if (extra && !baseList.includes(extra)) {
    baseList.push(extra)
  }

  return baseList.map((code) => ({
    value: code,
    label: code === 'RTB' ? translate(lang, 'currency.rtbOption') : code,
    description: getCurrencyDisplayName(code, lang),
  }))
}
