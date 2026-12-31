<script setup lang="ts">
import { computed } from 'vue'
import { liveDrawings } from '@/app/document/io/lgtm-design-file'
import { copies, downloadCopy } from '@/app/document/io/lgtm-design-room'
import { useEditorStore } from '@/app/editor/active-store'
import theme from '@/theme/collaboration/room-status'

defineProps<{ mobile?: boolean }>()

const surface = 'min-h-8 rounded-2xl border border-white/10 bg-panel px-3 py-1.5 text-surface shadow-md'
const store = useEditorStore()
const status = computed(() => liveDrawings.get(store.state)?.status.value)
const tone = computed(() => {
  if (status.value === 'Live') return 'live'
  if (status.value === 'Joining…' || status.value === 'Reconnecting…') return 'connecting'
  return 'idle'
})
</script>

<template>
  <div v-if="status || copies.length" :class="mobile ? 'flex min-w-0 flex-col items-end gap-1.5 sm:flex-row sm:items-start' : 'contents'">
    <p v-if="status" :class="[theme.slots.root, mobile && surface]" style="margin:0" role="status"
       :data-status="tone" data-test-id="collab-room-status">
      <span :class="theme.slots.dot" aria-hidden="true" />
      {{ status }}
    </p>
    <button v-if="copies.length" class="text-xs underline" :class="mobile ? surface : 'text-primary'"
            @click="downloadCopy">Download copy</button>
  </div>
</template>
