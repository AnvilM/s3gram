import { createI18n } from 'vue-i18n'
import en from './en.json'
import ru from './ru.json'

export { counted, plural } from './plural'

const ruCategory = new Intl.PluralRules('ru')

export const i18n = createI18n({
  legacy: false,
  locale: localStorage.getItem('locale') === 'en' ? 'en' : 'ru',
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
