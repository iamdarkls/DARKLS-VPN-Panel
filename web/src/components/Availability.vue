<script setup lang="ts">
import { computed, ref } from 'vue';
import type { Timeline, AvailabilityBucket } from '../types';
import { stamp, duration } from '../composables/ui';
import PanelBox from './PanelBox.vue';
const props = defineProps<{ timeline: Timeline }>();
const span = ref<'day' | 'week'>('day');
const selected = ref<number>();
const series = computed(() => props.timeline[span.value]);
const current = computed(
  () => series.value.find((row) => row.at === selected.value) ?? series.value.at(-1)
);
const events = computed(() =>
  (props.timeline.incidents || [])
    .filter((e) => !e.end || e.end > (series.value[0]?.at || 0))
    .slice()
    .reverse()
);
function describe(row: AvailabilityBucket) {
  const time = stamp(row.at);
  if (!row.observed) return time + ' · нет замеров';
  const percent = (100 * (row.observed - row.failed)) / row.observed;
  return (
    time +
    ' · ' +
    percent.toFixed(2) +
    '% · наблюдение ' +
    duration(row.observed) +
    ' · сбой ' +
    duration(row.failed)
  );
}
</script>
<template>
  <PanelBox title="Доступность туннеля" class="wide">
    <div class="uptime-range">
      <button
        v-for="range in ['day', 'week'] as const"
        :key="range"
        type="button"
        :aria-pressed="span === range"
        :class="{ primary: span === range }"
        @click="
          span = range;
          selected = undefined;
        "
      >
        {{ range === 'day' ? '24 часа' : '7 дней' }}
      </button>
    </div>
    <div class="uptime-bars">
      <button
        v-for="row in series"
        :key="row.at"
        type="button"
        :class="{ measured: row.observed, failed: row.failed }"
        :aria-label="describe(row)"
        :aria-pressed="current?.at === row.at"
        @focus="selected = row.at"
        @mouseenter="selected = row.at"
        @click="selected = row.at"
      ></button>
    </div>
    <p v-if="current">{{ describe(current) }}</p>
    <p class="tiny muted">
      Период столбца {{ span === 'day' ? '1 час' : '6 часов' }}. Красный отмечает сбой, серый —
      отсутствие замеров. История хранится в RAM до перезагрузки роутера.
    </p>
    <details>
      <summary>Сбои за период · {{ events.length }}</summary>
      <p v-for="e in events" :key="e.start">
        <strong>
          {{ stamp(e.start) }} · {{ e.end ? duration(e.end - e.start) : 'продолжается' }}
        </strong>
        <br />
        {{ e.cause }} · {{ e.action ? e.action + ' · ' : '' }}{{ e.result }}
        <span v-if="e.end">· {{ stamp(e.end) }}</span>
      </p>
    </details>
  </PanelBox>
</template>
<style scoped>
.uptime-range,
.uptime-bars {
  display: flex;
  gap: 6px;
  margin-block: 12px;
}
.uptime-bars {
  gap: clamp(2px, 0.3vw, 5px);
}
.uptime-bars button {
  min-width: 0;
  flex: 1;
  height: 52px;
  padding: 0;
  border: 0;
  border-radius: 4px;
  background: var(--line);
}
.uptime-bars .measured {
  background: var(--green);
}
.uptime-bars .failed {
  background: var(--red);
}
.uptime-bars button[aria-pressed='true'] {
  outline: 2px solid currentColor;
  outline-offset: 2px;
}
</style>
