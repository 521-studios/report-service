// The marks drawn on a picture, in image pixels, so a mark sits in the same
// place at any display size. The service checks these same shapes:
//   { type: 'box', x, y, w, h }  { type: 'arrow', x1, y1, x2, y2 }  { type: 'text', x, y, text }
// A cover, { type: 'cover', x, y, w, h }, is never sent: picture.js burns it in.

const round = (n) => Math.round(n * 10) / 10
const clamp = (n, max) => round(Math.min(Math.max(n, 0), max))

// A pointer position on the displayed image, as image pixels.
export const toImagePoint = ({ clientX, clientY }, rect, { width, height }) => ({
  x: clamp((clientX - rect.left) * width / rect.width, width),
  y: clamp((clientY - rect.top) * height / rect.height, height),
})

// Line width for an image: 1/320 of its long side, so marks look alike on phone and desktop shots.
export const markUnit = ({ width, height }) => Math.max(width, height) / 320

// The mark a drag makes, or null when it's too short to be meant.
export function markFromDrag(tool, from, to, size) {
  if (Math.hypot(to.x - from.x, to.y - from.y) < markUnit(size) * 4) return null
  if (tool === 'arrow') return { type: 'arrow', x1: from.x, y1: from.y, x2: to.x, y2: to.y }
  return {
    type: tool,
    x: Math.min(from.x, to.x), y: Math.min(from.y, to.y),
    w: round(Math.abs(to.x - from.x)), h: round(Math.abs(to.y - from.y)),
  }
}

// An arrow's line and head as an SVG path. The head shrinks to fit a short arrow.
export function arrowPath({ x1, y1, x2, y2 }, unit) {
  const length = Math.hypot(x2 - x1, y2 - y1)
  const head = Math.min(unit * 6, length / 2)
  const angle = Math.atan2(y2 - y1, x2 - x1)
  const barb = (turn) => `${round(x2 - head * Math.cos(angle + turn))} ${round(y2 - head * Math.sin(angle + turn))}`
  return `M${x1} ${y1}L${x2} ${y2}M${barb(0.5)}L${x2} ${y2}L${barb(-0.5)}`
}

const MAX_ZOOM = 6

// Two fingers on the picture: what was between them stays between them.
// start and now are { x, y, gap }, x and y from the picture's own corner
// before any zoom; view is { scale, x, y } as the fingers went down.
export function pinch(view, start, now, { width, height }) {
  const scale = Math.min(Math.max(view.scale * now.gap / start.gap, 1), MAX_ZOOM)
  const keepIn = (n, side) => Math.min(Math.max(n, side * (1 - scale)), 0)
  return {
    scale,
    x: keepIn(now.x - (start.x - view.x) / view.scale * scale, width),
    y: keepIn(now.y - (start.y - view.y) / view.scale * scale, height),
  }
}
