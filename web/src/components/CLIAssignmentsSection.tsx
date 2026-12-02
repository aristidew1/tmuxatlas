import { useMemo, useState } from 'react'
import { Terminal, User } from 'lucide-react'
import {
  fetchAdminUsers,
  fetchCLIAssignments,
  setCLIAssignment,
  type AccountUser,
  type CLIPersonAssignment,
} from '../lib/accountsApi'
import { errorText, patch, queryClient, useData, usePendingMarks, write } from '../lib/query'

export const CLI_ASSIGNMENTS = ['accounts', 'cli-assignments'] as const
const NO_PERSONS: CLIPersonAssignment[] = []
const NO_USERS: AccountUser[] = []

const CLI_LABELS: Record<string, string> = { claude: 'Claude', codex: 'Codex', agy: 'Antigravity' }

interface CLIAssignmentsSectionProps {
  users?: AccountUser[]
}

/**
 * Admin section that links each ai-accounts CLI person (Aris, Aris2, Nolwenn…)
 * to a TmuxAtlas account.
 */
export function CLIAssignmentsSection({ users }: CLIAssignmentsSectionProps) {
  const needsUsersFetch = users === undefined
  // Shown at once from the cache when already opened; the accounts are shared with the page above.
  const personsQuery = useData<CLIPersonAssignment[]>(CLI_ASSIGNMENTS, () => fetchCLIAssignments())
  const usersQuery = useData<AccountUser[]>(['accounts', 'users'], () => fetchAdminUsers(), { enabled: needsUsersFetch })
  const persons = personsQuery.data ?? NO_PERSONS
  const loading = personsQuery.isPending || (needsUsersFetch && usersQuery.isPending)
  const loadFailure = personsQuery.error ?? (needsUsersFetch ? usersQuery.error : null)
  const loadError = loadFailure ? errorText(loadFailure, 'Impossible de charger les sessions CLI.') : null
  const [mutationError, setMutationError] = useState<string | null>(null)
  const pending = usePendingMarks()

  const effectiveUsers = users ?? usersQuery.data ?? NO_USERS
  const usersById = useMemo(() => new Map(effectiveUsers.map(user => [user.id, user])), [effectiveUsers])

  // The choice shows at once; a refusal puts the previous owner back and says why.
  const handleChange = (person: string, owner: string) => {
    setMutationError(null)
    return write({
      keys: [CLI_ASSIGNMENTS],
      mark: `cli-assignment:${person}`,
      scope: `cli-assignment:${person}`,
      apply: () => patch<CLIPersonAssignment[]>(CLI_ASSIGNMENTS, list => list.map(entry => (entry.person === person ? { ...entry, owner: owner || null } : entry))),
      send: () => setCLIAssignment(person, owner),
      settled: true,
      onSaved: next => queryClient.setQueryData(CLI_ASSIGNMENTS, next),
      onFailed: err => setMutationError(errorText(err, 'Impossible d’assigner la session CLI.')),
    }).catch(() => undefined)
  }

  return (
    <section id="cli" aria-labelledby="admin-cli-heading" className="atlas-surface rounded-xl p-4 sm:p-5 scroll-mt-4">
      <h2 id="admin-cli-heading" className="text-sm font-medium text-foreground">
        Sessions CLI ({persons.length})
      </h2>
      <p className="mt-1 text-xs text-muted-foreground">
        Associez chaque session CLI (comptes Claude, Codex, Antigravity) à un compte TmuxAtlas pour pouvoir
        filtrer le monitoring par utilisateur.
      </p>
      {mutationError && (
        <p
          role="alert"
          className="mt-3 rounded border border-destructive/40 bg-destructive/10 px-3 py-2 text-xs text-destructive"
        >
          {mutationError}
        </p>
      )}
      {!mutationError && loadError && (
        <p
          role="status"
          className="mt-3 rounded border border-destructive/40 bg-destructive/10 px-3 py-2 text-xs text-destructive"
        >
          {loadError}
        </p>
      )}
      {loading ? (
        <p className="mt-4 text-xs text-muted-foreground">Chargement des sessions CLI…</p>
      ) : persons.length === 0 ? (
        <p className="mt-4 text-xs text-muted-foreground">Aucune session CLI trouvée sur cet hôte.</p>
      ) : (
        <div className="mt-4 divide-y divide-border">
          {persons.map(entry => {
            const owner = entry.owner ? usersById.get(entry.owner) : undefined
            const selectId = `cli-assign-${entry.person}`
            return (
              <div
                key={entry.person}
                data-testid={`admin-cli-row-${entry.person}`}
                className="flex flex-col gap-3 py-3 sm:flex-row sm:items-center sm:justify-between"
              >
                <div className="min-w-0 space-y-1">
                  <div className="flex flex-wrap items-center gap-2">
                    <Terminal size={14} aria-hidden="true" className="shrink-0 text-muted-foreground" />
                    <span className="font-medium text-foreground">{entry.person}</span>
                    {owner ? (
                      <span className="inline-flex items-center gap-1 rounded bg-secondary px-1.5 py-0.5 text-2xs text-muted-foreground">
                        <User size={12} aria-hidden="true" />
                        <span>{owner.username}</span>
                      </span>
                    ) : (
                      <span className="rounded bg-muted px-1.5 py-0.5 text-2xs text-muted-foreground">
                        Non assignée
                      </span>
                    )}
                    {entry.missing && (
                      <span className="rounded bg-destructive/15 px-1.5 py-0.5 text-2xs text-destructive">
                        Introuvable sur cet hôte
                      </span>
                    )}
                  </div>
                  {entry.profiles.length > 0 && (
                    <div className="flex flex-wrap gap-1.5">
                      {entry.profiles.map(profile => (
                        <span
                          key={`${profile.cli}/${profile.name}`}
                          title={profile.account || profile.name}
                          className={`rounded px-1.5 py-0.5 text-2xs ${
                            profile.connected ? 'bg-success/15 text-success' : 'bg-muted text-muted-foreground'
                          }`}
                        >
                          {CLI_LABELS[profile.cli] ?? profile.cli}
                          {profile.connected ? '' : ' · déconnecté'}
                        </span>
                      ))}
                    </div>
                  )}
                </div>
                <div className="flex flex-wrap items-center gap-2">
                  <label htmlFor={selectId} className="sr-only">
                    Assigner la session CLI {entry.person} à un compte
                  </label>
                  <select
                    id={selectId}
                    aria-label={`Assigner la session CLI ${entry.person} à un compte`}
                    value={entry.owner && usersById.has(entry.owner) ? entry.owner : ''}
                    disabled={pending.is(`cli-assignment:${entry.person}`)}
                    onChange={event => void handleChange(entry.person, event.target.value)}
                    className="ui-focus-ring min-h-11 rounded border border-border bg-input px-2.5 text-xs text-foreground"
                  >
                    <option value="">Non assignée</option>
                    {effectiveUsers.map(user => (
                      <option key={user.id} value={user.id}>
                        {user.username}
                        {user.disabled ? ' (désactivé)' : ''}
                      </option>
                    ))}
                  </select>
                </div>
              </div>
            )
          })}
        </div>
      )}
    </section>
  )
}
