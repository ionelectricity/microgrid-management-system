import { expect, test } from '@playwright/test'

// One session through the app against the backend's simulators: the first
// login with its forced password change, the live dashboard, a command, and
// an alarm from raise to acknowledgement.

const first = 'e2e first admin password'
const chosen = 'e2e chosen admin password'

test('login, live view, a command and an alarm', async ({ page }) => {
  await page.goto('/data-centers/dashboard')
  await expect(page).toHaveURL(/\/data-centers\/sign-in/)

  await page.getByLabel('User name').fill('admin')
  await page.getByLabel('Password').fill(first)
  await page.getByRole('button', { name: 'Login' }).click()

  // The bootstrap account must choose its own password first.
  const dialog = page.getByRole('dialog', { name: 'Choose your password' })
  await expect(dialog).toBeVisible()
  await dialog.getByLabel('Current password').fill(first)
  await dialog.getByLabel('New password', { exact: true }).fill(chosen)
  await dialog.getByLabel('New password again').fill(chosen)
  await dialog.getByRole('button', { name: 'Change password' }).click()
  await expect(dialog).toBeHidden()

  // Live view: the zone card fills from the WebSocket, and the screen says
  // the values are simulated.
  await expect(page.getByText('Simulated data')).toBeVisible()
  await expect(page.getByText('Cold aisle A').first()).toBeVisible()
  await expect(page.getByText(/\d+\.\d °C/).first()).toBeVisible()
  await expect(page.getByText(/warn ≥ 27 °C/)).toBeVisible()

  // A command, through the API with the session's CSRF token: start a
  // simulated leak.
  const me = await (await page.request.get('/api/v1/auth/me')).json()
  const res = await page.request.post('/api/v1/commands', {
    headers: { 'X-CSRF-Token': me.csrfToken },
    data: {
      action: 'sim.inject',
      target: 'sim-room',
      sector: 1,
      value: 'leak',
      confirm: true,
    },
  })
  expect((await res.json()).status).toBe('sent')

  // The alarm shows up live, then gets acknowledged from the list.
  await expect(page.getByText('Zone 1 water leak: true')).toBeVisible()
  await page.getByRole('link', { name: 'Alarms' }).click()
  const row = page.getByRole('row', { name: /Zone 1 water leak/ })
  await expect(row).toBeVisible()
  await expect(row.getByText('New', { exact: true })).toBeVisible()
  await row.getByRole('button', { name: 'Alarm actions' }).click()
  await page.getByRole('menuitem', { name: 'Acknowledge' }).click()
  await page.getByLabel('Comment (optional)').fill('checked the floor sensor')
  await page.getByRole('button', { name: 'Acknowledge', exact: true }).click()
  await expect(row.getByText('Acknowledged', { exact: true })).toBeVisible()
  await expect(row.getByText('acknowledged by admin')).toBeVisible()

  // The devices page shows the simulators communicating.
  await page.getByRole('link', { name: 'Devices' }).click()
  await expect(page.getByText('Simulated server room')).toBeVisible()
  await expect(page.getByText('Communicating').first()).toBeVisible()

  // User management: an admin adds an operator with a temporary password.
  await page.getByRole('link', { name: 'Users' }).click()
  await page.getByRole('button', { name: 'Add user' }).click()
  const add = page.getByRole('dialog', { name: 'Add user' })
  await add.getByLabel('User name').fill('op1')
  await add.getByLabel('Name', { exact: true }).fill('Night shift')
  await add.getByRole('combobox').click()
  await page.getByRole('option', { name: 'Operator' }).click()
  await add.getByLabel('Password').fill('temporary password 1')
  await add.getByRole('button', { name: 'Add user' }).click()
  const opRow = page.getByRole('row', { name: /op1/ })
  await expect(opRow).toBeVisible()
  await expect(opRow.getByText('Operator')).toBeVisible()
  await expect(opRow.getByText('Temporary password')).toBeVisible()

  // Logging out ends the session.
  await page.getByRole('button', { name: 'Account menu' }).click()
  await page.getByRole('menuitem', { name: 'Log out' }).click()
  await expect(page).toHaveURL(/\/data-centers\/sign-in/)
  expect((await page.request.get('/api/v1/auth/me')).status()).toBe(401)
})
