import { cleanup, render, screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { clearModelCatalogCache } from './AgentModelPicker'
import { AutoLoopsPage } from './AutoLoopsPage'
import type { AutoLoop, Expert, ExpertsView, Task } from './autoloopApi'

type Call = { url: string; body?: Record<string, unknown> }
let calls: Call[] = []
let loops: AutoLoop[] = []
// The experts' catalogue the server returns; null = a server without experts.
let expertsView: ExpertsView | null = null
let previewSuggestion = ''

const expert = (e: Partial<Expert> & Pick<Expert, 'id' | 'domain' | 'name'>): Expert => ({
  short: `Résumé de ${e.name}`,
  mission: `Mission de ${e.name}`,
  scouts: ['une piste à suivre'],
  review: ['une exigence du relecteur'],
  mode: 'fix',
  forbidden: [],
  max_files: 6,
  auto_start: true,
  keywords: [],
  ...e,
})

const sampleExperts = (): ExpertsView => ({
  domains: [
    { id: 'marketing', name: 'Marketing', group: 'vendre', hint: 'Faire comprendre le produit.' },
    { id: 'confiance', name: 'Confiance et légal', group: 'vendre', hint: 'Vendre dans les règles.' },
    { id: 'securite', name: 'Sécurité', group: 'code', hint: 'Fermer les failles.' },
  ],
  experts: [
    expert({ id: 'mkt-accueil', domain: 'marketing', name: 'Page d’accueil', auto_start: false, keywords: ["page d'accueil"] }),
    expert({ id: 'legal-pages', domain: 'confiance', name: 'Pages légales', auto_start: false, human: 'Un juriste doit valider les textes.', keywords: ['cgv'] }),
    expert({ id: 'sec-acces', domain: 'securite', name: 'Droits d’accès', keywords: ['droits'] }),
    expert({ id: 'code-batisseur', domain: 'securite', name: 'Bâtisseur', mode: 'build', needs_goal: true, scouts: [], keywords: ['nouvelle fonctionnalite'] }),
  ],
  stats: [{ expert: 'sec-acces', loops: 1, leads: 4, merged: 3, rejected: 0, failed: 0, reviewed: 3, first_pass: 2, verified: 1 }],
})

const meta = {
  host_id: 'h',
  projects: [
    { name: 'Voyagio', path: '/p/Voyagio', is_git: true, branch: 'main' },
    { name: 'tmuxatlas', path: '/p/tmuxatlas', is_git: true, branch: 'perso' },
  ],
  accounts: {
    claude: [{ id: 'c1', provider: 'claude', name: 'ArisClaude', person: 'Aris', connected: true }],
    codex: [{ id: 'x1', provider: 'codex', name: 'ArisCodex', person: 'Aris', connected: true }],
    agy: [{ id: 'a1', provider: 'agy', name: 'ArisAgy', person: 'Aris', connected: false }],
  },
  clis: [
    { cli: 'claude', label: 'Claude Code', available: true },
    { cli: 'codex', label: 'Codex', available: true },
    { cli: 'agy', label: 'AGY', available: true },
  ],
  presets: [],
}

const usage = { input: 0, cache_write: 0, cache_read: 0, output: 0 }

function task(p: Partial<Task> & Pick<Task, 'id' | 'number' | 'title' | 'state'>): Task {
  return {
    kind: 'bug',
    problem: 'Un problème.',
    importance: 3,
    seen_by: ['anthropic'],
    found_by: 'claude:Aris',
    spent: usage,
    created: '2026-11-27T20:00:00Z',
    updated: '2026-11-27T20:00:00Z',
    ...p,
  }
}

function sampleLoop(): AutoLoop {
  return {
    id: 'L1',
    name: 'Synchro hors ligne',
    project: '/p/Voyagio',
    project_name: 'Voyagio',
    base: 'main',
    objective: 'Rendre la synchro fiable',
    check_command: 'npm test',
    parallel: 2,
    max_waiting: 3,
    auto_start: true,
    mode: 'fix',
    allow_test_edits: false,
    forbidden: [],
    metrics: [],
    models: [],
    state: 'running',
    agents: [
      {
        id: 'claude:Aris',
        cli: 'claude',
        person: 'Aris',
        family: 'anthropic',
        status: 'working',
        action: { kind: 'fix', agent_id: 'claude:Aris', task_id: 't2', started: new Date().toISOString(), resumed: true, live: ['Lecture de outbox.ts'] },
        quotas: [{ window: 'seven_day', used: 0.88 }],
      },
      { id: 'codex:Aris', cli: 'codex', person: 'Aris', family: 'openai', status: 'idle' },
    ],
    tasks: [
      task({ id: 't1', number: 1, title: 'Dédoublonner à la reconnexion', state: 'lead', importance: 5, seen_by: ['anthropic', 'openai'], change: 'Un identifiant par élément.' }),
      task({ id: 't2', number: 2, title: 'Verrouiller la file', state: 'coding' }),
      task({
        id: 't3',
        number: 3,
        title: 'Retry exponentiel',
        state: 'ready',
        version: 1,
        last_check: { command: 'npm test', passed: true, duration_ms: 10, at: '2026-11-27T20:00:00Z' },
        reviews: [{ agent_id: 'codex:Aris', family: 'openai', approve: true, round: 1, at: '2026-11-27T20:00:00Z' }],
      }),
      task({ id: 't4', number: 4, title: 'Vider la file au démarrage', state: 'ready', version: 1 }),
      task({ id: 't5', number: 5, title: 'Réécrire le hub', state: 'rejected', reject_reason: 'trop gros' }),
    ],
    checking: false,
    spent: { total: usage, day: '2026-11-27', day_weighted: 120000, actions: 12, resumed: 9 },
    spent_today: 120000,
    created: '2026-11-27T19:00:00Z',
    updated: '2026-11-27T20:00:00Z',
  }
}

function json(body: unknown, status = 200) {
  return new Response(JSON.stringify(body), { status, headers: { 'Content-Type': 'application/json' } })
}

beforeEach(() => {
  clearModelCatalogCache()
  calls = []
  loops = []
  expertsView = null
  previewSuggestion = ''
  vi.stubGlobal(
    'fetch',
    vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
      const url = typeof input === 'string' ? input : input.toString()
      const body = init?.body ? JSON.parse(String(init.body)) : undefined
      calls.push({ url, body })
      if (url.startsWith('/api/loops/models')) {
        const cli = new URL(url, 'http://x').searchParams.get('cli')
        if (cli === 'claude') {
          return json({
            default: 'opus',
            default_label: 'Opus (le plus récent)',
            default_effort: 'high',
            options: [
              { id: 'opus', label: 'Opus (le plus récent)', efforts: ['low', 'medium', 'high', 'xhigh', 'max'] },
              { id: 'sonnet', label: 'Sonnet (le plus récent)', efforts: ['low', 'medium', 'high', 'xhigh', 'max'] },
            ],
            source: 'test',
            fetched_at: '2026-11-28T12:00:00Z',
          })
        }
        if (cli === 'codex') {
          return json({
            default: 'gpt-6-luna',
            default_label: 'GPT-6-Luna',
            default_effort: 'medium',
            options: [
              { id: 'gpt-6-luna', label: 'GPT-6-Luna', efforts: ['low', 'medium', 'high', 'xhigh', 'max'] },
              { id: 'gpt-5.6-terra', label: 'GPT-5.6-Terra', efforts: ['low', 'medium', 'high', 'xhigh', 'max', 'ultra'] },
            ],
            source: 'test',
            fetched_at: '2026-11-28T12:00:00Z',
          })
        }
        return json({
          default: 'gemini-pro-orchestrator-neon',
          default_label: 'Orchestrator (Neon)',
          options: [
            { id: 'gemini-4-neon-high', label: 'Gemini 4 Neon (High)', default_effort: 'high' },
            { id: 'gemini-4-neon-xhigh', label: 'Gemini 4 Neon (XHigh)', default_effort: 'xhigh' },
            { id: 'gemini-pro-orchestrator-neon', label: 'Orchestrator (Neon)' },
          ],
          source: 'agy models',
          fetched_at: '2026-11-28T12:00:00Z',
        })
      }
      if (url.startsWith('/api/loops/meta')) return json(meta)
      if (url === '/api/autoloop') return json({ loops })
      if (url === '/api/autoloop/project') return json({ loops: loops.map(l => ({ ...l, state: body.running ? 'running' : 'stopped' })) })
      if (url === '/api/autoloop/create') {
        const created = { ...sampleLoop(), id: 'L2', name: 'Nouvelle', project: body.project, project_name: 'tmuxatlas', tasks: [], state: body.start ? 'running' : 'stopped' }
        return json({ loop: created })
      }
      if (url === '/api/autoloop/projects' && body?.action === 'add') {
        if (!body.create) return json({ error: 'ce dossier n’existe pas', missing: true }, 409)
        return json({ projects: { added: [{ name: 'Neuf', path: body.path, is_git: true, branch: 'main' }], hidden: [] }, project: { name: 'Neuf', path: body.path, is_git: true, branch: 'main' } })
      }
      if (url === '/api/autoloop/projects' && body?.action === 'remove') return json({ projects: { added: [], hidden: [body.path] } })
      if (url === '/api/autoloop/projects') return json({ added: [], hidden: [] })
      if (url === '/api/autoloop/experts' && expertsView) return json(expertsView)
      if (url === '/api/autoloop/preview') return json({ base: 'main', head: 'abcdef1234567890', ...(previewSuggestion ? { suggestion: previewSuggestion } : {}) })
      if (url.startsWith('/api/files/list')) {
        const path = new URL(url, 'http://x').searchParams.get('path') || '/root'
        const dir = (name: string) => ({ name, path: `${path === '/' ? '' : path}/${name}`, type: 'dir', size: 0, mode: '', mtime: 0, hidden: name.startsWith('.') })
        return json({ path, home: '/root', writable: true, entries: path === '/root' ? [dir('Project'), dir('.cache')] : [dir('Neuf')] })
      }
      if (url.startsWith('/api/autoloop/journal')) return json({ decisions: [{ at: '2026-11-27T21:00:00Z', kind: 'feu vert', text: '« Retry » part seule en code.' }, { at: '2026-11-27T21:05:00Z', kind: 'relais', text: 'Claude · Aris épuisé : l’agent continue sur Claude · Aris2.' }] })
      if (url.startsWith('/api/autoloop/notes')) return json({ notes: 'Les tests vivent dans test/.', memory: '' })
      if (url.startsWith('/api/autoloop/')) return json({ loop: loops[0] })
      return json({ error: 'unexpected ' + url }, 404)
    }),
  )
})

afterEach(() => {
  cleanup()
  vi.unstubAllGlobals()
})

describe('AutoLoopsPage', () => {
  it('invites to create a loop when there is none', async () => {
    render(<AutoLoopsPage />)
    expect(await screen.findByText('Donne un objectif à tes agents')).toBeInTheDocument()
  })

  it('shows tasks in their columns with read-only priorities', async () => {
    loops = [sampleLoop()]
    render(<AutoLoopsPage />)
    const decide = await screen.findByRole('region', { name: 'À décider' })
    expect(within(decide).getByText('Dédoublonner à la reconnexion')).toBeInTheDocument()
    expect(within(decide).getByText('P1')).toBeInTheDocument()
    expect(within(decide).getByText('Claude et Codex')).toBeInTheDocument()
    expect(within(screen.getByRole('region', { name: 'En cours' })).getByText('Lecture de outbox.ts')).toBeInTheDocument()
    const done = screen.getByRole('region', { name: 'Faites' })
    expect(within(done).getByText('Retry exponentiel')).toBeInTheDocument()
    expect(within(done).getByText('Codex approuve')).toBeInTheDocument()
    // Priorities are set by the agents: nothing lets the user change them.
    expect(screen.queryByRole('radiogroup', { name: 'Priorité' })).not.toBeInTheDocument()
    // The rejected lead is folded away.
    expect(screen.queryByText('Réécrire le hub')).not.toBeInTheDocument()
    expect(screen.getByText('1 piste à décider', { exact: false })).toBeInTheDocument()
  })

  it('keeps a task refused in review, and the step built on it, out of the lot', async () => {
    const base = sampleLoop()
    loops = [
      {
        ...base,
        tasks: [
          ...(base.tasks ?? []),
          // Refused twice: "ready" only so that the user decides.
          task({
            id: 't6',
            number: 6,
            title: 'Stabiliser le menu',
            state: 'ready',
            version: 2,
            disputed: true,
            reviews: [
              { agent_id: 'codex:Aris', family: 'openai', approve: false, round: 1, at: '2026-11-27T20:00:00Z' },
              { agent_id: 'codex:Aris', family: 'openai', approve: false, round: 2, at: '2026-11-27T20:10:00Z' },
            ],
          }),
          task({ id: 't7', number: 7, title: 'Tester le menu', state: 'ready', version: 1, held_by: 6 }),
        ],
      },
    ]
    render(<AutoLoopsPage />)
    const done = await screen.findByRole('region', { name: 'Faites' })
    // Four ready tasks, two in the lot.
    const all = within(done).getByRole('button', { name: /Tout fusionner \(2\)/ })
    expect(all).toHaveAttribute('title', expect.stringContaining('2 tâches contestées par un relecteur, ou construites dessus, restent à décider une par une.'))
    const notes = within(done).getAllByRole('note')
    expect(notes.map(n => n.textContent)).toEqual([
      'Refusée en relecture : à toi de décider. Elle n’est pas dans « Tout fusionner ».',
      'Construite sur la tâche #6, refusée en relecture : décide d’abord celle-ci.',
    ])
  })

  it('shows what a lead points to outside the project, and offers no go-ahead when nothing is inside', async () => {
    const base = sampleLoop()
    loops = [
      {
        ...base,
        tasks: [
          task({ id: 'o1', number: 21, title: 'Page d’offre absente', state: 'lead', files: ['Suite/Site'], outside: ['Suite/Site'], outside_all: true }),
          task({ id: 'o2', number: 22, title: 'Lien vers la notice', state: 'lead', files: ['src/app.ts', 'Suite/Site'], outside: ['Suite/Site'] }),
        ],
      },
    ]
    render(<AutoLoopsPage />)
    const decide = await screen.findByRole('region', { name: 'À décider' })
    expect(within(decide).getAllByRole('note').map(n => n.textContent)).toEqual([
      'Hors de ce dépôt (Suite/Site) : c’est pour toi, aucun agent ne sera lancé dessus.',
      'En partie hors de ce dépôt (Suite/Site) : un agent ne fera que la part de ce dépôt, le reste est pour toi.',
    ])
    // One go-ahead only: the lead with nothing in the project can be refused, not started.
    expect(within(decide).getAllByRole('button', { name: 'Feu vert' })).toHaveLength(1)
    expect(within(decide).getAllByRole('button', { name: 'Refuser' })).toHaveLength(2)
  })

  it('sends decisions, merges, and switches agents off', async () => {
    const user = userEvent.setup()
    loops = [sampleLoop()]
    render(<AutoLoopsPage />)
    const decide = await screen.findByRole('region', { name: 'À décider' })

    await user.click(within(decide).getByRole('button', { name: 'Feu vert' }))
    await waitFor(() => expect(calls.find(c => c.url === '/api/autoloop/task')?.body).toEqual({ loop_id: 'L1', task_id: 't1', action: 'approve' }))

    await user.click(within(screen.getByRole('region', { name: 'Faites' })).getByRole('button', { name: /Tout fusionner \(2\)/ }))
    await waitFor(() => expect(calls.find(c => c.url === '/api/autoloop/merge-all')?.body).toEqual({ id: 'L1' }))

    await user.click(screen.getByRole('button', { name: 'Arrêter Claude · Aris sur Synchro hors ligne' }))
    await waitFor(() => expect(calls.find(c => c.url === '/api/autoloop/agent')?.body).toEqual({ loop_id: 'L1', agent_id: 'claude:Aris', action: 'pause' }))

    await user.click(screen.getByRole('switch', { name: 'Arrêter tous les agents de Voyagio' }))
    await waitFor(() => expect(calls.find(c => c.url === '/api/autoloop/project')?.body).toEqual({ project: '/p/Voyagio', running: false }))
  })

  /** Makes the server hold its answer to one route until the test lets it go. */
  function holdRoute(route: string, answer: () => Response) {
    const usual = globalThis.fetch as (input: RequestInfo | URL, init?: RequestInit) => Promise<Response>
    let release!: () => void
    const held = new Promise<void>(resolve => (release = resolve))
    vi.stubGlobal(
      'fetch',
      vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
        const url = typeof input === 'string' ? input : input.toString()
        if (url !== route) return usual(input, init)
        calls.push({ url, body: init?.body ? JSON.parse(String(init.body)) : undefined })
        await held
        return answer()
      }),
    )
    return release
  }

  it('moves a lead to « Acceptées » before the server answers', async () => {
    const user = userEvent.setup()
    loops = [sampleLoop()]
    const approved = { ...sampleLoop(), tasks: sampleLoop().tasks!.map(t => (t.id === 't1' ? { ...t, state: 'approved' as const } : t)) }
    const release = holdRoute('/api/autoloop/task', () => json({ loop: approved }))
    render(<AutoLoopsPage />)
    const decide = await screen.findByRole('region', { name: 'À décider' })
    expect(within(decide).getByText('Dédoublonner à la reconnexion')).toBeInTheDocument()

    await user.click(within(decide).getByRole('button', { name: 'Feu vert' }))
    const accepted = screen.getByRole('region', { name: 'Acceptées' })
    await waitFor(() => expect(within(accepted).getByText('Dédoublonner à la reconnexion')).toBeInTheDocument())
    expect(within(decide).queryByText('Dédoublonner à la reconnexion')).toBeNull()
    expect(calls.find(c => c.url === '/api/autoloop/task')?.body).toEqual({ loop_id: 'L1', task_id: 't1', action: 'approve' })

    loops = [approved]
    release()
    await waitFor(() => expect(within(accepted).getByText('Dédoublonner à la reconnexion')).toBeInTheDocument())
  })

  it('puts a lead back and says why when the server refuses the go-ahead', async () => {
    const user = userEvent.setup()
    loops = [sampleLoop()]
    const release = holdRoute('/api/autoloop/task', () => json({ error: 'action impossible maintenant : cette piste n’attend pas de feu vert' }, 409))
    render(<AutoLoopsPage />)
    const decide = await screen.findByRole('region', { name: 'À décider' })
    await user.click(within(decide).getByRole('button', { name: 'Feu vert' }))
    await waitFor(() => expect(within(decide).queryByText('Dédoublonner à la reconnexion')).toBeNull())

    release()
    expect(await screen.findByRole('alert')).toHaveTextContent('cette piste n’attend pas de feu vert')
    expect(within(decide).getByText('Dédoublonner à la reconnexion')).toBeInTheDocument()
  })

  it('sends a go-ahead while a merge is still running', async () => {
    const user = userEvent.setup()
    loops = [sampleLoop()]
    const release = holdRoute('/api/autoloop/merge-all', () => json({ loop: sampleLoop() }))
    render(<AutoLoopsPage />)
    await user.click(within(await screen.findByRole('region', { name: 'Faites' })).getByRole('button', { name: /Tout fusionner \(2\)/ }))
    await waitFor(() => expect(calls.some(c => c.url === '/api/autoloop/merge-all')).toBe(true))
    // The merge has not answered: the decision still leaves at once.
    await user.click(within(screen.getByRole('region', { name: 'À décider' })).getByRole('button', { name: 'Feu vert' }))
    await waitFor(() => expect(calls.find(c => c.url === '/api/autoloop/task')?.body).toEqual({ loop_id: 'L1', task_id: 't1', action: 'approve' }))
    release()
  })

  it('stops a project at once, and lets another action go on meanwhile', async () => {
    const user = userEvent.setup()
    loops = [sampleLoop()]
    const release = holdRoute('/api/autoloop/project', () => json({ loops: [{ ...sampleLoop(), state: 'stopped' }] }))
    render(<AutoLoopsPage />)
    await user.click(await screen.findByRole('switch', { name: 'Arrêter tous les agents de Voyagio' }))
    // The switch already says the project is stopped, and the lead can still be decided.
    const stopped = await screen.findAllByRole('switch', { name: 'Lancer les agents de Voyagio' })
    expect(stopped).toHaveLength(2)
    for (const toggle of stopped) expect(toggle).toBeDisabled()
    await user.click(within(screen.getByRole('region', { name: 'À décider' })).getByRole('button', { name: 'Feu vert' }))
    await waitFor(() => expect(calls.some(c => c.url === '/api/autoloop/task')).toBe(true))
    release()
    await waitFor(() => {
      for (const toggle of screen.getAllByRole('switch', { name: 'Lancer les agents de Voyagio' })) expect(toggle).not.toBeDisabled()
    })
  })

  it('opens a task and refuses it with a reason', async () => {
    const user = userEvent.setup()
    loops = [sampleLoop()]
    render(<AutoLoopsPage />)
    await user.click(await screen.findByText('Dédoublonner à la reconnexion'))
    const dialog = await screen.findByRole('dialog', { name: 'Dédoublonner à la reconnexion' })
    expect(within(dialog).getByText('Priorité 1 : à faire d’abord')).toBeInTheDocument()
    await user.type(within(dialog).getByLabelText('Note pour les agents'), 'hors sujet')
    await user.click(within(dialog).getByRole('button', { name: 'Refuser' }))
    await waitFor(() =>
      expect(calls.find(c => c.url === '/api/autoloop/task')?.body).toEqual({ loop_id: 'L1', task_id: 't1', action: 'reject', note: 'hors sujet' }),
    )
  })

  it('creates a loop with two families of AI by default', async () => {
    const user = userEvent.setup()
    render(<AutoLoopsPage />)
    await screen.findByText('Donne un objectif à tes agents')
    await user.click(screen.getAllByRole('button', { name: 'Nouvelle boucle' })[0])
    await user.click(await screen.findByRole('radio', { name: 'tmuxatlas' }))
    await user.click(screen.getByRole('button', { name: 'Ajouter des tests' }))
    await user.click(screen.getByRole('button', { name: 'Lancer la boucle' }))
    await waitFor(() => {
      const create = calls.find(c => c.url === '/api/autoloop/create')
      expect(create?.body).toMatchObject({
        project: '/p/tmuxatlas',
        agents: [
          { cli: 'claude', person: 'Aris' },
          { cli: 'codex', person: 'Aris' },
        ],
        parallel: 2,
        auto_start: true,
        max_waiting: 3,
        start: true,
      })
    })
  })

  it('finds the project’s check and sends it as a candidate, never as a tried check', async () => {
    previewSuggestion = 'cd frontend && npm ci && npm test'
    const user = userEvent.setup()
    render(<AutoLoopsPage />)
    await screen.findByText('Donne un objectif à tes agents')
    await user.click(screen.getAllByRole('button', { name: 'Nouvelle boucle' })[0])
    await user.click(await screen.findByRole('radio', { name: 'tmuxatlas' }))
    // Shown in the form itself, not hidden under « Plus de réglages ».
    const status = await screen.findByRole('status', { name: 'Contrôle de la boucle' })
    expect(status).toHaveTextContent('Contrôle trouvé dans le projet : cd frontend && npm ci && npm test')
    expect(status).toHaveTextContent('ne le garde que s’il réussit')
    // Detection reads the project's files: it runs no command.
    expect(calls.find(c => c.url === '/api/autoloop/preview')?.body).toMatchObject({ project: '/p/tmuxatlas', command: '' })
    await user.click(screen.getByRole('button', { name: 'Ajouter des tests' }))
    await user.click(screen.getByRole('button', { name: 'Lancer la boucle' }))
    await waitFor(() => {
      const body = calls.find(c => c.url === '/api/autoloop/create')?.body
      expect(body).toMatchObject({ check_proposal: 'cd frontend && npm ci && npm test' })
      expect(body).not.toHaveProperty('check_command')
    })
  })

  it('sends a check the user typed as the loop’s check, and warns when a project has none', async () => {
    const user = userEvent.setup()
    render(<AutoLoopsPage />)
    await screen.findByText('Donne un objectif à tes agents')
    await user.click(screen.getAllByRole('button', { name: 'Nouvelle boucle' })[0])
    await user.click(await screen.findByRole('radio', { name: 'tmuxatlas' }))
    const status = await screen.findByRole('status', { name: 'Contrôle de la boucle' })
    expect(status).toHaveTextContent('Aucun contrôle trouvé dans ce projet.')
    expect(status).toHaveTextContent('les tâches sortent « non vérifiées »')
    await user.click(screen.getByRole('button', { name: /Plus de réglages/ }))
    await user.type(screen.getByLabelText('Contrôle lancé par Atlas après chaque changement'), 'make test')
    expect(screen.getByRole('status', { name: 'Contrôle de la boucle' })).toHaveTextContent('Contrôle : make test')
    await user.click(screen.getByRole('button', { name: 'Ajouter des tests' }))
    await user.click(screen.getByRole('button', { name: 'Lancer la boucle' }))
    await waitFor(() => {
      const body = calls.find(c => c.url === '/api/autoloop/create')?.body
      expect(body).toMatchObject({ check_command: 'make test' })
      expect(body).not.toHaveProperty('check_proposal')
    })
  })

  it('creates a loop with an expert and no written objective', async () => {
    expertsView = sampleExperts()
    const user = userEvent.setup()
    render(<AutoLoopsPage />)
    await screen.findByText('Donne un objectif à tes agents')
    await user.click(screen.getAllByRole('button', { name: 'Nouvelle boucle' })[0])
    await user.click(await screen.findByRole('radio', { name: 'tmuxatlas' }))
    // A domain first, then an expert of that domain.
    const domains = await screen.findByRole('navigation', { name: 'Domaines d’experts' })
    // With experts, the form no longer asks for the type of loop nor shows examples,
    // and « no expert » is a state of the form, not a card in every domain.
    expect(screen.queryByRole('radiogroup', { name: 'Type de boucle' })).not.toBeInTheDocument()
    expect(screen.queryByRole('button', { name: 'Ajouter des tests' })).not.toBeInTheDocument()
    expect(screen.queryByRole('radio', { name: 'Sans expert' })).not.toBeInTheDocument()
    expect(screen.getByLabelText('Aucun expert choisi')).toHaveTextContent('cherchent des problèmes à corriger')
    expect(screen.getByRole('radio', { name: 'Expert Page d’accueil' })).toBeInTheDocument()
    expect(screen.queryByRole('radio', { name: 'Expert Droits d’accès' })).not.toBeInTheDocument()
    await user.click(within(domains).getByRole('button', { name: /Sécurité/ }))
    // What the caller's loops did with this expert is shown, never a made-up rate.
    // Three merged out of three would read as a perfect score: the card shows what
    // the reviewers and Atlas's check observed instead.
    expect(screen.getByRole('radio', { name: 'Expert Droits d’accès' })).toHaveTextContent('2 approuvées du premier coup sur 3 tâches relues · 1 vérifiée par un contrôle')
    expect(screen.getByRole('radio', { name: 'Expert Droits d’accès' })).not.toHaveTextContent('fusionnée')
    expect(screen.getByRole('radio', { name: 'Expert Bâtisseur' })).not.toHaveTextContent('approuvée')
    await user.click(within(domains).getByRole('button', { name: /Marketing/ }))
    await user.click(screen.getByRole('radio', { name: 'Expert Page d’accueil' }))
    const detail = screen.getByRole('region', { name: 'Ce que règle l’expert Page d’accueil' })
    expect(within(detail).getByText('une piste à suivre')).toBeInTheDocument()
    expect(within(detail).getByText('6 fichiers au plus par tâche')).toBeInTheDocument()
    expect(within(detail).getByText(/toujours donné par toi/)).toBeInTheDocument()
    expect(screen.getByLabelText('Expert choisi')).toHaveTextContent('Page d’accueil · Marketing')
    await user.click(screen.getByRole('button', { name: 'Lancer la boucle' }))
    await waitFor(() => {
      const create = calls.find(c => c.url === '/api/autoloop/create')
      expect(create?.body).toMatchObject({ project: '/p/tmuxatlas', expert: 'mkt-accueil', objective: '', auto_start: false, max_waiting: 3, start: true })
      expect(create?.body).not.toHaveProperty('mode')
    })
  })

  it('suggests an expert from the sentence, and asks a builder for a description', async () => {
    expertsView = sampleExperts()
    const user = userEvent.setup()
    render(<AutoLoopsPage />)
    await screen.findByText('Donne un objectif à tes agents')
    await user.click(screen.getAllByRole('button', { name: 'Nouvelle boucle' })[0])
    await user.click(await screen.findByRole('radio', { name: 'tmuxatlas' }))
    await screen.findByRole('navigation', { name: 'Domaines d’experts' })
    await user.type(screen.getByLabelText('Objectif de la boucle'), 'Il me faut des CGV')
    await user.click(screen.getByRole('button', { name: 'Prendre l’expert Pages légales' }))
    expect(screen.getByRole('radio', { name: 'Expert Pages légales' })).toBeChecked()
    expect(within(screen.getByRole('region', { name: 'Ce que règle l’expert Pages légales' })).getByRole('note')).toHaveTextContent('Un juriste doit valider les textes.')

    // The search crosses every domain.
    await user.type(screen.getByLabelText('Chercher un expert'), 'bâtisseur')
    await user.click(screen.getByRole('radio', { name: 'Expert Bâtisseur' }))
    await user.clear(screen.getByLabelText('Objectif de la boucle'))
    await user.click(screen.getByRole('button', { name: 'Lancer la boucle' }))
    expect(await screen.findByRole('alert')).toHaveTextContent('Décris ce que l’expert « Bâtisseur » doit construire.')
    expect(calls.find(c => c.url === '/api/autoloop/create')).toBeUndefined()

    // Back to no expert: the loop looks for problems to fix, with the usual go-ahead.
    await user.click(screen.getByRole('button', { name: 'Continuer sans expert' }))
    await user.type(screen.getByLabelText('Objectif de la boucle'), 'Corriger la synchro')
    await user.click(screen.getByRole('button', { name: 'Lancer la boucle' }))
    await waitFor(() => {
      const create = calls.find(c => c.url === '/api/autoloop/create')
      expect(create?.body).toMatchObject({ objective: 'Corriger la synchro', mode: 'fix', auto_start: true, max_waiting: 3 })
      expect(create?.body).not.toHaveProperty('expert')
    })
  })

  it('builds a feature through the builder expert, and warns when a sentence asks for one', async () => {
    expertsView = sampleExperts()
    const user = userEvent.setup()
    render(<AutoLoopsPage />)
    await screen.findByText('Donne un objectif à tes agents')
    await user.click(screen.getAllByRole('button', { name: 'Nouvelle boucle' })[0])
    await user.click(await screen.findByRole('radio', { name: 'tmuxatlas' }))
    await screen.findByRole('navigation', { name: 'Domaines d’experts' })

    // A sentence that asks for a feature, without an expert, would start a loop that
    // looks for problems: the form says so and offers the builder.
    await user.type(screen.getByLabelText('Objectif de la boucle'), 'Je veux une nouvelle fonctionnalité d’export')
    expect(screen.getByText(/Ta phrase ressemble à une fonctionnalité à construire/)).toBeInTheDocument()
    await user.click(screen.getByRole('button', { name: 'Prendre l’expert Bâtisseur' }))
    expect(screen.queryByText(/Ta phrase ressemble à une fonctionnalité à construire/)).not.toBeInTheDocument()
    expect(screen.getByLabelText('Expert choisi')).toHaveTextContent('Bâtisseur')

    // The shortcut picks the same expert.
    await user.click(screen.getByRole('button', { name: 'Continuer sans expert' }))
    await user.click(screen.getByRole('button', { name: /Tu veux une nouvelle fonctionnalité/ }))
    expect(screen.getByLabelText('Expert choisi')).toHaveTextContent('Bâtisseur')
    expect(screen.queryByRole('button', { name: /Tu veux une nouvelle fonctionnalité/ })).not.toBeInTheDocument()
    await user.click(screen.getByRole('button', { name: 'Lancer la boucle' }))
    await waitFor(() => {
      const create = calls.find(c => c.url === '/api/autoloop/create')
      expect(create?.body).toMatchObject({ expert: 'code-batisseur', objective: 'Je veux une nouvelle fonctionnalité d’export' })
      expect(create?.body).not.toHaveProperty('mode')
    })
  })

  it('adds a new folder after confirmation and removes a path from the list', async () => {
    const user = userEvent.setup()
    render(<AutoLoopsPage />)
    await screen.findByText('Donne un objectif à tes agents')
    await user.click(screen.getAllByRole('button', { name: 'Nouvelle boucle' })[0])
    await user.type(await screen.findByLabelText('Chemin du projet à ajouter'), '/p/Neuf')
    await user.click(screen.getByRole('button', { name: 'Ajouter' }))
    expect(await screen.findByText(/Ce dossier n’existe pas/)).toBeInTheDocument()
    await user.click(screen.getByRole('button', { name: 'Créer' }))
    await waitFor(() => expect(calls.filter(c => c.url === '/api/autoloop/projects' && c.body?.create).length).toBe(1))
    expect(await screen.findByRole('radio', { name: 'Neuf' })).toHaveAttribute('aria-checked', 'true')

    await user.click(screen.getByRole('button', { name: 'Retirer Voyagio de la liste' }))
    await user.click(screen.getByRole('button', { name: 'Retirer' }))
    await waitFor(() => expect(screen.queryByRole('radio', { name: 'Voyagio' })).not.toBeInTheDocument())
    expect(calls.find(c => c.body?.action === 'remove')?.body).toEqual({ action: 'remove', path: '/p/Voyagio' })
  })

  it('picks a folder with the folder browser', async () => {
    const user = userEvent.setup()
    render(<AutoLoopsPage />)
    await screen.findByText('Donne un objectif à tes agents')
    await user.click(screen.getAllByRole('button', { name: 'Nouvelle boucle' })[0])
    await user.click(await screen.findByRole('button', { name: 'Parcourir' }))
    const picker = await screen.findByRole('group', { name: 'Choisir un dossier' })
    await user.click(within(picker).getByRole('button', { name: 'Dossier personnel' }))
    await user.click(await within(picker).findByRole('button', { name: 'Project' }))
    expect(within(picker).queryByText('.cache')).not.toBeInTheDocument()
    await user.click(await within(picker).findByRole('button', { name: 'Neuf' }))
    await user.click(within(picker).getByRole('button', { name: 'Choisir ce dossier' }))
    await waitFor(() => expect(calls.find(c => c.url === '/api/autoloop/projects' && c.body?.action === 'add')?.body).toEqual({ action: 'add', path: '/root/Project/Neuf' }))
    expect(await screen.findByText(/Ce dossier n’existe pas/)).toBeInTheDocument()
  })

  it('accepts or revises the plan of a build loop', async () => {
    const user = userEvent.setup()
    const base = sampleLoop()
    loops = [
      {
        ...base,
        mode: 'build',
        plan_status: 'proposed',
        plan_summary: 'Deux étapes pour la synchro.',
        tasks: [
          { ...base.tasks![0], id: 'p1', number: 10, title: 'Poser la file d’attente', order: 1, state: 'lead' },
          { ...base.tasks![0], id: 'p2', number: 11, title: 'Rejouer à la reconnexion', order: 2, state: 'lead' },
        ],
      },
    ]
    render(<AutoLoopsPage />)
    const plan = await screen.findByRole('region', { name: 'Plan de Synchro hors ligne' })
    expect(within(plan).getByText('Deux étapes pour la synchro.')).toBeInTheDocument()
    expect(within(plan).getByText('Rejouer à la reconnexion')).toBeInTheDocument()
    // Steps are decided with the plan, not one by one.
    expect(screen.queryByRole('button', { name: 'Feu vert' })).not.toBeInTheDocument()
    await user.type(within(plan).getByLabelText('Ce qu’il faut changer dans le plan'), 'Ajoute des tests')
    await user.click(within(plan).getByRole('button', { name: 'Revoir le plan' }))
    await waitFor(() => expect(calls.find(c => c.url === '/api/autoloop/plan')?.body).toEqual({ id: 'L1', action: 'revise', note: 'Ajoute des tests' }))
    await user.click(within(plan).getByRole('button', { name: 'Accepter le plan' }))
    await waitFor(() => expect(calls.filter(c => c.url === '/api/autoloop/plan').slice(-1)[0]?.body).toEqual({ id: 'L1', action: 'accept' }))
  })

  it('shows the journal, the usage and saves the rules of a loop', async () => {
    const user = userEvent.setup()
    loops = [{ ...sampleLoop(), models: [{ role: 'fix', cli: 'codex', model: 'gpt-5.5', actions: 3, failed: 1, weighted: 120000, resumed: 2, merged: 1, verified: 2 }] }]
    render(<AutoLoopsPage />)
    await user.click(await screen.findByRole('button', { name: 'Détails de Synchro hors ligne' }))
    const panel = await screen.findByRole('dialog', { name: 'Boucle Synchro hors ligne' })
    expect(await within(panel).findByText('« Retry » part seule en code.')).toBeInTheDocument()
    await user.click(within(panel).getByRole('button', { name: 'relais' }))
    expect(within(panel).queryByText('« Retry » part seule en code.')).not.toBeInTheDocument()

    await user.click(within(panel).getByRole('tab', { name: 'Consommation' }))
    expect(within(panel).getByText('gpt-5.5')).toBeInTheDocument()
    expect(within(panel).getByText('2 / 1 / 0')).toBeInTheDocument()

    await user.click(within(panel).getByRole('tab', { name: 'Notes' }))
    expect(await within(panel).findByText('Les tests vivent dans test/.')).toBeInTheDocument()

    await user.click(within(panel).getByRole('tab', { name: 'Réglages' }))
    await user.type(within(panel).getByLabelText('Chemins interdits (un par ligne)'), 'migrations/**')
    await user.click(within(panel).getByRole('button', { name: 'Enregistrer' }))
    await waitFor(() => {
      const body = calls.find(c => c.url === '/api/autoloop/update')?.body
      expect(body).toMatchObject({ id: 'L1', forbidden: ['migrations/**'], allow_test_edits: false })
    })
  })

  it('says where an adopted check comes from, and keeps it when other settings are saved', async () => {
    const user = userEvent.setup()
    // The check was adopted after the loop was created: the loop had none.
    loops = [{ ...sampleLoop(), check_command: 'cd web && npm ci && npm test', check_proposal: { command: 'cd web && npm ci && npm test', by: 'Codex · Aris', status: 'adopted', head: 'abcdef1234567890', at: '2026-11-29T10:00:00Z' } }]
    render(<AutoLoopsPage />)
    await user.click(await screen.findByRole('button', { name: 'Détails de Synchro hors ligne' }))
    const panel = await screen.findByRole('dialog', { name: 'Boucle Synchro hors ligne' })
    await user.click(within(panel).getByRole('tab', { name: 'Réglages' }))
    expect(within(panel).getByText(/Ce contrôle a été proposé par Codex · Aris\. Atlas l’a adopté après l’avoir vu réussir sur main \(abcdef1\)/)).toBeInTheDocument()
    await user.type(within(panel).getByLabelText('Chemins interdits (un par ligne)'), 'migrations/**')
    await user.click(within(panel).getByRole('button', { name: 'Enregistrer' }))
    await waitFor(() => expect(calls.find(c => c.url === '/api/autoloop/update')?.body).toMatchObject({ forbidden: ['migrations/**'] }))
    // An unchanged check is not sent back: sending it would make it the user's.
    expect(calls.find(c => c.url === '/api/autoloop/update')?.body).not.toHaveProperty('check_command')
  })

  it('shows a candidate check that failed on the base, with its output', async () => {
    const user = userEvent.setup()
    loops = [{ ...sampleLoop(), check_command: undefined, check_proposal: { command: 'npm ci && npm test', detected: true, by: 'Atlas (fichiers du projet)', status: 'failed', output: 'npm error missing lock file', head: 'abcdef1234567890', at: '2026-11-29T10:00:00Z' } }]
    render(<AutoLoopsPage />)
    await user.click(await screen.findByRole('button', { name: 'Détails de Synchro hors ligne' }))
    const panel = await screen.findByRole('dialog', { name: 'Boucle Synchro hors ligne' })
    await user.click(within(panel).getByRole('tab', { name: 'Réglages' }))
    expect(within(panel).getByText('Aucun contrôle : rien n’est vérifié, les tâches sortent « non vérifiées ».')).toBeInTheDocument()
    expect(within(panel).getByText(/trouvé par Atlas dans les fichiers du projet, échoue sur main/)).toBeInTheDocument()
    expect(within(panel).getByText('npm error missing lock file')).toBeInTheDocument()
  })

  it('creates a loop with per-agent model and effort selection', async () => {
    const user = userEvent.setup()
    render(<AutoLoopsPage />)
    await screen.findByText('Donne un objectif à tes agents')
    await user.click(screen.getAllByRole('button', { name: 'Nouvelle boucle' })[0])
    const claudeModel = (await screen.findByLabelText('Modèle de Claude · Aris')) as HTMLSelectElement
    await waitFor(() => expect([...claudeModel.options].some(o => o.value === 'sonnet')).toBe(true))
    await user.selectOptions(claudeModel, 'sonnet')
    await user.selectOptions(screen.getByLabelText('Effort de Claude · Aris'), 'xhigh')

    const codexModel = screen.getByLabelText('Modèle de Codex · Aris') as HTMLSelectElement
    await waitFor(() => expect([...codexModel.options].some(o => o.value === 'gpt-5.6-terra')).toBe(true))
    await user.selectOptions(codexModel, 'gpt-5.6-terra')
    await user.selectOptions(screen.getByLabelText('Effort de Codex · Aris'), 'ultra')

    await user.click(screen.getByRole('button', { name: 'Ajouter des tests' }))
    await user.click(screen.getByRole('button', { name: 'Lancer la boucle' }))
    await waitFor(() => {
      const create = calls.find(c => c.url === '/api/autoloop/create')
      expect(create?.body).toMatchObject({
        agents: [
          { cli: 'claude', person: 'Aris', model: 'sonnet', effort: 'xhigh' },
          { cli: 'codex', person: 'Aris', model: 'gpt-5.6-terra', effort: 'ultra' },
        ],
      })
    })
  })

  it('shows each chosen agent’s model and effort as soon as the dialog opens, with what applies by default', async () => {
    const user = userEvent.setup()
    render(<AutoLoopsPage />)
    await screen.findByText('Donne un objectif à tes agents')
    await user.click(screen.getAllByRole('button', { name: 'Nouvelle boucle' })[0])
    const dialog = await screen.findByRole('dialog', { name: 'Nouvelle boucle' })
    // Nothing to unfold: the accounts and, for each chosen agent, its model and effort.
    expect(within(dialog).getByRole('button', { name: /Claude · Aris/ })).toBeVisible()
    const claudeModel = within(dialog).getByLabelText('Modèle de Claude · Aris') as HTMLSelectElement
    const claudeEffort = within(dialog).getByLabelText('Effort de Claude · Aris') as HTMLSelectElement
    expect(claudeModel).toBeVisible()
    expect(claudeEffort).toBeVisible()
    expect(within(dialog).getByLabelText('Modèle de Codex · Aris')).toBeVisible()
    // Left alone, the selectors say what will run: the account's model, the role's effort.
    await waitFor(() => expect(claudeModel.selectedOptions[0]?.textContent).toBe('Défaut du compte (Opus (le plus récent))'))
    expect(claudeEffort.value).toBe('')
    expect(claudeEffort.selectedOptions[0]?.textContent).toBe('Selon le rôle')
    expect(within(dialog).getByText(/recherche Faible, correctif Moyen/)).toBeVisible()
    expect(within(dialog).getByText(/Un effort choisi vaut pour tous les rôles de l’agent, recherches comprises\./)).toBeVisible()
  })

  it('adds an agent live with model & effort and configures existing/running agents', async () => {
    const user = userEvent.setup()
    const base = sampleLoop()
    loops = [
      {
        ...base,
        agents: [
          { ...base.agents![0], model: 'sonnet', effort: 'medium' },
          { id: 'agy:Aris', cli: 'agy', person: 'Aris', family: 'google', status: 'idle', model: 'gemini-4-neon-high', effort: 'high' },
        ],
      },
    ]
    render(<AutoLoopsPage />)
    expect(await screen.findByText('sonnet · medium')).toBeInTheDocument()
    expect(screen.getByText('gemini-4-neon-high')).toBeInTheDocument()

    // Add Codex · Aris with model + effort
    await user.click(screen.getByRole('button', { name: 'Agent' }))
    const addDlg = await screen.findByRole('dialog', { name: /Ajouter un agent sur/ })
    const codexModel = within(addDlg).getByLabelText('Modèle de Codex · Aris') as HTMLSelectElement
    await waitFor(() => expect([...codexModel.options].some(o => o.value === 'gpt-5.6-terra')).toBe(true))
    await user.selectOptions(codexModel, 'gpt-5.6-terra')
    await user.selectOptions(within(addDlg).getByLabelText('Effort de Codex · Aris'), 'xhigh')
    await user.click(within(addDlg).getByRole('button', { name: 'Ajouter' }))
    await waitFor(() =>
      expect(calls.find(c => c.url === '/api/autoloop/agent' && c.body?.action === 'add')?.body).toEqual({
        loop_id: 'L1',
        action: 'add',
        cli: 'codex',
        person: 'Aris',
        model: 'gpt-5.6-terra',
        effort: 'xhigh',
      }),
    )

    // Configure running Claude agent
    await user.click(screen.getByRole('button', { name: 'Configurer le modèle et l’effort de Claude · Aris' }))
    const claudeDlg = await screen.findByRole('dialog', { name: 'Modèle et effort de Claude · Aris' })
    expect(within(claudeDlg).getByText(/appliqué dès la prochaine étape/)).toBeInTheDocument()
    await user.selectOptions(within(claudeDlg).getByLabelText('Modèle de Claude · Aris'), 'opus')
    await user.selectOptions(within(claudeDlg).getByLabelText('Effort de Claude · Aris'), 'max')
    await user.click(within(claudeDlg).getByRole('button', { name: 'Appliquer' }))
    await waitFor(() =>
      expect(calls.find(c => c.url === '/api/autoloop/agent' && c.body?.action === 'configure' && c.body?.agent_id === 'claude:Aris')?.body).toEqual({
        loop_id: 'L1',
        agent_id: 'claude:Aris',
        action: 'configure',
        model: 'opus',
        effort: 'max',
      }),
    )

    // Configure AGY agent (resolves effort to exact model ID)
    await user.click(screen.getByRole('button', { name: 'Configurer le modèle et l’effort de AGY · Aris' }))
    const agyDlg = await screen.findByRole('dialog', { name: 'Modèle et effort de AGY · Aris' })
    const agyEffort = within(agyDlg).getByLabelText('Effort de AGY · Aris') as HTMLSelectElement
    await waitFor(() => expect([...agyEffort.options].some(o => o.value === 'xhigh')).toBe(true))
    await user.selectOptions(agyEffort, 'xhigh')
    await user.click(within(agyDlg).getByRole('button', { name: 'Appliquer' }))
    await waitFor(() =>
      expect(calls.find(c => c.url === '/api/autoloop/agent' && c.body?.action === 'configure' && c.body?.agent_id === 'agy:Aris')?.body).toEqual({
        loop_id: 'L1',
        agent_id: 'agy:Aris',
        action: 'configure',
        model: 'gemini-4-neon-xhigh',
        effort: 'xhigh',
      }),
    )
  })
})
