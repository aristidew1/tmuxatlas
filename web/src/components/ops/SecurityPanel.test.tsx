import { cleanup, render, screen, within } from '@testing-library/react'
import { afterEach, describe, expect, it } from 'vitest'
import { OpsView } from './OpsPage'
import { SecurityPanel } from './SecurityPanel'
import type { OpsSecurity, OpsSecurityCheck } from './types'
import { FIXED_NOW_MS, freezeClock } from '../../test/clock'

const now = Math.floor(FIXED_NOW_MS / 1000)

function check(id: string, status: OpsSecurityCheck['status'], extra: Partial<OpsSecurityCheck> = {}): OpsSecurityCheck {
  return { id, category: 'ssh', title: `Titre ${id}`, status, detail: `constat ${id}`, advice: `conseil ${id}`, ...extra }
}

function security(overrides: Partial<OpsSecurity> = {}): OpsSecurity {
  return {
    available: true, generated_at: now - 1800, age_seconds: 1800, stale: false, host: 'srv',
    total: 4, ok: 1, warn: 1, fail: 1, unknown: 1, tone: 'critical',
    checks: [check('os_support', 'fail'), check('exposed_ports', 'warn'), check('firewall', 'unknown'), check('apparmor', 'ok')],
    ...overrides,
  }
}

// The relative times shown ("il y a 10 s") are computed from a clock that does not
// move while the test runs.
freezeClock()

describe('SecurityPanel', () => {
  afterEach(cleanup)

  it('montre le score, la date et les vérifications dans l’ordre reçu, avec constat et conseil', () => {
    render(<SecurityPanel security={security()} />)
    const panel = screen.getByRole('region', { name: 'Sécurité du serveur' })
    expect(panel).toHaveTextContent('1/4 vérifications OK')
    expect(panel).toHaveTextContent('Rapport de srv')
    expect(panel).toHaveTextContent('il y a 30 min')
    expect(panel).not.toHaveTextContent('périmé')
    const rows = within(screen.getByRole('list', { name: 'Vérifications de sécurité' })).getAllByRole('listitem')
    expect(rows.map(r => r.textContent)).toEqual([
      expect.stringContaining('échecTitre os_support'),
      expect.stringContaining('à surveillerTitre exposed_ports'),
      expect.stringContaining('inconnuTitre firewall'),
      expect.stringContaining('okTitre apparmor'),
    ])
    expect(rows[0]).toHaveTextContent('constat os_support')
    expect(rows[0]).toHaveTextContent('conseil os_support')
    // A check that is fine needs no advice.
    expect(rows[3]).toHaveTextContent('constat apparmor')
    expect(rows[3]).not.toHaveTextContent('conseil apparmor')
  })

  it('met en évidence un rapport périmé et un échec devenu inconnu', () => {
    render(
      <SecurityPanel
        security={security({
          stale: true, generated_at: now - 4 * 3600,
          checks: [check('ssh_root_login', 'unknown', { last_known_fail: true })],
        })}
      />,
    )
    expect(screen.getByText(/périmé, l’audit horaire ne tourne plus/)).toBeInTheDocument()
    expect(screen.getByText(/Dernier état connu : en échec/)).toBeInTheDocument()
  })

  it('explique l’installation quand il n’y a pas encore de rapport', () => {
    render(
      <SecurityPanel
        security={{ available: false, error: 'fichier de statut absent', stale: false, total: 0, ok: 0, warn: 0, fail: 0, unknown: 0, tone: 'neutral', checks: [] }}
      />,
    )
    const panel = screen.getByRole('region', { name: 'Sécurité du serveur' })
    expect(panel).toHaveTextContent('Aucun rapport : fichier de statut absent')
    expect(panel).toHaveTextContent('docs/securite-serveur.md')
    expect(panel).not.toHaveTextContent('vérifications OK')
  })

  it('apparaît dans la page des ops', () => {
    render(
      <OpsView
        data={{
          configured: true,
          containers: { available: true, collected_at: now, stale: false, docker_ok: true, items: [] },
          security: security(),
          alerts: [],
        }}
      />,
    )
    expect(screen.getByRole('region', { name: 'Sécurité du serveur' })).toBeInTheDocument()
  })
})
