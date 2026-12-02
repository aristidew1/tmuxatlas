import { StatusBadge, toneColor, type Tone } from '../monitoring/primitives'
import { formatRelative } from '../monitoring/format'
import type { OpsSecurity, OpsSecurityCheck, OpsSecurityStatus } from './types'

const statusView: Record<OpsSecurityStatus, { tone: Tone; label: string }> = {
  fail: { tone: 'critical', label: 'échec' },
  warn: { tone: 'warning', label: 'à surveiller' },
  unknown: { tone: 'neutral', label: 'inconnu' },
  ok: { tone: 'ok', label: 'ok' },
}

function CheckRow({ check }: { check: OpsSecurityCheck }) {
  const view = statusView[check.status] ?? statusView.unknown
  const ok = check.status === 'ok'
  return (
    <li className="flex flex-col gap-1 px-3 py-2.5 sm:flex-row sm:gap-3">
      <div className="w-28 shrink-0 pt-px">
        <StatusBadge tone={view.tone} label={view.label} />
      </div>
      <div className="min-w-0 flex-1 text-xs leading-relaxed">
        <div className="font-medium text-foreground">{check.title}</div>
        <p className={ok ? 'break-words text-muted-foreground' : 'break-words'}>{check.detail}</p>
        {check.last_known_fail && (
          <p className="text-2xs" style={{ color: toneColor.critical }}>
            Dernier état connu : en échec. L’alerte reste active tant que la vérification n’est pas repassée.
          </p>
        )}
        {!ok && check.advice && <p className="mt-1 break-words text-muted-foreground">→ {check.advice}</p>}
      </div>
    </li>
  )
}

export function SecurityPanel({ security }: { security: OpsSecurity }) {
  const checks = security.checks ?? []
  const generated = security.generated_at ? new Date(security.generated_at * 1000).toLocaleString('fr-FR') : undefined
  return (
    <section className="mb-6" aria-label="Sécurité du serveur">
      <h2 className="mb-1 flex flex-wrap items-center gap-2 text-sm font-medium">
        Sécurité du serveur
        {security.available && (
          <StatusBadge tone={security.tone} label={`${security.ok}/${security.total} vérifications OK`} />
        )}
      </h2>
      {security.available ? (
        <>
          <p className="mb-3 text-2xs text-muted-foreground">
            Rapport{security.host ? ` de ${security.host}` : ''} du {generated} ({formatRelative(security.generated_at)})
            {security.stale && (
              <span style={{ color: toneColor.critical }}> — périmé, l’audit horaire ne tourne plus</span>
            )}
            {security.error && <span style={{ color: toneColor.warning }}> — lecture en échec : {security.error}</span>}
          </p>
          <ul
            className="divide-y divide-border rounded-lg border border-border bg-card"
            aria-label="Vérifications de sécurité"
          >
            {checks.map(c => (
              <CheckRow key={c.id} check={c} />
            ))}
          </ul>
        </>
      ) : (
        <p className="text-xs text-muted-foreground">
          Aucun rapport{security.error ? ` : ${security.error}` : ''}. Installe{' '}
          <code>contrib/ops/security-audit.sh</code> et son timer système, voir <code>docs/securite-serveur.md</code>.
        </p>
      )}
    </section>
  )
}
