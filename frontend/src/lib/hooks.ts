import { useCallback, useEffect, useState } from 'react'

// useLoad는 화면에 필요한 자료를 불러온다. key가 바뀌거나 reload를 부르면 다시 불러온다.
export function useLoad<T>(load: () => Promise<T>, key: unknown = '') {
  const [data, setData] = useState<T>()
  const [error, setError] = useState('')
  const [version, setVersion] = useState(0)

  useEffect(() => {
    let active = true // 화면을 떠난 뒤 늦게 온 응답은 버린다
    load()
      .then((d) => active && (setData(d), setError('')))
      .catch((e: Error) => active && setError(e.message))
    return () => {
      active = false
    }
    // load는 key에만 의존하므로 key와 version으로 다시 불러올 때를 정한다
    // oxlint-disable-next-line react-hooks/exhaustive-deps
  }, [key, version])

  const reload = useCallback(() => setVersion((v) => v + 1), [])
  return { data, error, reload }
}

// useAction은 버튼 동작의 진행 중 표시와 오류 문구를 관리한다.
export function useAction() {
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState('')

  const run = useCallback(async (fn: () => Promise<unknown>) => {
    setBusy(true)
    setError('')
    try {
      await fn()
      return true
    } catch (e) {
      setError((e as Error).message)
      return false
    } finally {
      setBusy(false)
    }
  }, [])

  return { busy, error, run, setError }
}
