import { useData } from '../lib/query'

export interface HostTrust {
  hub?: string
  local: boolean
  trusted: string[]
}

/**
 * Whether a host runs under an account that agents and guests do not control:
 * the hub itself or a pinned sudo peer. Unknown means untrusted, so the
 * warning shows while loading and when the server cannot answer.
 */
export function isTrustedHost(trust: HostTrust | null, hostId: string): boolean {
  if (!trust) return false
  if (hostId === '' || (trust.hub && hostId === trust.hub)) return trust.local
  return trust.trusted.includes(hostId)
}

export const HOST_TRUST = ['hosts', 'trust'] as const

async function fetchHostTrust(signal: AbortSignal): Promise<HostTrust | null> {
  const response = await fetch('/api/hosts/trust', { credentials: 'same-origin', signal })
  const value = response.ok ? ((await response.json()) as HostTrust) : null
  return value && Array.isArray(value.trusted) ? value : null
}

/** One read for every terminal on screen, checked again every minute. */
export function useHostTrust(hostId: string): boolean {
  const query = useData<HostTrust | null>(HOST_TRUST, fetchHostTrust, { always: 60_000, staleTime: 30_000, retry: false })
  // A failed read means unknown, hence untrusted.
  return isTrustedHost(query.isError ? null : (query.data ?? null), hostId)
}
