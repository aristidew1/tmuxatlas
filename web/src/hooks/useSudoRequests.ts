import { useEffect, useMemo, useState } from 'react'
import { errorText, useData } from '../lib/query'
import { SudoUnavailableError, requestsForSession, sudoApi, type SudoRequest } from '../lib/sudoApi'

const POLL_MS = 3000
export const SUDO_REQUESTS = ['sudo', 'requests'] as const
const NONE: SudoRequest[] = []

/**
 * Sudo requests of one session. The server announces each change of a request (topic `sudo`):
 * the list is read again at once, and polled only while the connection is cut. Stops for good
 * when the server says the sudo terminal is not offered to this user.
 */
export function useSudoRequests(hostId: string, sessionName: string, enabled: boolean) {
  // The server said the sudo terminal is not offered to this user: never asked again.
  const [unavailable, setUnavailable] = useState(false)
  const query = useData<SudoRequest[]>(SUDO_REQUESTS, () => sudoApi.list(), {
    enabled: enabled && !unavailable,
    poll: POLL_MS,
    // Asked again by the next announcement or poll: a retry would only delay the answer.
    retry: false,
  })
  if (query.error instanceof SudoUnavailableError && !unavailable) setUnavailable(true)
  useEffect(() => {
    if (!enabled) setUnavailable(false)
  }, [enabled])
  const available = enabled && !unavailable
  const requests = useMemo(
    () => (available && query.data ? requestsForSession(query.data, hostId, sessionName) : NONE),
    [available, query.data, hostId, sessionName],
  )
  const error = query.isError && !unavailable ? errorText(query.error, 'Demandes sudo indisponibles.') : ''
  return { requests, available, error, refresh: () => query.refetch().then(() => undefined) }
}
