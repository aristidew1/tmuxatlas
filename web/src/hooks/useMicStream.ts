import { useCallback, useEffect, useRef, useState } from 'react'
import { apiFetch } from '../lib/api'
import { createPcmEncoder } from '../lib/micPcm'
import { micTabId } from '../lib/micTab'

export type MicState = 'off' | 'starting' | 'on'
export type MicHandle = ReturnType<typeof useMicStream>

/** One dictation's hold on the microphone. */
export interface MicLease {
  /** Whether audio flows: false when the microphone could not open. */
  ready: Promise<boolean>
  /** Lets go; later calls, or calls after the stream was reset, do nothing. */
  release: () => void
}

interface VoiceStatus {
  enabled: boolean
  ready: boolean
  error?: string
}

const CAPTURE_WORKLET = `
class TmuxAtlasMicCapture extends AudioWorkletProcessor {
  process(inputs) {
    const channel = inputs[0] && inputs[0][0]
    if (channel) this.port.postMessage(channel.slice(0))
    return true
  }
}
registerProcessor('tmuxatlas-mic-capture', TmuxAtlasMicCapture)
`

// Past this much unsent audio (~1 s), drop frames: late dictation is worse than a gap.
const MAX_BUFFERED_BYTES = 32 * 1024
// After the last dictation lets go, keep streaming this long: the frames still
// on their way reach the recorder, and a quick second Talk reuses the stream.
export const MIC_RELEASE_TAIL_MS = 800

function micErrorMessage(error: unknown): string {
  if (!window.isSecureContext) return 'Le micro nécessite HTTPS ou localhost.'
  if (error instanceof DOMException) {
    if (error.name === 'NotAllowedError') return 'L’accès au micro a été refusé par le navigateur.'
    if (error.name === 'NotFoundError') return 'Cet appareil ne dispose pas de micro.'
  }
  return 'Impossible de démarrer le micro.'
}

async function fetchVoiceStatus(hostId: string): Promise<VoiceStatus> {
  const response = await apiFetch(hostId ? `/api/voice?host=${encodeURIComponent(hostId)}` : '/api/voice')
  if (!response.ok) return { enabled: false, ready: false }
  return (await response.json()) as VoiceStatus
}

/**
 * Streams the browser microphone to a host's virtual microphone: this server's
 * own when hostId is empty, or the agent of another host or Unix account.
 *
 * The browser microphone is only open while a dictation needs it: acquire()
 * opens it and returns a lease, whose ready says once audio flows (or that it
 * cannot), and the stream closes MIC_RELEASE_TAIL_MS after the last lease is
 * released. Several dictations may hold it at once, as on the Wall. Any stream
 * stops, and earlier leases stop counting, when hostId changes or access is lost.
 */
export function useMicStream(allowed: boolean, hostId = '') {
  // The host whose voice status said enabled: a stale answer for another host
  // never starts a stream to the new one.
  const [enabledHost, setEnabledHost] = useState<string | null>(null)
  const enabled = enabledHost === hostId
  const [state, setState] = useState<MicState>('off')
  const [error, setError] = useState('')
  const stopRef = useRef<(() => void) | null>(null)
  const attemptRef = useRef(0)
  // The stream being opened or open, resolving to whether audio flows.
  const openRef = useRef<Promise<boolean> | null>(null)
  const usersRef = useRef(0)
  // Bumped when the stream is reset: leases taken before then no longer count.
  const generationRef = useRef(0)
  const tailRef = useRef<number | null>(null)
  const availableRef = useRef(false)
  availableRef.current = allowed && enabled

  useEffect(() => {
    if (!allowed) return
    let cancelled = false
    fetchVoiceStatus(hostId)
      .then(status => {
        if (!cancelled) setEnabledHost(status.enabled ? hostId : null)
      })
      .catch(() => {
        if (!cancelled) setEnabledHost(null)
      })
    return () => {
      cancelled = true
    }
  }, [allowed, hostId])

  const clearTail = () => {
    if (tailRef.current !== null) window.clearTimeout(tailRef.current)
    tailRef.current = null
  }

  const stop = useCallback(() => {
    clearTail()
    attemptRef.current += 1
    openRef.current = null
    stopRef.current?.()
    stopRef.current = null
    setState('off')
  }, [])

  const start = useCallback(async (): Promise<boolean> => {
    const attempt = ++attemptRef.current
    const isCurrent = () => attemptRef.current === attempt
    const cleanups: (() => void)[] = []
    const cleanup = () => {
      for (const run of cleanups.splice(0).reverse()) {
        try {
          run()
        } catch {
          /* already released */
        }
      }
    }
    const fail = (message: string) => {
      cleanup()
      if (!isCurrent()) return false
      openRef.current = null
      stopRef.current = null
      setError(message)
      setState('off')
      return false
    }

    setError('')
    setState('starting')
    stopRef.current = cleanup
    try {
      // Created before any await, while the click that opened the microphone
      // still counts as a user gesture, so audio is not left suspended.
      const context = new AudioContext()
      cleanups.push(() => void context.close())
      void context.resume().catch(() => {})
      const status = await fetchVoiceStatus(hostId)
      if (!isCurrent()) return false
      if (status.error) throw new Error(status.error)
      if (!navigator.mediaDevices?.getUserMedia) {
        throw new Error('Le micro nécessite HTTPS ou localhost.')
      }

      const media = await navigator.mediaDevices.getUserMedia({
        audio: { channelCount: 1, echoCancellation: true, noiseSuppression: true, autoGainControl: true },
      })
      cleanups.push(() => media.getTracks().forEach(track => track.stop()))
      if (!isCurrent()) return (cleanup(), false)

      const moduleUrl = URL.createObjectURL(new Blob([CAPTURE_WORKLET], { type: 'text/javascript' }))
      try {
        await context.audioWorklet.addModule(moduleUrl)
      } finally {
        URL.revokeObjectURL(moduleUrl)
      }
      if (!isCurrent()) return (cleanup(), false)
      // Starting without a click can leave audio suspended until the next gesture.
      if (context.state !== 'running') {
        const resume = () => {
          void context.resume()
        }
        const gestures = ['pointerdown', 'keydown']
        resume()
        for (const gesture of gestures) document.addEventListener(gesture, resume, { capture: true })
        cleanups.push(() => {
          for (const gesture of gestures) document.removeEventListener(gesture, resume, { capture: true })
        })
      }

      const protocol = window.location.protocol === 'https:' ? 'wss:' : 'ws:'
      const socket = new WebSocket(`${protocol}//${window.location.host}/ws/mic?id=${micTabId}${hostId ? `&host=${encodeURIComponent(hostId)}` : ''}`)
      socket.binaryType = 'arraybuffer'
      cleanups.push(() => {
        socket.onclose = null
        socket.close()
      })
      await new Promise<void>((resolve, reject) => {
        socket.onopen = () => resolve()
        socket.onerror = () => reject(new Error('Le serveur a refusé le flux du micro.'))
      })
      if (!isCurrent()) return (cleanup(), false)

      const encoder = createPcmEncoder(context.sampleRate)
      const source = context.createMediaStreamSource(media)
      const capture = new AudioWorkletNode(context, 'tmuxatlas-mic-capture', { numberOfOutputs: 0 })
      capture.port.onmessage = (event: MessageEvent<Float32Array>) => {
        for (const frame of encoder.push(event.data)) {
          if (socket.readyState === WebSocket.OPEN && socket.bufferedAmount < MAX_BUFFERED_BYTES) {
            socket.send(frame.buffer)
          }
        }
      }
      source.connect(capture)
      cleanups.push(() => {
        capture.port.onmessage = null
        source.disconnect()
      })

      socket.onclose = event => {
        fail(event.reason || 'Le flux du micro a été interrompu.')
      }
      for (const track of media.getAudioTracks()) {
        track.onended = () => fail('Le navigateur a arrêté le micro.')
      }
      setState('on')
      return true
    } catch (startError) {
      return fail(micErrorMessage(startError))
    }
  }, [hostId])

  /**
   * Opens the microphone for one dictation, to call from the click that starts
   * it. The stream closes MIC_RELEASE_TAIL_MS after the last lease is released.
   */
  const acquire = useCallback((): MicLease => {
    if (!availableRef.current) return { ready: Promise.resolve(false), release: () => {} }
    const generation = generationRef.current
    usersRef.current += 1
    clearTail()
    if (!openRef.current) openRef.current = start()
    let released = false
    return {
      ready: openRef.current,
      release: () => {
        if (released || generationRef.current !== generation) return
        released = true
        usersRef.current -= 1
        if (usersRef.current > 0) return
        clearTail()
        tailRef.current = window.setTimeout(() => {
          tailRef.current = null
          if (usersRef.current === 0) stop()
        }, MIC_RELEASE_TAIL_MS)
      },
    }
  }, [start, stop])

  const reset = useCallback(() => {
    generationRef.current += 1
    usersRef.current = 0
    stop()
  }, [stop])

  useEffect(() => {
    if (!allowed || !enabled) reset()
  }, [allowed, enabled, reset])

  // A stream feeds one host: leaving it for another host's session ends it.
  useEffect(() => reset, [hostId, reset])

  return { available: allowed && enabled, state, error, acquire }
}
