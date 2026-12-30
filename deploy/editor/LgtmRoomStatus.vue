<script setup lang="ts">
import { computed } from 'vue'
import { liveDrawings } from '@/app/document/io/lgtm-design-file'
import { copies, downloadCopy } from '@/app/document/io/lgtm-design-room'
import { useEditorStore } from '@/app/editor/active-store'
import theme from '@/theme/collaboration/room-status'

const store = useEditorStore()
const status = computed(() => liveDrawings.get(store.state)?.status.value)
const tone = computed(() => {
  if (status.value === 'Live') return 'live'
  if (status.value === 'Joining…' || status.value === 'Reconnecting…') return 'connecting'
  return 'idle'
})
</script>

<template>
  <p v-if="status" :class="theme.slots.root" style="margin:0" role="status"
     :data-status="tone" data-test-id="collab-room-status">
    <span :class="theme.slots.dot" aria-hidden="true" />
    {{ status }}
  </p>
  <button v-if="copies.length" class="text-xs text-primary underline" @click="downloadCopy">Download copy</button>
</template>
