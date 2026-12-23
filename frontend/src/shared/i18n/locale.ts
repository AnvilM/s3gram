export type Locale = 'ru' | 'en'
export type LocalePreference = Locale | 'auto'

const STORAGE_KEY = 'locale'

/** The saved choice; without a valid one the language follows the device. */
export function readPreference(): LocalePreference {
  try {
    const saved = localStorage.getItem(STORAGE_KEY)
    return saved === 'ru' || saved === 'en' ? saved : 'auto'
  } catch {
    return 'auto'
  }
}

export function savePreference(preference: LocalePreference) {
  try {
    localStorage.setItem(STORAGE_KEY, preference)
  } catch {
    // The choice then lasts until the page is closed.
  }
}

/** The first supported language of the browser's list, English when there is none. */
export function detectLocale(languages: readonly string[]): Locale {
  for (const language of languages) {
    const base = language.toLowerCase().split('-')[0]
    if (base === 'ru' || base === 'en') return base
  }
  return 'en'
}
