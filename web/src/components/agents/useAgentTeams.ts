import { useData } from '../../lib/query'
import type { AgentTeam, AgentTeamsResponse } from './types'

const POLL_MS = 3000
export const AGENT_TEAMS = ['agent-teams', 'list'] as const
const NONE: AgentTeam[] = []

export type AgentTeamsStatus = 'loading' | 'ready' | 'forbidden' | 'error'

class Forbidden extends Error {}

async function fetchTeams(signal: AbortSignal): Promise<AgentTeam[]> {
  const res = await fetch('/api/agent-teams', { cache: 'no-store', signal })
  if (res.status === 401 || res.status === 403) throw new Forbidden()
  if (!res.ok) throw new Error(String(res.status))
  const body = (await res.json()) as AgentTeamsResponse
  return body.teams ?? []
}

/**
 * Reads GET /api/agent-teams (admin only). The teams are files the agents write themselves:
 * they stay polled, and the page opens on what the cache already holds. Polling pauses while the
 * tab is hidden.
 */
export function useAgentTeams() {
  const query = useData<AgentTeam[]>(AGENT_TEAMS, fetchTeams, { always: POLL_MS, retry: false })
  const status: AgentTeamsStatus =
    query.error instanceof Forbidden ? 'forbidden' : query.data ? 'ready' : query.isError ? 'error' : 'loading'
  return { teams: query.data ?? NONE, status, failed: query.isError }
}
