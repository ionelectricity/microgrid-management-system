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

  // Power: the simulated UPS and the DC microgrid with its sectors. A
  // utility failure puts the UPS on battery.
  await page.getByRole('link', { name: 'Dashboard' }).click()
  await page.getByRole('tab', { name: 'Power' }).click()
  const ups = page.getByTestId('ups-sim-room')
  await expect(ups.getByText('On mains')).toBeVisible()
  const dc = page.getByTestId('dc-panel')
  await expect(dc.getByText('DC microgrid')).toBeVisible()
  await expect(dc.getByRole('row', { name: /Sector 1/ })).toBeVisible()
  await page.request.post('/api/v1/commands', {
    headers: { 'X-CSRF-Token': me.csrfToken },
    data: {
      action: 'sim.inject',
      target: 'sim-room',
      value: 'utility_failure',
      confirm: true,
    },
  })
  await expect(ups.getByText('On battery')).toBeVisible()

  // Security: the leak contact is active.
  await page.getByRole('tab', { name: 'Security' }).click()
  const leak = page.getByTestId('security-sim-room/zone1.leak')
  await expect(leak.getByText('Leak', { exact: true })).toBeVisible()

  // IO: an operator switches an output; the command is confirmed by the
  // device's next reading. The timers are listed.
  await page.getByRole('tab', { name: 'IO' }).click()
  const fan = page.getByRole('row', { name: /Extract fan output/ })
  await expect(fan.getByText('off', { exact: true })).toBeVisible()
  await fan.getByRole('button', { name: 'Switch on' }).click()
  await page.getByLabel(/Reason/).fill('e2e: ventilate')
  await page.getByRole('button', { name: 'Send' }).click()
  await expect(page.getByText('Command confirmed').first()).toBeVisible()
  await expect(fan.getByText('on', { exact: true })).toBeVisible()
  await expect(page.getByText('Beacon off every night')).toBeVisible()

  // Notifications: the critical alarms went to the log and, as a dry
  // run, to the webhook; a test message can be sent.
  await page.getByRole('link', { name: 'Notifications' }).click()
  await expect(page.getByTestId('channel-noc-webhook').getByText('dry run')).toBeVisible()
  const sent = page.getByRole('row', { name: /noc-webhook.*CRITICAL alarm: Zone 1 water leak/ })
  await expect(sent.first()).toBeVisible()
  await expect(sent.first().getByText('dry run')).toBeVisible()
  await page.getByTestId('channel-log').getByRole('button', { name: 'Send a test' }).click()
  await expect(page.getByText('Test sent').first()).toBeVisible()

  // System: the audit chain verifies; the activity log shows the user's
  // commands.
  await page.getByRole('link', { name: 'System' }).click()
  await expect(page.getByText('SEMITRONICA-DC-EMS-MIB')).toBeVisible()
  await page.getByRole('button', { name: 'Verify the chain' }).click()
  await expect(page.getByTestId('audit-result')).toContainText('Intact')
  await page.getByLabel('User').fill('admin')
  await expect(page.getByRole('row', { name: /command.*admin/ }).first()).toBeVisible()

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
