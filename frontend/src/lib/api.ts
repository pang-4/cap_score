// 서버 API 호출. 로그인 토큰은 메모리에만 둔다 (새로고침하면 로그아웃 — 기능명세 3.1).

export class ApiError extends Error {
  status: number
  constructor(status: number, message: string) {
    super(message)
    this.status = status
  }
}

let token = ''
let onUnauthorized = () => {}

export function setToken(value: string) {
  token = value
}

export function setUnauthorizedHandler(fn: () => void) {
  onUnauthorized = fn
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

  const res = await fetch(`/api${path}`, { method, headers, body: payload })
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

  send: <T = void>(method: 'POST' | 'PUT' | 'PATCH', path: string, body?: unknown) =>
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
