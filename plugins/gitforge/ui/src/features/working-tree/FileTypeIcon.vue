<script setup lang="ts">
import { File } from '@lucide/vue'
defineProps<{ path: string; className?: string }>()
</script>

<template>
  <File :size="14" class="shrink-0 text-[var(--color-fg-subtle)]" :class="className" aria-hidden="true" />
</template>
