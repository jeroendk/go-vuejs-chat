<script setup lang="ts">
import { computed, ref } from 'vue'
import { api } from '../api'
import type { User } from '../protocol'

type Mode = 'guest' | 'login' | 'register'

const modes: { id: Mode; label: string }[] = [
  { id: 'guest', label: 'Guest' },
  { id: 'login', label: 'Log in' },
  { id: 'register', label: 'Register' },
]

const emit = defineEmits<{ 'signed-in': [user: User] }>()

const mode = ref<Mode>('guest')
const name = ref('')
const username = ref('')
const password = ref('')
const error = ref('')
const busy = ref(false)

const submitLabel = computed(
  () => ({ guest: 'Join as guest', login: 'Log in', register: 'Create account' })[mode.value],
)

function switchTo(m: Mode) {
  mode.value = m
  error.value = ''
}

async function submit() {
  error.value = ''
  busy.value = true
  try {
    let user: User
    if (mode.value === 'guest') user = await api.guest(name.value)
    else if (mode.value === 'login') user = await api.login(username.value, password.value)
    else user = await api.register(username.value, password.value, name.value)
    emit('signed-in', user)
  } catch (e) {
    error.value = e instanceof Error ? e.message : 'Something went wrong.'
  } finally {
    busy.value = false
  }
}
</script>

<template>
  <main class="login">
    <h1>Go + Vue chat</h1>
    <p class="tagline">Public rooms and private chats, over WebSockets.</p>

    <div class="tabs" role="tablist">
      <button
        v-for="m in modes"
        :key="m.id"
        type="button"
        role="tab"
        :aria-selected="mode === m.id"
        @click="switchTo(m.id)"
      >
        {{ m.label }}
      </button>
    </div>

    <form @submit.prevent="submit">
      <label v-if="mode !== 'login'">
        <span>{{ mode === 'guest' ? 'Nickname' : 'Display name (optional)' }}</span>
        <input v-model="name" maxlength="32" autocomplete="nickname" :required="mode === 'guest'" />
      </label>
      <template v-if="mode !== 'guest'">
        <label>
          <span>Username</span>
          <input v-model="username" required minlength="3" maxlength="32" autocomplete="username" />
        </label>
        <label>
          <span>Password</span>
          <input
            v-model="password"
            type="password"
            required
            :minlength="mode === 'register' ? 8 : undefined"
            :autocomplete="mode === 'register' ? 'new-password' : 'current-password'"
          />
        </label>
      </template>

      <p v-if="error" class="error" role="alert">{{ error }}</p>
      <button class="primary" :disabled="busy">{{ submitLabel }}</button>
    </form>
  </main>
</template>
