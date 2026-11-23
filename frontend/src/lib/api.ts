// 서버 API 호출. 로그인 토큰은 브라우저(localStorage)에 두어 새로고침해도 로그인이 유지된다 (기능명세 3.1).
// 서버 쪽 로그인은 7시간 뒤 만료되고, 로그아웃하면 지운다.

export class ApiError extends Error {
  status: number
  constructor(status: number, message: string) {
    super(message)
    this.status = status
  }
}

const TOKEN_KEY = 'simsa.token'

// 사생활 보호 모드 등에서는 저장소 접근이 막힐 수 있어 실패해도 메모리로만 동작한다.
function readStoredToken() {
  try {
    return localStorage.getItem(TOKEN_KEY) ?? ''
  } catch {
    return ''
  }
}

let token = readStoredToken()
let onUnauthorized = () => {}

export function setToken(value: string) {
  token = value
  try {
    if (value) localStorage.setItem(TOKEN_KEY, value)
    else localStorage.removeItem(TOKEN_KEY)
  } catch {
    // 저장 못 해도 이번 화면에서는 로그인 유지
  }
}

export const hasToken = () => token !== ''

// restoreSession은 저장된 토큰으로 로그인 상태를 되살린다. 만료됐으면 null (로그인 화면으로 보내지 않음).
export async function restoreSession<T>(): Promise<T | null> {
  if (!token) return null
  const res = await fetch('/api/auth/me', { headers: { Authorization: `Bearer ${token}` } })
  if (res.status === 401) return null
  if (!res.ok) throw new ApiError(res.status, '로그인 상태를 확인하지 못했습니다.')
  return res.json() as Promise<T>
}

export function setUnauthorizedHandler(fn: () => void) {
  onUnauthorized = fn
}

// 429(요청이 많음)는 서버가 처리하지 않고 돌려보낸 것이라 다시 보내도 안전하다.
// 학교 와이파이처럼 여러 명이 같은 IP로 한꺼번에 누르면 잠깐 걸릴 수 있어, 사용자에게 오류를 보이지 않고
// 1~2.5초, 2~3.5초 … 간격(사람마다 조금씩 다르게)으로 최대 6번 다시 보낸다.
const RETRIES = 6

async function fetchWithRetry(url: string, init: RequestInit): Promise<Response> {
  for (let attempt = 1; ; attempt++) {
    const res = await fetch(url, init)
    if (res.status !== 429 || attempt > RETRIES) return res
    await new Promise((resolve) => setTimeout(resolve, attempt * 1000 + Math.random() * 1500))
  }
}

async function request(method: string, path: string, body?: unknown): Promise<Response> {
  const headers: Record<string, string> = {}
  if (token) headers.Authorization = `Bearer ${token}`

  let payload: BodyInit | undefined
  if (body instanceof FormData) {
    payload = body
  } else if (body !== undefined) {
    headers['Content-Type'] = 'application/json'
    payload = JSON.stringify(body)
  }

  const res = await fetchWithRetry(`/api${path}`, { method, headers, body: payload })
  if (!res.ok) {
    const message = await res
      .json()
      .then((d: { error?: string }) => d.error)
      .catch(() => undefined)
    if (res.status === 401 && token) onUnauthorized()
    throw new ApiError(res.status, message ?? '요청을 처리하지 못했습니다. 잠시 후 다시 시도하세요.')
  }
  return res
}

export const api = {
  get: <T>(path: string) => request('GET', path).then((r) => r.json() as Promise<T>),

  send: <T = void>(method: 'POST' | 'PUT' | 'PATCH' | 'DELETE', path: string, body?: unknown) =>
    request(method, path, body).then((r) => (r.status === 204 ? undefined : r.json()) as Promise<T>),

  // 로그인이 필요한 파일은 링크로 바로 받을 수 없어서, 받아서 저장 창을 띄운다.
  download: async (path: string, filename: string) => {
    const blob = await request('GET', path).then((r) => r.blob())
    const url = URL.createObjectURL(blob)
    const a = document.createElement('a')
    a.href = url
    a.download = filename
    a.click()
    URL.revokeObjectURL(url)
  },
}
