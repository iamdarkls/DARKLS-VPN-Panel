<script setup lang="ts">
import { Button } from './ui/button';
import { notice, toastHistory, useAction } from '../composables/ui';
const props = withDefaults(
  defineProps<{
    action: () => Promise<unknown>;
    disabled?: boolean;
    kind?: 'secondary' | 'primary' | 'danger' | 'link-button';
    success?: string;
  }>(),
  { kind: 'secondary' }
);
const { pending, run } = useAction();
async function execute() {
  const previous = toastHistory.value[0]?.id;
  const result = await props.action();
  if (props.success && result !== false && toastHistory.value[0]?.id === previous)
    notice(props.success);
}
</script>
<template>
  <Button
    :variant="kind === 'secondary' ? 'outline' : kind === 'primary' ? 'default' : kind"
    type="button"
    :disabled="disabled || pending"
    :aria-busy="pending"
    @click="run(execute)"
  >
    <slot />
  </Button>
</template>
