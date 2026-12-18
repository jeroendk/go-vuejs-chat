import type { User } from './protocol'

export class ApiError extends Error {
  constructor(
    readonly status: number,
    message: string,
  ) {
    super(message)
  }
}

async function request<T>(method: string, path: string, body?: unknown): Promise<T> {
  const res = await fetch(path, {
    method,
    headers: body === undefined ? {} : { 'Content-Type': 'application/json' },
    body: body === undefined ? undefined : JSON.stringify(body),
  })
  if (res.status === 204) {
    return undefined as T
  }
  const data = await res.json().catch(() => ({}))
  if (!res.ok) {
    throw new ApiError(res.status, data.error ?? `Request failed (${res.status}).`)
  }
  return data as T
}

const userOf = (r: { user: User }) => r.user

export const api = {
  /** The logged-in user, or null when there is no session. */
  async me(): Promise<User | null> {
    try {
      return userOf(await request('GET', '/api/me'))
    } catch (e) {
      if (e instanceof ApiError && e.status === 401) return null
      throw e
    }
  },
  guest: (name: string) => request<{ user: User }>('POST', '/api/guest', { name }).then(userOf),
  login: (username: string, password: string) =>
    request<{ user: User }>('POST', '/api/login', { username, password }).then(userOf),
  register: (username: string, password: string, name: string) =>
    request<{ user: User }>('POST', '/api/register', { username, password, name }).then(userOf),
  logout: () => request<void>('POST', '/api/logout'),
}
