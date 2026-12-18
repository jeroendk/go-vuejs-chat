<script setup lang="ts">
import { computed, ref } from 'vue'
import { useChat } from '../chat'
import type { User } from '../protocol'
import RoomView from './RoomView.vue'

const props = defineProps<{ me: User }>()
const emit = defineEmits<{ logout: []; 'session-ended': [] }>()

const chat = useChat(props.me, () => emit('session-ended'))
const { state, status } = chat

const activeRoom = computed(() => state.rooms.find((r) => r.id === state.activeRoomId) ?? null)
const statusLabel = computed(
  () => ({ connecting: 'Connecting…', online: 'Online', reconnecting: 'Reconnecting…' })[status.value],
)

const roomName = ref('')
function joinRoom() {
  const name = roomName.value.trim()
  if (!name) return
  chat.joinRoom(name)
  roomName.value = ''
}
</script>

<template>
  <div class="chat-screen">
    <header class="topbar">
      <span class="brand">Go + Vue chat</span>
      <span class="status" :class="status">{{ statusLabel }}</span>
      <span class="me">
        {{ me.name }}
        <small v-if="me.guest" class="tag">guest</small>
      </span>
      <button class="link" @click="emit('logout')">Log out</button>
    </header>

    <aside class="sidebar">
      <form class="join" @submit.prevent="joinRoom">
        <input v-model="roomName" maxlength="32" placeholder="Join a room, e.g. general" aria-label="Room name" />
        <button>Join</button>
      </form>

      <h2>Rooms</h2>
      <ul class="list">
        <li v-for="room in state.rooms" :key="room.id">
          <button :class="{ active: room.id === state.activeRoomId }" @click="chat.selectRoom(room.id)">
            <span class="icon" aria-hidden="true">{{ room.private ? '@' : '#' }}</span>
            <span class="label">{{ room.name }}</span>
            <span v-if="room.unread" class="badge" :aria-label="`${room.unread} unread`">{{ room.unread }}</span>
          </button>
        </li>
      </ul>
      <p v-if="!state.rooms.length" class="hint">No rooms yet. Join one above, or pick someone below.</p>

      <h2>Online <span class="count">{{ state.users.length }}</span></h2>
      <ul class="list">
        <li v-for="user in state.users" :key="user.id">
          <button :title="`Chat privately with ${user.name}`" @click="chat.startPrivate(user)">
            <span class="dot" aria-hidden="true"></span>
            <span class="label">{{ user.name }}</span>
            <small v-if="user.guest" class="tag">guest</small>
          </button>
        </li>
      </ul>
      <p v-if="!state.users.length" class="hint">Nobody else is here. Open a second browser window to try it out.</p>
    </aside>

    <section class="main">
      <p v-if="state.error" class="toast" role="alert">
        {{ state.error }}
        <button class="link" aria-label="Dismiss" @click="chat.dismissError()">×</button>
      </p>
      <RoomView
        v-if="activeRoom"
        :key="activeRoom.id"
        :room="activeRoom"
        :me="me"
        :send="(text: string) => chat.sendMessage(activeRoom!.id, text)"
        @leave="chat.leaveRoom(activeRoom.id)"
      />
      <div v-else class="empty">
        <p>Join a room to start chatting.</p>
      </div>
    </section>
  </div>
</template>
