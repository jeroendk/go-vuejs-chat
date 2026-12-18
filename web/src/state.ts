// The chat state and how server events change it. Kept free of Vue and the
// WebSocket so it is easy to test.

import type { RoomInfo, ServerEvent, User } from './protocol'

/** Messages kept per room; older ones are dropped. */
export const MAX_MESSAGES = 500

export interface ChatMessage {
  id: string
  /** Missing for notices such as "Ada joined the room". */
  sender?: User
  text: string
  sentAt: Date
}

export interface Room extends RoomInfo {
  messages: ChatMessage[]
  unread: number
}

export interface ChatState {
  me: User
  /** Everyone online except me, sorted by name. */
  users: User[]
  rooms: Room[]
  activeRoomId: string | null
  /** Set when I asked to join a room, so the room opens when it arrives. */
  awaitingRoom: boolean
  error: string | null
}

export function createState(me: User): ChatState {
  return { me, users: [], rooms: [], activeRoomId: null, awaitingRoom: false, error: null }
}

export function findRoom(state: ChatState, id: string): Room | undefined {
  return state.rooms.find((r) => r.id === id)
}

function setUsers(state: ChatState, users: User[]) {
  state.users = users
    .filter((u) => u.id !== state.me.id)
    .sort((a, b) => a.name.localeCompare(b.name))
}

export function applyEvent(state: ChatState, event: ServerEvent): void {
  switch (event.type) {
    case 'online-users':
      setUsers(state, event.users ?? [])
      break

    case 'user-joined':
      if (!state.users.some((u) => u.id === event.user.id)) {
        setUsers(state, [...state.users, event.user])
      }
      break

    case 'user-left':
      state.users = state.users.filter((u) => u.id !== event.user.id)
      break

    case 'room-joined': {
      const existing = findRoom(state, event.room.id)
      if (existing) {
        // We joined again after a reconnect: keep the messages.
        existing.name = event.room.name
      } else {
        state.rooms.push({ ...event.room, messages: [], unread: 0 })
      }
      if (state.activeRoomId === null || state.awaitingRoom) {
        selectRoom(state, event.room.id)
      }
      state.awaitingRoom = false
      break
    }

    case 'message': {
      const room = findRoom(state, event.roomId)
      if (!room) break
      room.messages.push({
        id: event.id,
        sender: event.sender,
        text: event.text,
        sentAt: new Date(event.sentAt),
      })
      if (room.messages.length > MAX_MESSAGES) {
        room.messages.splice(0, room.messages.length - MAX_MESSAGES)
      }
      if (room.id !== state.activeRoomId && event.sender) {
        room.unread++
      }
      break
    }

    case 'error':
      state.error = event.error
      state.awaitingRoom = false
      break
  }
}

export function selectRoom(state: ChatState, id: string): void {
  const room = findRoom(state, id)
  if (!room) return
  state.activeRoomId = id
  room.unread = 0
}

export function removeRoom(state: ChatState, id: string): void {
  const index = state.rooms.findIndex((r) => r.id === id)
  if (index === -1) return
  state.rooms.splice(index, 1)
  if (state.activeRoomId === id) {
    const next = state.rooms[Math.min(index, state.rooms.length - 1)]
    state.activeRoomId = null
    if (next) selectRoom(state, next.id)
  }
}

/** The other participant of a private room, from its ID ("dm:<id>:<id>"). */
export function privatePartnerId(state: ChatState, room: RoomInfo): string | undefined {
  if (!room.private) return undefined
  return room.id
    .split(':')
    .slice(1)
    .find((id) => id !== state.me.id)
}

/**
 * How long to wait before reconnect attempt n (0-based): doubling from 1 to
 * 16 seconds, with jitter so clients don't all come back at once after a
 * server restart.
 */
export function reconnectDelay(attempt: number, random: () => number = Math.random): number {
  const base = Math.min(16_000, 1_000 * 2 ** attempt)
  return Math.round(base * (0.5 + random() / 2))
}
