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

// The second session: an OCPP charge point (dc-ems's simulated vehicle,
// connected to the central system) started from the dashboard and held by
// its circuit, the energy accounting, the floor plan and the site report.
test('charging, energy, the floor plan and reports', async ({ page }) => {
  await page.goto('/data-centers/sign-in')
  await page.getByLabel('User name').fill('admin')
  await page.getByLabel('Password').fill(chosen)
  await page.getByRole('button', { name: 'Login' }).click()
  await expect(page.getByText('Simulated data')).toBeVisible()

  // The charge point has connected; the vehicle plugs in 20 s after the
  // start, then an operator starts the session.
  await page.getByRole('tab', { name: 'Power' }).click()
  const charger = page.getByTestId('charger-carport')
  await expect(charger.getByText(/OCPP 1\.6J · dc-ems simulator/)).toBeVisible()
  const conn = page.getByTestId('connector-carport-1')
  await expect(conn.getByText('Vehicle connected')).toBeVisible({
    timeout: 30 * 1000,
  })
  await conn.getByRole('button', { name: 'Start' }).click()
  await page.getByLabel(/Reason/).fill('e2e: charge the van')
  await page.getByRole('button', { name: 'Start', exact: true }).last().click()
  await expect(page.getByText('Command sent').first()).toBeVisible()
  // The circuit raises a new session's limit at most every 30 s; at its
  // minimum or above, the vehicle charges.
  await expect(conn.getByText('Charging', { exact: true })).toBeVisible({
    timeout: 45 * 1000,
  })
  // The car park feeder (7.4 kW) holds the 16 A charger at 10.7 A.
  const feeder = page.getByTestId('circuit-car-park')
  await expect(feeder.getByText('carport c1: 10.7 A of 16 A')).toBeVisible({
    timeout: 45 * 1000,
  })
  await expect(feeder.getByText('within limits')).toBeVisible()

  // Energy: the meters are found by name, the grid is priced, and the
  // plan is listed; the CSV has a row per meter and slot.
  await page.getByRole('link', { name: 'Energy' }).click()
  await expect(page.getByRole('heading', { name: 'Energy' })).toBeVisible()
  await expect(page.getByTestId('meter-sim-dc.grid')).toBeVisible()
  await expect(page.getByTestId('meter-carport.c1')).toBeVisible()
  await expect(page.getByTestId('energy-total-grid')).toBeVisible()
  await expect(page.getByTestId('plan-night-purge').getByText('disabled')).toBeVisible()
  await expect(page.getByTestId('tariffs')).toContainText('Grid:')
  const csv = await page.request.get(
    await page.getByRole('link', { name: 'Download CSV' }).getAttribute('href') ?? ''
  )
  expect(csv.headers()['content-type']).toContain('text/csv')
  expect(await csv.text()).toMatch(/^start,meter,name,group,energy_kwh/)

  // The floor plan: markers on the drawing, with their values on hover.
  await page.getByRole('link', { name: 'Floor plan' }).click()
  const plan = page.getByTestId('floorplan-site')
  await expect(plan.getByRole('img', { name: 'Site plan' })).toBeVisible()
  const marker = page.getByTestId('marker-0')
  await expect(marker).toHaveAttribute('data-state', /ok|warning|critical/)
  await marker.hover()
  await expect(page.getByRole('tooltip').getByText(/Zone 1 cold aisle temperature/)).toBeVisible()
  await expect(page.getByTestId('marker-3')).toHaveAccessibleName(/Carport charger/)

  // Reports: the daily schedule is made on demand and archived, and a
  // report for any period downloads as a PDF.
  await page.getByRole('link', { name: 'Reports' }).click()
  const daily = page.getByTestId('schedule-daily')
  await expect(daily).toBeVisible()
  await daily.getByRole('button', { name: 'Make now' }).click()
  await expect(page.getByText(/Report for \d{4}-\d{2}-\d{2} made/).first()).toBeVisible()
  await expect(page.getByRole('link', { name: /^e2e-daily-\d{4}-\d{2}-\d{2}\.pdf$/ })).toBeVisible()
  const [download] = await Promise.all([
    page.waitForEvent('download'),
    page.getByRole('link', { name: 'Download the PDF' }).click(),
  ])
  expect(download.suggestedFilename()).toMatch(/^e2e-report-.*\.pdf$/)
  const pdf = await page.request.get(
    (await page.getByRole('link', { name: 'Download the PDF' }).getAttribute('href')) ?? ''
  )
  expect(pdf.headers()['content-type']).toBe('application/pdf')
  expect((await pdf.body()).subarray(0, 7).toString()).toBe('%PDF-1.')
})
