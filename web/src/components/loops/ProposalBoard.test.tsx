import { cleanup, render, screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { ProposalBoard } from './ProposalBoard'
import { LoopsPage } from './LoopsPage'
import type { LoopItem, Proposal } from './loopsApi'

type Call = { url: string; body?: Record<string, unknown> }
let calls: Call[] = []

function json(body: unknown, status = 200) {
  return new Response(JSON.stringify(body), { status, headers: { 'Content-Type': 'application/json' } })
}

function proposal(over: Partial<Proposal>): Proposal {
  return {
    id: 'p0',
    number: 0,
    kind: 'bug',
    title: 'Sans titre',
    problem: 'Un problème',
    importance: 3,
    stage: 'found',
    status: 'pending',
    found_by: 'claude:Aris',
    created_at: '2026-11-27T10:00:00Z',
    updated_at: '2026-11-27T10:00:00Z',
    ...over,
  }
}

function makeLoop(over: Partial<LoopItem> = {}): LoopItem {
  return {
    id: 'loop-p',
    name: 'Voyagio · propositions',
    project_dir: '/root/Project/Atelier/Project/Voyagio',
    work_dir: '/data/loops/worktrees/loop-p/exploration',
    branch: 'atlas/voyagio-loop/acceptees',
    cli: 'claude',
    person: 'Aris',
    prompt: 'Missions : Trouver et corriger des bugs.',
    mode: 'proposals',
    verify_command: 'npm ci && npm test',
    max_iterations: 0,
    delay_seconds: 0,
    auto_approve: true,
    use_worktree: false,
    stop_when_done: false,
    status: 'running',
    phase: 'fixing',
    current_iteration: 4,
    active_worker_id: 'codex:Nolwenn',
    active_proposal_id: 'p20',
    running: [{ key: 'p20', action: 'fix', proposal_id: 'p20', worker_id: 'codex:Nolwenn', phase: 'fixing', iteration: 4, started_at: '2026-11-27T10:00:00Z' }],
    rotation_mode: 'each',
    proposal: {
      missions: ['hunt'],
      auto_accept_leads: 4,
      max_waiting: 3,
      cross_review: true,
      quick_verify_command: 'npm test',
      integration_branch: 'atlas/voyagio-loop/acceptees',
    },
    workers: [
      { id: 'claude:Aris', cli: 'claude', person: 'Aris', enabled: true, paused: false, status: 'ready', run_count: 2 },
      { id: 'codex:Nolwenn', cli: 'codex', person: 'Nolwenn', enabled: true, paused: false, status: 'running', run_count: 1 },
      { id: 'agy:Aris', cli: 'agy', person: 'Aris', enabled: true, paused: false, status: 'rate_limited', run_count: 1 },
    ],
    proposals: [
      proposal({ id: 'p17', number: 17, title: 'Historique vide', importance: 2, stage: 'found', kind: 'ux' }),
      proposal({ id: 'p19', number: 19, title: 'Faute de frappe', importance: 1, stage: 'found', kind: 'ux' }),
      proposal({ id: 'p20', number: 20, title: 'Séances effacées à la déconnexion', importance: 5, stage: 'fixing', auto_approved: true, found_by: 'codex:Nolwenn' }),
      proposal({ id: 'p15', number: 15, title: 'Date décalée', importance: 3, stage: 'fixing' }),
      proposal({ id: 'p21', number: 21, title: 'Tests des macros', importance: 2, stage: 'fixing', paused: true, paused_reason: 'user' }),
      proposal({
        id: 'p12',
        number: 12,
        title: 'Minuteur qui continue',
        importance: 4,
        stage: 'decide',
        fixed_by: 'codex:Nolwenn',
        branch: 'atlas/voyagio-loop/p12-minuteur',
        files: [{ path: 'src/RestTimer.tsx', add: 6, del: 2 }],
        checks: { command: 'npm ci && npm test', output: '148 tests', passed: true },
        reviews: [{ by: 'claude:Aris', verdict: 'reserve', note: 'Le serveur reste à protéger.', at: '2026-11-27T10:05:00Z' }],
      }),
      proposal({ id: 'p14', number: 14, title: 'Fin de séance hors ligne', importance: 5, stage: 'decide', branch: 'atlas/voyagio-loop/p14-hors-ligne' }),
      proposal({ id: 'p11', number: 11, title: 'Calcul du 1RM', importance: 3, stage: 'done', status: 'accepted', merge_commit: 'abc', decided_at: '2026-11-27T09:00:00Z' }),
    ],
    created_at: '2026-11-27T08:00:00Z',
    updated_at: '2026-11-27T10:00:00Z',
    iterations: [],
    ...over,
  }
}

beforeEach(() => {
  calls = []
  vi.stubGlobal(
    'fetch',
    vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
      const url = typeof input === 'string' ? input : input.toString()
      const body = init?.body ? JSON.parse(String(init.body)) : undefined
      calls.push({ url, body })
      if (url.startsWith('/api/loops/proposal-diff')) {
        return json({ loop_id: 'loop-p', proposal_id: 'p12', diff: 'diff --git a/x b/x\n+ajout\n-retrait\n' })
      }
      if (url === '/api/loops/proposal' || url === '/api/loops/proposal-settings') return json(makeLoop())
      return json({ error: 'unexpected ' + url }, 404)
    }),
  )
})

afterEach(() => {
  cleanup()
  vi.unstubAllGlobals()
})

function renderBoard(loop = makeLoop()) {
  const onLoopUpdated = vi.fn()
  const onError = vi.fn()
  render(<ProposalBoard loop={loop} missionLabels={{ hunt: 'Trouver et corriger des bugs' }} onLoopUpdated={onLoopUpdated} onError={onError} />)
  return { onLoopUpdated, onError }
}

function column(name: string) {
  return within(screen.getByRole('region', { name }))
}

function titlesIn(name: string) {
  return column(name)
    .getAllByRole('article')
    .map(card => card.querySelector('span.leading-snug')?.textContent)
}

describe('ProposalBoard', () => {
  it('sorts every column by importance and shows queue, pause and work in progress', () => {
    renderBoard()
    expect(titlesIn('Pistes repérées')).toEqual(['Historique vide', 'Faute de frappe'])
    expect(titlesIn('Correctif en cours')).toEqual(['Séances effacées à la déconnexion', 'Date décalée', 'Tests des macros'])
    expect(titlesIn('À toi de décider')).toEqual(['Fin de séance hors ligne', 'Minuteur qui continue'])
    const fixing = column('Correctif en cours')
    expect(fixing.getByText('écrit')).toBeInTheDocument()
    expect(fixing.getByText(/en file · n° 1/)).toBeInTheDocument()
    expect(fixing.getByText('En pause, branche conservée')).toBeInTheDocument()
    expect(fixing.getByText('piste acceptée seule')).toBeInTheDocument()
    expect(column('À toi de décider').getByText('réserve en relecture')).toBeInTheDocument()
    expect(screen.getByText(/Codex CLI · Nolwenn écrit le correctif #20/)).toBeInTheDocument()
  })

  it('shows several agents at work at once and sets the parallel limit', async () => {
    const user = userEvent.setup()
    const onReconnect = vi.fn()
    const loop = makeLoop({
      running: [
        { key: 'p20', action: 'fix', proposal_id: 'p20', worker_id: 'codex:Nolwenn', phase: 'fixing', iteration: 4, started_at: '2026-11-27T10:00:00Z' },
        { key: 'p15', action: 'fix', proposal_id: 'p15', worker_id: 'claude:Aris', phase: 'verifying', iteration: 5, started_at: '2026-11-27T10:00:00Z' },
      ],
    })
    loop.workers = loop.workers!.map(w => (w.id === 'agy:Aris' ? { ...w, status: 'disconnected' as const, last_error: 'Compte agy · Aris déconnecté' } : w))
    render(<ProposalBoard loop={loop} missionLabels={{}} onLoopUpdated={vi.fn()} onError={vi.fn()} onReconnect={onReconnect} />)
    expect(screen.getByText(/2 agents au travail : Codex CLI · Nolwenn écrit le correctif #20 · Atlas teste le correctif #15/)).toBeInTheDocument()
    const fixing = column('Correctif en cours')
    expect(fixing.getByText('écrit')).toBeInTheDocument()
    expect(fixing.getByText('tests')).toBeInTheDocument()
    expect(screen.getByText(/AGY · Aris/).textContent).toContain('déconnecté')
    await user.click(screen.getByRole('button', { name: 'Reconnecter' }))
    expect(onReconnect).toHaveBeenCalledWith('agy', 'Aris')
    await user.selectOptions(screen.getByLabelText('Agents qui travaillent en même temps'), '2')
    await waitFor(() => expect(calls.find(c => c.url === '/api/loops/proposal-settings')?.body).toEqual({ id: 'loop-p', max_parallel: 2 }))
  })

  it('pauses the running action and resumes a paused one', async () => {
    const user = userEvent.setup()
    const { onLoopUpdated } = renderBoard()
    const running = column('Correctif en cours').getAllByRole('article')[0]
    await user.click(within(running).getByRole('button', { name: 'Pause' }))
    const paused = column('Correctif en cours').getAllByRole('article')[2]
    await user.click(within(paused).getByRole('button', { name: 'Reprendre' }))
    await waitFor(() => {
      const actions = calls.filter(c => c.url === '/api/loops/proposal').map(c => c.body)
      expect(actions).toEqual([
        { loop_id: 'loop-p', proposal_id: 'p20', action: 'pause' },
        { loop_id: 'loop-p', proposal_id: 'p21', action: 'resume' },
      ])
    })
    expect(onLoopUpdated).toHaveBeenCalledTimes(2)
  })

  it('approves leads below the threshold, ranks them and accepts proposals', async () => {
    const user = userEvent.setup()
    renderBoard()
    const lead = column('Pistes repérées').getAllByRole('article')[0]
    await user.click(within(lead).getByRole('button', { name: 'Corrige' }))
    await user.click(within(lead).getByRole('radio', { name: 'Importance 5 sur 5' }))
    const decide = column('À toi de décider').getAllByRole('article')[0]
    await user.click(within(decide).getByRole('button', { name: 'Accepter' }))
    await waitFor(() => {
      expect(calls.filter(c => c.url === '/api/loops/proposal').map(c => c.body)).toEqual([
        { loop_id: 'loop-p', proposal_id: 'p17', action: 'approve' },
        { loop_id: 'loop-p', proposal_id: 'p17', action: 'importance', importance: 5 },
        { loop_id: 'loop-p', proposal_id: 'p14', action: 'accept' },
      ])
    })
  })

  it('changes the auto-acceptance and the waiting limit live', async () => {
    const user = userEvent.setup()
    renderBoard()
    await user.click(screen.getByRole('radio', { name: 'Tout auto' }))
    await user.selectOptions(screen.getByLabelText('Seuil d’acceptation automatique'), '5')
    await user.selectOptions(screen.getByLabelText('Propositions à décider avant la pause du relais'), '1')
    await waitFor(() => {
      expect(calls.filter(c => c.url === '/api/loops/proposal-settings').map(c => c.body)).toEqual([
        { id: 'loop-p', auto_accept_leads: 1 },
        { id: 'loop-p', auto_accept_leads: 5 },
        { id: 'loop-p', max_waiting: 1 },
      ])
    })
  })

  it('opens a proposal with its diff, checks and review, then sends it back with a note', async () => {
    const user = userEvent.setup()
    renderBoard()
    const decide = column('À toi de décider').getAllByRole('article')[1]
    await user.click(within(decide).getByRole('button', { name: 'Voir' }))
    const sheet = await screen.findByRole('dialog')
    expect(within(sheet).getByText('Tests lancés par Atlas : réussis')).toBeInTheDocument()
    expect(within(sheet).getByText(/Relecture de Claude Code · Aris : avec réserve/)).toBeInTheDocument()
    expect(within(sheet).getByText(/Atlas lance « npm ci && npm test », puis un autre agent relit/)).toBeInTheDocument()
    expect(await within(sheet).findByText('+ajout')).toBeInTheDocument()
    expect(calls.some(c => c.url === '/api/loops/proposal-diff?id=loop-p&proposal=p12')).toBe(true)
    await user.click(within(sheet).getByRole('button', { name: 'Retoucher' }))
    await user.type(within(sheet).getByRole('textbox'), 'Protège aussi le serveur')
    await user.click(within(sheet).getByRole('button', { name: 'Renvoyer en retouche' }))
    await waitFor(() => {
      expect(calls.find(c => c.url === '/api/loops/proposal')?.body).toEqual({
        loop_id: 'loop-p',
        proposal_id: 'p12',
        action: 'retouch',
        note: 'Protège aussi le serveur',
      })
    })
    await waitFor(() => expect(screen.queryByRole('dialog')).not.toBeInTheDocument())
  })

  it('adds a standing instruction for every agent', async () => {
    const user = userEvent.setup()
    vi.stubGlobal(
      'fetch',
      vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
        calls.push({ url: String(input), body: init?.body ? JSON.parse(String(init.body)) : undefined })
        return json(makeLoop({ directives: [{ text: 'Ne touche pas à server/', at: '2026-11-27T10:00:00Z' }] }))
      }),
    )
    renderBoard(makeLoop({ directives: [{ text: 'Garde le style actuel', at: '2026-11-27T09:00:00Z' }] }))
    await user.click(screen.getByText('Consignes pour les agents (1)'))
    expect(screen.getByText('· Garde le style actuel')).toBeInTheDocument()
    await user.type(screen.getByLabelText('Nouvelle consigne pour les agents'), 'Ne touche pas à server/')
    await user.click(screen.getByRole('button', { name: 'Ajouter' }))
    await waitFor(() => expect(calls.find(c => c.url === '/api/loops/instruction')?.body).toEqual({ id: 'loop-p', text: 'Ne touche pas à server/' }))
    expect(screen.getByLabelText('Nouvelle consigne pour les agents')).toHaveValue('')
  })

  it('explains why the relay waits and shows errors from the server', async () => {
    const user = userEvent.setup()
    const loop = makeLoop({ phase: 'waiting_decision', active_proposal_id: '', active_worker_id: '' })
    loop.proposals = loop.proposals!.map(p => (p.stage === 'fixing' ? { ...p, stage: 'decide' as const } : p))
    vi.stubGlobal('fetch', vi.fn(async () => json({ error: 'conflit avec des propositions déjà acceptées' }, 409)))
    const { onError } = renderBoard(loop)
    expect(screen.getByText(/attendent ta décision \(limite 3\)/)).toBeInTheDocument()
    await user.click(within(column('À toi de décider').getAllByRole('article')[0]).getByRole('button', { name: 'Accepter' }))
    await waitFor(() => expect(onError).toHaveBeenCalledWith('conflit avec des propositions déjà acceptées'))
  })
})

describe('Proposals loop creation', () => {
  it('creates a proposals loop with missions, free text, relay order and guards', async () => {
    const user = userEvent.setup()
    const meta = {
      host_id: 'h',
      projects: [{ name: 'Atelier/Project/Voyagio', path: '/root/Project/Atelier/Project/Voyagio', is_git: true, branch: 'main' }],
      accounts: {
        claude: [{ id: 'c1', provider: 'claude', name: 'Aris Claude', person: 'Aris' }],
        codex: [{ id: 'x1', provider: 'codex', name: 'Nolwenn Codex', person: 'Nolwenn' }],
        agy: [],
      },
      clis: [
        { cli: 'claude', label: 'Claude Code', available: true },
        { cli: 'codex', label: 'Codex CLI', available: true },
        { cli: 'agy', label: 'Antigravity', available: false },
      ],
      presets: [],
      missions: [
        { id: 'improve', label: 'Améliorer le projet', description: '' },
        { id: 'hunt', label: 'Trouver et corriger des bugs', description: '' },
        { id: 'security', label: 'Sécurité', description: '' },
      ],
    }
    vi.stubGlobal(
      'fetch',
      vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
        const url = typeof input === 'string' ? input : input.toString()
        const body = init?.body ? JSON.parse(String(init.body)) : undefined
        calls.push({ url, body })
        if (url === '/api/loops/meta') return json(meta)
        if (url === '/api/loops') return json({ loops: [] })
        if (url.startsWith('/api/monitor')) {
          return json({ cli_accounts: [{ cli: 'codex', person: 'Nolwenn', windows: [{ used_percent: 40, window_minutes: 300 }] }] })
        }
        if (url === '/api/loops/create') return json(makeLoop({ id: 'new', proposals: [] }), 201)
        return json({ error: 'unexpected ' + url }, 404)
      }),
    )
    window.localStorage.clear()
    render(<LoopsPage sessions={[]} onOpenSession={vi.fn()} />)
    await user.click(await screen.findByRole('button', { name: 'Créer une boucle' }))
    const dialog = await screen.findByRole('dialog')
    expect(await within(dialog).findByText('60 % restant')).toBeInTheDocument()
    await user.click(within(dialog).getByRole('button', { name: /Sécurité/ }))
    await user.click(within(dialog).getByRole('button', { name: /Améliorer le projet/ }))
    await user.type(within(dialog).getByLabelText('Choix libre'), 'Fin de séance hors ligne')
    await user.click(within(dialog).getByRole('button', { name: 'Monter Codex CLI · Nolwenn' }))
    await user.selectOptions(within(dialog).getByDisplayValue('acceptées seules dès 4/5'), '5')
    await user.type(within(dialog).getByPlaceholderText('Ex. npm ci && npm test && npm run build'), 'npm test')
    await user.click(within(dialog).getByRole('button', { name: 'Lancer la boucle' }))
    await waitFor(() => {
      const create = calls.find(c => c.url === '/api/loops/create')
      expect(create?.body).toMatchObject({
        project_dir: '/root/Project/Atelier/Project/Voyagio',
        mode: 'proposals',
        rotation_mode: 'each',
        verify_command: 'npm test',
        continuous: true,
        max_iterations: 0,
        start_now: true,
        use_worktree: false,
        proposal: { missions: ['hunt', 'security'], free_text: 'Fin de séance hors ligne', auto_accept_leads: 5, max_waiting: 3, cross_review: true },
      })
      expect((create?.body?.workers as { cli: string }[]).map(w => w.cli)).toEqual(['codex', 'claude'])
    })
    expect(window.localStorage.getItem('tmuxatlas:loops-proposal-rotation')).toBe('codex:Nolwenn,claude:Aris')
    expect(await screen.findByRole('region', { name: 'Tableau des propositions' })).toBeInTheDocument()
  })

  it('refuses to launch without agent or mission', async () => {
    const user = userEvent.setup()
    vi.stubGlobal(
      'fetch',
      vi.fn(async (input: RequestInfo | URL) => {
        const url = typeof input === 'string' ? input : input.toString()
        if (url === '/api/loops/meta') {
          return json({ host_id: 'h', projects: [{ name: 'p', path: '/p', is_git: true }], accounts: { claude: [], codex: [], agy: [] }, clis: [], presets: [], missions: [{ id: 'hunt', label: 'Trouver et corriger des bugs', description: '' }] })
        }
        if (url === '/api/loops') return json({ loops: [] })
        return json({}, 404)
      }),
    )
    render(<LoopsPage sessions={[]} onOpenSession={vi.fn()} />)
    await user.click(await screen.findByRole('button', { name: 'Créer une boucle' }))
    const dialog = await screen.findByRole('dialog')
    await user.click(within(dialog).getByRole('button', { name: /Trouver et corriger des bugs/ }))
    await user.click(within(dialog).getByRole('button', { name: 'Lancer la boucle' }))
    expect(await within(dialog).findByRole('alert')).toHaveTextContent('Coche au moins une mission')
  })
})

describe('Logged-out accounts', () => {
  it('shows them with Reconnecter in the creation dialog and opens the login', async () => {
    const user = userEvent.setup()
    const onOpenSession = vi.fn()
    vi.stubGlobal(
      'fetch',
      vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
        const url = typeof input === 'string' ? input : input.toString()
        calls.push({ url, body: init?.body ? JSON.parse(String(init.body)) : undefined })
        if (url.startsWith('/api/loops/meta')) {
          return json({
            host_id: 'h',
            projects: [{ name: 'p', path: '/p', is_git: true, branch: 'main' }],
            accounts: {
              claude: [
                { id: 'c1', provider: 'claude', name: 'Aris Claude', person: 'Aris', connected: true, status: 'connecté (état local)' },
                { id: 'c2', provider: 'claude', name: 'Nolwenn Claude', person: 'Nolwenn', connected: false, status: 'non connecté' },
              ],
              codex: [],
              agy: [],
            },
            clis: [
              { cli: 'claude', label: 'Claude Code', available: true },
              { cli: 'codex', label: 'Codex', available: false },
              { cli: 'agy', label: 'AGY', available: false },
            ],
            subscriptions: [{ id: 'claude:Aris', cli: 'claude', person: 'Aris', label: 'Aris Claude', enabled: true, paused: false, status: 'ready', run_count: 0 }],
            presets: [],
            missions: [{ id: 'hunt', label: 'Trouver et corriger des bugs', description: '' }],
          })
        }
        if (url === '/api/loops') return json({ loops: [] })
        if (url === '/api/loops/account-login') return json({ host_id: 'h', session: 'connexion-claude-Nolwenn', key: 'h/connexion-claude-Nolwenn', cwd: '/', cli: 'claude' })
        return json({}, 404)
      }),
    )
    render(<LoopsPage sessions={[]} onOpenSession={onOpenSession} />)
    await user.click(await screen.findByRole('button', { name: 'Créer une boucle' }))
    const dialog = await screen.findByRole('dialog')
    expect(within(dialog).getByText('non connecté')).toBeInTheDocument()
    expect(within(dialog).queryByRole('checkbox', { name: 'Claude Code · Nolwenn' })).not.toBeInTheDocument()
    await user.click(within(dialog).getByRole('button', { name: 'Vérifier à nouveau' }))
    await waitFor(() => expect(calls.some(c => c.url === '/api/loops/meta?refresh=1')).toBe(true))
    await user.click(within(dialog).getByRole('button', { name: 'Reconnecter' }))
    await waitFor(() => expect(onOpenSession).toHaveBeenCalledWith('h/connexion-claude-Nolwenn'))
    expect(calls.find(c => c.url === '/api/loops/account-login')?.body).toEqual({ cli: 'claude', person: 'Nolwenn' })
  })
})

describe('Merge into the project branch', () => {
  it('offers the merge as soon as a proposal is accepted, then shows the conflict being resolved', async () => {
    const user = userEvent.setup()
    const loop = makeLoop()
    loop.proposal!.base_ref = 'main'
    const onLoopUpdated = vi.fn()
    const { rerender } = render(<ProposalBoard loop={loop} missionLabels={{}} onLoopUpdated={onLoopUpdated} onError={vi.fn()} />)
    expect(screen.getByText('1 proposition acceptée n’est pas encore dans main.')).toBeInTheDocument()
    const done = column('Terminé').getAllByRole('article')[0]
    expect(within(done).getByRole('button', { name: 'Fusionner dans main' })).toBeInTheDocument()
    await user.click(screen.getAllByRole('button', { name: 'Fusionner dans main' })[0])
    await waitFor(() => expect(calls.find(c => c.url === '/api/loops/deliver')?.body).toEqual({ id: 'loop-p' }))

    const resolving = makeLoop({ delivery: { target: 'main', state: 'resolving', conflicts: ['src/pot.js'] } })
    resolving.proposal!.base_ref = 'main'
    rerender(<ProposalBoard loop={resolving} missionLabels={{}} onLoopUpdated={onLoopUpdated} onError={vi.fn()} />)
    expect(screen.getAllByRole('status').some(el => /Conflit avec main \(src\/pot.js\) : un agent le résout/.test(el.textContent ?? ''))).toBe(true)

    const delivered = makeLoop({ delivery: { target: 'main', merged: 'abc' } })
    delivered.proposal!.base_ref = 'main'
    delivered.proposals = delivered.proposals!.map(p => (p.status === 'accepted' ? { ...p, delivered: true } : p))
    rerender(<ProposalBoard loop={delivered} missionLabels={{}} onLoopUpdated={onLoopUpdated} onError={vi.fn()} />)
    expect(within(column('Terminé').getAllByRole('article')[0]).getByText('dans main')).toBeInTheDocument()
    expect(screen.queryByRole('button', { name: 'Fusionner dans main' })).not.toBeInTheDocument()
  })
})

describe('Model per agent', () => {
  it('lists each agent’s models from its account and sends the choice', async () => {
    const user = userEvent.setup()
    vi.stubGlobal(
      'fetch',
      vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
        const url = String(input)
        calls.push({ url, body: init?.body ? JSON.parse(String(init.body)) : undefined })
        if (url.startsWith('/api/loops/meta')) {
          return json({
            host_id: 'h',
            projects: [{ name: 'p', path: '/p', is_git: true, branch: 'main' }],
            accounts: { claude: [], codex: [], agy: [{ id: 'a1', provider: 'agy', name: 'Aris Agy', person: 'Aris', connected: true }] },
            clis: [{ cli: 'agy', label: 'AGY', available: true }],
            subscriptions: [{ id: 'agy:Aris', cli: 'agy', person: 'Aris', label: 'Aris Agy', enabled: true, paused: false, status: 'ready', run_count: 0 }],
            presets: [],
            missions: [{ id: 'hunt', label: 'Trouver et corriger des bugs', description: '' }],
          })
        }
        if (url.startsWith('/api/loops/models')) {
          return json({
            default: 'gemini-pro-orchestrator-argon',
            default_label: 'Orchestrator (Argon)',
            options: [
              { id: 'gemini-pro-orchestrator-argon', label: 'Orchestrator (Argon)' },
              { id: 'gemini-4-hydrogen-high', label: 'Gemini 4 Hydrogen (High)' },
            ],
            source: 'agy models',
            fetched_at: '2026-11-27T10:00:00Z',
          })
        }
        if (url === '/api/loops') return json({ loops: [] })
        if (url === '/api/loops/create') return json(makeLoop({ id: 'new', proposals: [] }), 201)
        return json({}, 404)
      }),
    )
    window.localStorage.clear()
    render(<LoopsPage sessions={[]} onOpenSession={vi.fn()} />)
    await user.click(await screen.findByRole('button', { name: 'Créer une boucle' }))
    const dialog = await screen.findByRole('dialog')
    const picker = await within(dialog).findByLabelText('Modèle de AGY · Aris')
    expect(within(picker).getByRole('option', { name: 'Défaut du compte (Orchestrator (Argon))' })).toBeInTheDocument()
    expect(calls.some(c => c.url === '/api/loops/models?cli=agy&person=Aris')).toBe(true)
    await user.selectOptions(picker, 'gemini-4-hydrogen-high')
    await user.click(within(dialog).getByRole('button', { name: 'Lancer la boucle' }))
    await waitFor(() => {
      const create = calls.find(c => c.url === '/api/loops/create')
      expect((create?.body as { workers: { model?: string }[] }).workers[0].model).toBe('gemini-4-hydrogen-high')
    })
  })
})

describe('Proposals loops on the Kanban page', () => {
  it('puts a loop waiting for a decision in Action requise and opens its board', async () => {
    const user = userEvent.setup()
    const loop = makeLoop({ status: 'idle', running: [] })
    vi.stubGlobal(
      'fetch',
      vi.fn(async (input: RequestInfo | URL) => {
        const url = String(input)
        if (url.startsWith('/api/loops/meta')) {
          return json({ host_id: 'h', projects: [{ name: 'Voyagio', path: loop.project_dir, is_git: true, branch: 'main' }], accounts: { claude: [], codex: [], agy: [] }, clis: [], missions: [{ id: 'hunt', label: 'Trouver et corriger des bugs' }] })
        }
        if (url.startsWith('/api/loops/logs')) return json({ loop_id: loop.id, iteration: 0, content: '' })
        if (url === '/api/loops') return json({ loops: [loop] })
        return json({}, 404)
      }),
    )
    render(<LoopsPage sessions={[]} onOpenSession={vi.fn()} />)
    const action = await screen.findByRole('region', { name: 'Action requise' })
    const card = await within(action).findByTestId('loop-card-loop-p')
    expect(within(card).getByText(/à décider/)).toBeInTheDocument()
    expect(within(card).queryByRole('button', { name: 'Valider' })).not.toBeInTheDocument()

    await user.click(card)
    const drawer = await screen.findByRole('dialog', { name: 'Inspecteur : Voyagio · propositions' })
    expect(within(drawer).getByRole('region', { name: 'Tableau des propositions' })).toBeInTheDocument()
    expect(within(drawer).queryByRole('tablist', { name: 'Détails de la boucle' })).not.toBeInTheDocument()

    // Editing a proposals loop opens its own dialog, not the classic form.
    await user.click(within(drawer).getByRole('button', { name: 'Modifier' }))
    expect(await screen.findByRole('dialog', { name: /Modifier la boucle/ })).toBeInTheDocument()
  })
})
