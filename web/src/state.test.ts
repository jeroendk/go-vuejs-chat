import { describe, expect, it } from 'vitest'
import type { ServerEvent, User } from './protocol'
import {
  MAX_MESSAGES,
  applyEvent,
  createState,
  privatePartnerId,
  reconnectDelay,
  removeRoom,
  selectRoom,
} from './state'

const me: User = { id: 'me', name: 'Me' }
const ada: User = { id: 'ada', name: 'Ada' }
const grace: User = { id: 'grace', name: 'Grace', guest: true }

const roomJoined = (id: string, name = id, priv = false): ServerEvent => ({
  type: 'room-joined',
  room: { id, name, private: priv },
})

let seq = 0
const message = (roomId: string, text: string, sender?: User): ServerEvent => ({
  type: 'message',
  id: `m${++seq}`,
  roomId,
  sender,
  text,
  sentAt: '2026-12-18T10:00:00Z',
})

describe('users', () => {
  it('lists online users without me, sorted by name', () => {
    const s = createState(me)
    applyEvent(s, { type: 'online-users', users: [grace, me, ada] })
    expect(s.users.map((u) => u.name)).toEqual(['Ada', 'Grace'])
  })

  it('adds a joined user once and removes a user who left', () => {
    const s = createState(me)
    applyEvent(s, { type: 'online-users' })
    applyEvent(s, { type: 'user-joined', user: grace })
    applyEvent(s, { type: 'user-joined', user: grace })
    applyEvent(s, { type: 'user-joined', user: ada })
    applyEvent(s, { type: 'user-joined', user: me })
    expect(s.users.map((u) => u.id)).toEqual(['ada', 'grace'])

    applyEvent(s, { type: 'user-left', user: ada })
    expect(s.users.map((u) => u.id)).toEqual(['grace'])
  })
})

describe('rooms', () => {
  it('opens the first room, and a room I asked for', () => {
    const s = createState(me)
    applyEvent(s, roomJoined('room:a'))
    expect(s.activeRoomId).toBe('room:a')

    // Someone else starts a private chat: it does not steal focus.
    applyEvent(s, roomJoined('dm:ada:me', 'Ada', true))
    expect(s.activeRoomId).toBe('room:a')

    s.awaitingRoom = true
    applyEvent(s, roomJoined('room:b'))
    expect(s.activeRoomId).toBe('room:b')
    expect(s.awaitingRoom).toBe(false)

    // Joining a room I am already in opens it.
    s.awaitingRoom = true
    applyEvent(s, roomJoined('room:a'))
    expect(s.activeRoomId).toBe('room:a')
    expect(s.rooms).toHaveLength(3)

    // Rejoining after a reconnect does not change the open room.
    applyEvent(s, roomJoined('room:b'))
    expect(s.activeRoomId).toBe('room:a')
  })

  it('keeps messages when a room is joined again after a reconnect', () => {
    const s = createState(me)
    applyEvent(s, roomJoined('room:a'))
    applyEvent(s, message('room:a', 'hello', ada))
    applyEvent(s, roomJoined('room:a'))
    expect(s.rooms).toHaveLength(1)
    expect(s.rooms[0]!.messages).toHaveLength(1)
  })

  it('counts unread messages in other rooms, not notices', () => {
    const s = createState(me)
    applyEvent(s, roomJoined('room:a'))
    applyEvent(s, roomJoined('room:b'))
    applyEvent(s, message('room:b', 'hi', ada))
    applyEvent(s, message('room:b', 'Grace joined the room'))
    applyEvent(s, message('room:a', 'here', ada))
    expect(s.rooms.map((r) => r.unread)).toEqual([0, 1])

    selectRoom(s, 'room:b')
    expect(s.rooms[1]!.unread).toBe(0)
  })

  it('ignores messages for rooms I am not in', () => {
    const s = createState(me)
    applyEvent(s, message('room:x', 'hi', ada))
    expect(s.rooms).toHaveLength(0)
  })

  it(`keeps at most ${MAX_MESSAGES} messages`, () => {
    const s = createState(me)
    applyEvent(s, roomJoined('room:a'))
    for (let i = 0; i < MAX_MESSAGES + 5; i++) applyEvent(s, message('room:a', `#${i}`, ada))
    const msgs = s.rooms[0]!.messages
    expect(msgs).toHaveLength(MAX_MESSAGES)
    expect(msgs[0]!.text).toBe('#5')
  })

  it('opens a neighbouring room after leaving the open one', () => {
    const s = createState(me)
    for (const id of ['room:a', 'room:b', 'room:c']) applyEvent(s, roomJoined(id))
    selectRoom(s, 'room:c')
    removeRoom(s, 'room:c')
    expect(s.activeRoomId).toBe('room:b')
    removeRoom(s, 'room:a')
    expect(s.activeRoomId).toBe('room:b')
    removeRoom(s, 'room:b')
    expect(s.activeRoomId).toBeNull()
  })

  it('finds the other user of a private room', () => {
    const s = createState(me)
    expect(privatePartnerId(s, { id: 'dm:ada:me', name: 'Ada', private: true })).toBe('ada')
    expect(privatePartnerId(s, { id: 'dm:me:zed', name: 'Zed', private: true })).toBe('zed')
    expect(privatePartnerId(s, { id: 'room:general', name: 'general', private: false })).toBeUndefined()
  })
})

it('shows server errors and stops waiting for a room', () => {
  const s = createState(me)
  s.awaitingRoom = true
  applyEvent(s, { type: 'error', error: 'Nope.' })
  expect(s.error).toBe('Nope.')
  expect(s.awaitingRoom).toBe(false)
})

it('backs off exponentially with jitter, up to 16 seconds', () => {
  expect(reconnectDelay(0, () => 1)).toBe(1000)
  expect(reconnectDelay(0, () => 0)).toBe(500)
  expect(reconnectDelay(3, () => 1)).toBe(8000)
  expect(reconnectDelay(10, () => 1)).toBe(16000)
})
