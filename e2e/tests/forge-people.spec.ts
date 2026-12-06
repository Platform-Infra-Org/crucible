import { expect, test, type Browser, type Page } from '@playwright/test'
import { addParticipant, contentEdits, setEditorText } from './helpers'

async function login(browser: Browser, user: string): Promise<Page> {
  const page = await (await browser.newContext()).newPage()
  page.on('dialog', (d) => d.accept())
  await page.goto('/')
  await page.getByRole('button', { name: 'Enter the forge' }).click() // the gate, then the identity provider
  await page.locator('#username').fill(user)
  await page.locator('#password').fill(user)
  await page.locator('#kc-login').click()
  await expect(page.getByRole('heading', { name: 'Hearth' })).toBeVisible()
  return page
}

// Idempotent on a KEEP=1 stack: titles and the appended line carry a run id, and addParticipant tolerates an existing role.
const run = Date.now().toString(36)

test('a content edit is reviewed and merged; the trainee earns a badge; senior and leader see the journey', async ({ browser }) => {
  // The leader makes the trainee a participant of Forge 102 (a no-op on a KEEP=1 rerun).
  const leader = await login(browser, 'leader')
  await addParticipant(leader, 'forge-102', 'trainee@crucible.local')

  // The leader proposes an edit; authors never approve their own.
  await (await contentEdits(leader, 'forge-102')).getByRole('link', { name: 'Edit content' }).click()
  await leader.getByRole('treeitem', { name: 'modules/01-sparks/reading/sparks.md', exact: true }).click()
  const sparks = await (await leader.request.get('/api/content/forge-102/file?path=modules/01-sparks/reading/sparks.md')).json()
  expect(sparks.content).toMatch(/Every blade starts as a spark/)
  await setEditorText(leader, sparks.content + `\nThe anvil remembers ${run}.\n`)
  await expect(leader.getByTestId('edit-preview')).toContainText(`The anvil remembers ${run}.`)
  await leader.getByLabel('Title').fill(`Add a line about the anvil ${run}`)
  await leader.getByRole('button', { name: 'Submit for review' }).click()
  await expect(leader.getByRole('heading', { name: `Add a line about the anvil ${run}` })).toBeVisible()
  await expect(leader.getByTestId('edit-status')).toHaveText('pending')
  await expect(leader.getByRole('button', { name: 'Approve and merge' })).toHaveCount(0)

  // The senior (an editor of Forge 102, through forge_seniors) reviews the diff and merges.
  const senior = await login(browser, 'senior')
  await (await contentEdits(senior, 'forge-102')).getByRole('link', { name: `Add a line about the anvil ${run}` }).click()
  await expect(senior.getByTestId('diff')).toContainText(`+The anvil remembers ${run}.`)
  await senior.getByLabel('Review note').fill('Lovely.')
  await senior.getByRole('button', { name: 'Approve and merge' }).click()
  await expect(senior.getByTestId('edit-status')).toHaveText('merged', { timeout: 30_000 })

  // The trainee reads the merged text, passes the quiz, and earns the badge.
  const trainee = await login(browser, 'trainee')
  await trainee.getByRole('link', { name: /Forge 102/ }).click()
  await trainee.getByRole('link', { name: 'A Spark', exact: true }).click() // not "Start: A Spark"
  await expect(trainee.getByText(`The anvil remembers ${run}.`)).toBeVisible()
  await expect(trainee.getByRole('progressbar', { name: 'Reading progress' })).toBeVisible()
  await trainee.getByRole('button', { name: 'Mark as read and continue' }).click() // lands on the module's quiz
  await trainee.getByLabel('Hot iron').check()
  await trainee.getByRole('button', { name: 'Submit answers' }).click()
  await expect(trainee.getByRole('status').filter({ hasText: 'Passed' })).toBeVisible()
  await trainee.getByRole('navigation', { name: 'Main' }).getByRole('link', { name: 'Hearth', exact: true }).click()
  await expect(trainee.getByTestId('badges')).toContainText('Forge 102: Sparks')
  // CARRY (M4): Forge 101's cluster module can't be finished in local-check, so never assert a particular rank.
  const nice = trainee.getByRole('button', { name: 'Nice' }) // a rank-up banner may be showing
  if (await nice.first().isVisible()) await nice.first().click()
  await expect(trainee.getByRole('heading', { name: 'Your craft' })).toBeVisible()
  await expect(trainee.locator('.craft .smith-mark')).toBeVisible()
  await expect(trainee.locator('article.card', { hasText: 'Forge 102' })).toContainText('sword:')

  // The team's senior and leader see Forge 102 forged on the Journey; there is no mentor page any more.
  await expect(senior.getByRole('link', { name: 'Mentor', exact: true })).toHaveCount(0)
  await senior.goto('/teams/forge/journey')
  await expect(senior.getByTestId('journey-trainee@crucible.local-forge-102').getByRole('listitem').filter({ hasText: 'Sparks' })).toContainText(/Sparks\s*:\s*forged/)
  await expect(senior.getByTestId('journey-person-trainee@crucible.local').locator('.journey-group-head .smith-mark')).toContainText(/\S/) // the smith rank in words in the person's header
  await expect(senior.getByTestId('journey-trainee@crucible.local-forge-102').locator('.badge')).toContainText(/\S/) // the row's sword rank
  // The leader reaches the team from their user card: their icon, name, email and teams.
  await leader.getByRole('button', { name: /Leo Leader/ }).click()
  const card = leader.getByRole('dialog', { name: 'Your user card' })
  await expect(card).toContainText('leader@crucible.local')
  await card.getByRole('button', { name: 'Anvil' }).click()
  await expect(card.getByRole('button', { name: 'Anvil' })).toHaveAttribute('aria-pressed', 'true')
  await card.getByRole('link', { name: 'The Forge' }).click()
  await expect(leader.getByRole('heading', { name: 'The Forge' })).toBeVisible()
  await expect(leader.getByRole('row').filter({ hasText: 'trainee@crucible.local' }).locator('.smith-mark')).toContainText(/\S/) // the Team page too
  await leader.getByRole('link', { name: 'Journey', exact: true }).click()
  await expect(leader.getByTestId('journey-trainee@crucible.local-forge-102').getByRole('listitem').filter({ hasText: 'Sparks' })).toContainText(/Sparks\s*:\s*forged/)

  // The catalog lists Forge 102 with its estimate, and the trainee's labs page answers.
  await trainee.getByRole('link', { name: 'Trainings', exact: true }).click()
  await expect(trainee.getByRole('heading', { name: 'Forge 102: Sparks' })).toBeVisible()
  await expect(trainee.getByTestId('catalog-forge-102')).toContainText('≈ 0.25 h')
  await trainee.getByRole('link', { name: 'Labs', exact: true }).click()
  await expect(trainee.getByRole('heading', { name: 'Labs' })).toBeVisible()
})
