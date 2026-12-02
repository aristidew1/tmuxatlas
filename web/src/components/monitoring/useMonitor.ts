import { useCallback, useState } from 'react'
import { queryClient, useData } from '../../lib/query'
import { rangeSeconds, type MonitorRange, type MonitorResponse, type MonitorSample } from './types'

const POLL_MS = 5000

export type MonitorStatus = 'loading' | 'ready' | 'unavailable' | 'error'

/** What the cache keeps for one range: the last answer and the series built so far. */
interface MonitorCache {
  body: MonitorResponse
  series: MonitorSample[]
  lastT: number
  range: MonitorRange
}

class Unavailable extends Error {}

export const monitorKey = (range: MonitorRange) => ['monitor', 'series', range] as const

/**
 * The series is fetched once per range, then only points newer than the last one received are
 * requested and appended to what the cache holds.
 */
async function fetchMonitor(range: MonitorRange, signal?: AbortSignal, forceRefresh = false): Promise<MonitorCache> {
  const previous = queryClient.getQueryData<MonitorCache>(monitorKey(range))
  const after = previous?.lastT ?? 0
  const url = `/api/monitor?range=${range}&after=${after}${forceRefresh ? '&refresh=1' : ''}`
  const res = await fetch(url, { cache: 'no-store', signal })
  if (res.status === 404) throw new Unavailable()
  if (!res.ok) throw new Error(String(res.status))
  const body = (await res.json()) as MonitorResponse
  if (!body.supported) throw new Unavailable()
  const incoming = body.series ?? []
  const cutoff = Date.now() - rangeSeconds[range] * 1000
  const merged = after === 0 || !previous ? incoming : previous.series.concat(incoming)
  const firstKept = merged.findIndex(s => s.t >= cutoff)
  return {
    body,
    series: firstKept <= 0 ? merged : merged.slice(firstKept),
    lastT: incoming.length > 0 ? incoming[incoming.length - 1].t : after,
    range,
  }
}

const NO_SERIES: MonitorSample[] = []

/**
 * Reads GET /api/monitor. Metrics only exist as samples: they stay polled (every 5 s, every 2 s
 * while quotas are being read again), and the page opens on the series the cache already holds.
 * Polling pauses while the tab is hidden.
 */
export function useMonitor(range: MonitorRange, enabled = true) {
  const [manualRefreshing, setManualRefreshing] = useState(false)
  const key = monitorKey(range)
  const cachedRefreshing = Boolean(queryClient.getQueryData<MonitorCache>(key)?.body.quota_refreshing)
  const query = useData<MonitorCache>(key, signal => fetchMonitor(range, signal), {
    enabled,
    always: manualRefreshing || cachedRefreshing ? 2000 : POLL_MS,
    // The previous series stays on screen until the new range arrives.
    keepPrevious: true,
    retry: false,
  })
  const data = query.data?.body ?? null
  const unavailable = query.error instanceof Unavailable
  const status: MonitorStatus = unavailable ? 'unavailable' : data ? 'ready' : query.isError ? 'error' : 'loading'
  const refreshing = manualRefreshing || Boolean(data?.quota_refreshing)

  const refresh = useCallback(() => query.refetch().then(() => undefined), [query.refetch])

  const refreshAll = useCallback(async () => {
    if (!enabled) return
    setManualRefreshing(true)
    try {
      await queryClient.cancelQueries({ queryKey: key })
      queryClient.setQueryData(key, await fetchMonitor(range, undefined, true))
    } catch {
      // The next poll tells what the server holds.
    } finally {
      setManualRefreshing(false)
    }
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [enabled, range])

  return {
    data,
    series: query.data?.series ?? NO_SERIES,
    status,
    lastUpdate: query.dataUpdatedAt,
    failed: query.isError && !unavailable,
    refreshing,
    refresh,
    refreshAll,
  }
}
