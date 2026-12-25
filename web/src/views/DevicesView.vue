<script setup lang="ts">
import PanelBox from '../components/PanelBox.vue';
import ActionButton from '../components/ActionButton.vue';

import { useDevices } from '../composables/useDevices';
const { draft, busy, loadDevices, online, traffic, repair, bytes, all, selected, toggle } =
  useDevices();
defineExpose({ refresh: loadDevices });
</script>
<template>
  <section id="devices-view">
    <PanelBox
      title="Для каких устройств использовать VPN"
      description="Выбранные сайты будут идти через VPN только с учётом этого режима."
    >
      <label>
        Режим
        <select v-if="draft" id="device-mode" v-model="draft.policy.mode" :disabled="busy">
          <option value="all">Вся домашняя сеть</option>
          <option value="include">Только выбранные устройства</option>
          <option value="exclude">Все, кроме выбранных</option>
        </select>
      </label>
      <ActionButton id="refresh-devices" :action="loadDevices" success="Список устройств обновлён.">
        Обновить список
      </ActionButton>
      <p id="device-summary" class="tiny muted">
        {{
          draft?.policy.mode === 'all'
            ? 'VPN применяется ко всей домашней сети.'
            : 'Выбрано устройств: ' + draft?.policy.devices.length
        }}
      </p>
      <div id="devices-list" class="device-list">
        <label v-for="d in all" :key="d.mac" class="device-row">
          <input
            type="checkbox"
            :aria-label="d.name || d.ip || d.mac"
            :checked="selected(d.mac)"
            :disabled="busy || draft?.policy.mode === 'all'"
            @change="toggle(d, ($event.target as HTMLInputElement).checked)"
          />
          <span>
            <strong>{{ d.name || 'Устройство' }}</strong>
            <span class="tiny muted">
              {{ d.ip || 'IP пока не найден' }} · {{ d.mac }} ·
              {{ d.online ? 'видно в ARP' : 'известно роутеру' }}
            </span>
          </span>
        </label>
        <div v-if="!all.length" class="empty">
          Пока нет устройств в DHCP/ARP. Подключи устройство к домашней сети и обнови список.
        </div>
      </div>
      <p class="footnote">
        Выбор сохраняется по MAC-адресу. IP обновляются каждые 15 секунд. Уже открытые соединения
        могут сохранять прежний маршрут. Если устройство сменит приватный MAC, выбери его заново.
      </p>
    </PanelBox>
    <PanelBox
      title="Активные соединения"
      description="Снимок IPv4 при обновлении списка. Счётчики относятся к открытым соединениям по всем маршрутам."
    >
      <p v-if="!traffic?.available" class="muted">
        Прошивка не предоставила таблицу соединений. Доступна проверка маршрутов.
      </p>
      <p v-if="traffic?.partial" class="muted">Таблица показана частично.</p>
      <p v-if="!online.length" class="muted">Нет устройств с подтверждённым адресом.</p>
      <div v-for="d in online" :key="d.mac" class="device-row">
        <div>
          <strong>{{ d.name || d.mac }} · {{ d.ip }}</strong>
          <p v-if="d.stats" class="tiny muted">
            {{ d.stats.flows }} соединений · UDP/443 без ответа {{ d.stats.waiting }}
            <br />
            <template v-if="d.stats.accounted">
              ↑ {{ bytes(d.stats.sent) }} · ↓ {{ bytes(d.stats.received) }}
            </template>
            <template v-else>Учёт байтов недоступен</template>
          </p>
        </div>
        <ActionButton
          :disabled="
            busy ||
            (draft?.policy.mode === 'include' && !selected(d.mac)) ||
            (draft?.policy.mode === 'exclude' && !!selected(d.mac))
          "
          :action="() => repair(d)"
        >
          Восстановить связь
        </ActionButton>
      </div>
    </PanelBox>
  </section>
</template>
