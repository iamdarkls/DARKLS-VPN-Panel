<script setup lang="ts">
import { vSearchGuard } from './directives/searchGuard';
import { applyPhaseLabel, applyStepLabel, applyStateLabel } from './labels';
import { hasUnsavedForms } from './stores/forms';
import { computed, nextTick, onMounted, onUnmounted, reactive, ref, watch } from 'vue';
import { api } from './api';
import { auth, login, logoutLocal, initialize } from './stores/session';
import {
  apply,
  applyProgress,
  cancelApply,
  dirty,
  discard,
  dismissApplyProgress,
  prepareApply,
  preview,
} from './stores/draft';
import { busy } from './stores/sessionState';
import {
  exclusiveOperation,
  operation,
  refreshOperation,
  status,
  refreshStatus,
  setPower,
} from './stores/vpn';
import { Button } from './components/ui/button';
import OverviewView from './views/OverviewView.vue';
import ThemePicker from './components/ThemePicker.vue';
import {
  useAction,
  perform,
  errorMessage,
  stamp,
  usePolling,
  mobileQuery,
  toasts,
} from './composables/ui';
import { views, menus, tabs } from './navigation';
import type { View } from './navigation';
import PanelBox from './components/PanelBox.vue';
import Facts from './components/Facts.vue';
import Modal from './components/Modal.vue';
import Tabs from './components/Tabs.vue';
import Notifications from './components/Notifications.vue';
import SitesView from './views/SitesView.vue';
import DevicesView from './views/DevicesView.vue';
import ServersView from './views/ServersView.vue';
import DiagnosticsView from './views/DiagnosticsView.vue';
import StabilityView from './views/StabilityView.vue';
import TuningView from './views/TuningView.vue';
import UpdatesView from './views/UpdatesView.vue';
import BackupsView from './views/BackupsView.vue';
import ResourcesView from './views/ResourcesView.vue';
import PasswordView from './views/PasswordView.vue';
import NavIcon from './components/NavIcon.vue';
import LogsDialog from './components/LogsDialog.vue';
const mobile = ref(mobileQuery.matches);
const drawer = ref<HTMLDialogElement>();
const searching = ref(false);
const queryField = ref<HTMLInputElement>();
const expandedChecks = ref(false);
function resizeMenu() {
  drawer.value?.close?.();
  mobile.value = mobileQuery.matches;
  closeSearch();
}
function closeSearch() {
  searching.value = false;
  menuSearch.value = '';
}
async function openSearch() {
  if (mobile.value && !drawer.value?.open) drawer.value?.showModal();
  searching.value = true;
  await nextTick();
  queryField.value?.focus();
}
function shortcut(e: KeyboardEvent) {
  if (!auth.loggedIn || e.altKey || !(e.metaKey || e.ctrlKey) || e.key.toLowerCase() !== 'k')
    return;
  const modal = document.querySelector('dialog[open]');
  if (modal && modal !== drawer.value) return;
  e.preventDefault();
  void openSearch();
}
const logsOpen = ref(false),
  collapsed = ref(false),
  menuSearch = ref('');
try {
  collapsed.value = localStorage.getItem('darkls-sidebar-collapsed') === '1';
} catch {}
watch(collapsed, (value) => {
  try {
    localStorage.setItem('darkls-sidebar-collapsed', value ? '1' : '0');
  } catch {}
});
watch(
  () => auth.loggedIn,
  (value) => {
    if (!value) {
      logsOpen.value = false;
      closeSearch();
      expandedChecks.value = false;
      view.value = 'overview';
    }
  }
);
const filteredMenus = computed(() => {
  const query = menuSearch.value.trim().toLowerCase();
  return menus
    .map(([name, items]): [string, View[]] => [
      name,
      items.filter((id) => views[id].title.toLowerCase().includes(query)),
    ])
    .filter(([, items]) => items.length);
});
function navigate(id: View) {
  closeSearch();
  if (mobile.value) drawer.value?.close();
  window.scrollTo(0, 0);
  if (id === 'logs') logsOpen.value = true;
  else view.value = id;
}
const view = ref<View>('overview'),
  selected = reactive<Record<string, string>>({
    servers: 'main',
    stability: 'history',
    updates: 'panel',
    backups: 'history',
  }),
  user = ref('admin'),
  password = ref(''),
  loginPending = ref(false),
  navigationBusy = ref(false),
  savebar = ref<HTMLElement>();
const { pending, run } = useAction();
type Screen = { refresh: (tab?: string) => Promise<unknown> };
const screens: Partial<Record<View, Screen | null>> = {};
let refreshAgain = false,
  resize: ResizeObserver | undefined,
  stopResizeWatch: (() => void) | undefined;
function screenRef(name: View, element: unknown) {
  screens[name] = element as Screen | null;
}
async function refresh() {
  if (!auth.loggedIn) return;
  if (navigationBusy.value) {
    refreshAgain = true;
    return;
  }
  navigationBusy.value = true;
  try {
    const destination = view.value,
      tab = selected[destination];
    await screens[destination]?.refresh(destination === 'logs' ? 'logs' : tab);
  } catch (e) {
    await perform(async () => {
      throw e;
    });
  } finally {
    navigationBusy.value = false;
    if (refreshAgain) {
      refreshAgain = false;
      if (auth.loggedIn) await refresh();
    }
  }
}
watch([view, () => selected[view.value]], () => {
  // Hide overlays from the previous screen without acknowledging alerts or erasing history.
  if (mobile.value) toasts.value = [];
  void refresh();
});
async function submitLogin() {
  if (loginPending.value) return;
  loginPending.value = true;
  try {
    await login(user.value, password.value);
    password.value = '';
    await nextTick();
    await refresh();
  } catch (e) {
    auth.error = errorMessage(e);
  } finally {
    password.value = '';
    loginPending.value = false;
  }
}
async function logout() {
  if ((dirty.value || hasUnsavedForms.value) && !confirm('Выйти без сохранения?')) return;
  try {
    await api('logout', 'POST', {});
  } finally {
    logoutLocal();
    password.value = '';
  }
}
const checks = computed(() => {
  const s = status.value;
  return [
    ['xray', 'Xray'],
    ['dns', 'DNS'],
    ['nat', 'TCP'],
    ['udp', 'UDP'],
    ['input', 'INPUT'],
    ['watch', 'Автоконтроль'],
  ]
    .map(([key, label]) => ({ label, ok: !!s[key as keyof typeof s] }))
    .concat(s.monitor ? [{ label: 'Цикл контроля', ok: s.monitor.fresh }] : [], [
      { label: 'HTTPS', ok: !!s.probe_fresh && !!s.probe?.ok },
    ]);
});
const description = computed(() =>
  status.value.active
    ? 'Последняя успешная HTTPS-проверка: ' + stamp(status.value.probe?.last_success)
    : status.value.disabled
      ? 'Сайты открываются через обычное подключение.'
      : status.value.recovery_confirmation?.error ||
        status.value.probe?.error ||
        'Ожидаем свежую HTTPS-проверку автоконтроля.'
);
function beforeUnload(event: BeforeUnloadEvent) {
  if (dirty.value || hasUnsavedForms.value) {
    event.preventDefault();
    event.returnValue = '';
  }
}
function visible() {
  if (!document.hidden && auth.loggedIn) {
    void perform(refreshStatus);
    void refreshOperation();
    void refresh();
  }
}
usePolling(async () => {
  if (auth.loggedIn && !busy.value) {
    await refreshStatus();
    if (['overview', 'devices', 'metrics', 'logs'].includes(view.value)) await refresh();
  }
}, 30000);
usePolling(refreshOperation, 5000);
onMounted(async () => {
  mobileQuery.addEventListener('change', resizeMenu);
  window.addEventListener('keydown', shortcut);
  window.addEventListener('beforeunload', beforeUnload);
  document.addEventListener('visibilitychange', visible);
  await initialize();
  await nextTick();
  if (auth.loggedIn) await refresh();
  resize = new ResizeObserver(() => {
    document.documentElement.style.setProperty(
      '--savebar-space',
      (savebar.value?.offsetHeight || 0) + 'px'
    );
  });
  stopResizeWatch = watch(
    savebar,
    (element) => {
      resize?.disconnect();
      if (element) resize?.observe(element);
    },
    { immediate: true }
  );
});
onUnmounted(() => {
  mobileQuery.removeEventListener('change', resizeMenu);
  window.removeEventListener('keydown', shortcut);
  window.removeEventListener('beforeunload', beforeUnload);
  document.removeEventListener('visibilitychange', visible);
  stopResizeWatch?.();
  resize?.disconnect();
});
</script>
<template>
  <section v-if="!auth.loggedIn" id="login" class="login">
    <form id="login-form" class="login-card" @submit.prevent="submitLogin">
      <ThemePicker />
      <div class="wordmark">
        <NavIcon name="mark" />
        DARKLS
        <span>VPN</span>
      </div>
      <h1>Вход в панель</h1>
      <p class="muted">Панель DARKLS VPN для ASUS</p>
      <label>
        Логин
        <input v-model="user" name="user" autocomplete="username" required />
      </label>
      <label>
        Пароль
        <input
          v-model="password"
          name="password"
          type="password"
          autocomplete="current-password"
          required
        />
      </label>
      <button class="primary" type="submit" :disabled="loginPending || !auth.ready">
        Войти в панель
        <span>→</span>
      </button>
      <p id="login-error" class="error" role="alert">{{ auth.error }}</p>
      <p class="tiny muted">Адрес панели: 192.168.50.1:8088</p>
    </form>
  </section>
  <div
    v-else
    id="app"
    :key="auth.epoch"
    class="app"
    :class="{ 'sidebar-collapsed': collapsed && !mobile && !searching }"
  >
    <component
      :is="mobile ? 'dialog' : 'aside'"
      ref="drawer"
      class="rail"
      :class="{ compact: collapsed && !mobile && !searching }"
      aria-label="Меню панели"
      @close="closeSearch"
      @click.self="
        mobile &&
        $event.clientX > ($event.target as HTMLElement).getBoundingClientRect().right &&
        drawer?.close()
      "
    >
      <div class="sidebar-brand">
        <button
          v-if="!mobile"
          class="icon-button collapse-menu"
          :aria-expanded="!collapsed"
          aria-label="Свернуть или развернуть меню"
          @click="
            closeSearch();
            collapsed = !collapsed;
          "
        >
          <NavIcon name="menu" />
        </button>
        <button
          v-else
          class="icon-button collapse-menu"
          aria-label="Закрыть меню"
          @click="drawer?.close()"
        >
          <NavIcon name="close" />
        </button>
        <a class="wordmark" href="/">
          <NavIcon name="mark" />
          DARKLS
          <span>VPN</span>
        </a>
      </div>
      <div class="router-label">ASUS TUF-BE6500</div>
      <button
        v-show="!searching"
        class="search-launch"
        aria-label="Найти раздел"
        title="Поиск (Ctrl+K)"
        @click="openSearch"
      >
        <NavIcon name="search" />
        <span>Поиск</span>
        <kbd v-if="!mobile">Ctrl K</kbd>
      </button>
      <form
        v-show="searching"
        @keydown.esc.prevent.stop="closeSearch"
        role="search"
        name="panel-section-search"
        autocomplete="off"
        @submit.prevent
      >
        <input
          ref="queryField"
          v-model="menuSearch"
          type="search"
          v-search-guard
          name="section-query"
          autocomplete="off"
          autocapitalize="none"
          spellcheck="false"
          data-1p-ignore
          data-lpignore="true"
          class="menu-search"
          placeholder="Найти раздел…"
          aria-label="Поиск раздела"
        />
        <button type="button" class="icon-button" aria-label="Закрыть поиск" @click="closeSearch">
          <NavIcon name="close" />
        </button>
      </form>
      <nav aria-label="Разделы панели">
        <div v-for="[group, items] in filteredMenus" :key="group" class="nav-group">
          <p class="nav-heading">{{ group }}</p>
          <button
            v-for="id in items"
            :key="id"
            class="nav"
            :class="{ active: view === id }"
            :data-view="id"
            :aria-current="view === id ? 'page' : undefined"
            @click="navigate(id)"
            :aria-label="views[id].title"
            :title="views[id].title"
          >
            <NavIcon :name="id" />
            <span class="nav-label">{{ views[id].title }}</span>
          </button>
        </div>
        <p v-if="!filteredMenus.length" class="muted">Раздел не найден</p>
      </nav>
      <div class="aside-bottom">
        <button
          class="profile"
          title="Настройки профиля"
          aria-label="Настройки профиля"
          @click="navigate('settings')"
        >
          <span class="avatar">{{ (auth.user || 'A').slice(0, 1).toUpperCase() }}</span>
          <span class="identity">
            {{ auth.user || 'Администратор' }}
            <small id="version">Панель · v{{ auth.version }}</small>
          </span>
        </button>
        <button
          id="logout"
          class="icon-button"
          aria-label="Выйти"
          title="Выйти"
          @click="run(logout)"
        >
          <NavIcon name="logout" />
        </button>
      </div>
    </component>
    <main :aria-busy="navigationBusy">
      <header>
        <button
          v-if="mobile"
          id="open-menu"
          class="icon-button"
          aria-label="Открыть меню"
          @click="drawer?.showModal()"
        >
          <NavIcon name="drawer" />
        </button>
        <div class="page-heading">
          <h1 id="page-title">{{ views[view].title }}</h1>
          <p id="page-subtitle" class="muted">{{ views[view].subtitle }}</p>
        </div>
        <div class="header-actions">
          <Button id="open-logs" title="Журналы" aria-label="Журналы" @click="logsOpen = true">
            <NavIcon name="logs" />
            <span>Журналы</span>
          </Button>
          <Button title="Ресурсы" aria-label="Ресурсы" @click="navigate('metrics')">
            <NavIcon name="metrics" />
            <span>Ресурсы</span>
          </Button>
          <Notifications />
          <ThemePicker />
        </div>
      </header>
      <PanelBox
        v-show="status.recovery_pending"
        id="recovery-warning"
        title="Нужно завершить восстановление"
        role="status"
        :class="{ hidden: !status.recovery_pending }"
      >
        <p>
          Изменение настроек временно заблокировано. Открой Контроль связи → Восстановление. При
          недоступном прежнем сервере можно завершить откат с выключенным VPN; для отката обновления
          ядра может потребоваться флешка с резервной копией. Диагностика и журналы доступны.
        </p>
      </PanelBox>
      <section class="health" :class="{ connected: status.active, paused: status.disabled }">
        <span id="vpn-light" class="shield">
          <NavIcon
            :name="status.active ? 'stability' : status.disabled ? 'power' : 'diagnostics'"
          />
        </span>
        <div class="health-copy">
          <strong id="vpn-title">
            <span id="connection">
              {{
                status.active
                  ? '● VPN работает'
                  : status.disabled
                    ? '○ VPN выключен'
                    : status.routes
                      ? 'Проверяем соединение'
                      : 'Восстанавливаем маршруты'
              }}
            </span>
          </strong>
          <p id="vpn-desc" class="muted">{{ description }}</p>
        </div>
        <button
          class="details-button"
          aria-controls="checks"
          :aria-expanded="expandedChecks"
          @click="expandedChecks = !expandedChecks"
        >
          Проверки
          <NavIcon name="expand" />
        </button>
        <button
          id="power"
          class="secondary"
          :disabled="busy || exclusiveOperation"
          @click="run(setPower)"
        >
          <NavIcon name="power" />
          {{ status.disabled ? 'Включить VPN' : 'Выключить VPN' }}
        </button>
        <div v-show="expandedChecks" id="checks" class="checks">
          <span
            v-for="check in checks"
            :key="check.label"
            class="check"
            :class="{ bad: !check.ok }"
          >
            <NavIcon :name="check.ok ? 'tick' : 'circle'" />
            {{ check.label }}
          </span>
        </div>
      </section>
      <p v-if="operation" id="active-operation" class="muted" role="status">
        <template v-if="operation.label">
          Выполняется: {{ operation.label }} · {{ operation.elapsed_seconds }} с.
        </template>
        <template v-if="operation.waiting">Ожидает: {{ operation.waiting }}.</template>
        <template v-else-if="operation.interruptible">Ручные действия доступны.</template>
      </p>
      <div id="notice" class="notice hidden" role="status"></div>
      <Tabs
        v-if="tabs[view]"
        :group="view"
        :items="tabs[view]!"
        :model-value="selected[view]!"
        @update:model-value="selected[view] = $event"
      />
      <OverviewView
        v-show="view === 'overview'"
        class="view-motion"
        :ref="(el) => screenRef('overview', el)"
        @navigate="navigate"
      />
      <SitesView
        class="view-motion"
        :ref="(el) => screenRef('sites', el)"
        v-show="view === 'sites'"
      />
      <DevicesView
        class="view-motion"
        :ref="(el) => screenRef('devices', el)"
        v-show="view === 'devices'"
      />
      <ServersView
        class="view-motion"
        :ref="(el) => screenRef('servers', el)"
        v-show="view === 'servers'"
        :tab="selected.servers!"
      />
      <DiagnosticsView
        class="view-motion"
        :ref="(el) => screenRef('diagnostics', el)"
        v-show="view === 'diagnostics'"
      />
      <StabilityView
        class="view-motion"
        :ref="(el) => screenRef('stability', el)"
        v-show="view === 'stability'"
        :tab="selected.stability!"
      />
      <TuningView
        class="view-motion"
        :ref="(el) => screenRef('tuning', el)"
        v-show="view === 'tuning'"
      />
      <UpdatesView
        class="view-motion"
        :ref="(el) => screenRef('updates', el)"
        v-show="view === 'updates'"
        :tab="selected.updates!"
      />
      <BackupsView
        class="view-motion"
        :ref="(el) => screenRef('backups', el)"
        v-show="view === 'backups'"
        :tab="selected.backups!"
      />
      <ResourcesView
        class="view-motion"
        :ref="(el) => screenRef('metrics', el)"
        v-show="view === 'metrics'"
        mode="metrics"
      />

      <PasswordView class="view-motion" v-show="view === 'settings'" />
    </main>
    <Modal
      :open="!!applyProgress"
      :pending="busy"
      label="Применение настроек"
      @close="dismissApplyProgress"
    >
      <section v-if="applyProgress" id="apply-progress" class="panel-box" aria-live="polite">
        <strong>{{ applyPhaseLabel(applyProgress.phase) }}</strong>
        <p>{{ applyProgress.message || 'Дождись завершения операции.' }}</p>
        <ol>
          <li v-for="step in applyProgress.steps" :key="step.name">
            {{ applyStepLabel(step.name) }} · {{ applyStateLabel(step.state) }}
          </li>
        </ol>
        <p v-if="applyProgress.backup" class="tiny muted">Копия: {{ applyProgress.backup }}</p>
        <button v-if="!busy" class="secondary" @click="dismissApplyProgress">
          Закрыть результат
        </button>
      </section>
    </Modal>
    <footer id="savebar" ref="savebar" :class="{ 'has-changes': dirty || busy }">
      <div>
        <strong id="save-title">
          {{
            busy
              ? 'Выполняем операцию…'
              : dirty
                ? 'Есть несохранённые изменения'
                : 'Все изменения сохранены'
          }}
        </strong>
        <span id="save-subtitle">
          {{
            busy
              ? 'Дождись завершения.'
              : dirty
                ? 'Они вступят в силу после нажатия «Применить».'
                : 'Настройки действуют для домашней сети.'
          }}
        </span>
      </div>
      <div class="save-actions">
        <button id="discard" class="secondary" :disabled="!dirty || busy" @click="discard">
          Отменить
        </button>
        <button id="apply" class="primary" :disabled="!dirty || busy" @click="run(prepareApply)">
          Применить изменения
          <span>↗</span>
        </button>
      </div>
    </footer>
    <LogsDialog v-if="logsOpen" @close="logsOpen = false" />
    <Modal :open="!!preview" label="Перед применением" @close="cancelApply">
      <div v-if="preview" class="panel-box">
        <h2>Перед применением</h2>
        <Facts
          :rows="[
            ['Домены добавятся', preview.data.added_domains.join(', ') || 'Нет'],
            ['Домены уберутся', preview.data.removed_domains.join(', ') || 'Нет'],
            ['Группы', preview.data.groups.join('; ') || 'Без изменений'],
            [
              'Режим устройств',
              preview.data.old_device_mode + ' → ' + preview.data.new_device_mode,
            ],
            [
              'Затронутые устройства',
              preview.data.affected_devices || preview.data.selected_devices,
            ],
            ['Перезапуск Xray', preview.data.xray_restart ? 'Да' : 'Не требуется'],
            ['Перезапуск DNS helper', preview.data.dns_reload ? 'Да' : 'Нет'],
          ]"
        />
        <p class="muted">{{ preview.data.note }}</p>
        <button class="secondary" @click="cancelApply">Вернуться к редактированию</button>
        <button
          class="primary"
          :disabled="pending"
          @click="
            run(async () => {
              await apply();
              await refresh();
            })
          "
        >
          Применить эти изменения
        </button>
      </div>
    </Modal>
  </div>
</template>
