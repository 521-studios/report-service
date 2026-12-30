import { expect, test } from '@playwright/test'

const button = (page) => page.getByRole('button', { name: /^Report a problem/ })
const screen = (page) => page.getByRole('dialog', { name: 'Report a problem' })
const send = (page) => page.getByRole('button', { name: 'Send', exact: true })
const note = (page) => page.getByRole('textbox', { name: /What/ })
const marks = (page) => page.locator('.Report521__marks')

async function open(page, query = '') {
  await page.goto(`/?${query}`)
  await button(page).click()
  await expect(screen(page)).toBeVisible()
}

// Drags across the picture, in fractions of its size.
async function drag(page, tool, [x1, y1], [x2, y2]) {
  await page.getByRole('button', { name: tool, exact: true }).click()
  const box = await marks(page).boundingBox()
  const at = (x, y) => [box.x + box.width * x, box.y + box.height * y]
  await page.mouse.move(...at(x1, y1))
  await page.mouse.down()
  await page.mouse.move(...at((x1 + x2) / 2, (y1 + y2) / 2))
  await page.mouse.move(...at(x2, y2))
  await page.mouse.up()
}

const sent = (page) => page.evaluate(() => window.demo.calls.filter((c) => c.path === '/reports').map((c) => c.body))

// The uploaded picture: its type, size, raw bytes as text, and the colours at the given fractions.
const uploaded = (page, points = []) => page.evaluate(async (points) => {
  const form = Object.fromEntries(window.demo.uploads.at(-1))
  const names = window.demo.uploads.at(-1).map(([name]) => name)
  const image = await createImageBitmap(form.file)
  const canvas = Object.assign(document.createElement('canvas'), { width: image.width, height: image.height })
  const ink = canvas.getContext('2d')
  ink.drawImage(image, 0, 0)
  const all = ink.getImageData(0, 0, image.width, image.height).data
  let solid = true
  for (let i = 3; i < all.length; i += 4) solid &&= all[i] === 255
  const bytes = new Uint8Array(await form.file.arrayBuffer())
  return {
    names, solid, type: form.file.type, declared: form['Content-Type'], width: image.width, height: image.height,
    text: Array.from(bytes, (b) => String.fromCharCode(b)).join(''),
    colours: points.map(([x, y]) => [...ink.getImageData(Math.floor(image.width * x), Math.floor(image.height * y), 1, 1).data].slice(0, 3)),
  }
}, points)

test('sends the picture, the marks and where it happened', async ({ page }) => {
  await open(page, 'token=hunter2')
  await drag(page, 'Box', [0.2, 0.3], [0.5, 0.5])
  await drag(page, 'Arrow', [0.6, 0.6], [0.8, 0.8])
  await page.getByRole('button', { name: 'Text', exact: true }).click()
  const box = await marks(page).boundingBox()
  await page.mouse.click(box.x + box.width * 0.3, box.y + box.height * 0.7)
  await page.getByRole('textbox', { name: 'Label text' }).fill('here')
  await page.keyboard.press('Enter')
  await note(page).fill('The total is wrong')
  await page.getByRole('radio', { name: 'Feature request' }).check()
  await send(page).click()
  await expect(page.getByText('Sent. The answer will show here, under the bullhorn.')).toBeVisible()

  const [body] = await sent(page)
  expect(body).toMatchObject({ app: 'party-treasure', version: 'demo', game_id: '42', kind: 'feature', note: 'The total is wrong', image_type: 'image/png', page: '/' })
  expect(body).not.toHaveProperty('encounter_id') // the demo's is null
  expect(body.marks.map((m) => Object.keys(m).sort().join())).toEqual(['h,type,w,x,y', 'type,x1,x2,y1,y2', 'text,type,x,y'])
  expect(JSON.stringify(body)).not.toContain('hunter2')
  const { width, height } = page.viewportSize()
  const scale = Math.min(await page.evaluate(() => window.devicePixelRatio), 2)
  const picture = await uploaded(page)
  // The admin page takes anything see-through as a picture made by hand.
  expect(picture).toMatchObject({ solid: true, type: 'image/png', declared: 'image/png', width: width * scale, height: height * scale })
  expect(picture.names.at(-1)).toBe('file') // S3 ignores what comes after it
  expect(body.marks[0].x / picture.width).toBeCloseTo(0.2, 1)
})

test('the picture is what was on screen: scrolled, with the sticky bars', async ({ page }) => {
  await page.goto('/')
  await page.evaluate(() => window.scrollTo(0, 400))
  await button(page).click()
  await note(page).fill('x')
  await send(page).click()
  await expect(page.getByText(/^Sent\./)).toBeVisible()
  const { height } = page.viewportSize()
  const { colours: [band, bar] } = await uploaded(page, [[0.01, 28 / height], [0.9, 80 / height]])
  expect(band).toEqual([247, 150, 57])
  expect(bar).toEqual([20, 23, 27])
})

test('covered parts are gone from the file, and covers are never sent as marks', async ({ page }) => {
  await page.goto('/')
  const secret = await page.locator('#secret').boundingBox()
  await button(page).click()
  await expect(screen(page)).toBeVisible()
  const { width, height } = page.viewportSize()
  const [left, top, right, bottom] = [secret.x / width, secret.y / height, (secret.x + secret.width) / width, (secret.y + secret.height) / height]
  await expect(page.getByText('Covered parts are removed')).toHaveCount(0)
  await drag(page, 'Cover', [left / 2, top - 0.01], [Math.min(right + 0.01, 0.995), bottom + 0.01])
  await expect(page.getByText("Covered parts are removed from the picture before it's sent.")).toBeVisible()
  await note(page).fill('x')
  await send(page).click()
  await expect(page.getByText(/^Sent\./)).toBeVisible()
  const grid = Array.from({ length: 60 }, (_, i) => [left + (right - left) * (0.01 + i % 20 / 20.5), top + (bottom - top) * [0.1, 0.5, 0.9][Math.floor(i / 20)]])
  const { colours } = await uploaded(page, [...grid, [0.5, 0.95]])
  expect(colours.slice(0, -1).every((c) => c.join() === '0,0,0')).toBe(true)
  expect(colours.at(-1)).not.toEqual([0, 0, 0]) // only what was covered
  expect((await sent(page))[0].marks).toEqual([])
})

test('a stroke ends where it was lifted, even if the page was too busy to follow', async ({ page }) => {
  await open(page)
  await page.getByRole('button', { name: 'Cover', exact: true }).click()
  await marks(page).evaluate(async (svg) => {
    svg.setPointerCapture = () => {} // it refuses a made-up pointer
    const { left, top, width, height } = svg.getBoundingClientRect()
    const send = (type, x, y) => svg.dispatchEvent(new PointerEvent(type, { bubbles: true, isPrimary: true, pointerId: 7, button: 0, clientX: left + width * x, clientY: top + height * y }))
    send('pointerdown', 0.2, 0.2)
    await Promise.resolve() // React has seen it, but nothing after it is drawn before the lift
    send('pointermove', 0.4, 0.4)
    send('pointermove', 0.8, 0.6)
    send('pointerup', 0.8, 0.6)
  })
  const cover = page.locator('.Report521__marks rect').last()
  await expect(cover).toBeVisible()
  const [box, all] = [await cover.boundingBox(), await marks(page).boundingBox()]
  expect(box.width / all.width).toBeCloseTo(0.6, 1)
  expect(box.height / all.height).toBeCloseTo(0.4, 1)
})

test('Undo takes a cover back', async ({ page }) => {
  await open(page)
  await drag(page, 'Cover', [0.1, 0.1], [0.9, 0.4])
  await page.getByRole('button', { name: 'Undo' }).click()
  await expect(page.locator('.Report521__cover')).toHaveCount(0)
  await note(page).fill('x')
  await send(page).click()
  await expect(page.getByText(/^Sent\./)).toBeVisible()
  expect((await uploaded(page, [[0.5, 0.2]])).colours[0]).not.toEqual([0, 0, 0])
})

test('sends without the picture, and says nothing of one', async ({ page }) => {
  await open(page)
  await drag(page, 'Box', [0.2, 0.3], [0.5, 0.5])
  await note(page).fill('Just words')
  await page.getByRole('button', { name: 'Send without the picture' }).click()
  await expect(page.getByText(/^Sent\./)).toBeVisible()
  expect((await sent(page))[0]).toMatchObject({ image_type: '', marks: [] })
  expect(await page.evaluate(() => window.demo.uploads.length)).toBe(0)
})

test('a note is required, and blanks are not one', async ({ page }) => {
  await open(page)
  await note(page).fill('  \n ')
  await send(page).click()
  await expect(note(page)).toBeFocused()
  expect(await sent(page)).toEqual([])
})

// A JPEG with a place written in it, as a phone's camera does.
async function photo(page, width, height) {
  const base64 = await page.evaluate(async ([width, height]) => {
    const canvas = Object.assign(document.createElement('canvas'), { width, height })
    const ink = canvas.getContext('2d')
    ink.fillStyle = '#0a0'
    ink.fillRect(0, 0, width, height)
    return canvas.toDataURL('image/jpeg').split(',')[1]
  }, [width, height])
  const jpeg = Buffer.from(base64, 'base64')
  const exif = Buffer.from('Exif\0\0GPS 51.5007N 0.1246W')
  const segment = Buffer.concat([Buffer.from([0xff, 0xe1, 0, exif.length + 2]), exif])
  return { name: 'me.jpg', mimeType: 'image/jpeg', buffer: Buffer.concat([jpeg.subarray(0, 2), segment, jpeg.subarray(2)]) }
}

test('my own picture replaces the capture, without its location', async ({ page }) => {
  await open(page)
  await drag(page, 'Box', [0.2, 0.3], [0.5, 0.5])
  const file = await photo(page, 4000, 2000)
  expect(file.buffer.includes('GPS 51.5007N')).toBe(true)
  const asked = []
  page.on('dialog', (d) => { asked.push(d.message()); d.accept() })
  const chooser = page.waitForEvent('filechooser')
  await page.getByRole('button', { name: 'Use my own picture' }).click()
  await (await chooser).setFiles(file)
  await expect(page.locator('.Report521__marks g')).toHaveCount(0)
  expect(asked).toEqual(['Use another picture? What you drew on this one will be lost.'])
  await note(page).fill('x')
  await send(page).click()
  await expect(page.getByText(/^Sent\./)).toBeVisible()
  const picture = await uploaded(page, [[0.5, 0.5]])
  expect(picture).toMatchObject({ type: 'image/jpeg', declared: 'image/jpeg', width: 3000, height: 1500 })
  expect(picture.text).not.toContain('GPS')
  expect(picture.colours[0][1]).toBeGreaterThan(150)
})

test('a file that is no picture is refused, and the capture stays', async ({ page }) => {
  await open(page)
  await page.getByLabel('Picture from this device').setInputFiles({ name: 'x.png', mimeType: 'image/png', buffer: Buffer.from('<html>') })
  await expect(page.getByRole('alert')).toHaveText("That file isn't a picture we can read.")
  await expect(marks(page)).toBeVisible()
})

test('when the page can\'t be captured, a picture or a note still can be sent', async ({ page }) => {
  await open(page, 'nocapture')
  await expect(page.getByText("We couldn't take a picture of this page.")).toBeVisible()
  await expect(page.getByRole('button', { name: 'Use my own picture' })).toBeVisible()
  await expect(page.getByText('521 app admins can see')).toHaveCount(0)
  await note(page).fill('x')
  await send(page).click()
  await expect(page.getByText(/^Sent\./)).toBeVisible()
  expect((await sent(page))[0].image_type).toBe('')
})

test('a refused report keeps the note and says why', async ({ page }) => {
  await open(page, 'fail=daily_limit')
  await note(page).fill('Precious words')
  await send(page).click()
  await expect(page.getByRole('alert')).toContainText("Not sent. You've sent 10 reports today")
  await expect(note(page)).toHaveValue('Precious words')
  await expect(send(page)).toBeEnabled()
})

test('one failed upload is tried again', async ({ page }) => {
  await open(page, 'lose=1')
  await note(page).fill('x')
  await send(page).click()
  await expect(page.getByText(/^Sent\./)).toBeVisible()
  await expect(page.getByText("The picture didn't upload")).toHaveCount(0)
  expect(await page.evaluate(() => window.demo.uploads.length)).toBe(1)
})

test('a lost picture is not a lost report', async ({ page }) => {
  await open(page, 'lose=2')
  await note(page).fill('x')
  await send(page).click()
  await expect(page.getByText("The picture didn't upload, so we have your note without it.")).toBeVisible()
  expect(await sent(page)).toHaveLength(1)
})

test('Escape asks before it discards, every time', async ({ page }) => {
  await open(page)
  await note(page).fill('Precious words')
  let asked = 0
  page.on('dialog', (d) => { asked += 1; d.dismiss() })
  await page.keyboard.press('Escape')
  await page.keyboard.press('Escape')
  await page.keyboard.press('Escape')
  expect(asked).toBe(3)
  await expect(note(page)).toHaveValue('Precious words')
})

test('no way out loses a report without asking', async ({ page }) => {
  await open(page, 'fail=daily_limit')
  await note(page).fill('Precious words')
  await send(page).click()
  await expect(page.getByRole('alert')).toBeVisible()
  let asked = 0
  page.on('dialog', (d) => { asked += 1; d.dismiss() })
  await page.evaluate(() => document.activeElement.blur()) // where a failed send leaves the focus
  for (let i = 0; i < 3; i += 1) await page.keyboard.press('Escape')
  expect(asked).toBe(3)
  await page.getByRole('button', { name: 'Cancel' }).click()
  expect(asked).toBe(4)
  await page.evaluate(() => document.querySelector('dialog').close()) // as a phone's second Back does
  await expect.poll(() => asked).toBe(5)
  await expect(note(page)).toHaveValue('Precious words')
  await expect(note(page)).toBeInViewport()
})

test('marks alone are worth asking about, and yes discards', async ({ page }) => {
  await open(page)
  await drag(page, 'Box', [0.2, 0.3], [0.5, 0.5])
  const asked = []
  page.on('dialog', (d) => { asked.push(d.message()); d.accept() })
  await page.getByRole('button', { name: 'Cancel' }).click()
  await expect(screen(page)).toHaveCount(0)
  expect(asked).toEqual(['Discard this report?'])
})

test('while it sends, nothing can be drawn, and leaving says it may still arrive', async ({ page }) => {
  await open(page, 'stuck')
  await page.getByRole('button', { name: 'Cover', exact: true }).click()
  await note(page).fill('x')
  const box = await marks(page).boundingBox()
  const drawTo = async (x, y) => page.mouse.move(box.x + box.width * x, box.y + box.height * y)
  await drawTo(0.2, 0.2)
  await page.mouse.down()
  await drawTo(0.6, 0.6)
  await expect(page.locator('.Report521__cover')).toHaveCount(1)
  await send(page).evaluate((el) => el.click()) // by keyboard, with the cover half drawn
  await expect(page.getByRole('button', { name: 'Sending…' })).toBeVisible()
  await expect(page.locator('.Report521__cover')).toHaveCount(0)
  await page.mouse.up()
  await drawTo(0.2, 0.2)
  await page.mouse.down()
  await drawTo(0.6, 0.6)
  await page.mouse.up()
  await expect(page.locator('.Report521__cover')).toHaveCount(0)
  const asked = []
  page.on('dialog', (d) => { asked.push(d.message()); if (asked.length === 1) d.dismiss(); else d.accept() })
  await page.keyboard.press('Escape')
  await expect(screen(page)).toBeVisible()
  await page.getByRole('button', { name: 'Cancel' }).click()
  await expect(screen(page)).toHaveCount(0)
  expect(asked).toEqual(Array(2).fill('Still sending. Leave anyway? The report may still arrive.'))
})

test('Your reports: focus follows, closing asks, and a cancelled file chooser does not', async ({ page }) => {
  await open(page)
  await note(page).fill('Precious words')
  let asked = 0
  page.on('dialog', (d) => { asked += 1; d.dismiss() })
  await page.getByLabel('Picture from this device').evaluate((el) => el.dispatchEvent(new Event('cancel', { bubbles: true })))
  expect(asked).toBe(0)
  await page.getByRole('button', { name: 'Your reports' }).click()
  await expect(page.getByRole('button', { name: 'New report' })).toBeFocused()
  await page.getByRole('button', { name: 'Close' }).click()
  expect(asked).toBe(1)
  await page.getByRole('button', { name: 'New report' }).click()
  await expect(page.getByRole('button', { name: 'Box', exact: true })).toBeFocused()
  await expect(note(page)).toHaveValue('Precious words')
})

for (const [width, height, scrolls] of [[320, 568], [390, 480], [320, 480, true]]) {
  test(`at ${width}x${height} the note shows, even with a cover and an error`, async ({ page }) => {
    await page.setViewportSize({ width, height })
    await open(page, 'fail=daily_limit')
    await drag(page, 'Cover', [0.1, 0.1], [0.9, 0.4])
    await note(page).fill('one\ntwo')
    await send(page).click()
    await expect(page.getByRole('alert')).toBeVisible()
    const seen = await page.evaluate(() => {
      const box = (name) => document.querySelector(name).getBoundingClientRect()
      const [form, label, words, picture, buttons] = ['form', '.Report521__note', 'textarea', '.Report521__frame', '.Report521__buttons'].map((n) => box(`.Report521 ${n}`))
      const row = [...document.querySelectorAll('.Report521__tools button')].map((b) => b.getBoundingClientRect().top)
      return { label: label.top >= form.top, words: Math.min(words.bottom, form.bottom) - words.top, picture: picture.height, row: new Set(row).size, end: buttons.bottom,
        apart: box('.Report521__tools').bottom <= label.top, wide: document.querySelector('.Report521__new').scrollWidth }
    })
    expect(seen).toMatchObject({ label: true, row: 1, apart: true, wide: width })
    expect(seen.words).toBeGreaterThanOrEqual(8 + 2 * 22)
    expect(seen.picture).toBeGreaterThanOrEqual(80)
    if (!scrolls) expect(seen.end).toBeLessThanOrEqual(height)
    await send(page).scrollIntoViewIfNeeded()
    await expect(send(page)).toBeInViewport({ ratio: 1 })
  })
}

test('a picture that cannot be covered is not sent', async ({ page }) => {
  await open(page)
  await drag(page, 'Cover', [0.1, 0.1], [0.9, 0.4])
  await note(page).fill('x')
  await page.evaluate(() => { HTMLCanvasElement.prototype.toBlob = function (done) { done(null) } })
  await send(page).click()
  await expect(page.getByRole('alert')).toHaveText("Not sent. We couldn't cover the picture. Try again, or send without it.")
  expect(await sent(page)).toEqual([])
})

test('Escape in a label drops the label only', async ({ page }) => {
  await open(page)
  await page.getByRole('button', { name: 'Text', exact: true }).click()
  await marks(page).click()
  await page.getByRole('textbox', { name: 'Label text' }).fill('no')
  await page.keyboard.press('Escape')
  await expect(page.getByRole('textbox', { name: 'Label text' })).toHaveCount(0)
  await expect(page.locator('.Report521__marks text')).toHaveCount(0)
  await expect(screen(page)).toBeVisible()
})

test('the picture shows, and leaves the email out', async ({ page }) => {
  await page.goto('/')
  const email = await page.locator('#email').boundingBox()
  await button(page).click()
  const shown = page.getByAltText('What will be sent')
  await expect.poll(() => shown.evaluate((img) => img.complete && img.naturalWidth)).toBeGreaterThan(0)
  await note(page).fill('x')
  await send(page).click()
  await expect(page.getByText(/^Sent\./)).toBeVisible()
  const { width, height } = page.viewportSize()
  const row = Array.from({ length: 20 }, (_, i) => [(email.x + email.width * (i + 0.5) / 20) / width, (email.y + email.height / 2) / height])
  const { colours } = await uploaded(page, row)
  expect(new Set(colours.map(String))).toEqual(new Set(['247,150,57'])) // the bare band
})

test('a page with no colour of its own is sent as it looks: white', async ({ page }) => {
  await open(page, 'plain')
  await note(page).fill('x')
  await send(page).click()
  await expect(page.getByText(/^Sent\./)).toBeVisible()
  const picture = await uploaded(page, [[0.005, 0.5]])
  expect(picture.colours[0]).toEqual([255, 255, 255])
  expect(picture.solid).toBe(true)
})

test('my own see-through picture is sent on white', async ({ page }) => {
  await open(page)
  const base64 = await page.evaluate(() => Object.assign(document.createElement('canvas'), { width: 40, height: 20 }).toDataURL('image/png').split(',')[1])
  const chooser = page.waitForEvent('filechooser')
  await page.getByRole('button', { name: 'Use my own picture' }).click()
  await (await chooser).setFiles({ name: 'clear.png', mimeType: 'image/png', buffer: Buffer.from(base64, 'base64') })
  await note(page).fill('x')
  await send(page).click()
  await expect(page.getByText(/^Sent\./)).toBeVisible()
  expect(await uploaded(page, [[0.5, 0.5]])).toMatchObject({ solid: true, width: 40, height: 20, colours: [[255, 255, 255]] })
})

test('a picture over 5 MB is made smaller', async ({ page }) => {
  await open(page)
  const base64 = await page.evaluate(() => {
    const canvas = Object.assign(document.createElement('canvas'), { width: 1600, height: 1600 })
    const ink = canvas.getContext('2d')
    const noise = ink.createImageData(1600, 1600)
    for (let i = 0; i < noise.data.length; i += 1) noise.data[i] = i % 4 === 3 ? 255 : Math.random() * 256
    ink.putImageData(noise, 0, 0)
    return canvas.toDataURL('image/png').split(',')[1]
  })
  const buffer = Buffer.from(base64, 'base64')
  expect(buffer.length).toBeGreaterThan(5 * 1024 * 1024)
  await page.getByLabel('Picture from this device').setInputFiles({ name: 'x.png', mimeType: 'image/png', buffer })
  await expect.poll(() => page.getByAltText('What will be sent').evaluate((img) => img.naturalWidth)).toBe(1600)
  await note(page).fill('x')
  await send(page).click()
  await expect(page.getByText(/^Sent\./)).toBeVisible()
  const picture = await uploaded(page)
  expect(picture).toMatchObject({ type: 'image/jpeg', declared: 'image/jpeg' })
  expect(picture.text.length).toBeLessThanOrEqual(5 * 1024 * 1024)
})

test('nothing can be sent while a picked picture is being read', async ({ page }) => {
  await open(page)
  await note(page).fill('x')
  await page.evaluate(() => {
    const real = window.createImageBitmap
    window.createImageBitmap = async (...args) => { await new Promise((go) => { window.read = go }); return real(...args) }
  })
  const buffer = Buffer.from('iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVR42mNk+M9QDwADhgGAWjR9awAAAABJRU5ErkJggg==', 'base64')
  await page.getByLabel('Picture from this device').setInputFiles({ name: 'x.png', mimeType: 'image/png', buffer })
  await expect(send(page)).toBeDisabled()
  await expect(page.getByRole('button', { name: 'Send without the picture' })).toBeDisabled()
  await page.waitForFunction(() => window.read)
  await page.evaluate(() => window.read())
  await expect(send(page)).toBeEnabled()
})

test('nonsense from the server harms neither the app nor the screen', async ({ page }) => {
  await open(page, 'broken')
  await page.getByRole('button', { name: 'Your reports' }).click()
  await expect(page.getByRole('alert')).toHaveText('Something went wrong. Try again in a minute.')
  await expect(page.getByText('Loading…')).toHaveCount(0)
  await expect(page.locator('#secret')).toBeVisible()
})

test('an app can vouch for an admin itself', async ({ page }) => {
  await open(page, 'vouched')
  await expect(page.getByRole('link', { name: 'All reports (admin)' })).toBeVisible()
  await expect(page.locator('.Report521__count')).toHaveCount(0)
})

test('an answer opens "Your reports" first, once', async ({ page }) => {
  await page.goto('/?unread')
  await page.getByRole('button', { name: 'Report a problem, you have an answer' }).click()
  await expect(page.getByRole('heading', { name: 'Your reports' })).toBeVisible()
  await expect(page.getByRole('listitem').filter({ hasText: 'disadvantage' })).toContainText('Fixed in the update on December 28.')
  await expect.poll(() => page.evaluate(() => window.demo.calls.filter((c) => c.path === '/mine/seen').map((c) => c.body))).toEqual([{ ids: ['b'] }])
  await page.getByRole('button', { name: 'New report' }).click()
  await expect(marks(page)).toBeVisible() // the page, taken before the list opened
  await page.getByRole('button', { name: 'Cancel' }).click()
  await page.getByRole('button', { name: 'Report a problem', exact: true }).click()
  await expect(note(page)).toBeVisible()
})

test('looking at your reports keeps what you wrote', async ({ page }) => {
  await open(page)
  await note(page).fill('Precious words')
  await page.getByRole('button', { name: 'Your reports' }).click()
  await expect(note(page)).toBeHidden()
  await page.getByRole('button', { name: 'New report' }).click()
  await expect(note(page)).toHaveValue('Precious words')
})

test('an admin sees the number, the dot beside it, and the link', async ({ page }) => {
  await page.goto('/?admin&unread')
  await page.getByRole('button', { name: 'Report a problem, 3 new, you have an answer' }).click()
  await expect(page.locator('.Report521__count')).toHaveText('3')
  await expect(page.locator('.Report521__dot')).toBeVisible()
  await page.getByRole('button', { name: 'New report' }).click()
  await expect(page.getByRole('link', { name: 'All reports (admin)' })).toHaveAttribute('href', '#admin')
})

test('nobody else sees the link or a number', async ({ page }) => {
  await open(page)
  await expect(page.locator('.Report521__count, .Report521__dot')).toHaveCount(0)
  await expect(page.getByRole('link', { name: /admin/ })).toHaveCount(0)
})

test('everything needed is on screen, and nothing scrolls sideways', async ({ page }) => {
  await open(page)
  for (const it of [note(page), send(page), page.getByRole('button', { name: 'Cancel' }), page.getByRole('button', { name: 'Cover' }), page.getByRole('button', { name: 'Use my own picture' })]) {
    await expect(it).toBeInViewport({ ratio: 1 })
  }
  const row = await Promise.all(['Box', 'Use my own picture'].map((name) => page.getByRole('button', { name, exact: true }).boundingBox()))
  expect(row[0].y).toBe(row[1].y)
  expect(await page.evaluate(() => { const d = document.querySelector('.Report521__new'); return d.scrollWidth - d.clientWidth })).toBe(0)
})

test('two fingers zoom and draw nothing; one finger then draws where it touches @touch', async ({ page, isMobile }) => {
  test.skip(!isMobile, 'needs a touch screen')
  await open(page)
  const cdp = await page.context().newCDPSession(page)
  const touch = (type, ...points) => cdp.send('Input.dispatchTouchEvent', { type, touchPoints: points.map(([x, y], id) => ({ x, y, id })) })
  const was = await marks(page).boundingBox()
  const [cx, cy] = [was.x + was.width / 2, was.y + was.height / 2]
  await touch('touchStart', [cx - 30, cy])
  await touch('touchStart', [cx - 30, cy], [cx + 30, cy])
  await touch('touchMove', [cx - 60, cy], [cx + 60, cy])
  await touch('touchEnd')
  const now = await marks(page).boundingBox()
  expect(now.width / was.width).toBeCloseTo(2, 1)
  expect(now.x + now.width / 2).toBeCloseTo(cx, 0)
  await expect(page.locator('.Report521__marks g')).toHaveCount(0)

  await touch('touchStart', [cx, cy])
  await touch('touchMove', [cx + 20, cy + 20])
  await touch('touchMove', [cx + 40, cy + 40])
  await touch('touchEnd')
  const drawn = await page.locator('.Report521__line rect').boundingBox()
  expect(Math.abs(drawn.x - cx)).toBeLessThan(5)
  expect(Math.abs(drawn.y - cy)).toBeLessThan(5)
})
