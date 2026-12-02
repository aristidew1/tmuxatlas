import { createContext, useCallback, useContext, useMemo, useState, type ReactNode } from 'react'
import { queryClient, useData } from '../lib/query'
import type { MonitorCLIAccount, MonitorCLIUser } from '../components/monitoring/types'

export interface CLIQuotasContextValue {
  accounts: MonitorCLIAccount[]
  users: MonitorCLIUser[]
  collectedAt: number | null
  loading: boolean
  refreshing: boolean
  supported: boolean
  refresh: (force?: boolean) => Promise<void>
}

const defaultValue: CLIQuotasContextValue = {
  accounts: [],
  users: [],
  collectedAt: null,
  loading: false,
  refreshing: false,
  supported: false,
  refresh: async () => {},
}

const CLIQuotasContext = createContext<CLIQuotasContextValue>(defaultValue)

interface CLIQuotasPayload {
  cli_accounts?: MonitorCLIAccount[] | null
  cli_users?: MonitorCLIUser[] | null
  collected_at?: number
}

interface CLIQuotas {
  accounts: MonitorCLIAccount[]
  users: MonitorCLIUser[]
  collectedAt: number | null
}

class Unsupported extends Error {}

export const CLI_QUOTAS = ['quotas', 'cli'] as const

async function fetchCLIQuotas(force: boolean, signal?: AbortSignal): Promise<CLIQuotas> {
  const res = await fetch(`/api/cli-quotas${force ? '?refresh=1' : ''}`, { signal, cache: 'no-store' })
  if (res.status === 404) throw new Unsupported()
  if (!res.ok) throw new Error(String(res.status))
  const data = (await res.json()) as CLIQuotasPayload
  return { accounts: data.cli_accounts ?? [], users: data.cli_users ?? [], collectedAt: data.collected_at ?? null }
}

const NO_ACCOUNTS: MonitorCLIAccount[] = []
const NO_USERS: MonitorCLIUser[] = []

/**
 * The quotas of the CLI accounts, read every 30 s while the tab is visible: the server reads
 * them from the CLIs on its own schedule. A server without quotas is asked once.
 */
export function CLIQuotasProvider({ children }: { children: ReactNode }) {
  const [refreshing, setRefreshing] = useState(false)
  const [unsupported, setUnsupported] = useState(false)
  const query = useData<CLIQuotas>(CLI_QUOTAS, signal => fetchCLIQuotas(false, signal), {
    enabled: !unsupported,
    always: 30_000,
    retry: false,
  })
  if (query.error instanceof Unsupported && !unsupported) setUnsupported(true)

  const refresh = useCallback(async (force = true) => {
    if (force) setRefreshing(true)
    try {
      await queryClient.cancelQueries({ queryKey: CLI_QUOTAS })
      queryClient.setQueryData(CLI_QUOTAS, await fetchCLIQuotas(force))
      setUnsupported(false)
    } catch (error) {
      if (error instanceof Unsupported) setUnsupported(true)
    } finally {
      setRefreshing(false)
    }
  }, [])

  const value = useMemo<CLIQuotasContextValue>(
    () => ({
      accounts: query.data?.accounts ?? NO_ACCOUNTS,
      users: query.data?.users ?? NO_USERS,
      collectedAt: query.data?.collectedAt ?? null,
      loading: !unsupported && query.isPending,
      refreshing,
      supported: !unsupported,
      refresh,
    }),
    [query.data, query.isPending, unsupported, refreshing, refresh],
  )

  return <CLIQuotasContext.Provider value={value}>{children}</CLIQuotasContext.Provider>
}

export function useCLIQuotas(): CLIQuotasContextValue {
  return useContext(CLIQuotasContext)
}

export { CLIQuotasContext }
