import { expect, test, type BrowserContext, type Page, type WebSocketRoute } from '@playwright/test'
import { execFileSync, spawn, type ChildProcessWithoutNullStreams } from 'node:child_process'
import { mkdir, mkdtemp, rm, writeFile } from 'node:fs/promises'
import { tmpdir } from 'node:os'
import { join, resolve } from 'node:path'

// A whole server of its own (data, tmux, port), with loops written in advance and no AI CLI on
// the PATH: nothing here can reach the hub in service or spend a token.
const baseURL = 'http://localhost:17662'
const binaryPath = resolve(process.cwd(), '../dist/tmuxatlas')
let server: ChildProcessWithoutNullStreams | undefined
let testHome = ''
let tmuxTmpDir = ''
let serverEnv: NodeJS.ProcessEnv = {}

const usage = { input: 0, cache_write: 0, cache_read: 0, output: 0 }
const lead = (id: string, number: number, title: string) => ({
  id, number, title, kind: 'bug', problem: `Problème de « ${title} ».`, importance: 3,
  seen_by: ['anthropic', 'openai'], found_by: 'claude:Aris', state: 'lead', spent: usage,
  created: '2026-11-27T20:00:00Z', updated: '2026-11-27T20:00:00Z',
})

test.beforeAll(async () => {
  testHome = await mkdtemp(join(tmpdir(), 'tmuxatlas-live-home-'))
  tmuxTmpDir = await mkdtemp(join(tmpdir(), 'tmuxatlas-live-tmux-'))
  const dataHome = join(testHome, '.local', 'share')
  const project = join(testHome, 'projet-alpha')
  await mkdir(project, { recursive: true })
  execFileSync('git', ['init', '-q', '-b', 'main', project])
  await mkdir(join(dataHome, 'tmuxatlas', 'autoloop'), { recursive: true })
  await writeFile(join(dataHome, 'tmuxatlas', 'autoloop', 'state.json'), JSON.stringify({
    loops: [{
      id: 'L1', name: 'Boucle Alpha', project, base: 'main', objective: 'Fiabiliser Alpha',
      agents: [{ id: 'a1', cli: 'claude', person: 'Aris' }, { id: 'a2', cli: 'codex', person: 'Aris' }],
      parallel: 1, max_waiting: 10, auto_start: false, state: 'stopped', next_number: 6,
      tasks: [
        lead('T1', 1, 'Corriger l’écriture'), lead('T2', 2, 'Corriger la lecture'),
        lead('T3', 3, 'Corriger le tri'), lead('T4', 4, 'Corriger la date'), lead('T5', 5, 'Corriger le total'),
      ],
      spent: {}, created: '2026-11-27T19:00:00Z', updated: '2026-11-27T19:00:00Z',
    }],
  }), { mode: 0o600 })

  const env: NodeJS.ProcessEnv = {
    ...process.env,
    HOME: testHome,
    PATH: '/usr/local/go/bin:/usr/bin:/bin',
    XDG_CONFIG_HOME: join(testHome, '.config'),
    XDG_DATA_HOME: dataHome,
    XDG_STATE_HOME: join(testHome, '.local', 'state'),
    XDG_RUNTIME_DIR: join(testHome, 'runtime'),
    TMUX_TMPDIR: tmuxTmpDir,
    TMUXATLAS_AUTH: 'accounts',
    TMUXATLAS_DOCKER: 'off',
    TMUXATLAS_MONITOR: 'off',
  }
  delete env.TMUX
  delete env.TMUX_PANE
  delete env.TMUXATLAS_NO_AUTH
  delete env.TMUXATLAS_OPS_DIR
  serverEnv = env

  execFileSync('tmux', ['new-session', '-d', '-s', 'live-session'], { env })
  execFileSync(binaryPath, ['users', 'bootstrap-admin', '--username', 'admin', '--password-stdin'], { env, input: 'admin-password-123\n' })
  server = spawn(binaryPath, ['server', '--listen', '127.0.0.1:17662', '--public-url', baseURL], { env, stdio: ['ignore', 'pipe', 'pipe'] })
  await expect
    .poll(async () => {
      try {
        const response = await fetch(`${baseURL}/api/auth/status`)
        return response.ok ? await response.json() : null
      } catch {
        return null
      }
    }, { timeout: 15_000 })
    .toMatchObject({ mode: 'accounts', authenticated: false })
})

test.afterAll(async () => {
  server?.kill('SIGTERM')
  try {
    execFileSync('tmux', ['kill-server'], { env: serverEnv, stdio: 'ignore' })
  } catch {
    // The tmux server may already be gone.
  }
  if (testHome) await rm(testHome, { recursive: true, force: true })
  if (tmuxTmpDir) await rm(tmuxTmpDir, { recursive: true, force: true })
})

async function signIn(page: Page, username: string, password: string) {
  await page.goto(baseURL)
  await page.getByLabel('Nom d’utilisateur').fill(username)
  await page.getByLabel('Mot de passe').fill(password)
  await page.getByRole('button', { name: 'Se connecter' }).click()
  await expect(page.getByRole('button', { name: 'Nouvelle session', exact: true }).first()).toBeVisible()
}

/** Counts the reads of the loops list this page sends. */
function countListReads(page: Page) {
  const state = { reads: 0 }
  page.on('request', request => {
    const url = new URL(request.url())
    if (request.method() === 'GET' && url.pathname === '/api/autoloop') state.reads++
  })
  return state
}

async function openLoops(page: Page) {
  await page.goto(`${baseURL}/loops`)
  await expect(page.getByRole('region', { name: 'À décider' }).getByText('Corriger le total', { exact: true })).toBeVisible()
}

async function decide(page: Page, title: string, button: string) {
  await page.getByRole('region', { name: 'À décider' }).getByText(title, { exact: true }).click()
  const detail = page.getByRole('dialog', { name: title })
  await detail.getByRole('button', { name: button }).click()
  return detail
}

test.describe.configure({ mode: 'serial' })
test.setTimeout(90_000)

let adminContext: BrowserContext

test('the Loops page waits for the server’s announcements instead of polling', async ({ browser }) => {
  adminContext = await browser.newContext()
  const page = await adminContext.newPage()
  await signIn(page, 'admin', 'admin-password-123')
  const list = countListReads(page)
  await openLoops(page)

  // Nothing changes on the server: the page used to read the list every 8 seconds.
  const before = list.reads
  await page.waitForTimeout(9_500)
  expect(list.reads - before).toBe(0)

  // Another tab gives a go-ahead: this one shows it within about a second, without a reload.
  const other = await adminContext.newPage()
  await openLoops(other)
  await decide(other, 'Corriger l’écriture', 'Donner le feu vert')
  await expect(page.getByRole('region', { name: 'Acceptées' }).getByText('Corriger l’écriture', { exact: true })).toBeVisible({ timeout: 2_500 })
  expect(list.reads - before).toBeGreaterThan(0)
  await other.close()
  await page.close()
})

test('a decision shows before the server answers, and comes back when the server refuses', async () => {
  const page = await adminContext.newPage()
  await openLoops(page)

  // The server takes two seconds to answer: the lead is already in « Acceptées ».
  let answered = false
  await page.route('**/api/autoloop/task', async route => {
    await new Promise(done => setTimeout(done, 2_000))
    answered = true
    await route.continue()
  })
  const detail = await decide(page, 'Corriger la lecture', 'Donner le feu vert')
  await expect(page.getByRole('region', { name: 'Acceptées' }).getByText('Corriger la lecture', { exact: true })).toBeVisible({ timeout: 800 })
  expect(answered).toBe(false)
  await expect.poll(() => answered, { timeout: 5_000 }).toBe(true)
  await expect(page.getByRole('region', { name: 'Acceptées' }).getByText('Corriger la lecture', { exact: true })).toBeVisible()
  await detail.getByRole('button', { name: 'Fermer' }).click()
  await page.unroute('**/api/autoloop/task')

  // The server refuses: the lead leaves « À décider » at once, then comes back with the reason.
  await page.route('**/api/autoloop/task', async route => {
    await new Promise(done => setTimeout(done, 1_200))
    await route.fulfill({ status: 409, contentType: 'application/json', body: JSON.stringify({ error: 'action impossible maintenant : refus d’essai' }) })
  })
  const leads = page.getByRole('region', { name: 'À décider' })
  const refused = await decide(page, 'Corriger le tri', 'Donner le feu vert')
  await expect(leads.getByText('Corriger le tri', { exact: true })).toBeHidden({ timeout: 800 })
  await expect(page.getByRole('alert')).toContainText('refus d’essai', { timeout: 5_000 })
  await expect(leads.getByText('Corriger le tri', { exact: true })).toBeVisible()
  await refused.getByRole('button', { name: 'Fermer' }).click()
  await page.unroute('**/api/autoloop/task')
  await page.close()
})

test('a cut connection brings polling back, and the reconnection reads everything again', async () => {
  const page = await adminContext.newPage()
  let blocked = false
  let accepted = 0
  let readsAtAccept = 0
  const list = countListReads(page)
  const sockets: WebSocketRoute[] = []
  await page.routeWebSocket(/\/ws\/events/, socket => {
    if (blocked) {
      void socket.close({ code: 1001, reason: 'cut' })
      return
    }
    socket.connectToServer()
    sockets.push(socket)
    readsAtAccept = list.reads
    accepted++
  })
  await openLoops(page)
  await page.waitForTimeout(1_500)
  const quiet = list.reads

  blocked = true
  for (const socket of sockets) void socket.close({ code: 1001, reason: 'cut' })
  // Without announcements the page polls again (every 8 seconds for stopped loops).
  await expect.poll(() => list.reads - quiet, { timeout: 20_000, intervals: [500] }).toBeGreaterThanOrEqual(2)

  // Back on line (the page retries with a growing delay): one read to catch up, then silence.
  const acceptedBefore = accepted
  blocked = false
  await expect.poll(() => accepted - acceptedBefore, { timeout: 45_000, intervals: [250] }).toBeGreaterThanOrEqual(1)
  await expect.poll(() => list.reads - readsAtAccept, { timeout: 3_000, intervals: [100] }).toBeGreaterThanOrEqual(1)
  await page.waitForTimeout(1_500)
  const settled = list.reads
  await page.waitForTimeout(9_500)
  expect(list.reads - settled).toBe(0)
  await page.close()
})

test('the admin page changes a row at once, and puts it back when the server refuses', async () => {
  const page = await adminContext.newPage()
  await page.goto(`${baseURL}/admin`)
  await page.getByLabel('Nom d’utilisateur').fill('bob')
  await page.getByLabel('Mot de passe', { exact: true }).fill('bob-password-123')
  await page.getByLabel('Confirmer le mot de passe').fill('bob-password-123')
  await page.getByRole('button', { name: 'Créer le compte' }).click()
  const row = page.getByTestId('admin-user-row-bob')
  await expect(row).toBeVisible()

  // The server takes two seconds: the row already says « Réactiver », and the role is changed.
  let answered = 0
  await page.route('**/api/admin/users/*', async route => {
    await new Promise(done => setTimeout(done, 2_000))
    answered++
    await route.continue()
  })
  await row.getByRole('button', { name: 'Désactiver' }).click()
  await expect(row.getByRole('button', { name: 'Réactiver' })).toBeVisible({ timeout: 800 })
  expect(answered).toBe(0)
  await expect.poll(() => answered, { timeout: 6_000 }).toBe(1)
  await expect(row.getByRole('button', { name: 'Réactiver' })).toBeVisible()
  await page.getByLabel('Rôle de bob').selectOption('admin')
  await expect(page.getByLabel('Rôle de bob')).toHaveValue('admin', { timeout: 800 })
  await expect.poll(() => answered, { timeout: 6_000 }).toBe(2)
  await expect(page.getByLabel('Rôle de bob')).toHaveValue('admin')
  await page.unroute('**/api/admin/users/*')

  // A refusal: the row goes back to what the server holds, and the reason is shown.
  await page.route('**/api/admin/users/*', async route => {
    await new Promise(done => setTimeout(done, 1_000))
    await route.fulfill({ status: 409, contentType: 'application/json', body: JSON.stringify({ error: 'refus d’essai' }) })
  })
  await row.getByRole('button', { name: 'Réactiver' }).click()
  await expect(row.getByRole('button', { name: 'Désactiver' })).toBeVisible({ timeout: 800 })
  await expect(page.getByText('refus d’essai')).toBeVisible({ timeout: 5_000 })
  await expect(row.getByRole('button', { name: 'Réactiver' })).toBeVisible()
  await page.unroute('**/api/admin/users/*')

  // The session, given to the administrator at the first start, is released then given again.
  const session = page.getByTestId('admin-session-row-live-session')
  await session.getByRole('button', { name: 'Libérer' }).click()
  await expect(session).toContainText('Libre')
  await page.getByLabel('Assigner live-session à un compte').selectOption({ label: 'admin' })
  await session.getByRole('button', { name: 'Assigner' }).click()
  await expect(session.getByTestId('admin-session-owner-badge')).toContainText('admin')
  await page.close()
})

test('an account with the « user » role hears about the loops too', async ({ browser }) => {
  const admin = await adminContext.newPage()
  await admin.goto(`${baseURL}/admin`)
  await admin.getByLabel('Nom d’utilisateur').fill('alice')
  await admin.getByLabel('Mot de passe', { exact: true }).fill('alice-password-123')
  await admin.getByLabel('Confirmer le mot de passe').fill('alice-password-123')
  await admin.getByRole('button', { name: 'Créer le compte' }).click()
  await expect(admin.getByTestId('admin-user-row-alice')).toBeVisible()

  const aliceContext = await browser.newContext()
  const alice = await aliceContext.newPage()
  await signIn(alice, 'alice', 'alice-password-123')
  const list = countListReads(alice)
  await openLoops(alice)
  const before = list.reads
  await alice.waitForTimeout(9_500)
  expect(list.reads - before).toBe(0)

  await openLoops(admin)
  await decide(admin, 'Corriger la date', 'Donner le feu vert')
  await expect(alice.getByRole('region', { name: 'Acceptées' }).getByText('Corriger la date', { exact: true })).toBeVisible({ timeout: 2_500 })
  await aliceContext.close()
  await adminContext.close()
})
