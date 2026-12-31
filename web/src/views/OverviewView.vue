<script setup lang="ts">
import { computed, ref } from 'vue';
import { api } from '../api';
import { original } from '../stores/draft';
import { status, devices, traffic, loadDevices } from '../stores/vpn';
import { useResources } from '../composables/useResources';
import { stamp, mib } from '../composables/ui';
import type { ServiceHistory, Timeline } from '../types';
import NavIcon from '../components/NavIcon.vue';
import { Button } from '../components/ui/button';
defineEmits<{ navigate: [view: 'devices' | 'sites' | 'stability'] }>();
const timeline = ref<Timeline>();
const period = ref<'day' | 'week'>('day');
const { metrics, refresh: loadMetrics } = useResources();
const clientsReady = ref(false);
const clients = computed(() =>
  devices.value
    .filter((d) => d.ip && d.online)
    .map((d) => ({
      ...d,
      flows: traffic.value?.available ? (traffic.value.clients?.[d.ip!]?.flows ?? 0) : undefined,
    }))
    .sort((a, b) => (b.flows ?? 0) - (a.flows ?? 0))
);
const enabled = computed(() => original.value?.groups.filter((g) => g.enabled) || []);
const series = computed(() => timeline.value?.[period.value] || []);
function rate(observed: number, failed: number) {
  return observed
    ? ((1 - failed / observed) * 100).toLocaleString('ru-RU', { maximumFractionDigits: 2 }) + '%'
    : '—';
}
const availability = computed(() =>
  rate(
    series.value.reduce((n, b) => n + b.observed, 0),
    series.value.reduce((n, b) => n + b.failed, 0)
  )
);
const cards = computed(() => [
  {
    icon: 'devices',
    title: 'В сети',
    value: clientsReady.value ? clients.value.length : '—',
    note: 'Устройства в ARP',
  },
  {
    icon: 'sites',
    title: 'Группы VPN',
    value: enabled.value.length,
    note: 'Из ' + (original.value?.groups.length ?? 0) + ' групп',
  },
  {
    icon: 'cpu',
    title: 'Процессор',
    value: metrics.value?.cpu_percent == null ? '—' : metrics.value.cpu_percent.toFixed(1) + '%',
    note: 'Загрузка роутера',
  },
  {
    icon: 'ram',
    title: 'Свободная память',
    value: mib(metrics.value?.memory_available_kib),
    note: 'Всего ' + mib(metrics.value?.memory_total_kib),
  },
]);
async function refresh() {
  // A missing telemetry source should not hide the other sections.
  const [history, resources, lan] = await Promise.allSettled([
    api<ServiceHistory>('service-history'),
    loadMetrics(),
    loadDevices(),
  ]);
  timeline.value = history.status === 'fulfilled' ? history.value.timeline : undefined;
  if (resources.status === 'rejected') metrics.value = undefined;
  clientsReady.value = lan.status === 'fulfilled';
}
defineExpose({ refresh });
</script>
<template>
  <section id="overview-view" class="grid gap-5">
    <div class="summary-grid grid gap-4">
      <article v-for="card in cards" :key="card.icon" class="surface">
        <div class="flex items-center justify-between gap-2 muted">
          {{ card.title }}
          <NavIcon :name="card.icon" />
        </div>
        <strong class="metric-value">{{ card.value }}</strong>
        <span class="tiny muted">{{ card.note }}</span>
      </article>
    </div>
    <div class="overview-grid grid gap-5">
      <article class="surface">
        <div class="flex items-center justify-between flex-wrap gap-3">
          <h2>Доступность VPN</h2>
          <div class="period">
            <button
              v-for="key in ['day', 'week'] as const"
              :key="key"
              :aria-pressed="period === key"
              @click="period = key"
            >
              {{ key === 'day' ? '24 часа' : '7 дней' }}
            </button>
          </div>
        </div>
        <strong class="metric-value">{{ availability }}</strong>
        <div class="history-chart" v-if="series.length">
          <div
            v-for="row in series"
            :key="row.at"
            :class="{ measured: row.observed, failed: row.failed }"
            :title="stamp(row.at) + ' · ' + rate(row.observed, row.failed)"
          ></div>
        </div>
        <p v-else class="muted">История замеров пока недоступна</p>
        <div class="legend tiny muted flex flex-wrap gap-4">
          <span>Доступен</span>
          <span>Были сбои</span>
          <span>Нет замеров</span>
        </div>
        <Button variant="ghost" @click="$emit('navigate', 'stability')">История связи →</Button>
      </article>
      <article class="surface">
        <h2>Проверка туннеля</h2>
        <div class="reading">
          <span>HTTPS</span>
          <b>
            {{
              status.probe_fresh && status.probe?.duration_ms != null
                ? status.probe.duration_ms + ' мс'
                : '—'
            }}
          </b>
        </div>
        <div class="reading">
          <span>Восстановлений</span>
          <b>{{ status.probe?.recoveries ?? '—' }}</b>
        </div>
        <div class="reading">
          <span>Автоконтроль</span>
          <b>{{ status.watch ? 'Активен' : 'Нет подтверждения' }}</b>
        </div>
      </article>
    </div>
    <article class="surface">
      <div class="flex items-center justify-between gap-2 flex-wrap">
        <h2>Устройства в сети</h2>
        <Button variant="ghost" @click="$emit('navigate', 'devices')">Все устройства →</Button>
      </div>
      <p v-if="!clientsReady" class="muted">Список пока недоступен</p>
      <p v-else-if="!clients.length" class="muted">Роутер пока не обнаружил устройств.</p>
      <template v-else>
        <div class="client tiny muted">
          <span>Устройство</span>
          <span>IP-адрес</span>
          <span>Соединения</span>
        </div>
        <div v-for="d in clients.slice(0, 6)" :key="d.mac" class="client">
          <strong>{{ d.name || d.mac }}</strong>
          <span class="muted">{{ d.ip }}</span>
          <div class="flex items-center gap-3">
            <meter min="0" :max="clients[0]?.flows || 1" :value="d.flows" v-if="d.flows != null" />
            {{ d.flows ?? '—' }}
          </div>
        </div>
        <small v-if="traffic?.partial" class="muted">Доступна часть соединений</small>
      </template>
    </article>
  </section>
</template>
<style scoped>
.summary-grid {
  grid-template-columns: repeat(4, minmax(0, 1fr));
}
.overview-grid {
  grid-template-columns: minmax(0, 1.8fr) minmax(310px, 1fr);
}
.surface {
  background: var(--surface);
  border: 1px solid var(--line);
  border-radius: 14px;
  min-width: 0;
  padding: clamp(16px, 1.5vw, 26px);
}
h2 {
  margin: 0;
  font-size: 18px;
}
.metric-value {
  display: block;
  font-size: clamp(24px, 2vw, 34px);
  letter-spacing: -0.04em;
  margin: 10px 0 0;
  font-weight: 650;
}
.period {
  background: var(--bg);
  border-radius: 8px;
  padding: 3px;
}
.period button {
  color: var(--muted);
  background: none;
  border: 0;
  border-radius: 6px;
  padding: 6px 12px;
  font-size: 14px;
}
.period button[aria-pressed='true'] {
  color: var(--ink);
  background: var(--surface);
  box-shadow: 0 0 0 1px var(--line);
}
.history-chart {
  display: flex;
  gap: 4px;
  margin: 12px 0;
}
.history-chart div {
  height: 52px;
  flex: 1;
  background: var(--input-border);
  border-radius: 4px;
}
.history-chart .measured,
.legend span:first-child:before {
  background: #21b88c;
}
.history-chart .failed,
.legend span:nth-child(2):before {
  background: #f56b7c;
}
.legend span:before {
  content: '';
  display: inline-block;
  width: 8px;
  height: 8px;
  background: var(--input-border);
  margin-right: 6px;
  border-radius: 50%;
}
.legend {
  margin-bottom: 8px;
}
.reading {
  display: flex;
  justify-content: space-between;
  gap: 10px;
  color: var(--muted);
  padding: 17px 0;
  border-bottom: 1px solid var(--line);
}
.reading b {
  color: var(--ink);
  font-weight: 550;
}
.client {
  display: grid;
  grid-template-columns: 2fr 1.5fr 2fr;
  gap: 10px;
  align-items: center;
  padding: 12px 0;
  overflow-wrap: anywhere;
  border-bottom: 1px solid var(--line);
}
.client:last-child,
.reading:last-child {
  border: 0;
}
meter {
  width: 75%;
  accent-color: #6366f1;
}
meter::-webkit-meter-optimum-value {
  background: #6366f1;
}
@media (max-width: 1120px) {
  .summary-grid {
    grid-template-columns: repeat(2, minmax(0, 1fr));
  }
  .overview-grid {
    grid-template-columns: 1fr;
  }
}
@media (max-width: 600px) {
  .summary-grid {
    gap: 8px;
    font-size: 14px;
  }
  .summary-grid article {
    padding: 12px;
  }
  .summary-grid svg,
  meter {
    display: none;
  }
  .client {
    font-size: 13px;
    grid-template-columns: 1fr 1fr 65px;
  }
  .client.tiny span:last-child {
    font-size: 0;
  }
  .client.tiny span:last-child:before {
    content: 'Связи';
    font-size: 13px;
  }
  .metric-value {
    font-size: 21px;
  }
}
</style>
