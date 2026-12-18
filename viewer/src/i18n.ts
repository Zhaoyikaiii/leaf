import {english, singular, type Message} from './locales/en.ts'

export type Language = 'zh-CN' | 'en'
export type LanguagePreference = Language | 'system'
const storageKey = 'wuwei.language'
let desktopLocale: string | undefined
let saveDesktopPreference: ((preference: LanguagePreference) => Promise<void>) | undefined

export function parseLanguage(value: string | null): LanguagePreference {
  return value === 'zh-CN' || value === 'en' ? value : 'system'
}

export function resolveLanguage(preference: LanguagePreference, system: string): Language {
  if (preference !== 'system') return preference
  return !system || /^zh(?:[-_]|$)/i.test(system) ? 'zh-CN' : 'en'
}

function readPreference() {
  try { return parseLanguage(localStorage.getItem(storageKey)) } catch { return 'system' }
}

function snapshot(preference: LanguagePreference) {
  const system = desktopLocale ?? (typeof window === 'undefined' ? '' : window.navigator.language)
  return {preference, locale: resolveLanguage(preference, system)}
}

let current = snapshot(readPreference())
export const languageSnapshot = () => current
export const getLocale = () => current.locale
const listeners = new Set<() => void>()

function update(preference: LanguagePreference) {
  const next = snapshot(preference)
  if (next.preference === current.preference && next.locale === current.locale) return
  current = next
  for (const notify of listeners) notify()
}

// MyGo owns the desktop preference and resolves the OS language for native menus.
export function connectDesktopLanguage(
  locale: string, preference: string, save: (preference: LanguagePreference) => Promise<void>,
) {
  desktopLocale = locale
  saveDesktopPreference = save
  update(parseLanguage(preference))
}

export function desktopLanguageChanged(locale: string) {
  desktopLocale = locale
  update(current.preference)
}

export function setLanguage(preference: LanguagePreference) {
  if (saveDesktopPreference) {
    void saveDesktopPreference(preference).catch((error) => console.error('Could not save language', error))
  } else {
    try { localStorage.setItem(storageKey, preference) } catch { /* Keep the choice for this window. */ }
  }
  update(preference)
}

function systemChanged() { update(current.preference) }
function storageChanged(e: StorageEvent) {
  if (e.key === storageKey || e.key === null) update(parseLanguage(e.newValue))
}

export function subscribeLanguage(notify: () => void) {
  if (!listeners.size && !saveDesktopPreference) {
    window.addEventListener('languagechange', systemChanged)
    window.addEventListener('storage', storageChanged)
  }
  listeners.add(notify)
  return () => {
    listeners.delete(notify)
    if (!listeners.size && !saveDesktopPreference) {
      window.removeEventListener('languagechange', systemChanged)
      window.removeEventListener('storage', storageChanged)
    }
  }
}

type Value = string | number | null | undefined
export function tr(key: Message, ...args: Value[]): string {
  let text: string = key
  if (current.locale === 'en') {
    const one = singular[key]
    text = one && Number(args[one[0]]) === 1 ? one[1] : english[key]
  }
  return args.length ? text.replace(/\{(\d+)\}/g, (_, index) => String(args[Number(index)] ?? '')) : text
}
export type {Message} from './locales/en.ts'
