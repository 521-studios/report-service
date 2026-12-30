import { domToCanvas } from 'modern-screenshot'
import { fromCanvas } from './picture.js'

const TIME_LIMIT = 10000
const SHIFT = 'data-shot-shift'

// The picture is drawn from a copy of the page that is moved, not scrolled, so a sticky or
// fixed bar would move away with it. This notes on each bar how far it sits from where the
// copy would put it. Returns a function that removes the notes.
function notePinnedBars() {
  const bars = [...document.body.querySelectorAll('*')]
    .map((el) => ({ el, position: window.getComputedStyle(el).position }))
    .filter(({ position }) => position === 'sticky' || position === 'fixed')
  const sticky = bars.filter(({ position }) => position === 'sticky').map(({ el }) => el)

  const pinned = sticky.map((el) => el.getBoundingClientRect())
  const inline = sticky.map((el) => el.style.position)
  sticky.forEach((el) => { el.style.position = 'static' })
  const resting = sticky.map((el) => el.getBoundingClientRect())
  sticky.forEach((el, i) => { el.style.position = inline[i] }) // before the browser paints

  sticky.forEach((el, i) => el.setAttribute(SHIFT, `${pinned[i].left - resting[i].left} ${pinned[i].top - resting[i].top}`))
  bars.filter(({ position }) => position === 'fixed')
    .forEach(({ el }) => el.setAttribute(SHIFT, `${window.scrollX} ${window.scrollY}`))
  return () => bars.forEach(({ el }) => el.removeAttribute(SHIFT))
}

// Elements wholly off screen. The copy keeps them, so the layout holds, but empty: a long game
// has 1,000 rolls, too many to copy. One with a pinned bar inside is copied whole.
function findOffScreen() {
  const offScreen = new Set()
  const visit = (el) => {
    const { top, bottom, left, right, width, height } = el.getBoundingClientRect()
    const outside = bottom < 0 || right < 0 || top > window.innerHeight || left > window.innerWidth
    if (outside && width && height && window.getComputedStyle(el).display !== 'inline' && !el.querySelector(`[${SHIFT}]`)) {
      offScreen.add(el)
    } else {
      [...el.children].forEach(visit)
    }
  }
  visit(document.body)
  return offScreen
}

function fixCopy(node) {
  const shift = node.getAttribute?.(SHIFT)
  if (shift) {
    const [x, y] = shift.split(' ').map(Number)
    if (node.style.position === 'sticky') Object.assign(node.style, { position: 'relative', inset: 'auto' })
    if (x || y) node.style.transform = `translate(${x}px, ${y}px)`
  }
  if (node.hasAttribute?.('data-report-hide')) node.style.opacity = '0'
  // The button is dimmed while this runs; the page being reported didn't have it so.
  if (node.classList?.contains('Report521__button')) node.style.opacity = '1'
}

// The first of the body and the page with a colour, else the browser's white. A
// see-through picture would look different here and to an admin.
const pageColour = () => [document.body, document.documentElement]
  .map((el) => window.getComputedStyle(el).backgroundColor)
  .find((colour) => colour !== 'rgba(0, 0, 0, 0)') ?? '#fff'

async function draw() {
  const removeNotes = notePinnedBars()
  try {
    const offScreen = findOffScreen()
    const canvas = await domToCanvas(document.documentElement, {
      width: window.innerWidth,
      height: window.innerHeight,
      // Twice the CSS size is sharp enough; a phone's 3x would only make a bigger file.
      scale: Math.min(window.devicePixelRatio || 1, 2),
      backgroundColor: pageColour(),
      features: { restoreScrollPosition: true },
      timeout: 5000, // for each image or font; one that fails is left blank
      filter: (node) => !offScreen.has(node.parentNode),
      drawImageInterval: 20, // Safari redraws once per image, 100ms apart by default: 4s on a long game
      onCloneEachNode: fixCopy,
    })
    return await fromCanvas(canvas)
  } finally {
    removeNotes()
  }
}

// Draws what's on screen now into an image, with no browser permission prompt.
// Returns { blob, width, height }; throws when the page can't be drawn, or not in time.
export function captureScreen() {
  const tooSlow = new Promise((_, reject) => {
    setTimeout(() => reject(new Error('Drawing the page took too long')), TIME_LIMIT)
  })
  return Promise.race([draw(), tooSlow])
}
