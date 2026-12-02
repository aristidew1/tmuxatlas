import { useEffect, useMemo, useState } from 'react'
import { ArrowRightLeft, Sparkles } from 'lucide-react'
import { fetchConversationSwitch, switchConversation, type ConversationSwitchOptions, type ConversationTarget } from '../lib/sessionApi'
import { RuntimeAPIError } from '../lib/runtimeApi'
import { useCLIQuotas } from '../hooks/useCLIQuotas'
import {
  findLiveAccountForSession,
  formatResetCountdown,
  getAccountQuotaSummary,
  getCLIMeta,
  rankSwitchProfiles,
  type RankedSwitchProfile,
} from '../lib/cliMeta'
import { Button, Dialog } from './ui'

const providerLabel = { claude: 'Claude Code', codex: 'Codex', agy: 'Antigravity (AGY)' }

interface Props {
  target: ConversationTarget
  onClose: () => void
  onResume: () => void
}

function ProfileCard({
  item,
  selected,
  disabled,
  onSelect,
}: {
  item: RankedSwitchProfile
  selected: boolean
  disabled: boolean
  onSelect: () => void
}) {
  const { profile, quota, recommended, recommendationReason } = item
  const meta = getCLIMeta(profile.provider)
  const remaining = quota?.remainingPercent
  const reset = quota?.resetsAt ? formatResetCountdown(quota.resetsAt) : ''
  const barColor =
    quota?.tier === 'critical'
      ? 'var(--destructive)'
      : quota?.tier === 'warning'
        ? 'var(--warning)'
        : meta.color

  return (
    <button
      type="button"
      disabled={disabled}
      onClick={onSelect}
      className={`ui-focus-ring flex w-full flex-col gap-1.5 rounded-lg border p-2.5 text-left transition-all ${
        selected
          ? 'border-primary bg-primary/12 shadow-sm'
          : recommended
            ? 'border-primary/40 bg-card hover:border-primary/65 hover:bg-secondary/60'
            : 'border-border/70 bg-input/60 hover:border-border hover:bg-secondary/50'
      }`}
    >
      <div className="flex items-center justify-between gap-2">
        <div className="flex min-w-0 items-center gap-2">
          <span
            className="h-2 w-2 shrink-0 rounded-full"
            style={{ background: meta.color }}
            aria-hidden="true"
          />
          <span className="truncate text-xs font-semibold text-foreground">
            {providerLabel[profile.provider]} · {profile.name}
          </span>
          {profile.person && profile.person !== profile.name && (
            <span className="truncate text-2xs text-muted-foreground">({profile.person})</span>
          )}
        </div>
        <div className="flex shrink-0 items-center gap-1.5">
          {recommended && (
            <span className="inline-flex items-center gap-1 rounded-full border border-primary/40 bg-primary/15 px-1.5 py-0.5 text-[10px] font-semibold text-primary">
              <Sparkles size={9} aria-hidden />
              Recommandé
            </span>
          )}
          {remaining !== null && remaining !== undefined && (
            <span
              className={`font-mono text-2xs font-semibold tabular-nums ${
                quota?.tier === 'critical'
                  ? 'text-destructive'
                  : quota?.tier === 'warning'
                    ? 'text-warning'
                    : 'text-foreground'
              }`}
            >
              {Math.round(remaining)}% libre
            </span>
          )}
        </div>
      </div>

      {quota && (
        <div className="flex items-center gap-2">
          <div className="h-1 flex-1 overflow-hidden rounded-full bg-secondary">
            <div
              className="h-full rounded-full transition-all"
              style={{
                width: `${remaining !== null && remaining !== undefined ? (remaining === 0 ? 0 : Math.max(4, Math.min(100, remaining))) : 100}%`,
                background: barColor,
              }}
            />
          </div>
          <span className="shrink-0 text-[10px] text-muted-foreground tabular-nums">
            {quota.tier === 'critical'
              ? reset
                ? `Saturé · reset ${reset}`
                : 'Saturé'
              : recommendationReason || (reset ? `Reset ${reset}` : 'Disponible')}
          </span>
        </div>
      )}
    </button>
  )
}

export function ConversationSwitchDialog({ target, onClose, onResume }: Props) {
  const [options, setOptions] = useState<ConversationSwitchOptions | null>(null)
  const [profileId, setProfileId] = useState('')
  const [error, setError] = useState('')
  const [busy, setBusy] = useState(false)
  const { accounts: cliAccounts } = useCLIQuotas()
  const profile = options?.profiles.find(candidate => candidate.id === profileId)

  useEffect(() => {
    const controller = new AbortController()
    void fetchConversationSwitch(target, controller.signal)
      .then(result => {
        if (!controller.signal.aborted) setOptions(result)
      })
      .catch(err => {
        if (!controller.signal.aborted) setError(err instanceof Error ? err.message : 'Reprise indisponible.')
      })
    return () => controller.abort()
  }, [target])

  const ranked = useMemo(() => {
    if (!options) return []
    return rankSwitchProfiles(options.profiles, cliAccounts, options.provider)
  }, [cliAccounts, options])

  const bestCandidate = useMemo(() => ranked.find(item => item.recommended) ?? null, [ranked])
  const nativeProfiles = useMemo(() => ranked.filter(item => item.sameProvider), [ranked])
  const crossProfiles = useMemo(() => ranked.filter(item => !item.sameProvider), [ranked])

  const sourceAccount = useMemo(
    () => (options ? findLiveAccountForSession(cliAccounts, target.session, options.provider) : null),
    [cliAccounts, options, target.session],
  )
  const sourceQuota = sourceAccount ? getAccountQuotaSummary(sourceAccount) : null

  const submit = async () => {
    if (!options || !profile || busy) return
    setError('')
    setBusy(true)
    try {
      await switchConversation(target, options.conversation, profile.id)
      onResume()
    } catch (err) {
      setError(err instanceof RuntimeAPIError ? err.serverMessage || err.message : 'Impossible d’ouvrir la reprise.')
      setBusy(false)
    }
  }

  return (
    <Dialog
      open
      onOpenChange={open => {
        if (!open && !busy) onClose()
      }}
      title="Switch"
      description="Reprenez cette conversation dans un autre compte ou CLI. La fenêtre source reste accessible."
      footer={(
        <>
          <Button variant="secondary" onClick={onClose} disabled={busy}>Annuler</Button>
          <Button variant="primary" onClick={submit} disabled={!profile} loading={busy}>Reprendre</Button>
        </>
      )}
    >
      {error && <p role="alert" className="text-sm text-destructive">{error}</p>}
      {!options && !error && <p role="status" className="text-sm text-muted-foreground">Recherche des comptes disponibles…</p>}
      {options && options.profiles.length === 0 && (
        <p className="text-sm text-muted-foreground">Aucun autre compte CLI connecté n’est disponible sur cet hôte.</p>
      )}
      {options && options.profiles.length > 0 && (
        <div className="mt-2 space-y-3">
          {/* Source Banner */}
          <div className="flex items-center justify-between gap-2 rounded-lg border border-border/70 bg-input/70 px-3 py-2 text-xs">
            <div className="flex min-w-0 items-center gap-2">
              <span
                className="atlas-cli-chip"
                style={{ '--cli-color': getCLIMeta(options.provider).color } as React.CSSProperties}
              >
                {providerLabel[options.provider]}
              </span>
              <span className="truncate font-medium text-foreground">{target.session}</span>
            </div>
            {sourceAccount && (
              <span className="shrink-0 text-2xs text-muted-foreground tabular-nums">
                {sourceAccount.name}
                {sourceQuota?.remainingPercent !== null && sourceQuota?.remainingPercent !== undefined
                  ? ` · ${Math.round(sourceQuota.remainingPercent)}% libre`
                  : ''}
              </span>
            )}
          </div>

          {/* 1-click Smart Recommendation shortcut */}
          {bestCandidate && profileId !== bestCandidate.profile.id && (
            <button
              type="button"
              disabled={busy}
              onClick={() => setProfileId(bestCandidate.profile.id)}
              className="ui-focus-ring flex w-full items-center justify-between gap-2 rounded-lg border border-primary/35 bg-primary/10 px-3 py-2 text-xs text-primary transition-colors hover:bg-primary/16"
            >
              <span className="flex items-center gap-1.5 font-medium">
                <Sparkles size={13} aria-hidden />
                Choisir le meilleur compte ({bestCandidate.profile.name})
              </span>
              <span className="text-2xs opacity-85">{bestCandidate.recommendationReason}</span>
            </button>
          )}

          {/* Accessible synchronized combobox (preserved contract) */}
          <label className="block text-xs text-muted-foreground">
            Compte de destination
            <select
              value={profileId}
              onChange={event => setProfileId(event.target.value)}
              disabled={busy}
              className="ui-focus-ring mt-1 min-h-11 w-full rounded-lg border border-border bg-input px-3 text-sm text-foreground"
            >
              <option value="" disabled>Choisir un compte</option>
              {options.profiles.map(candidate => (
                <option key={candidate.id} value={candidate.id}>
                  {providerLabel[candidate.provider]} · {candidate.name}{candidate.person && candidate.person !== candidate.name ? ` (${candidate.person})` : ''}
                </option>
              ))}
            </select>
          </label>

          {/* Ranked interactive cards */}
          <div className="max-h-56 space-y-2.5 overflow-y-auto pr-0.5">
            {nativeProfiles.length > 0 && (
              <div className="space-y-1.5">
                <div className="flex items-center gap-1.5 text-[11px] font-semibold uppercase tracking-wider text-muted-foreground">
                  <ArrowRightLeft size={11} aria-hidden />
                  Reprise native ({providerLabel[options.provider]})
                </div>
                {nativeProfiles.map(item => (
                  <ProfileCard
                    key={item.profile.id}
                    item={item}
                    selected={profileId === item.profile.id}
                    disabled={busy}
                    onSelect={() => setProfileId(item.profile.id)}
                  />
                ))}
              </div>
            )}
            {crossProfiles.length > 0 && (
              <div className="space-y-1.5">
                <div className="flex items-center gap-1.5 text-[11px] font-semibold uppercase tracking-wider text-muted-foreground">
                  <ArrowRightLeft size={11} aria-hidden />
                  Transfert vers un autre CLI
                </div>
                {crossProfiles.map(item => (
                  <ProfileCard
                    key={item.profile.id}
                    item={item}
                    selected={profileId === item.profile.id}
                    disabled={busy}
                    onSelect={() => setProfileId(item.profile.id)}
                  />
                ))}
              </div>
            )}
          </div>

          {profile && (
            <p className="rounded-lg border border-border/60 bg-input/50 px-3 py-2 text-xs text-muted-foreground">
              {profile.provider === options.provider
                ? profile.provider === 'agy'
                  ? 'Le CLI rouvre la conversation native complète (base, artefacts et historique) dans ce compte.'
                  : 'Le CLI rouvre l’historique natif complet dans une nouvelle branche de la conversation.'
                : 'Le CLI de destination ouvrira une nouvelle conversation avec l’historique complet (échanges, outils, résultats et contexte).'}
            </p>
          )}
        </div>
      )}
    </Dialog>
  )
}
