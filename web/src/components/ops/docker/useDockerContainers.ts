import { useEffect, useState } from 'react'
import { errorText, useData } from '../../../lib/query'
import { DockerApiError, fetchContainers } from './api'
import type { DockerList, DockerStats } from './types'

export const POLL_MS = 3000
/** Samples kept per container for the charts: 5 minutes at one every 3 s. */
export const HISTORY_SIZE = 100

export type DockerStatus = 'loading' | 'ready' | 'forbidden' | 'error'

export type StatsHistory = ReadonlyMap<string, readonly DockerStats[]>

/** Adds the new samples of a listing to the history, dropping removed containers. */
export function appendHistory(previous: StatsHistory, list: DockerList): StatsHistory {
  const next = new Map<string, readonly DockerStats[]>()
  for (const c of list.containers ?? []) {
    const kept = previous.get(c.id) ?? []
    if (!c.stats) {
      if (kept.length) next.set(c.id, kept)
      continue
    }
    const last = kept[kept.length - 1]
    next.set(c.id, last && last.at === c.stats.at ? kept : [...kept, c.stats].slice(-HISTORY_SIZE))
  }
  return next
}

export const DOCKER_CONTAINERS = ['docker', 'containers'] as const

/**
 * Reads GET /api/docker/containers every 3 s while the page is visible: the CPU and memory of
 * the charts only exist as samples. The page opens on the last listing the cache holds, and an
 * action on a container reads the listing again at once.
 */
export function useDockerContainers(intervalMs = POLL_MS) {
  const query = useData<DockerList>(DOCKER_CONTAINERS, signal => fetchContainers(signal), { always: intervalMs, retry: false })
  const data = query.data ?? null
  const [history, setHistory] = useState<StatsHistory>(() => (data ? appendHistory(new Map(), data) : new Map()))
  useEffect(() => {
    if (data) setHistory(previous => appendHistory(previous, data))
  }, [data])
  const forbidden = query.error instanceof DockerApiError && (query.error.status === 401 || query.error.status === 403)
  const status: DockerStatus = forbidden ? 'forbidden' : data ? 'ready' : query.isError ? 'error' : 'loading'
  const failure = query.isError && !forbidden ? errorText(query.error, 'Erreur inconnue') : null
  return { data, history, status, failure, refresh: () => query.refetch().then(() => undefined) }
}
