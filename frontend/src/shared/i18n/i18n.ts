import { createI18n } from 'vue-i18n'
import en from './en.json'
import { detectLocale, readPreference } from './locale'
import ru from './ru.json'

const saved = readPreference()
const ruCategory = new Intl.PluralRules('ru')

export const i18n = createI18n({
  legacy: false,
  locale: saved === 'auto' ? detectLocale(navigator.languages) : saved,
  messages: { ru, en },
  // Russian messages hold three forms: one | few | many.
  pluralRules: {
    ru: (count: number) => {
      const category = ruCategory.select(count)
      if (category === 'one') return 0
      return category === 'few' ? 1 : 2
    },
  },
})
