import { execFileSync } from 'node:child_process'
import { expect, test } from '@playwright/test'
import { addParticipant, login } from './helpers'

// Forge 401's namespace lab on Crucible's own cluster (kind here): no agent, no virtual cluster, and a web page the lab
// serves, opened from the lab page through Traefik's Gateway on localhost:18081 (cluster-check.sh port-forwards it).
test('a namespace lab on Crucible\'s cluster: what it uses, and its web page', async ({ browser }) => {
  const leader = await login(browser, 'leader')
  await addParticipant(leader, 'forge-401', 'trainee@crucible.local')

  const trainee = await login(browser, 'trainee')
  await trainee.goto('/p/forge/forge-401/m/02-web-heat/lab')
  await trainee.getByLabel('Run it on').selectOption({ label: "Crucible's cluster · nothing to install" })
  await trainee.getByRole('button', { name: /^Ignite (the forge|again)$/ }).click() // again: a KEEP=1 stack's earlier lab
  await expect(trainee.getByRole('tab', { name: 'shell', exact: true })).toBeVisible({ timeout: 5 * 60_000 })

  // What this lab uses: its reservation (the namespace lab's defaults), what its pods claim, and its share.
  const uses = trainee.getByRole('region', { name: 'What this lab uses' })
  await expect(uses).toBeVisible({ timeout: 30_000 })
  await expect(uses).toContainText('Namespace lab.')
  await expect(uses).toContainText('of 10') // pods, of the 10 a namespace lab reserves
  await expect(uses).toContainText(/Reserved: .* of Crucible's cluster CPU/)

  // Open hearth: a new tab on the lab's own origin, signed in by the enter link, showing the lab's page.
  const [tab] = await Promise.all([
    trainee.waitForEvent('popup'),
    trainee.getByRole('button', { name: 'Open hearth', exact: true }).click(),
  ])
  await expect(tab.getByRole('heading', { name: 'The hearth is lit.' })).toBeVisible({ timeout: 30_000 })
  const info = await (await trainee.request.get('/api/programs/forge/forge-401/modules/02-web-heat/lab')).json()
  expect(tab.url()).toBe(`http://hearth-${info.lab.id}.lab.localhost:18081/`) // the token is gone from the address
  expect(info.lab.cluster_context).toBe('crucible-hosted')
  await tab.close()

  await trainee.getByRole('button', { name: 'Check' }).click()
  await expect(trainee.getByText(/Lab forged/)).toBeVisible({ timeout: 90_000 })

  const ns = `lab-${info.lab.id}`
  await trainee.getByRole('button', { name: 'End lab' }).click()
  await expect(trainee.getByRole('heading', { name: 'The forge has cooled' })).toBeVisible({ timeout: 3 * 60_000 })
  await expect(async () => {
    const left = execFileSync('kubectl', ['--kubeconfig', process.env.CRUCIBLE_E2E_KUBECONFIG!, 'get', 'ns', ns, '--ignore-not-found', '-o', 'name']).toString().trim()
    expect(left).toBe('')
  }).toPass({ timeout: 3 * 60_000 })
})
