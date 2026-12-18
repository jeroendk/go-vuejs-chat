<script setup lang="ts">
import { nextTick, onMounted, ref, useTemplateRef, watch } from 'vue'
import type { User } from '../protocol'
import type { ChatMessage, Room } from '../state'

const props = defineProps<{
  room: Room
  me: User
  /** Sends a message; returns false when it could not be sent. */
  send: (text: string) => boolean
}>()
const emit = defineEmits<{ leave: [] }>()

const draft = ref('')
const list = useTemplateRef<HTMLElement>('list')
let followLatest = true

const time = new Intl.DateTimeFormat(undefined, { hour: '2-digit', minute: '2-digit' })

/** Show the sender unless the previous message is theirs and recent. */
function showSender(index: number): boolean {
  const msg = props.room.messages[index]
  const prev = props.room.messages[index - 1]
  if (!msg?.sender) return false
  if (!prev?.sender || prev.sender.id !== msg.sender.id) return true
  return msg.sentAt.getTime() - prev.sentAt.getTime() > 5 * 60_000
}

const isMine = (msg: ChatMessage) => msg.sender?.id === props.me.id

function scrollToEnd() {
  list.value?.scrollTo({ top: list.value.scrollHeight })
}

function onScroll() {
  const el = list.value
  if (el) followLatest = el.scrollHeight - el.scrollTop - el.clientHeight < 48
}

watch(
  () => props.room.messages.length,
  async () => {
    if (!followLatest) return
    await nextTick()
    scrollToEnd()
  },
)
onMounted(scrollToEnd)

function submit() {
  const text = draft.value.trim()
  if (text && props.send(text)) {
    draft.value = ''
    followLatest = true
  }
}

function onKeydown(e: KeyboardEvent) {
  if (e.key === 'Enter' && !e.shiftKey && !e.isComposing) {
    e.preventDefault()
    submit()
  }
}
</script>

<template>
  <div class="room">
    <header class="room-header">
      <h1>
        <span class="icon" aria-hidden="true">{{ room.private ? '@' : '#' }}</span>{{ room.name }}
      </h1>
      <span v-if="room.private" class="hint">private chat</span>
      <button class="link" @click="emit('leave')">Leave</button>
    </header>

    <ol ref="list" class="messages" aria-live="polite" @scroll="onScroll">
      <li v-for="(msg, i) in room.messages" :key="msg.id" :class="{ notice: !msg.sender, mine: isMine(msg) }">
        <template v-if="msg.sender">
          <div v-if="showSender(i)" class="meta">
            <strong>{{ isMine(msg) ? 'You' : msg.sender.name }}</strong>
            <time :datetime="msg.sentAt.toISOString()">{{ time.format(msg.sentAt) }}</time>
          </div>
          <p class="bubble">{{ msg.text }}</p>
        </template>
        <p v-else>{{ msg.text }}</p>
      </li>
    </ol>

    <form class="composer" @submit.prevent="submit">
      <textarea
        v-model="draft"
        rows="1"
        maxlength="2000"
        :placeholder="`Message ${room.private ? '@' : '#'}${room.name}`"
        aria-label="Message"
        @keydown="onKeydown"
      ></textarea>
      <button class="primary">Send</button>
    </form>
  </div>
</template>
