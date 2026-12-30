import { useEffect, useRef, useState } from 'react'
import Picture from './Picture.jsx'
import { burnIn, fromFile } from './picture.js'
import { sendReport } from './service.js'

const TOOLS = [['box', 'Box'], ['arrow', 'Arrow'], ['text', 'Text'], ['cover', 'Cover']]
const KINDS = [['bug', 'Bug'], ['feature', 'Feature request']]
const MAX_MARKS = 100 // the service's

const PictureIcon = () => (
  <svg viewBox='0 0 24 24' width='22' height='22' aria-hidden='true' fill='none' stroke='currentColor' strokeWidth='2' strokeLinejoin='round'>
    <rect x='3' y='4' width='18' height='16' rx='2' />
    <circle cx='8.5' cy='9.5' r='1.5' />
    <path d='M4 18l5.5-5 3.5 3 3-3 4.5 4.5' />
  </svg>
)

// Marks up the picture, takes a note and sends both. A failed send keeps everything.
export default function NewReport({ call, about, capture, hidden, corner, onState, onSent, onCancel }) {
  const words = useRef(null)
  const file = useRef(null)
  const root = useRef(null)
  const [picture, setPicture] = useState(capture)
  const [tool, setTool] = useState('box')
  const [marks, setMarks] = useState([])
  const [kind, setKind] = useState('bug')
  const [note, setNote] = useState('')
  const [sending, setSending] = useState(false)
  const [reading, setReading] = useState(false) // a picked picture; until it shows, Send would send the one it replaces
  const [error, setError] = useState(null)

  const dirty = marks.length > 0 || note.trim() !== '' || picture !== capture
  useEffect(() => onState({ dirty, sending }), [dirty, sending])

  // Back from "Your reports". Not the note: a phone would open its keyboard over the picture.
  useEffect(() => { if (!hidden) root.current.querySelector('button:enabled')?.focus() }, [hidden])

  const pickPicture = () => {
    if (!marks.length || window.confirm('Use another picture? What you drew on this one will be lost.')) file.current.click()
  }
  const usePicked = async (e) => {
    const [picked] = e.target.files
    e.target.value = '' // so the same file can be picked again
    if (!picked) return
    setError(null)
    setReading(true)
    try {
      setPicture(await fromFile(picked))
      setMarks([])
    } catch (failure) {
      console.error('report a problem: could not read the picture', failure)
      setError("That file isn't a picture we can read.")
    }
    setReading(false)
  }

  const send = async (withPicture) => {
    if (sending || reading) return
    words.current.setCustomValidity(note.trim() ? '' : 'Write a few words first.')
    if (!words.current.reportValidity()) return
    setSending(true)
    setError(null)
    try {
      const covers = marks.filter((mark) => mark.type === 'cover')
      const covered = withPicture && picture ? await burnIn(picture, covers).catch((cause) => {
        throw new Error("We couldn't cover the picture. Try again, or send without it.", { cause })
      }) : null
      const arrived = await sendReport(call, {
        ...about, kind, note,
        marks: marks.filter((mark) => mark.type !== 'cover'),
        picture: covered,
      })
      onSent(arrived)
    } catch (failure) {
      console.error('report a problem: not sent', failure)
      setError(`Not sent. ${failure.message}`)
      setSending(false)
    }
  }

  const ownPicture = (className) => (
    <button type='button' className={className} title='Use my own picture' disabled={sending || reading} onClick={pickPicture}>
      <PictureIcon /><span>Use my own picture</span>
    </button>
  )

  return (
    <div className='Report521__new' ref={root} hidden={hidden}>
      <div className='Report521__stage'>
        <input ref={file} type='file' hidden accept='image/png,image/jpeg,image/webp' aria-label='Picture from this device' onChange={usePicked} />
        {picture ? (
          <>
            <div className='Report521__tools' role='toolbar' aria-label='Drawing tools'>
              {TOOLS.map(([id, name]) => (
                <button key={id} type='button' aria-pressed={tool === id} disabled={sending} onClick={() => setTool(id)}>{name}</button>
              ))}
              <button type='button' disabled={sending || !marks.length} onClick={() => setMarks(marks.slice(0, -1))}>Undo</button>
              {ownPicture('Report521__own')}
              {marks.some((mark) => mark.type === 'cover') && (
                <p>Covered parts are removed from the picture before it's sent.</p>
              )}
            </div>
            <div className='Report521__frame'>
              <Picture key={picture.blob.size + picture.width} picture={picture} tool={tool} marks={marks} locked={sending}
                addMark={(mark) => setMarks((all) => all.length < MAX_MARKS ? [...all, mark] : all)} />
            </div>
          </>
        ) : (
          <div className='Report521__none'>
            <p>We couldn't take a picture of this page. Take a screenshot and add it here, or just send a note.</p>
            {ownPicture('Report521__main')}
          </div>
        )}
      </div>
      <form className='Report521__form' noValidate onSubmit={(e) => { e.preventDefault(); send(true) }}>
        <label className='Report521__note'>
          {kind === 'bug' ? 'What went wrong?' : 'What would you like?'}
          <textarea ref={words} aria-required maxLength={5000} rows={5} value={note} disabled={sending}
            onChange={(e) => { e.target.setCustomValidity(''); setNote(e.target.value) }} />
        </label>
        <fieldset>
          <legend>What is it?</legend>
          {KINDS.map(([id, name]) => (
            <label key={id}><input type='radio' name='kind' checked={kind === id} disabled={sending} onChange={() => setKind(id)} />{name}</label>
          ))}
        </fieldset>
        {corner}
      </form>
      <div className='Report521__send'>
        {error && <p className='Report521__error' role='alert'>{error}</p>}
        {picture && <p>521 app admins can see this picture. If you're the GM, cover anything your players shouldn't know.</p>}
        <div className='Report521__buttons'>
          <button type='button' onClick={onCancel}>Cancel</button>
          {picture && <button type='button' disabled={sending || reading} onClick={() => send(false)}>Send without the picture</button>}
          <button type='button' className='Report521__main' disabled={sending || reading} onClick={() => send(true)}>{sending ? 'Sending…' : 'Send'}</button>
        </div>
      </div>
    </div>
  )
}
