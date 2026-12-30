import { useCallback, useEffect, useRef, useState } from 'react'
import { createPortal } from 'react-dom'
import NewReport from './NewReport.jsx'
import YourReports from './YourReports.jsx'
import { getSummary } from './service.js'
import './report.css'

const Bullhorn = () => (
  <svg viewBox='0 0 24 24' width='26' height='26' aria-hidden='true' fill='currentColor'>
    <path d='M20 3.2v15.6c0 .7-.8 1.1-1.4.7L13 16H5.5a3.5 3.5 0 0 1-3.5-3.5v-3A3.5 3.5 0 0 1 5.5 6H13l5.6-3.5c.6-.4 1.4 0 1.4.7z' />
    <path d='M6 17.5h3.6l1.1 3.6c.2.7-.3 1.4-1 1.4H8.2c-.5 0-.9-.3-1-.8z' />
    <path d='M21.3 8.3a3 3 0 0 1 0 5.4z' />
  </svg>
)

function Screen({ call, about, capture, first, adminHref, onSeen, onClose }) {
  const dialog = useRef(null)
  const now = useRef({ dirty: false, sending: false })
  const leaving = useRef(false)
  const [view, setView] = useState(first) // new, reports, sent or unpictured
  const sent = view === 'sent' || view === 'unpictured'

  const close = () => {
    const { dirty, sending } = now.current
    const ask = sending ? 'Still sending. Leave anyway? The report may still arrive.' : dirty && 'Discard this report?'
    if (!sent && ask && !window.confirm(ask)) return
    leaving.current = true
    dialog.current.close()
  }
  const latest = useRef(close)
  latest.current = close

  // Escape is ours, wherever the focus is: a dialog may refuse the browser's only
  // once before the next one closes it.
  useEffect(() => {
    if (!dialog.current.open) dialog.current.showModal()
    const key = (e) => {
      if (e.key !== 'Escape' || e.defaultPrevented || e.isComposing) return
      e.preventDefault()
      latest.current()
    }
    document.addEventListener('keydown', key)
    return () => document.removeEventListener('keydown', key)
  }, [])

  // A phone's second Back can't be refused, so what it closed opens again, and asks.
  const closed = () => {
    if (leaving.current) { onClose(); return }
    dialog.current.showModal()
    close()
  }

  return (
    <dialog className='Report521' ref={dialog} aria-label='Report a problem' onClose={closed}
      onCancel={(e) => { if (e.target === dialog.current) { e.preventDefault(); close() } }}>
      {!sent && (
        <NewReport call={call} about={about} capture={capture} hidden={view !== 'new'}
          onState={(state) => { now.current = state }} onCancel={close}
          onSent={(arrived) => setView(arrived ? 'sent' : 'unpictured')}
          corner={(
            <p className='Report521__corner'>
              <button type='button' onClick={() => setView('reports')}>Your reports</button>
              {adminHref && <a href={adminHref} target='_blank' rel='noreferrer'>All reports (admin)</a>}
            </p>
          )} />
      )}
      {view === 'reports' && <YourReports call={call} onSeen={onSeen} onClose={close} onNew={() => setView('new')} />}
      {sent && (
        <div className='Report521__sent' role='status'>
          <p>Sent. The answer will show here, under the bullhorn.</p>
          {view === 'unpictured' && <p>The picture didn't upload, so we have your note without it.</p>}
          <button type='button' className='Report521__main' autoFocus onClick={close}>Close</button>
        </div>
      )}
    </dialog>
  )
}

/**
 * The bullhorn for the orange band: takes a picture of the page, then opens the
 * report screen on it. Show it to signed-in people only. Anything on the page
 * marked data-report-hide is left out of the picture: the app marks the
 * person's email.
 *
 * app        'lets-roll', 'encounter-builder', 'party-treasure' or 'monster-lab'
 * version    the app's build, as text
 * call       (path, init) => Promise<Response>: a signed-in fetch to /api/report + path
 * context    { game_id, encounter_id }, both optional
 * adminHref  the admin page. Shown when the service says the person is an admin
 * admin      true to show it anyway: Let's Roll's server can't ask the service
 */
export function ReportButton({ app, version, call, context, adminHref, admin = false }) {
  const [summary, setSummary] = useState({ unread: false })
  const [busy, setBusy] = useState(false)
  const [open, setOpen] = useState(null) // { capture, first } while the screen is open; capture is null if it failed

  // An app may pass a new function on every render.
  const latest = useRef(call)
  latest.current = call
  const steady = useCallback((path, init) => latest.current(path, init), [])

  const refresh = useCallback(() => {
    getSummary(steady).then(setSummary, (error) => console.error('report a problem: no summary', error))
  }, [steady])
  useEffect(refresh, [refresh])

  const start = async () => {
    if (busy) return
    setBusy(true)
    let capture = null
    try {
      const { captureScreen } = await import('./capture.js')
      capture = await captureScreen()
    } catch (error) {
      console.error('report a problem: could not take a picture of the page', error)
    }
    setOpen({ capture, first: summary.unread ? 'reports' : 'new' })
    setBusy(false)
  }

  const says = ['Report a problem', summary.new > 0 && `${summary.new} new`, summary.unread && 'you have an answer'].filter(Boolean).join(', ')
  return (
    <>
      <button type='button' className='Report521__button' onClick={start} aria-busy={busy} aria-label={says} title='Report a problem'>
        <Bullhorn />
        {summary.new > 0 && <span className='Report521__count'>{summary.new > 99 ? '99+' : summary.new}</span>}
        {summary.unread && <span className='Report521__dot' />}
      </button>
      {open && createPortal(
        <Screen call={steady} about={{ app, version, context }} {...open}
          adminHref={admin || summary.new !== undefined ? adminHref : undefined}
          onSeen={() => setSummary((was) => ({ ...was, unread: false }))}
          onClose={() => { setOpen(null); refresh() }} />,
        document.body,
      )}
    </>
  )
}
