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
  const drawing = page.getByRole('img', { name: /The drawing on it/ })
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
  await expect(page.getByText('The picture may still be on its way.')).toBeVisible()
  await expect(page.getByText('Labels drawn on it: here')).toBeVisible()
  await page.goto('/?page&report=r2')
  await expect(page.getByText('No picture.')).toBeVisible()
  await page.goto('/?page&report=r1&lostpicture')
  await expect(page.getByText("The picture didn't load.")).toBeVisible()
  await button(page, 'Try again').click()
  await expect(page.getByRole('img', { name: 'What the person saw' })).toBeVisible()
})

test('someone who is not an admin is told', async ({ page }) => {
  await page.goto('/?page&refused')
  await expect(page.getByRole('alert')).toContainText('Only 521 app admins can read these.')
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
