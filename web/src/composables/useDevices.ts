import { computed } from 'vue';
import { draft } from '../stores/draft';
import { devices, traffic, loadDevices } from '../stores/vpn';
import { busy } from '../stores/sessionState';
import { api } from '../api';
import { notice, bytes } from './ui';
import { cleanDraft } from '../stores/draft';
import type { Device, RepairResult } from '../types';

/** Combine discovered devices with saved policy entries, including offline devices.
 * Create once per mounted view; mutable form state must not become a module singleton. */
export function useDevices() {
  const all = computed(() => {
    const list = [...devices.value];
    for (const d of draft.value?.policy.devices || [])
      if (!list.some((x) => x.mac === d.mac)) list.push(d);
    return list;
  });
  function selected(mac: string) {
    return draft.value?.policy.devices.some((d) => d.mac === mac);
  }
  function toggle(d: Device, checked: boolean) {
    if (!draft.value) return;
    draft.value.policy.devices = draft.value.policy.devices.filter((x) => x.mac !== d.mac);
    if (checked) draft.value.policy.devices.push({ mac: d.mac, name: d.name || '' });
  }
  const online = computed(() =>
    all.value
      .filter((d) => d.ip && d.online)
      .map((d) => ({ ...d, stats: traffic.value?.clients?.[d.ip!] }))
  );
  async function repair(d: Device) {
    cleanDraft();
    const cleanup = !!traffic.value?.can_delete;
    const detail = cleanup
      ? ' Для этого устройства будут удалены повторно обнаруженные записи UDP/443 без ответа к адресам VPN.'
      : ' Очистка UDP на этой прошивке недоступна.';
    if (!confirm('Проверить общие правила DNS и маршрут для ' + d.ip + '?' + detail)) return;
    const result = await api<RepairResult>('device-repair', 'POST', {
      mac: d.mac,
      ip: d.ip,
      cleanup,
    });
    notice(
      'Восстановлено адресов: ' +
        result.restored +
        (result.supported
          ? ' · Удалено записей UDP: ' + result.cleared
          : ' · Очистка UDP недоступна')
    );
    await loadDevices();
  }
  return { draft, busy, loadDevices, online, traffic, repair, bytes, all, selected, toggle };
}
