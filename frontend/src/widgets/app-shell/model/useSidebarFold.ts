import { createGlobalState } from '@vueuse/core'
import { ref } from 'vue'

/** Whether the sidebar is folded to icons. Kept in memory; between 640 and 1023 px it starts folded. */
export const useSidebarFold = createGlobalState(() =>
  ref(window.innerWidth >= 640 && window.innerWidth < 1024),
)
