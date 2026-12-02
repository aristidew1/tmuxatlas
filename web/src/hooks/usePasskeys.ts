import { passkeyError } from './useAuth'
import { useCallback, useState } from 'react'
import { patch, useData, write } from '../lib/query'
import { registerPasskey, responseError } from '../lib/webauthn'

export interface PasskeyMetadata {
  id: string
  label: string
  created_at: string
  last_used_at?: string
}

export const PASSKEYS = ['auth', 'passkeys'] as const
const NONE: PasskeyMetadata[] = []

async function fetchPasskeys(signal?: AbortSignal): Promise<PasskeyMetadata[]> {
  const response = await fetch('/api/auth/passkeys', { signal })
  if (!response.ok) throw new Error(await responseError(response, 'Impossible de charger les passkeys'))
  const body = await response.json()
  return body.passkeys || []
}

/** The passkeys of the account. A rename or a removal shows at once; a refusal puts the list back. */
export function usePasskeys() {
  const query = useData<PasskeyMetadata[]>(PASSKEYS, fetchPasskeys)
  const [pending, setPending] = useState<string | null>(null)
  const [actionError, setError] = useState<string | null>(null)
  const refetch = query.refetch
  const refresh = useCallback(async () => {
    await refetch()
  }, [refetch])

  const add = useCallback(
    async (label: string) => {
      setPending('add')
      setError(null)
      try {
        await registerPasskey('', label.trim())
        await refresh()
        return true
      } catch (cause) {
        setError(passkeyError(cause, 'Impossible d’ajouter la passkey'))
        return false
      } finally {
        setPending(null)
      }
    },
    [refresh],
  )

  const change = useCallback(async (id: string, apply: (list: PasskeyMetadata[]) => PasskeyMetadata[], init: RequestInit, failure: string) => {
    setPending(id)
    setError(null)
    try {
      await write({
        keys: [PASSKEYS],
        scope: `passkey-${id}`,
        apply: () => patch<PasskeyMetadata[]>(PASSKEYS, apply),
        send: async () => {
          const response = await fetch(`/api/auth/passkeys/${encodeURIComponent(id)}`, init)
          if (!response.ok) throw new Error(await responseError(response, failure))
        },
      })
      return true
    } catch (cause) {
      setError(passkeyError(cause, failure))
      return false
    } finally {
      setPending(null)
    }
  }, [])

  const rename = useCallback(
    (id: string, label: string) =>
      change(
        id,
        list => list.map(item => (item.id === id ? { ...item, label } : item)),
        { method: 'PATCH', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify({ label }) },
        'Impossible de renommer la passkey',
      ),
    [change],
  )

  const remove = useCallback(
    (id: string) => change(id, list => list.filter(item => item.id !== id), { method: 'DELETE' }, 'Impossible de supprimer la passkey'),
    [change],
  )

  const error = actionError ?? (query.isError ? passkeyError(query.error, 'Impossible de charger les passkeys') : null)
  return { passkeys: query.data ?? NONE, loading: query.isPending, pending, error, refresh, add, rename, remove }
}
