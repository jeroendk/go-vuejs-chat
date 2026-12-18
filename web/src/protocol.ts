// The messages that go over the WebSocket. They mirror internal/chat/protocol.go.

export interface User {
  id: string
  name: string
  guest?: boolean
}

export interface RoomInfo {
  id: string
  name: string
  private: boolean
}

/** A command the browser sends to the server. */
export type Command =
  | { type: 'join-room'; room: string }
  | { type: 'leave-room'; roomId: string }
  | { type: 'start-private'; userId: string }
  | { type: 'send-message'; roomId: string; text: string }

/** An event the server sends to the browser. */
export type ServerEvent =
  | { type: 'online-users'; users?: User[] }
  | { type: 'user-joined'; user: User }
  | { type: 'user-left'; user: User }
  | { type: 'room-joined'; room: RoomInfo }
  | { type: 'message'; id: string; roomId: string; sender?: User; text: string; sentAt: string }
  | { type: 'error'; error: string }
