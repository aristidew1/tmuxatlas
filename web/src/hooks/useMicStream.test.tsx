import { act, cleanup, renderHook, waitFor } from '@testing-library/react'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { MIC_RELEASE_TAIL_MS, useMicStream } from './useMicStream'

const apiFetch = vi.fn()
vi.mock('../lib/api', () => ({ apiFetch: (path: string) => apiFetch(path) }))

/** A browser whose microphone, audio graph and socket all work. */
function stubWorkingAudio() {
  const track = { stop: vi.fn(), onended: null as null | (() => void) }
  const media = { getTracks: () => [track], getAudioTracks: () => [track] }
  const sockets: { close: ReturnType<typeof vi.fn> }[] = []
  class FakeAudioContext {
    sampleRate = 48000
    state = 'running'
    audioWorklet = { addModule: vi.fn(async () => {}) }
    close = vi.fn(async () => {})
    resume = vi.fn(async () => {})
    createMediaStreamSource() {
      return { connect: vi.fn(), disconnect: vi.fn() }
    }
  }
  class FakeWorkletNode {
    port = { onmessage: null }
  }
  class FakeWebSocket {
    static OPEN = 1
    readyState = 1
    bufferedAmount = 0
    binaryType = ''
    onopen: null | (() => void) = null
    onerror: null | (() => void) = null
    onclose: null | ((event: { reason: string }) => void) = null
    send = vi.fn()
    close = vi.fn()
    constructor() {
      sockets.push(this)
      queueMicrotask(() => this.onopen?.())
    }
  }
  vi.stubGlobal('AudioContext', FakeAudioContext)
  vi.stubGlobal('AudioWorkletNode', FakeWorkletNode)
  vi.stubGlobal('WebSocket', FakeWebSocket)
  vi.stubGlobal('URL', Object.assign(URL, { createObjectURL: () => 'blob:worklet', revokeObjectURL: () => {} }))
  return { track, media, sockets }
}

describe('useMicStream', () => {
  const getUserMedia = vi.fn()

  beforeEach(() => {
    localStorage.clear()
    getUserMedia.mockReset().mockRejectedValue(new DOMException('denied', 'NotAllowedError'))
    apiFetch.mockReset().mockResolvedValue({ ok: true, json: async () => ({ enabled: true, ready: true }) })
    vi.stubGlobal('isSecureContext', true)
    Object.defineProperty(navigator, 'mediaDevices', { configurable: true, value: { getUserMedia } })
  })
  afterEach(() => {
    cleanup()
    vi.unstubAllGlobals()
  })

  it('never opens the browser microphone by itself', async () => {
    const { result } = renderHook(() => useMicStream(true))
    await waitFor(() => expect(result.current.available).toBe(true))
    await act(async () => {
      await new Promise(resolve => setTimeout(resolve, 20))
    })
    expect(getUserMedia).not.toHaveBeenCalled()
    expect(result.current.state).toBe('off')
  })

  it('does not capture on a host where it is not allowed', async () => {
    const { result } = renderHook(() => useMicStream(false))
    await act(async () => {
      expect(await result.current.acquire().ready).toBe(false)
    })
    expect(apiFetch).not.toHaveBeenCalled()
    expect(getUserMedia).not.toHaveBeenCalled()
  })

  it('reports a refused microphone to the dictation that asked', async () => {
    stubWorkingAudio()
    const { result } = renderHook(() => useMicStream(true))
    await waitFor(() => expect(result.current.available).toBe(true))
    let ready: boolean | undefined
    await act(async () => {
      ready = await result.current.acquire().ready
    })
    expect(ready).toBe(false)
    expect(result.current.error).toContain('refusé')
    expect(result.current.state).toBe('off')
  })

  it('opens for a dictation and closes shortly after it ends', async () => {
    const audio = stubWorkingAudio()
    getUserMedia.mockResolvedValue(audio.media)
    const { result } = renderHook(() => useMicStream(true))
    await waitFor(() => expect(result.current.available).toBe(true))

    const lease = result.current.acquire()
    expect(await act(async () => lease.ready)).toBe(true)
    expect(result.current.state).toBe('on')
    expect(getUserMedia).toHaveBeenCalledTimes(1)

    act(() => lease.release())
    expect(result.current.state).toBe('on')
    await waitFor(() => expect(result.current.state).toBe('off'), { timeout: MIC_RELEASE_TAIL_MS + 1000 })
    expect(audio.track.stop).toHaveBeenCalled()
    expect(audio.sockets[0].close).toHaveBeenCalled()
  })

  it('stays open while another dictation holds it, and reuses a closing stream', async () => {
    const audio = stubWorkingAudio()
    getUserMedia.mockResolvedValue(audio.media)
    const { result } = renderHook(() => useMicStream(true))
    await waitFor(() => expect(result.current.available).toBe(true))

    const first = result.current.acquire()
    const second = result.current.acquire()
    await act(async () => {
      await Promise.all([first.ready, second.ready])
    })
    expect(getUserMedia).toHaveBeenCalledTimes(1)
    act(() => {
      first.release()
      first.release()
    })
    await act(async () => {
      await new Promise(resolve => setTimeout(resolve, MIC_RELEASE_TAIL_MS + 100))
    })
    // Releasing the same lease twice never ends another dictation's hold.
    expect(result.current.state).toBe('on')

    // The last release starts the tail; a new Talk within it keeps the stream.
    act(() => second.release())
    let third: ReturnType<typeof result.current.acquire> | undefined
    await act(async () => {
      third = result.current.acquire()
      expect(await third.ready).toBe(true)
    })
    await act(async () => {
      await new Promise(resolve => setTimeout(resolve, MIC_RELEASE_TAIL_MS + 100))
    })
    expect(result.current.state).toBe('on')
    expect(getUserMedia).toHaveBeenCalledTimes(1)
    expect(audio.track.stop).not.toHaveBeenCalled()
    act(() => third?.release())
    await waitFor(() => expect(result.current.state).toBe('off'), { timeout: MIC_RELEASE_TAIL_MS + 1000 })
  })

  it('asks this server for voice without a host, and the session host otherwise', async () => {
    renderHook(() => useMicStream(false))
    renderHook(() => useMicStream(true))
    await waitFor(() => expect(apiFetch).toHaveBeenCalledWith('/api/voice'))
    renderHook(() => useMicStream(true, 'agents host'))
    await waitFor(() => expect(apiFetch).toHaveBeenCalledWith('/api/voice?host=agents%20host'))
  })

  it('stops the stream when the session moves to another host', async () => {
    stubWorkingAudio()
    getUserMedia.mockReturnValue(new Promise(() => {}))
    const hook = renderHook(({ host }) => useMicStream(true, host), { initialProps: { host: 'host-a' } })
    await waitFor(() => expect(hook.result.current.available).toBe(true))
    act(() => void hook.result.current.acquire())
    await waitFor(() => expect(hook.result.current.state).toBe('starting'))
    apiFetch.mockResolvedValue({ ok: true, json: async () => ({ enabled: false, ready: false }) })
    hook.rerender({ host: 'host-b' })
    await waitFor(() => expect(hook.result.current.state).toBe('off'))
    await waitFor(() => expect(apiFetch).toHaveBeenCalledWith('/api/voice?host=host-b'))
    expect(hook.result.current.available).toBe(false)
    expect(getUserMedia).toHaveBeenCalledTimes(1)
  })
})
