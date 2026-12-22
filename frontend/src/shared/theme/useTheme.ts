import { createGlobalState, useColorMode } from '@vueuse/core'
import { computed } from 'vue'

export type ThemePreference = 'light' | 'dark' | 'auto'

/** Keeps data-theme in step with localStorage.theme and, in "auto" mode, with the OS. */
export const useTheme = createGlobalState(() => {
  const mode = useColorMode({ attribute: 'data-theme', storageKey: 'theme' })
  const preference = computed(() => mode.store.value as ThemePreference)
  /** The theme on screen. */
  const resolved = computed(() => mode.state.value as 'light' | 'dark')

  function set(next: ThemePreference) {
    mode.store.value = next
  }

  function toggle() {
    set(resolved.value === 'dark' ? 'light' : 'dark')
  }

  return { preference, resolved, set, toggle }
})
