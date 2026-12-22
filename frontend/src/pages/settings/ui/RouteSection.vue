<script setup lang="ts">
import { useI18n } from 'vue-i18n'
import { ArrowRight } from '@/shared/icons'
import { UiBadge } from '@/shared/ui/badge'
import type { MemberView } from '../model/memberView'
import type { Role } from '../model/roles'
import type { Route, RouteStatus } from '../model/routeStatus'
import NodeCard from './NodeCard.vue'

const props = defineProps<{
  route: Route
  status: RouteStatus
  /** The bot role and the chat role, left to right. */
  nodes: [{ role: Role; rows: MemberView[] }, { role: Role; rows: MemberView[] }]
  pendingKey?: string
}>()
const emit = defineEmits<{ remove: [role: Role, id: number]; add: [role: Role] }>()
const { t } = useI18n()

const anchor = (side: 'a' | 'b') => `--${props.route}-${side}`
/** The middle of the lower card. */
const top = () => `min(anchor(${anchor('a')} center), anchor(${anchor('b')} center))`
</script>

<template>
  <section class="route">
    <div class="head">
      <div class="intro">
        <h2>{{ t(`settings.route.${route}.title`) }}</h2>
        <i18n-t v-if="status.reason" :keypath="status.reason.key" tag="p" class="text" scope="global">
          <template #pool>
            <RouterLink to="/pool">{{ t('settings.poolLink') }}</RouterLink>
          </template>
          <template v-for="(value, name) in status.reason.params" :key="name" #[name]>{{ value }}</template>
        </i18n-t>
        <p v-else class="text">{{ t(`settings.route.${route}.text`) }}</p>
      </div>
      <UiBadge v-if="status.level" :tone="status.level">
        {{ t(status.level === 'error' ? 'settings.status.stopped' : 'settings.status.partial') }}
      </UiBadge>
    </div>
    <div class="lane">
      <template v-for="(node, index) in nodes" :key="node.role">
        <div v-if="index === 1" class="middle">
          <div class="arrow" :style="{ '--top': top() }">
            <ArrowRight class="icon icon-lg" aria-hidden="true" />
            <span class="t-meta">{{ t(`settings.route.${route}.arrow`) }}</span>
          </div>
        </div>
        <div class="slot" :style="{ 'anchor-name': anchor(index === 0 ? 'a' : 'b') }">
          <NodeCard
            :role="node.role"
            :rows="node.rows"
            :pending-key="pendingKey"
            @remove="(id) => emit('remove', node.role, id)"
            @add="emit('add', node.role)"
          />
        </div>
      </template>
    </div>
  </section>
</template>

<style scoped>
.route { display:flex; flex-direction:column; gap:var(--space-5); }
.head { display:flex; flex-wrap:wrap; justify-content:space-between; align-items:center; gap:var(--space-3); }
.intro { min-inline-size:0; overflow-wrap:anywhere; }
.text { color:var(--text-secondary); }
.lane { position:relative; display:grid; grid-template-columns:minmax(0,1fr) 6rem minmax(0,1fr);
  gap:var(--space-4); align-items:start; }
.slot { min-inline-size:0; }
.arrow { display:grid; justify-items:center; color:var(--text-tertiary); }
@supports (top:anchor(center)) { .arrow { position:absolute; left:50%; top:var(--top); translate:-50% -50%; } }
@media (max-width:900px) {
  .lane { grid-template-columns:minmax(0,1fr); }
  .arrow { position:static; translate:none; }
  .arrow svg { transform:rotate(90deg); }
}
</style>
