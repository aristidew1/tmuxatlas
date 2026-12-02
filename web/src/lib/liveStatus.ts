/**
 * What the server announces right now, for the fallback polling.
 *
 * The state WebSocket carries one counter per topic (`pkg/live`). A topic is « live » while the
 * socket is ready and the server listed the topic: its pages then wait for an announcement
 * instead of polling. Any other topic, an older server, or a cut connection: polling as before.
 */
import { useSyncExternalStore } from 'react'

let ready = false
let topics = new Set<string>()
const listeners = new Set<() => void>()

function emit() {
  for (const listener of listeners) listener()
}

function subscribe(listener: () => void) {
  listeners.add(listener)
  return () => {
    listeners.delete(listener)
  }
}

export function setLiveStatus(next: { ready: boolean; topics: Iterable<string> }) {
  const nextTopics = new Set(next.topics)
  const same = next.ready === ready && nextTopics.size === topics.size && [...nextTopics].every(t => topics.has(t))
  if (same) return
  ready = next.ready
  topics = nextTopics
  emit()
}

export function isTopicLive(topic: string) {
  return ready && topics.has(topic)
}

/** True while at least one topic is announced: a focus on the tab has nothing to catch up. */
export function isLiveUp() {
  return ready && topics.size > 0
}

export function useTopicLive(topic: string) {
  return useSyncExternalStore(subscribe, () => isTopicLive(topic))
}

/** For tests. */
export function resetLiveStatus() {
  ready = false
  topics = new Set()
  emit()
}
