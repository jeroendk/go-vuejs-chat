<script setup lang="ts">
import { onMounted, ref } from 'vue'
import { api } from './api'
import type { User } from './protocol'
import ChatScreen from './components/ChatScreen.vue'
import LoginForm from './components/LoginForm.vue'

const user = ref<User | null>(null)
const loading = ref(true)
const unreachable = ref(false)

async function loadSession() {
  loading.value = true
  unreachable.value = false
  try {
    user.value = await api.me()
  } catch {
    unreachable.value = true
  } finally {
    loading.value = false
  }
}

async function logout() {
  try {
    await api.logout()
  } finally {
    user.value = null
  }
}

onMounted(loadSession)
</script>

<template>
  <p v-if="loading" class="splash">Loading…</p>
  <div v-else-if="unreachable" class="splash">
    <p>The chat server is not reachable.</p>
    <button class="primary" @click="loadSession">Try again</button>
  </div>
  <LoginForm v-else-if="!user" @signed-in="user = $event" />
  <ChatScreen v-else :key="user.id" :me="user" @logout="logout" @session-ended="user = null" />
</template>
