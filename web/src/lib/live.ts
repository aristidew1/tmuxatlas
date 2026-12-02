/**
 * Live data: the server announces each change on the state WebSocket, as one counter per topic
 * in the metadata `live` and `live-admin` (see `pkg/live`). A counter that moved means « read
 * this topic again »: every query whose key starts with the topic is refetched.
 *
 * - A burst of announcements gives one refresh.
 * - While a write of this tab is on its way, the refresh waits for it (4 s at most): reading
 *   before would put an outdated state over the optimistic one.
 * - After a cut (sleep, network, a restart of the server), missed announcements are lost:
 *   everything on screen is read again when the connection is back.
 * - While the connection is cut, or for a topic the server does not announce, pages poll as
 *   before (`poll` of `useData`).
 */
import type { StateEnvelope } from '../state/types'
import { setLiveStatus } from './liveStatus'
import { queryClient, writesInFlight } from './query'

const LIVE_KEYS = ['live', 'live-admin'] as const
type LiveKey = (typeof LIVE_KEYS)[number]

const FLUSH_MS = 120
const MAX_WAIT_MS = 4000

let instanceId: string | null = null
let counters: Record<LiveKey, Record<string, number> | null> = { live: null, 'live-admin': null }
let connected = false
let everConnected = false
let pending = new Set<string>()
let firstWaitAt = 0
let flushTimer: ReturnType<typeof setTimeout> | undefined

function publishStatus() {
  const topics = LIVE_KEYS.flatMap(key => Object.keys(counters[key] ?? {}))
  setLiveStatus({ ready: connected, topics })
}

function run() {
  flushTimer = undefined
  if (writesInFlight() > 0 && Date.now() - firstWaitAt < MAX_WAIT_MS) {
    flushTimer = setTimeout(run, FLUSH_MS)
    return
  }
  const topics = pending
  pending = new Set()
  firstWaitAt = 0
  for (const topic of topics) void queryClient.invalidateQueries({ queryKey: [topic] })
}

function schedule(topic: string) {
  pending.add(topic)
  if (!firstWaitAt) firstWaitAt = Date.now()
  if (flushTimer === undefined) flushTimer = setTimeout(run, FLUSH_MS)
}

function asCounters(value: unknown): Record<string, number> | null {
  if (!value || typeof value !== 'object' || Array.isArray(value)) return null
  const result: Record<string, number> = {}
  for (const [topic, counter] of Object.entries(value)) {
    if (typeof counter === 'number') result[topic] = counter
  }
  return result
}

function applyCounters(key: LiveKey, value: unknown, announce: boolean) {
  const next = asCounters(value)
  const previous = counters[key]
  counters[key] = next
  if (!announce || !next) return
  for (const [topic, counter] of Object.entries(next)) {
    if ((previous?.[topic] ?? 0) !== counter) schedule(topic)
  }
}

/** Reads the announcements out of an envelope of the state WebSocket. */
export function applyLiveEnvelope(envelope: StateEnvelope) {
  if (envelope.type === 'snapshot') {
    const sameServer = instanceId !== null && instanceId === envelope.instance_id
    // A reconnection: announcements made during the cut are lost, read everything again. The
    // same holds for another server instance, whose counters start again from zero. A plain
    // snapshot on a connection that never dropped (accounts with the « user » role get one per
    // change) is compared counter by counter.
    const catchUp = everConnected && (!connected || !sameServer)
    instanceId = envelope.instance_id
    for (const key of LIVE_KEYS) applyCounters(key, envelope.state.metadata?.[key], connected && sameServer)
    connected = true
    everConnected = true
    publishStatus()
    if (catchUp) void queryClient.invalidateQueries()
    return
  }
  if (envelope.type === 'delta') {
    for (const operation of envelope.operations) {
      if (operation.kind !== 'set-metadata') continue
      if (operation.key !== 'live' && operation.key !== 'live-admin') continue
      applyCounters(operation.key, operation.metadata, true)
    }
    publishStatus()
  }
}

/** Follows the connection: a cut switches the pages back to polling. */
export function setLiveConnection(status: string) {
  const ready = status === 'ready'
  if (!ready && connected) {
    connected = false
    publishStatus()
  }
}

/**
 * Sign-out, or another account: nothing read for the previous one may stay. What no screen shows
 * is dropped; what is still on screen goes back to « loading » and is read again.
 */
export function clearLiveData() {
  queryClient.removeQueries({ type: 'inactive' })
  void queryClient.resetQueries()
}

/** For tests. */
export function resetLive() {
  instanceId = null
  counters = { live: null, 'live-admin': null }
  connected = false
  everConnected = false
  pending = new Set()
  firstWaitAt = 0
  if (flushTimer !== undefined) clearTimeout(flushTimer)
  flushTimer = undefined
  setLiveStatus({ ready: false, topics: [] })
}
