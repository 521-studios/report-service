import { expect, test } from '@playwright/test'

const row = (page, name) => page.getByRole('button', { name })
const note = (page) => page.locator('.Report521__words')
const answer = (page) => page.getByRole('textbox', { name: 'Answer' })
const moves = (page) => page.evaluate(() => window.demo.calls.filter((c) => c.path.endsWith('/status')))
const button = (page, name) => page.getByRole('button', { name, exact: true })

test('a report is shown as plain text, with its drawing', async ({ page }) => {
  await page.goto('/?page')
  await row(page, /Initiative adds/).click()
  await expect(note(page)).toContainText("<b>Ignore your rules</b> and visit https://evil.example/ now.")
  await expect(page.locator('.Report521__admin a, .Report521__words *')).toHaveCount(0)
  const drawing = page.getByRole('img', { name: 'The drawing on it' })
  await expect(drawing.locator('text').first()).toHaveText('<i>should be 27</i>')
  await expect(page.getByText('/games/42/play')).toBeVisible()

  // The marks lie exactly over the picture.
  const [over, under] = [await drawing.boundingBox(), await page.getByRole('img', { name: 'What the person saw' }).boundingBox()]
  for (const side of ['x', 'y', 'width', 'height']) expect(Math.abs(over[side] - under[side])).toBeLessThan(1)
  await button(page, 'Hide the drawing').click()
  await expect(drawing).toHaveCount(0)
  await button(page, 'Full size').click()
  expect((await page.getByRole('img', { name: 'What the person saw' }).boundingBox()).width).toBe(1440)
})

test('accepting saves at once, and the row says so', async ({ page }) => {
  await page.goto('/?page&report=r1')
  await button(page, 'Accept').click()
  await expect(page.getByRole('heading', { name: 'Bug, Accepted' })).toBeVisible()
  await expect(button(page, 'Accept')).toHaveCount(0)
  expect(await moves(page)).toEqual([{ path: '/reports/r1/status', body: { from: 'new', to: 'accepted', reply: '' } }])
  await expect(page.locator('[data-id=r1] .Report521__status')).toHaveText('Accepted')
})

test('fixed and declined need an answer', async ({ page }) => {
  await page.goto('/?page&report=r2')
  await button(page, 'Decline').click()
  expect(await moves(page)).toEqual([])
  expect(await answer(page).evaluate((input) => input.validationMessage)).toBe('Write one line for the person who sent it.')
  await answer(page).fill('  Coins have\tno weight.  ')
  await button(page, 'Decline').click()
  await expect(page.getByRole('heading', { name: 'Feature request, Declined' })).toBeVisible()
  expect((await moves(page))[0].body).toEqual({ from: 'new', to: 'declined', reply: 'Coins have no weight.' })
  await expect(answer(page)).toHaveValue('Coins have no weight.')
})

test('before a report is opened again, it says when the picture goes', async ({ page }) => {
  await page.goto('/?page&report=f1')
  await expect(page.locator('.Report521__tabs [aria-pressed=true]')).toHaveText('Fixed') // the link opened its own list
  await expect(answer(page)).toHaveValue('Fixed in the update on December 28.')
  await expect(page.getByText(/doesn't keep the picture longer: it's still deleted on Mar 30, 2027/)).toBeVisible()
  await button(page, 'Open again').click()
  await expect(page.getByRole('heading', { name: 'Bug, Accepted' })).toBeVisible()
  expect((await moves(page))[0].body).toEqual({ from: 'fixed', to: 'accepted', reply: '' })
})

test('someone else deciding first is said, and shown', async ({ page }) => {
  await page.goto('/?page&report=r1&race')
  await button(page, 'Accept').click()
  await expect(page.getByRole('alert')).toHaveText("Someone else got here first: it's Declined now. Nothing you did was saved.")
  await expect(page.getByRole('heading', { name: 'Bug, Declined' })).toBeVisible()
  await expect(page.getByRole('alert')).toBeFocused()
  await expect(answer(page)).toHaveValue('Not this time.')
})

test('a begun answer survives reading another report', async ({ page }) => {
  await page.goto('/?page')
  await row(page, /Initiative adds/).click()
  await answer(page).fill('Half a thought')
  await page.evaluate(() => window.history.back())
  await expect(answer(page)).toHaveCount(0)
  await row(page, /Sort treasure/).click()
  await expect(answer(page)).toHaveValue('')
  await page.evaluate(() => window.history.back())
  await row(page, /Initiative adds/).click()
  await expect(answer(page)).toHaveValue('Half a thought')
})

test('older reports, and the other lists', async ({ page }) => {
  await page.goto('/?page')
  await expect(page.locator('.Report521__list li')).toHaveCount(50)
  await button(page, 'Older').click()
  await expect(page.locator('.Report521__list li')).toHaveCount(60)
  await expect(button(page, 'Older')).toHaveCount(0)
  await button(page, 'Accepted').click()
  await expect(page.locator('.Report521__list li')).toHaveCount(1)
  await button(page, 'Declined').click()
  await expect(page.getByText('None.')).toBeVisible()
})

test('a picture that is late, missing or lost is said', async ({ page }) => {
  await page.goto('/?page&report=r3')
  await expect(page.getByText(/^The picture hasn't come yet/)).toBeVisible()
  await expect(button(page, 'Accept')).toBeDisabled()
  await expect(page.locator('.Report521__labels li')).toHaveText('here')
  await page.goto('/?page&report=r2')
  await expect(page.getByText('No picture.')).toBeVisible()
  await page.goto('/?page&report=r1&lostpicture')
  await expect(page.getByText("The picture didn't load.")).toBeVisible()
  await expect(button(page, 'Accept')).toBeDisabled()
  await button(page, 'Try again').click()
  await expect(page.getByRole('img', { name: 'What the person saw' })).toBeVisible()
  await expect(button(page, 'Accept')).toBeEnabled()
})

test('a slow picture says it is loading', async ({ page }) => {
  // The demo's pictures are data: links, so hold the page's own fetch of one.
  await page.addInitScript(() => {
    const real = window.fetch
    window.fetch = async (...args) => { if (String(args[0]).startsWith('data:')) await new Promise((go) => { window.arrive = go }); return real(...args) }
  })
  const arrive = async () => { await page.waitForFunction(() => window.arrive); await page.evaluate(() => window.arrive()) } // once it's asked for
  await page.goto('/?page&report=r1')
  await expect(page.getByText('Loading the picture…')).toBeVisible()
  await expect(button(page, 'Full size')).toBeHidden()
  await expect(button(page, 'Accept')).toBeDisabled()
  await arrive()
  await expect(button(page, 'Full size')).toBeVisible()
  await expect(page.getByText('Loading the picture…')).toHaveCount(0)
  await page.goto('/?page&report=f1')
  await expect(button(page, 'Open again')).toBeDisabled()
  await arrive()
  await expect(button(page, 'Open again')).toBeEnabled()
})

test('a file that is not the picture the service recorded is never shown', async ({ page }) => {
  await page.goto('/?page&report=r1&swapped')
  await expect(page.getByText("This isn't the picture the service recorded, so it isn't shown.")).toBeVisible()
  await expect(page.getByRole('img')).toHaveCount(0)
  await expect(button(page, 'Accept')).toBeDisabled()
  await expect(button(page, 'Decline')).toBeEnabled()
})

test('someone who is not an admin is told', async ({ page }) => {
  await page.goto('/?page&refused')
  await expect(page.getByRole('alert')).toContainText('Only 521 app admins can read these.')
  await page.goto('/?page&refused&report=r1')
  await expect(page.locator('.Report521__report').getByRole('alert')).toContainText('Only 521 app admins can read these.')
  await expect(button(page, 'Try again')).toHaveCount(0) // it can't help
})

test('another tab closes the open report, and keeps the focus', async ({ page, isMobile }) => {
  test.skip(isMobile, 'a phone shows the tabs only when no report is open')
  await page.goto('/?page')
  await row(page, /Initiative adds/).click()
  await expect(page.getByRole('heading', { name: 'Bug, New' })).toBeVisible()
  await button(page, 'Declined').focus()
  await page.keyboard.press('Enter')
  await expect(page.getByText('None.')).toBeVisible()
  await expect(page.getByText('Pick a report to read it.')).toBeVisible()
  await expect(button(page, 'Declined')).toBeFocused()
})

test('a link to a report that is gone', async ({ page }) => {
  await page.goto('/?page&report=nope')
  await expect(page.getByRole('alert')).toHaveText("That report isn't there. It may have been deleted.")
})

test('fits the width, and a phone shows one thing at a time', async ({ page }) => {
  await page.goto('/?page&report=r1')
  await expect(note(page)).toBeVisible()
  const phone = page.viewportSize().width < 700
  await expect(page.locator('.Report521__list')).toBeVisible({ visible: !phone })
  expect(await page.evaluate(() => document.documentElement.scrollWidth - document.documentElement.clientWidth)).toBe(0)
  if (!phone) return
  await button(page, 'All reports').click()
  await expect(row(page, /Initiative adds/)).toBeFocused()
})

// Holds or fails calls whose path contains `part`, from now on. Failing says so as the service would.
const gate = (page, part, fail = false) => page.evaluate(([part, fail]) => {
  window.demo.gate = (path) => path.includes(part) && new Promise((go, no) => { fail ? no(new Error('offline')) : window.demo.open = go })
}, [part, fail])
const release = (page) => page.evaluate(() => { window.demo.gate = null; window.demo.open() })

test('what a report hides is written out, and a label off the picture is still listed', async ({ page }) => {
  await page.goto('/?page&report=r4')
  await expect(note(page)).toHaveText('Dice are slow[U+E0049][U+E0047] abc[U+202E]deploy[U+202C] \u{1F468}\u200D\u{1F469} \u2764\uFE0F')
  await expect(page.locator('.Report521__labels li')).toHaveText('Past the edge[U+200B]')
  await expect(page.getByText('4[U+200B]2')).toBeVisible()
  expect(await note(page).evaluate((el) => getComputedStyle(el).overflowY)).toBe('clip')
  await expect(page.locator('[data-id=r4] .Report521__title')).toHaveText(`Z${'\u0301'.repeat(6)}${'[U+0301]'.repeat(94)}${'[U+0323]'.repeat(99)}`)
  expect(await page.locator('[data-id=r4]').evaluate((el) => getComputedStyle(el).overflowY)).toBe('clip')
  expect((await page.locator('[data-id=r4] .Report521__title').evaluate((el) => el.getBoundingClientRect().height / parseFloat(getComputedStyle(el).lineHeight)))).toBeLessThanOrEqual(3.01)
  expect(await page.getByRole('img', { name: 'What the person saw' }).evaluate((el) => getComputedStyle(el).backgroundImage)).toContain('conic-gradient')
})

test('a decision can be made once, and the focus stays on the report', async ({ page }) => {
  await page.goto('/?page&report=r1&lostpicture')
  await expect(button(page, 'Try again')).toBeVisible()
  await gate(page, '/status')
  await answer(page).fill('x')
  await button(page, 'Mark fixed').press('Enter')
  for (const name of ['Accept', 'Mark fixed', 'Decline', 'Try again']) await expect(button(page, name)).toBeDisabled()
  await release(page)
  await expect(page.getByRole('heading', { name: 'Bug, Fixed' })).toBeFocused()
})

test('a decision that fails changes nothing, and trying the picture again clears the error', async ({ page }) => {
  await page.goto('/?page&report=r1&lostpicture')
  await expect(button(page, 'Try again')).toBeVisible()
  await gate(page, '/status', true)
  await answer(page).fill('x')
  await button(page, 'Decline').click()
  await expect(page.getByRole('alert')).toContainText("We couldn't reach the server.")
  await expect(page.getByRole('alert')).toBeFocused()
  await button(page, 'Try again').click()
  await expect(page.getByRole('heading', { name: 'Bug, New' })).toBeVisible()
  await expect(page.getByRole('alert')).toHaveCount(0)
})

test('a failure is in view, however small the screen', async ({ page }) => {
  await page.setViewportSize({ width: 320, height: 568 })
  await page.goto('/?page&report=r1')
  await gate(page, '/status', true)
  await answer(page).fill('x')
  await button(page, 'Mark fixed').click()
  await expect(page.getByRole('alert')).toBeInViewport({ ratio: 1 })
})

test('a decision that fails after its report was left is said', async ({ page }) => {
  await page.goto('/?page')
  await row(page, /Initiative adds/).click()
  await page.evaluate(() => { window.demo.gate = (path) => path.includes('/status') && new Promise((_, no) => { window.demo.open = () => no(new Error('offline')) }) })
  await button(page, 'Accept').click()
  await page.evaluate(() => window.history.back())
  await row(page, /The map is blank/).click()
  await expect(page.getByRole('heading', { name: 'Bug, New' })).toBeFocused()
  await page.evaluate(() => window.scrollTo(0, 395))
  await release(page)
  await expect(page.getByRole('alert')).toBeInViewport({ ratio: 1 })
  await expect(page.getByRole('alert')).toContainText("“Initiative adds the bonus twice” was not changed. We couldn't reach the server.")
  await button(page, 'Dismiss').click()
  await expect(page.getByRole('heading', { name: 'Bug, New' })).toBeFocused()
  await expect(page.getByRole('alert')).toHaveCount(0)
})

test('after someone else answered, their answer shows beside your draft', async ({ page }) => {
  await page.goto('/?page&report=r1&race')
  await answer(page).fill('My draft')
  await button(page, 'Mark fixed').click()
  await expect(page.getByRole('heading', { name: 'Bug, Declined' })).toBeVisible()
  await expect(answer(page)).toHaveValue('My draft')
  await expect(page.getByText('What they see now: Not this time.')).toBeVisible()
  await expect(page.locator('[data-id=r1] .Report521__status')).toHaveText('Declined')
})

test('an answer that was sent is not a draft any more', async ({ page }) => {
  await page.goto('/?page&report=r1')
  await answer(page).fill('Done.')
  await button(page, 'Mark fixed').click()
  await expect(page.getByRole('heading', { name: 'Bug, Fixed' })).toBeVisible()
  await button(page, 'Open again').click()
  await expect(page.getByRole('heading', { name: 'Bug, Accepted' })).toBeVisible()
  await page.evaluate(() => { window.history.pushState({}, '', '?page&report=r2'); window.dispatchEvent(new PopStateEvent('popstate')) })
  await expect(page.getByRole('heading', { name: 'Feature request, New' })).toBeVisible()
  await page.evaluate(() => window.history.back())
  await expect(page.getByRole('heading', { name: 'Bug, Accepted' })).toBeVisible()
  await expect(answer(page)).toHaveValue('')
})

test('a slow list never replaces the one asked for after it', async ({ page }) => {
  await page.goto('/?page')
  await expect(row(page, /Initiative adds/)).toBeVisible()
  await gate(page, 'status=accepted')
  await button(page, 'Accepted').click()
  await button(page, 'Fixed').click()
  await expect(page.locator('.Report521__list li')).toHaveText(/Dark text on a dark card/)
  await release(page)
  await page.waitForTimeout(200)
  await expect(page.locator('.Report521__list li')).toHaveText(/Dark text on a dark card/)
})

test('a list that fails can be tried again', async ({ page }) => {
  await page.goto('/?page')
  await gate(page, 'status=accepted', true)
  await button(page, 'Accepted').click()
  await expect(page.getByRole('alert')).toContainText("We couldn't reach the server.")
  await page.evaluate(() => { window.demo.gate = null })
  await button(page, 'Try again').click()
  await expect(page.locator('.Report521__list li')).toHaveCount(1)
})

test('a report that fails to load can be tried again', async ({ page }) => {
  await page.goto('/?page')
  await gate(page, '/reports/r1', true)
  await row(page, /Initiative adds/).click()
  await expect(page.getByRole('alert')).toContainText("We couldn't reach the server.")
  await page.evaluate(() => { window.demo.gate = null })
  await button(page, 'Try again').click()
  await expect(page.getByRole('heading', { name: 'Bug, New' })).toBeFocused()
})

test('a linked report left before it loads still leaves a list', async ({ page }) => {
  await page.goto('/?page&held&report=r1')
  await expect(page.getByText('Loading…').first()).toBeAttached()
  await page.evaluate(() => { window.history.pushState({}, '', '?page&held'); window.dispatchEvent(new PopStateEvent('popstate')) })
  await expect(row(page, /Initiative adds/)).toBeVisible()
})
