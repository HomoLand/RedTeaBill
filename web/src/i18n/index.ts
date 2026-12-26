import { zhStrings, zhLists } from './locales/zh'
import { enStrings, enLists } from './locales/en'

export const LOCALES = {
  zh: { code: 'zh', label: '简体中文', shortLabel: '中', intlLocale: 'zh-CN' },
  en: { code: 'en', label: 'English', shortLabel: 'EN', intlLocale: 'en-US' },
} as const

export type Lang = keyof typeof LOCALES
export type Vars = Record<string, string | number>
export type I18nKey = keyof typeof zhStrings
export type I18nListKey = keyof typeof zhLists

const MESSAGES: Record<Lang, Record<string, string>> = {
  zh: zhStrings,
  en: enStrings,
}

const LISTS: Record<Lang, Record<I18nListKey, readonly string[]>> = {
  zh: zhLists,
  en: enLists,
}

export function isChineseLang(lang: Lang): boolean {
  return lang.startsWith('zh')
}

export function getIntlLocale(lang: Lang): string {
  return LOCALES[lang]?.intlLocale ?? 'en-US'
}

export function getNextLang(lang: Lang): Lang {
  const keys = Object.keys(LOCALES) as Lang[]
  const idx = keys.indexOf(lang)
  return keys[(idx + 1) % keys.length]
}

function interpolate(template: string, vars?: Vars): string {
  if (!vars) return template
  return template.replace(/\{(\w+)\}/g, (match, name: string) => {
    const val = vars[name]
    return val !== undefined ? String(val) : match
  })
}

export function translate(lang: Lang, key: I18nKey | (string & {}), vars?: Vars): string {
  const raw = MESSAGES[lang]?.[key] ?? MESSAGES.en[key] ?? key
  return interpolate(raw, vars)
}

export function translateList(lang: Lang, key: I18nListKey): readonly string[] {
  return LISTS[lang]?.[key] ?? LISTS.en[key]
}

export function createTranslator(lang: Lang) {
  const t = (key: I18nKey | (string & {}), vars?: Vars): string => translate(lang, key, vars)
  const tList = (key: I18nListKey): readonly string[] => translateList(lang, key)
  return {
    lang,
    isZh: isChineseLang(lang),
    intlLocale: getIntlLocale(lang),
    t,
    tList,
  }
}
