import { cleanup, render, screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { LoopsPage } from './LoopsPage'

type Call = { url: string; init?: RequestInit }
let calls: Call[] = []

function json(body: unknown, status = 200) {
  return new Response(JSON.stringify(body), { status, headers: { 'Content-Type': 'application/json' } })
}

const sampleMeta = {
  host_id: 'local-host',
  projects: [
    { name: 'tmuxatlas', path: '/root/Project/tmuxatlas', is_git: true, branch: 'perso' },
    { name: 'Aris/QuizMania', path: '/root/Project/Aris/QuizMania', is_git: true, branch: 'main' },
  ],
  accounts: {
    claude: [
      { id: 'c1', provider: 'claude', name: 'ArisClaude', person: 'Aris' },
      { id: 'c2', provider: 'claude', name: 'Aris2Claude', person: 'Aris2' },
    ],
    codex: [{ id: 'x1', provider: 'codex', name: 'ArisCodex', person: 'Aris' }],
    agy: [{ id: 'a1', provider: 'agy', name: 'ArisAgy', person: 'Aris' }],
  },
  clis: [
    { cli: 'claude', label: 'Claude Code', available: true },
    { cli: 'codex', label: 'Codex CLI', available: true },
    { cli: 'agy', label: 'Antigravity (agy)', available: true },
  ],
  presets: [
    {
      id: 'quality-bugs',
      label: 'Qualité & Bugs',
      description: 'Corriger les bugs.',
      prompt: 'Inspecte et corrige un bug réel.',
    },
  ],
}

let mockLoops: Record<string, unknown>[] = []

beforeEach(() => {
  calls = []
  mockLoops = []
  window.localStorage.clear()
  vi.stubGlobal(
    'fetch',
    vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
      const url = typeof input === 'string' ? input : input.toString()
      calls.push({ url, init })
      if (url === '/api/loops/meta') return json(sampleMeta)
      if (url === '/api/loops') return json({ loops: mockLoops })
      if (url.startsWith('/api/loops/logs')) {
        return json({ loop_id: 'l1', iteration: 1, content: 'itérations ok' })
      }
      if (url === '/api/loops/chat') {
        const body = JSON.parse(String(init?.body || '{}'))
        return json({
          host_id: 'local-host',
          session: `tmuxatlas-${body.cli}`,
          key: `local-host/tmuxatlas-${body.cli}`,
          cwd: body.cwd,
          cli: body.cli,
          person: body.person,
        })
      }
      if (url === '/api/loops/create') {
        const body = JSON.parse(String(init?.body || '{}'))
        const created = {
          id: 'loop-1',
          name: body.name || 'tmuxatlas · mission',
          project_dir: body.project_dir,
          work_dir: body.project_dir,
          cli: body.cli || 'claude',
          person: body.person,
          prompt: body.prompt,
          max_iterations: body.max_iterations ?? 0,
          delay_seconds: body.delay_seconds,
          auto_approve: body.auto_approve,
          use_worktree: body.use_worktree,
          stop_when_done: body.stop_when_done,
          status: body.start_now ? 'running' : 'idle',
          current_iteration: 0,
          workers: (body.workers || []).map((w: Record<string, unknown>) => ({
            id: w.person ? `${w.cli}:${w.person}` : w.cli,
            ...w,
            status: w.enabled ? 'ready' : 'disabled',
            run_count: 0,
          })),
          created_at: '2026-11-16T10:00:00Z',
          updated_at: '2026-11-16T10:00:00Z',
          iterations: [],
        }
        mockLoops = [created, ...mockLoops]
        return json(created, 201)
      }
      if (url === '/api/loops/worker') {
        const body = JSON.parse(String(init?.body || '{}'))
        const base = mockLoops.find(l => l.id === body.loop_id) || mockLoops[0] || {}
        const workers = ((base.workers as Array<Record<string, unknown>>) || []).map(w => {
          if (body.action === 'pause' && w.id === body.worker_id) {
            return { ...w, paused: true, status: 'paused' }
          }
          if (body.action === 'resume' && w.id === body.worker_id) {
            return { ...w, paused: false, status: 'ready' }
          }
          if (body.action === 'enable_all') {
            return { ...w, enabled: true, paused: false, status: 'ready' }
          }
          return w
        })
        const updated: Record<string, unknown> = { ...base, workers }
        mockLoops = mockLoops.map(l => (l.id === updated.id ? updated : l))
        return json(updated)
      }
      if (url === '/api/loops/review') {
        const body = JSON.parse(String(init?.body || '{}'))
        const base = mockLoops.find(l => l.id === body.id) || {}
        const updated: Record<string, unknown> = { ...base, status: 'completed', outcome: 'achieved' }
        mockLoops = mockLoops.map(l => (l.id === updated.id ? updated : l))
        return json(updated)
      }
      if (url === '/api/loops/instruction') {
        const body = JSON.parse(String(init?.body || '{}'))
        const base = mockLoops.find(l => l.id === body.id) || {}
        const updated: Record<string, unknown> = { ...base, pending_instruction: body.text }
        mockLoops = mockLoops.map(l => (l.id === updated.id ? updated : l))
        return json(updated)
      }
      return json({ error: 'unexpected ' + url }, 404)
    }),
  )
})

afterEach(() => {
  cleanup()
  vi.unstubAllGlobals()
})

describe('LoopsPage', () => {
  it('shows one mission entry point without general chats', async () => {
    render(<LoopsPage sessions={[]} onOpenSession={vi.fn()} />)
    expect(await screen.findByText('Quel objectif veux-tu faire avancer ?')).toBeInTheDocument()
    expect(screen.getAllByRole('button', { name: 'Créer une boucle' })).toHaveLength(1)
    expect(screen.queryByText('Ouvrir un chat tmux')).not.toBeInTheDocument()
  })

  it('creates and starts a mission from the 1-screen modal into the Kanban board', async () => {
    const user = userEvent.setup()
    render(<LoopsPage sessions={[]} onOpenSession={vi.fn()} />)

    await screen.findByText('Quel objectif veux-tu faire avancer ?')
    // A proposals loop is the default; the classic mission is one click away.
    await user.click(screen.getByRole('button', { name: 'Créer une boucle' }))
    await user.click(await screen.findByRole('button', { name: /Mission classique/ }))

    const createBtn = await screen.findByRole('button', { name: /Créer & Démarrer/i })
    await user.click(createBtn)

    await waitFor(() => {
      const createCall = calls.find(c => c.url === '/api/loops/create')
      expect(createCall).toBeTruthy()
      const payload = JSON.parse(String(createCall?.init?.body))
      expect(payload.project_dir).toBe('/root/Project/tmuxatlas')
      expect(payload.cli).toBe('claude')
      expect(payload.continuous).toBe(false)
      expect(payload.max_iterations).toBe(10)
      expect(payload.mode).toBe('mission')
      expect(payload.use_worktree).toBe(true)
      expect(payload.workers).toHaveLength(4)
      expect(payload.workers.every((w: { enabled: boolean }) => w.enabled)).toBe(true)
      expect(payload.start_now).toBe(true)
    })

    expect(await screen.findByTestId('loop-card-loop-1')).toBeInTheDocument()
    expect(screen.getByRole('region', { name: 'En exécution' })).toContainElement(
      screen.getByTestId('loop-card-loop-1'),
    )
  })

  it('opens drawer from Kanban card, chats, manages workers in Plan & Relais, and filters by project', async () => {
    const user = userEvent.setup()
    const resetAt = new Date(Date.now() + 3600_000).toISOString()
    mockLoops = [
      {
        id: 'loop-live',
        name: 'QuizMania · continu',
        project_dir: '/root/Project/Aris/QuizMania',
        work_dir: '/root/Project/Aris/QuizMania',
        cli: 'claude',
        person: 'Aris2',
        prompt: 'Amélioration continue',
        max_iterations: 0,
        delay_seconds: 5,
        auto_approve: true,
        use_worktree: false,
        stop_when_done: false,
        status: 'waiting_reset',
        active_worker_id: '',
        next_reset_at: resetAt,
        current_iteration: 3,
        workers: [
          {
            id: 'claude:Aris',
            cli: 'claude',
            person: 'Aris',
            label: 'ArisClaude',
            enabled: true,
            paused: false,
            status: 'rate_limited',
            reset_at: resetAt,
            run_count: 2,
          },
          {
            id: 'claude:Aris2',
            cli: 'claude',
            person: 'Aris2',
            label: 'Aris2Claude',
            enabled: true,
            paused: false,
            status: 'ready',
            run_count: 1,
          },
        ],
        created_at: '2026-11-16T10:00:00Z',
        updated_at: '2026-11-16T10:00:00Z',
        iterations: [],
      },
    ]

    render(<LoopsPage sessions={[]} onOpenSession={vi.fn()} />)

    const card = await screen.findByTestId('loop-card-loop-live')
    expect(screen.getByRole('region', { name: 'En attente / Pause' })).toContainElement(card)

    await user.click(card)
    const drawer = await screen.findByRole('dialog', { name: /Inspecteur : QuizMania · continu/i })
    expect(within(drawer).getByText(/Comptes temporairement indisponibles/i)).toBeInTheDocument()

    await user.click(within(drawer).getByRole('button', { name: /^Claude Code$/ }))
    await waitFor(() => {
      const chat = calls.find(c => c.url === '/api/loops/chat')
      expect(chat).toBeTruthy()
      const payload = JSON.parse(String(chat?.init?.body))
      expect(payload.cwd).toBe('/root/Project/Aris/QuizMania')
      expect(payload.person).toBe('Aris2')
      expect(payload.prompt).toContain('Amélioration continue')
    })

    await user.click(within(drawer).getByRole('tab', { name: 'Plan & Relais' }))
    const pauseButtons = within(drawer).getAllByRole('button', { name: /^Pause$/i })
    await user.click(pauseButtons[pauseButtons.length - 1])

    await waitFor(() => {
      const workerCall = calls.find(c => c.url === '/api/loops/worker')
      expect(workerCall).toBeTruthy()
      expect(JSON.parse(String(workerCall?.init?.body))).toEqual({
        loop_id: 'loop-live',
        worker_id: 'claude:Aris2',
        action: 'pause',
      })
    })

    const resumeBtn = await within(drawer).findByRole('button', { name: /^Réactiver$/i })
    await user.click(resumeBtn)
    await waitFor(() => {
      const workerCalls = calls
        .filter(c => c.url === '/api/loops/worker')
        .map(c => JSON.parse(String(c.init?.body)))
      expect(workerCalls).toContainEqual({
        loop_id: 'loop-live',
        worker_id: 'claude:Aris2',
        action: 'resume',
      })
    })

    await user.click(within(drawer).getByRole('button', { name: 'Fermer l’inspecteur' }))

    await user.selectOptions(screen.getByLabelText('Filtrer par projet'), '/root/Project/Aris/QuizMania')
    expect(localStorage.getItem('tmuxatlas:loops-chat-project')).toBe('/root/Project/Aris/QuizMania')
  })

  it('validates an Action requise card quickly and queues instructions from the drawer', async () => {
    const user = userEvent.setup()
    mockLoops = [
      {
        id: 'loop-review',
        name: 'Synchro outbox',
        project_dir: '/root/Project/tmuxatlas',
        work_dir: '/root/Project/tmuxatlas/.worktrees/outbox',
        branch: 'atlas/outbox',
        cli: 'claude',
        person: 'Aris',
        prompt: 'Corriger outbox',
        max_iterations: 6,
        delay_seconds: 5,
        auto_approve: true,
        use_worktree: true,
        stop_when_done: true,
        status: 'paused',
        outcome: 'review',
        current_iteration: 2,
        workers: [],
        created_at: '2026-11-16T10:00:00Z',
        updated_at: '2026-11-16T10:00:00Z',
        iterations: [
          {
            number: 2,
            status: 'completed',
            cli: 'claude',
            person: 'Aris',
            started_at: '2026-11-16T10:05:00Z',
            duration_ms: 12000,
            exit_code: 0,
            changed_files: 1,
            result: {
              problem: 'Doublon',
              change: 'Verrou ajouté',
              checks: 'OK',
              limitations: 'Aucune',
              next: 'LOOP_DONE',
            },
          },
        ],
      },
    ]

    render(<LoopsPage sessions={[]} onOpenSession={vi.fn()} />)

    const card = await screen.findByTestId('loop-card-loop-review')
    expect(screen.getByRole('region', { name: 'Action requise' })).toContainElement(card)

    // Queue instruction from drawer
    await user.click(card)
    const drawer = await screen.findByRole('dialog', { name: /Inspecteur : Synchro outbox/i })
    await user.type(within(drawer).getByLabelText('Consigne pour la prochaine passe'), 'Ajoute un test')
    await user.click(within(drawer).getByRole('button', { name: /Transmettre pour la prochaine passe/i }))

    await waitFor(() => {
      const instrCall = calls.find(c => c.url === '/api/loops/instruction')
      expect(instrCall).toBeTruthy()
      expect(JSON.parse(String(instrCall?.init?.body))).toEqual({ id: 'loop-review', text: 'Ajoute un test' })
    })
    expect(await within(drawer).findByText('Ajoute un test')).toBeInTheDocument()

    await user.click(within(drawer).getByRole('button', { name: 'Fermer l’inspecteur' }))

    // Quick Validate from Kanban card
    await user.click(within(card).getByRole('button', { name: 'Valider' }))
    await waitFor(() => {
      const reviewCall = calls.find(c => c.url === '/api/loops/review')
      expect(reviewCall).toBeTruthy()
      expect(JSON.parse(String(reviewCall?.init?.body))).toEqual({ id: 'loop-review' })
    })

    expect(screen.getByRole('region', { name: 'Validées' })).toContainElement(
      await screen.findByTestId('loop-card-loop-review'),
    )
  })
})
