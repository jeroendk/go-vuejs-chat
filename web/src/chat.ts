import { onUnmounted, reactive, ref } from 'vue'
import { api } from './api'
import type { Command, ServerEvent, User } from './protocol'
import {
  applyEvent,
  createState,
  privatePartnerId,
  reconnectDelay,
  removeRoom,
  selectRoom,
} from './state'

export type ConnectionStatus = 'connecting' | 'online' | 'reconnecting'

/**
 * useChat keeps a WebSocket to the chat server open for the logged-in user.
 * When the connection drops it reconnects with backoff and joins the user's
 * rooms again. When the session has ended it calls onSessionEnded.
 */
export function useChat(me: User, onSessionEnded: () => void) {
  const state = reactive(createState(me))
  const status = ref<ConnectionStatus>('connecting')

  let ws: WebSocket | null = null
  let attempt = 0
  let timer: ReturnType<typeof setTimeout> | undefined
  let stopped = false
  let connectedBefore = false

  function connect() {
    const protocol = location.protocol === 'https:' ? 'wss:' : 'ws:'
    const socket = new WebSocket(`${protocol}//${location.host}/ws`)
    ws = socket

    socket.addEventListener('open', () => {
      attempt = 0
      status.value = 'online'
      if (connectedBefore) rejoinRooms()
      connectedBefore = true
    })

    socket.addEventListener('message', (e: MessageEvent<string>) => {
      try {
        applyEvent(state, JSON.parse(e.data) as ServerEvent)
      } catch (err) {
        console.error('Invalid message from the server', err)
      }
    })

    socket.addEventListener('close', () => {
      if (ws !== socket) return
      ws = null
      if (!stopped) void scheduleReconnect()
    })
  }

  async function scheduleReconnect() {
    status.value = 'reconnecting'
    try {
      // The browser does not tell us why a WebSocket failed. If the
      // session expired, reconnecting is pointless.
      if ((await api.me()) === null) {
        stop()
        onSessionEnded()
        return
      }
    } catch {
      // The server is unreachable: keep trying.
    }
    if (stopped) return
    timer = setTimeout(connect, reconnectDelay(attempt++))
  }

  /**
   * The server forgets our public rooms when the connection drops. Private
   * rooms need no rejoining: the server adds both users again with every
   * private message.
   */
  function rejoinRooms() {
    for (const room of state.rooms) {
      if (!room.private) send({ type: 'join-room', room: room.name })
    }
  }

  function send(command: Command): boolean {
    if (ws?.readyState !== WebSocket.OPEN) {
      state.error = 'Not connected. Reconnecting…'
      return false
    }
    ws.send(JSON.stringify(command))
    return true
  }

  function stop() {
    stopped = true
    clearTimeout(timer)
    ws?.close(1000)
    ws = null
  }

  connect()
  onUnmounted(stop)

  return {
    state,
    status,
    joinRoom(name: string) {
      state.error = null
      if (send({ type: 'join-room', room: name })) state.awaitingRoom = true
    },
    startPrivate(user: User) {
      state.error = null
      const existing = state.rooms.find((r) => privatePartnerId(state, r) === user.id)
      if (existing) {
        selectRoom(state, existing.id)
        return
      }
      if (send({ type: 'start-private', userId: user.id })) state.awaitingRoom = true
    },
    leaveRoom(roomId: string) {
      send({ type: 'leave-room', roomId })
      removeRoom(state, roomId)
    },
    sendMessage(roomId: string, text: string): boolean {
      return send({ type: 'send-message', roomId, text })
    },
    selectRoom(roomId: string) {
      selectRoom(state, roomId)
    },
    dismissError() {
      state.error = null
    },
  }
}

export type Chat = ReturnType<typeof useChat>
