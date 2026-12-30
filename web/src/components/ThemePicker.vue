<script setup lang="ts">
import { theme } from '../composables/theme';
import NavIcon from './NavIcon.vue';
</script>
<template>
  <div class="theme-picker" title="Тема оформления">
    <NavIcon :name="theme === 'dark' ? 'moon' : 'sun'" />
    <select id="theme-select" v-model="theme" aria-label="Тема оформления">
      <option value="auto">Как в системе</option>
      <option value="light">Светлая</option>
      <option value="dark">Тёмная</option>
    </select>
  </div>
</template>
