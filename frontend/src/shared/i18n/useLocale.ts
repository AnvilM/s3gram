import { createGlobalState, usePreferredLanguages } from '@vueuse/core'
import { ref, watchEffect } from 'vue'
import { i18n } from './i18n'
import { detectLocale, type LocalePreference, readPreference, savePreference } from './locale'

/** Keeps the language on screen in step with the choice and, in "auto" mode, with the browser. */
export const useLocale = createGlobalState(() => {
  const preference = ref(readPreference())
  const languages = usePreferredLanguages()

  watchEffect(() => {
    i18n.global.locale.value =
      preference.value === 'auto' ? detectLocale(languages.value) : preference.value
  })

  function set(next: LocalePreference) {
    preference.value = next
    savePreference(next)
  }

  return { preference, set }
})
