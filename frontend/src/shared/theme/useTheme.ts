import { createGlobalState, useColorMode } from '@vueuse/core'
import { computed } from 'vue'

export type ThemePreference = 'light' | 'dark' | 'auto'

/** Keeps data-theme in step with localStorage.theme and, in "auto" mode, with the OS. */
export const useTheme = createGlobalState(() => {
  const mode = useColorMode({ attribute: 'data-theme', storageKey: 'theme' })
  const preference = computed(() => mode.store.value as ThemePreference)

  function set(next: ThemePreference) {
    mode.store.value = next
  }

  return { preference, set }
})
