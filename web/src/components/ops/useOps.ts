import { useData } from '../../lib/query'
import type { OpsResponse } from './types'

const POLL_MS = 15000
export const OPS_STATUS = ['ops', 'status'] as const

export type OpsStatus = 'loading' | 'ready' | 'forbidden' | 'error'

class Forbidden extends Error {}

async function fetchOps(signal: AbortSignal): Promise<OpsResponse> {
  const res = await fetch('/api/ops', { cache: 'no-store', signal })
  if (res.status === 401 || res.status === 403) throw new Forbidden()
  if (!res.ok) throw new Error(String(res.status))
  return (await res.json()) as OpsResponse
}

/**
 * Reads GET /api/ops (admin only). The status comes from files a collector writes on its own
 * schedule: it stays polled, and the page opens on what the cache already holds. Polling pauses
 * while the tab is hidden.
 */
export function useOps() {
  const query = useData<OpsResponse>(OPS_STATUS, fetchOps, { always: POLL_MS, retry: false })
  const data = query.data ?? null
  const status: OpsStatus =
    query.error instanceof Forbidden ? 'forbidden' : data ? 'ready' : query.isError ? 'error' : 'loading'
  return { data, status, failed: query.isError, refresh: () => query.refetch().then(() => undefined) }
}
