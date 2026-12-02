import { spawn, type ChildProcessWithoutNullStreams } from 'node:child_process'
import { expect, test } from '@playwright/test'

let backend: ChildProcessWithoutNullStreams
let frontend: ChildProcessWithoutNullStreams
let backendURL = ''
const frontendURL = 'http://127.0.0.1:17686'

function waitForOutput(process: ChildProcessWithoutNullStreams, pattern: RegExp) {
  return new Promise<string>((resolve, reject) => {
    let output = ''
    const append = (chunk: Buffer) => {
      output += chunk.toString()
      const match = pattern.exec(output)
      if (match) resolve(match[1] ?? match[0])
    }
    process.stdout.on('data', append)
    process.stderr.on('data', append)
    process.once('error', reject)
    process.once('exit', () => reject(new Error(output)))
  })
}

test.use({ actionTimeout: 12_000 })
test.setTimeout(65_000)

test.beforeAll(async () => {
  frontend = spawn('node', ['node_modules/vite/bin/vite.js', '--host', '127.0.0.1', '--port', '17686', '--strictPort'])
  backend = spawn('go', ['test', './pkg/autoloop', '-run', '^TestAutoLoopBrowserFixture$', '-count=1', '-v'], {
    cwd: '..', env: { ...process.env, ATLAS_BROWSER_FIXTURE: '1' },
  })
  const [url] = await Promise.all([
    waitForOutput(backend, /ATLAS_TEST_URL=(http:\/\/[^\s]+)/),
    waitForOutput(frontend, /127\.0\.0\.1:17686/),
  ])
  backendURL = url
})

test.afterAll(async () => {
  if (backendURL) await fetch(`${backendURL}/__finish`, { method: 'POST' }).catch(() => {})
  else backend?.kill()
  frontend?.kill()
})

test('checks the combined delivery and keeps the target unchanged until it passes', async ({ page, request }) => {
  await page.route('**/api/**', async route => {
    const url = new URL(route.request().url())
    await route.fulfill({ response: await route.fetch({ url: backendURL + url.pathname + url.search }) })
  })
  await page.goto(`${frontendURL}/e2e/fixtures/autoloop.html`)
  await page.getByRole('button', { name: 'Nouvelle boucle' }).first().click()
  const form = page.getByRole('dialog', { name: 'Nouvelle boucle' })
  await form.getByRole('radio', { name: 'Dépôt A' }).click()
  await form.getByRole('textbox', { name: /objectif/i }).fill('Faire cohabiter A et B')
  await form.getByRole('button', { name: /Plus de réglages/ }).click()
  await form.getByLabel('Contrôle lancé par Atlas après chaque changement').fill('test "$(cat a)$(cat b)" != 11')
  await form.getByRole('button', { name: 'Essayer le contrôle' }).click()
  await expect(form.getByText(/Contrôle réussi sur/)).toBeVisible()
  await form.getByRole('button', { name: 'Réutiliser pour ce projet' }).click()
  await expect(form.getByText('Profil enregistré')).toBeVisible()
  await form.getByRole('button', { name: 'Lancer la boucle' }).click()

  const leads = page.getByRole('region', { name: 'À décider' })
  const ready = page.getByRole('region', { name: 'Faites' })
  for (const title of ['Corriger l’écriture', 'Corriger la lecture']) {
    await leads.getByText(title, { exact: true }).click()
    const detail = page.getByRole('dialog', { name: title })
    await detail.getByRole('button', { name: 'Donner le feu vert' }).click()
    await detail.getByRole('button', { name: 'Fermer' }).click()
  }
  await ready.getByRole('button', { name: 'Tout fusionner (2)' }).click()
  await expect(page.getByRole('alert')).toContainText('échoue sur la fusion candidate')
  let git = await (await request.get(`${backendURL}/__git`)).json()
  expect(git.head).toBe(git.base)

  await ready.getByText('Corriger la lecture', { exact: true }).click()
  const detail = page.getByRole('dialog', { name: 'Corriger la lecture' })
  await expect(detail.getByText('Contrôles sur la fusion candidate')).toBeVisible()
  await detail.getByRole('textbox', { name: 'Note pour les agents' }).fill('Retouche de compatibilité')
  await detail.getByRole('button', { name: 'Retoucher' }).click()
  await detail.getByRole('button', { name: 'Fermer' }).click()
  await ready.getByRole('button', { name: 'Tout fusionner (2)' }).click()
  await expect.poll(async () => {
    git = await (await request.get(`${backendURL}/__git`)).json()
    return [git.a, git.b]
  }).toEqual(['1', '2'])

  await ready.getByRole('button', { name: '2 fusionnées' }).click()
  await ready.getByRole('button', { name: 'Corriger l’écriture', exact: true }).click()
  const delivered = page.getByRole('dialog', { name: 'Corriger l’écriture' })
  await expect(delivered.getByText('Ce commit a été fusionné sur main.')).toBeVisible()
  await delivered.getByRole('button', { name: 'Fermer' }).click()

  await page.getByRole('button', { name: 'Nouvelle boucle' }).click()
  await form.getByRole('radio', { name: 'Dépôt B' }).click()
  await form.getByRole('textbox', { name: /objectif/i }).fill('La configuration fonctionne déjà')
  await form.getByRole('button', { name: /Plus de réglages/ }).click()
  await form.getByLabel('Scénario de réussite avant / après').fill('grep -qx ok app.txt')
  await form.getByRole('button', { name: 'Lancer la boucle' }).click()
  await leads.getByRole('button', { name: '1 refusée ou abandonnée' }).click()
  await leads.getByRole('button', { name: 'La configuration fonctionne déjà', exact: true }).click()
  const satisfied = page.getByRole('dialog', { name: 'La configuration fonctionne déjà' })
  await expect(satisfied.getByText('L’objectif était déjà satisfait')).toBeVisible()
  await satisfied.getByText('Évaluation de la stratégie', { exact: true }).click()
  await satisfied.getByLabel('Résultat attendu').selectOption('stop')
  await satisfied.getByRole('button', { name: 'Garder comme cas d’évaluation' }).click()
  await satisfied.getByRole('button', { name: 'Rejouer le scénario historique' }).click()
  await expect(satisfied.getByText('Référence rejouée · réussi')).toBeVisible()
  await satisfied.getByRole('button', { name: 'Fermer' }).click()
  await page.getByRole('button', { name: 'Tous les projets' }).click()
  await expect(page.getByRole('region', { name: 'Décisions par projet' }).getByText('Faire cohabiter A et B', { exact: true })).toBeVisible()
})

test('finds the check of a project, tries it on the base and says where it comes from', async ({ page }) => {
  await page.route('**/api/**', async route => {
    const url = new URL(route.request().url())
    await route.fulfill({ response: await route.fetch({ url: backendURL + url.pathname + url.search }) })
  })
  await page.goto(`${frontendURL}/e2e/fixtures/autoloop.html`)
  await page.getByRole('button', { name: 'Nouvelle boucle' }).first().click()
  const form = page.getByRole('dialog', { name: 'Nouvelle boucle' })
  // A project without tests: the form says that nothing will be verified.
  await form.getByRole('radio', { name: 'Dépôt B' }).click()
  await expect(form.getByRole('status', { name: 'Contrôle de la boucle' })).toContainText('Aucun contrôle trouvé dans ce projet.')
  // A project whose tests live in a subfolder: the command is found without a click.
  await form.getByRole('radio', { name: 'Dépôt C' }).click()
  const status = form.getByRole('status', { name: 'Contrôle de la boucle' })
  await expect(status).toContainText('Contrôle trouvé dans le projet : cd svc && go test ./...')
  await expect(status).toContainText('ne le garde que s’il réussit')
  await form.getByRole('textbox', { name: /objectif/i }).fill('Fiabiliser le service')
  await form.getByRole('button', { name: 'Lancer la boucle' }).click()

  // Atlas tries the command on main, adopts it, and the loop's settings say so.
  await page.getByRole('button', { name: /^Détails de Fiabiliser le service/ }).click()
  const panel = page.getByRole('dialog', { name: /^Boucle Fiabiliser le service/ })
  await expect(panel.getByText(/Contrôle adopté : « cd svc && go test \.\/\.\.\. », proposé par Atlas \(fichiers du projet\), réussi sur main/)).toBeVisible({ timeout: 30_000 })
  await panel.getByRole('tab', { name: 'Réglages' }).click()
  await expect(panel.getByLabel('Contrôle lancé par Atlas')).toHaveValue('cd svc && go test ./...')
  await expect(panel.getByText(/Ce contrôle a été trouvé par Atlas dans les fichiers du projet\. Atlas l’a adopté après l’avoir vu réussir sur main/)).toBeVisible()
})
