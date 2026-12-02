import '@testing-library/jest-dom/vitest'
import { cleanup, configure } from '@testing-library/react'
import { afterEach } from 'vitest'
import { resetLive } from '../lib/live'
import { queryClient, resetQueryState } from '../lib/query'

// findBy and waitFor wait up to 1 s by default: on a busy machine React can take longer
// to show what a correct screen shows. Waiting longer changes no assertion, only how
// long a broken screen takes to fail.
configure({ asyncUtilTimeout: 5000 })

// One cache for the whole app: each test starts with an empty one, and a refused read is
// reported at once instead of after a retry.
queryClient.setDefaultOptions({
  queries: { ...queryClient.getDefaultOptions().queries, retry: false },
  mutations: queryClient.getDefaultOptions().mutations,
})
afterEach(() => {
  // The cache is shared: a component left mounted by a test would show the next test's data.
  cleanup()
  resetQueryState()
  resetLive()
})

class MockWebSocket {
  static readonly CONNECTING = 0
  static readonly OPEN = 1
  static readonly CLOSING = 2
  static readonly CLOSED = 3

  readonly url: string
  readyState = MockWebSocket.CONNECTING
  onopen: ((event: Event) => void) | null = null
  onmessage: ((event: MessageEvent) => void) | null = null
  onerror: ((event: Event) => void) | null = null
  onclose: ((event: CloseEvent) => void) | null = null

  constructor(url: string | URL) {
    this.url = String(url)
  }

  close() {
    this.readyState = MockWebSocket.CLOSED
    this.onclose?.(new CloseEvent('close'))
  }

  send() {}
}

Object.defineProperty(globalThis, 'WebSocket', {
  writable: true,
  value: MockWebSocket,
})

Object.defineProperty(document, 'hidden', {
  configurable: true,
  writable: true,
  value: false,
})
