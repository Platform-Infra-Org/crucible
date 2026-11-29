import { expect, test, type Browser, type Page } from '@playwright/test'
import { spawn, type ChildProcess } from 'node:child_process'
import { addParticipant } from './helpers'

let agent: ChildProcess | undefined
test.afterAll(() => {
  agent?.kill('SIGTERM') // the agent tears down its compose projects on exit
})

// Each person gets their own browser context (own session cookie), signed in through Keycloak.
async function login(browser: Browser, user: string): Promise<Page> {
  const page = await (await browser.newContext()).newPage()
  page.on('dialog', (d) => d.accept()) // kill switch and "End lab" confirm
  await page.goto('/')
  await page.getByRole('button', { name: 'Enter the forge' }).click() // the gate, then the identity provider
  await page.locator('#username').fill(user)
  await page.locator('#password').fill(user)
  await page.locator('#kc-login').click()
  await expect(page.getByRole('heading', { name: 'Hearth' })).toBeVisible()
  return page
}

test('a leader makes a trainee a participant on Manage trainings, approves a paid lab, and an admin pauses all labs', async ({ browser }) => {
  // The Forge owns Forge 201; its leader makes the trainee a participant.
  const leader = await login(browser, 'leader')
  await leader.getByRole('link', { name: 'Teams', exact: true }).click()
  await expect(leader.getByRole('heading', { name: 'The Forge' })).toBeVisible()
  await expect(leader.getByRole('link', { name: 'Register a training' })).toBeVisible()
  await addParticipant(leader, 'forge-201', 'trainee@crucible.local')

  // The trainee now sees Forge 201, pairs the laptop and asks for the paid lab.
  const trainee = await login(browser, 'trainee')
  await expect(trainee.getByRole('link', { name: /Forge 201/ })).toBeVisible()
  await trainee.locator('.user-button').click()
  await trainee.getByRole('dialog', { name: 'Your user card' }).getByRole('link', { name: 'Connect your laptop' }).click()
  await trainee.getByRole('button', { name: 'Generate pairing token' }).click()
  const token = (await trainee.getByTestId('pairing-token').textContent())!.trim()
  agent = spawn(process.env.CRUCIBLE_AGENT!, ['agent', '--server', 'http://localhost:8080'], { stdio: 'inherit', env: { ...process.env, CRUCIBLE_TOKEN: token } })
  await expect(trainee.getByRole('status').filter({ hasText: /Agent connected/ })).toBeVisible({ timeout: 30_000 })
  await trainee.goto('/p/forge/forge-201/m/01-paid-lab/lab')
  await trainee.getByRole('button', { name: 'Request approval ($0.50)' }).click()
  await expect(trainee.getByTestId('request-status')).toContainText('Waiting for approval')

  // The leader (default approver, $0.50 is within tier 1) approves from the inbox.
  await leader.getByRole('link', { name: 'Approvals' }).click()
  const card = leader.getByRole('listitem', { name: 'Request from trainee@crucible.local' })
  await expect(card.getByTestId('estimate')).toContainText('$0.50')
  await card.getByRole('button', { name: 'Approve' }).click()
  await expect(leader.getByText('Nothing waiting. The forge is quiet.')).toBeVisible()

  // The approved lab starts on the trainee's laptop (the lobby polls the pending request).
  await expect(trainee.getByRole('tab', { name: 'shell', exact: true })).toBeVisible({ timeout: 5 * 60_000 })

  // An admin pulls the kill switch: the lab dies and new requests are blocked.
  const admin = await login(browser, 'admin')
  await admin.getByRole('button', { name: /Administrator/ }).click()
  await admin.getByRole('menuitem', { name: 'Forge Status' }).click()
  await admin.getByRole('button', { name: 'Pause all labs' }).click()
  await expect(admin.getByTestId('kill-switch-status')).toContainText('Labs are paused')
  await expect(trainee.getByText('An admin paused all labs.')).toBeVisible({ timeout: 60_000 })
  await trainee.reload()
  await expect(trainee.getByText('Labs are paused by an admin.')).toBeVisible()

  // Resume so the rest of the suite can run labs.
  await admin.getByRole('button', { name: 'Resume labs' }).click()
  await expect(admin.getByTestId('kill-switch-status')).toContainText('Labs are running')

  // The Ledger shows the leader the team's budget burn and the paid lab (local-check has no AWS: estimates only).
  await leader.getByRole('link', { name: 'Ledger' }).click()
  await expect(leader.getByRole('meter', { name: 'The Forge spend' })).toBeVisible()
  await expect(leader.getByTestId('ledger-labs')).toContainText('forge-201 / 01-paid-lab')
})
