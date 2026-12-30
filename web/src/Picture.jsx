import { useEffect, useRef, useState } from 'react'
import Marks from './Marks.jsx'
import { markFromDrag, pinch, toImagePoint } from './marks.js'

const WHOLE = { scale: 1, x: 0, y: 0 }

// The picture with the marks being drawn on it. One finger or the mouse draws;
// two fingers zoom and move the picture. While locked nothing can be drawn: a
// cover added after Send would show here and not be in the file.
export default function Picture({ picture, tool, marks, addMark, locked }) {
  const [url, setUrl] = useState(null)
  useEffect(() => {
    const made = URL.createObjectURL(picture.blob)
    setUrl(made)
    return () => URL.revokeObjectURL(made)
  }, [picture])
  const surface = useRef(null)
  const fingers = useRef(new Map())
  const zooming = useRef(null) // { view, start, corner, size } as the second finger went down
  const [drag, setDrag] = useState(null) // { from, to } in image pixels
  const [label, setLabel] = useState(null) // { x, y, text } while typing
  const [view, setView] = useState(WHOLE)

  const point = (e) => toImagePoint(e, surface.current.getBoundingClientRect(), picture)
  const drawing = drag && !locked && markFromDrag(tool, drag.from, drag.to, picture)

  const between = ({ x: left, y: top }) => {
    const [a, b] = [...fingers.current.values()]
    return { x: (a.x + b.x) / 2 - left, y: (a.y + b.y) / 2 - top, gap: Math.max(Math.hypot(a.x - b.x, a.y - b.y), 1) }
  }

  const down = (e) => {
    if (e.button !== 0 || fingers.current.size === 2) return
    if (e.isPrimary) {
      fingers.current.clear() // one that left without telling us
      zooming.current = null
    }
    fingers.current.set(e.pointerId, { x: e.clientX, y: e.clientY })
    surface.current.setPointerCapture(e.pointerId)
    if (fingers.current.size === 2) {
      const rect = surface.current.getBoundingClientRect()
      const corner = { x: rect.left - view.x, y: rect.top - view.y }
      zooming.current = { view, start: between(corner), corner, size: { width: rect.width / view.scale, height: rect.height / view.scale } }
      setDrag(null)
    } else if (e.isPrimary && tool !== 'text' && !locked) {
      setDrag({ from: point(e), to: point(e) })
    }
  }
  const move = (e) => {
    if (!fingers.current.has(e.pointerId)) return
    fingers.current.set(e.pointerId, { x: e.clientX, y: e.clientY })
    const zoom = zooming.current
    if (zoom && fingers.current.size === 2) setView(pinch(zoom.view, zoom.start, between(zoom.corner), zoom.size))
    else if (drag) setDrag({ ...drag, to: point(e) })
  }
  const lift = (e) => fingers.current.delete(e.pointerId)
  const up = (e) => {
    // From where it was lifted: the last move may not have been drawn yet.
    const drawn = lift(e) && drag && !locked && markFromDrag(tool, drag.from, point(e), picture)
    if (drawn) addMark(drawn)
    setDrag(null)
  }
  // zooming stays set until the next first finger, so the click a pinch may end in places no label.
  const placeLabel = (e) => { if (tool === 'text' && !locked && !zooming.current) setLabel({ ...point(e), text: '' }) }

  const saveLabel = () => {
    if (label?.text.trim()) addMark({ type: 'text', x: label.x, y: label.y, text: label.text.trim() })
    setLabel(null)
  }
  const labelKey = (e) => {
    if (e.key === 'Enter') { e.preventDefault(); saveLabel() }
    if (e.key === 'Escape') { e.preventDefault(); e.stopPropagation(); setLabel(null) }
  }

  return (
    <div className='Report521__picture' style={{
      aspectRatio: `${picture.width} / ${picture.height}`,
      '--shape': picture.width / picture.height,
      transform: `translate(${view.x}px, ${view.y}px) scale(${view.scale})`,
    }}>
      <img src={url ?? undefined} alt='What will be sent' draggable={false} />
      <Marks ref={surface} size={picture} marks={drawing ? [...marks, drawing] : marks} data-tool={tool}
        onPointerDown={down} onPointerMove={move} onPointerUp={up} onPointerCancel={(e) => { lift(e); setDrag(null) }}
        onClick={placeLabel} />
      {label && (
        <input className='Report521__label' autoFocus maxLength={200} aria-label='Label text' placeholder='Type, then Enter'
          style={{ left: `${label.x / picture.width * 100}%`, top: `${label.y / picture.height * 100}%`, '--unzoom': 1 / view.scale }}
          value={label.text} onChange={(e) => setLabel({ ...label, text: e.target.value })}
          onKeyDown={labelKey} onBlur={saveLabel} />
      )}
    </div>
  )
}
