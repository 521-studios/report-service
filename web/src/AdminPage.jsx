import { useEffect, useLayoutEffect, useRef, useState } from 'react'
import { flushSync } from 'react-dom'
import Marks from './Marks.jsx'
import { getPicture, getReport, getReports, moveReport } from './service.js'
import { visible } from './visible.js'

const TABS = [['new', 'New'], ['accepted', 'Accepted'], ['fixed', 'Fixed'], ['declined', 'Declined']]
const STATUS = Object.fromEntries(TABS)
const APP = { 'lets-roll': "Let's Roll", 'encounter-builder': 'Encounter Builder', 'party-treasure': 'Party Treasure', 'monster-lab': 'Monster Lab' }
const KIND = { bug: 'Bug', feature: 'Feature request' }
const day = new Intl.DateTimeFormat(undefined, { dateStyle: 'medium' })
const time = new Intl.DateTimeFormat(undefined, { dateStyle: 'medium', timeStyle: 'short' })
const utcDay = new Intl.DateTimeFormat(undefined, { dateStyle: 'medium', timeZone: 'UTC' }) // the service names a day, not a moment

// Read as text too: on the picture, a label can sit past its edge, and still reach whoever reads the report next.
const Labels = ({ labels }) => labels.length > 0 && (
  <div className='Report521__labels'>
    <p>Labels drawn on it:</p>
    <ul>{labels.map((label, i) => <li key={i}>{label}</li>)}</ul>
  </div>
)

function Picture({ report, busy, onShown, onRetry }) {
  const { image } = report
  const marks = report.marks?.map((mark) => mark.type === 'text' ? { ...mark, text: visible(mark.text) } : mark)
  const [size, setSize] = useState(null)
  const [url, setUrl] = useState(null)
  const [failed, setFailed] = useState(null)
  const [plain, setPlain] = useState(false)
  const [full, setFull] = useState(false)
  const labels = marks?.filter((mark) => mark.type === 'text').map((mark) => mark.text) ?? []

  // Fetched and checked by us, not by the img: the file could be replaced between
  // the service's look at it and the browser's. These are the bytes it recorded.
  useEffect(() => {
    if (image.state !== 'ok') return
    let gone = false, made
    getPicture(image).then((blob) => { if (!gone) setUrl(made = URL.createObjectURL(blob)) }, (failure) => {
      console.error('report a problem: could not show a picture', failure)
      if (!gone) setFailed(failure.message)
    })
    return () => { gone = true; URL.revokeObjectURL(made) }
  }, [image.sha256])

  if (image.state !== 'ok' || failed) {
    return (
      <div className='Report521__nopicture'>
        <p>{failed ?? (image.state === 'waiting' ? "The picture hasn't come yet. You can accept once it has, or a few minutes after the report was sent." : 'No picture.')}</p>
        {(failed || image.state === 'waiting') && <button type='button' disabled={busy} onClick={onRetry}>Try again</button>}
        <Labels labels={labels} />
      </div>
    )
  }
  return (
    <figure className='Report521__shot'>
      {!size && <p role='status'>Loading the picture…</p>}
      <div className='Report521__tools' hidden={!size}>
        {marks?.length > 0 && <button type='button' aria-pressed={plain} onClick={() => setPlain(!plain)}>Hide the drawing</button>}
        <button type='button' aria-pressed={full} onClick={() => setFull(!full)}>Full size</button>
        {image.deleted_on && <p>This picture is deleted on {utcDay.format(new Date(image.deleted_on))}.</p>}
      </div>
      <div className='Report521__scroll' data-full={full || undefined} tabIndex={full ? 0 : undefined}>
        <div className='Report521__picture' style={size && { '--wide': `${size.width}px`, '--shape': size.width / size.height }}>
          {url && <img src={url} alt='What the person saw' onError={() => setFailed("The picture didn't load.")}
            onLoad={({ target }) => { setSize({ width: target.naturalWidth, height: target.naturalHeight }); onShown() }} />}
          {size && !plain && marks?.length > 0 && <Marks marks={marks} size={size} role='img' aria-label='The drawing on it' />}
        </div>
      </div>
      <Labels labels={labels} />
    </figure>
  )
}

function Report({ call, id, drafts, onLoaded, onMoved, onLost, onBack }) {
  const [report, setReport] = useState(null)
  const [loads, setLoads] = useState(0)
  const [reply, setReply] = useState(drafts[id] ?? '')
  const [seen, setSeen] = useState(false) // its picture
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState(null)
  const heading = useRef(null)
  const refusal = useRef(null)
  const answer = useRef(null)
  const [refused, setRefused] = useState(false)
  const here = useRef(true)
  const again = () => setLoads((n) => n + 1)

  useEffect(() => {
    let gone = false
    getReport(call, id).then((loaded) => {
      if (gone) return
      setReport(loaded)
      if (drafts[id] === undefined) setReply(loaded.reply ?? '')
      onLoaded(loaded)
    }, (failure) => {
      if (gone) return
      console.error('report a problem: could not load a report', failure)
      setError(failure.message)
      setRefused(failure.cause?.error === 'admin_only')
      onLoaded(null)
    })
    return () => { gone = true }
  }, [loads])

  // Reads the report out, and brings its top into view on a phone. Before it's
  // painted: later, it took the focus from an answer box already in use.
  const shown = report !== null
  useLayoutEffect(() => { if (shown) heading.current.focus() }, [shown])
  useEffect(() => { here.current = true; return () => { here.current = false } }, [])

  const write = (text) => {
    answer.current.setCustomValidity('')
    drafts[id] = text
    setReply(text)
  }
  const move = async (to) => {
    const line = to === 'accepted' ? '' : reply.replace(/\p{Cc}/gu, ' ').trim()
    if (to !== 'accepted') {
      answer.current.setCustomValidity(line ? '' : 'Write one line for the person who sent it.')
      if (!answer.current.reportValidity()) return
    }
    setBusy(true)
    setError(null)
    let says = null
    try {
      await moveReport(call, id, { from: report.status, to, reply: line })
      if (to !== 'accepted') {
        delete drafts[id]
        setReply(line)
      }
      setReport((was) => was && { ...was, status: to, reply: line })
      onMoved(id, to)
    } catch (failure) {
      console.error('report a problem: could not change a report', failure)
      const now = failure.cause?.error === 'status_changed' && failure.cause.status
      says = now ? `Someone else got here first: it's ${STATUS[now]} now. Nothing you did was saved.` : failure.message
      if (!here.current) onLost(`“${visible(report.title)}” was not changed. ${says}`)
      if (now) onMoved(id, now)
    }
    flushSync(() => { setBusy(false); setError(says) })
    // The button pressed may be gone. This also brings what happened into view, and reads it out.
    ;(refusal.current ?? heading.current)?.focus()
    again() // the day its picture goes may have moved, and so may someone else's answer
  }

  const back = <button type='button' className='Report521__back' onClick={onBack}>All reports</button>
  if (!report) {
    return (
      <section className='Report521__report'>
        {back}
        {error ? (
          <>
            <p className='Report521__error' role='alert'>{error}</p>
            {!refused && <button type='button' onClick={() => { setError(null); again() }}>Try again</button>}
          </>
        ) : <p role='status'>Loading…</p>}
      </section>
    )
  }

  const unseen = report.image.state !== 'none' && !seen // nobody accepts a picture they haven't looked at
  const closed = report.status === 'fixed' || report.status === 'declined'
  const facts = [
    ['App', [APP[report.app] ?? report.app, report.version].filter(Boolean).join(', ')],
    ['Page', report.page], ['Game', report.game_id], ['Encounter', report.encounter_id],
    ['Screen', report.screen], ['Browser', report.browser], ['Person', report.sub], ['Report', report.id],
  ].filter(([, value]) => value)
  return (
    <section className='Report521__report' aria-busy={busy}>
      <div className='Report521__said'>
        {back}
        <h3 ref={heading} tabIndex={-1}>{KIND[report.kind] ?? report.kind}, {STATUS[report.status] ?? report.status}</h3>
        <p className='Report521__when'>{time.format(new Date(report.created_at))}</p>
        <p className='Report521__words'>{visible(report.note)}</p>
      </div>
      <Picture report={report} busy={busy} onShown={() => setSeen(true)} onRetry={() => { setError(null); setReport(null); setSeen(false); again() }} />
      <div className='Report521__decide'>
        {error && <p ref={refusal} tabIndex={-1} className='Report521__error' role='alert'>{error}</p>}
        {report.status === 'new' && (
          <button type='button' className='Report521__main' disabled={busy || unseen} onClick={() => move('accepted')}>Accept</button>
        )}
        <label>
          Answer
          <input ref={answer} type='text' maxLength={500} value={reply} disabled={busy} onChange={(e) => write(e.target.value)} />
        </label>
        <p>One line. The person who sent this sees it.</p>
        {closed && reply !== (report.reply ?? '') && <p>What they see now: {report.reply}</p>}
        <div className='Report521__buttons'>
          <button type='button' disabled={busy} onClick={() => move('fixed')}>Mark fixed</button>
          <button type='button' disabled={busy} onClick={() => move('declined')}>Decline</button>
        </div>
        {closed && (
          <>
            <button type='button' disabled={busy || unseen} onClick={() => move('accepted')}>Open again</button>
            {report.image.deleted_on && (
              <p>Opening it again takes the answer away, and doesn't keep the picture longer: it's still deleted on {utcDay.format(new Date(report.image.deleted_on))}.</p>
            )}
          </>
        )}
      </div>
      <dl>{facts.map(([name, value]) => <div key={name}><dt>{name}</dt><dd>{visible(value)}</dd></div>)}</dl>
    </section>
  )
}

/**
 * Every report, for admins: read, accept, decline and answer. The service
 * decides who is an admin; anyone else gets its refusal. Fills the width it's
 * given. Import style.css with it.
 *
 * call      as ReportButton's
 * reportId  the open report, from the app's address, or undefined
 * onOpen    (id or undefined) => void: put it in the address and pass it back
 *
 * If the app has a sticky header, set --report521-top to its height.
 */
export default function AdminPage({ call, reportId, onOpen }) {
  const [status, setStatus] = useState(reportId ? null : 'new') // null until a linked report says which list it's in
  const [loads, setLoads] = useState(0)
  const [list, setList] = useState(null) // { reports, next }, null while loading
  const [error, setError] = useState(null)
  const [moved, setMoved] = useState({}) // statuses changed since the list was asked for, by id
  const [lost, setLost] = useState(null) // a decision that failed after its report was closed
  const drafts = useRef({}) // answers begun, so reading another report doesn't lose them
  const page = useRef(null)
  const rows = useRef(null)
  const asked = useRef(0) // the newest list request; an older one's answer is dropped

  const load = (before) => {
    const mine = ++asked.current
    setError(null)
    getReports(call, status, before).then(({ reports, next }) => {
      if (mine === asked.current) setList((was) => ({ reports: [...(before && was ? was.reports : []), ...reports], next }))
    }, (failure) => {
      if (mine !== asked.current) return
      console.error('report a problem: could not list the reports', failure)
      setError(failure)
    })
  }
  useEffect(() => {
    setList(null)
    setMoved({})
    if (status) load()
    return () => { asked.current++ }
  }, [status, loads])

  // Left before the linked report could say which list it's in.
  useEffect(() => { if (!reportId) setStatus((was) => was ?? 'new') }, [reportId])

  const last = useRef(reportId)
  useEffect(() => {
    // Not when a tab closed it: the focus stays there.
    if (!reportId && last.current && !rows.current.contains(document.activeElement)) rows.current?.querySelector(`[data-id="${CSS.escape(last.current)}"]`)?.focus()
    last.current = reportId
  }, [reportId])

  return (
    <div className='Report521 Report521__admin' ref={page} data-open={reportId ? true : undefined}>
      <div className='Report521__list' ref={rows}>
        <div className='Report521__tabs' role='group' aria-label='Which reports'>
          {TABS.map(([id, name]) => (
            <button key={id} type='button' aria-pressed={status === id} onClick={() => { setStatus(id); setLoads(loads + 1); if (reportId) onOpen(undefined) }}>{name}</button>
          ))}
        </div>
        {error && <p className='Report521__error' role='alert'>{error.message} {error.cause?.error !== 'admin_only' && <button type='button' onClick={() => load(list?.next)}>Try again</button>}</p>}
        {!list && !error && <p role='status'>Loading…</p>}
        {list?.reports.length === 0 && <p>None.</p>}
        <ul>
          {list?.reports.map((listed) => ({ ...listed, status: moved[listed.id] ?? listed.status })).map((report) => (
            <li key={report.id}>
              <button type='button' data-id={report.id} aria-current={report.id === reportId || undefined} onClick={() => onOpen(report.id)}>
                <span className='Report521__title'>{visible(report.title)}</span>
                <span className='Report521__when'>
                  {[day.format(new Date(report.created_at)), APP[report.app] ?? report.app, KIND[report.kind] ?? report.kind].join(' · ')}
                </span>
                {report.status !== status && <span className='Report521__status' data-status={report.status}>{STATUS[report.status] ?? report.status}</span>}
              </button>
            </li>
          ))}
        </ul>
        {list?.next && !error && <button type='button' onClick={() => load(list.next)}>Older</button>}
      </div>
      {reportId ? (
        <Report key={reportId} call={call} id={reportId} drafts={drafts.current} onBack={() => onOpen(undefined)}
          onLoaded={(report) => setStatus((was) => was ?? report?.status ?? 'new')}
          onMoved={(id, to) => setMoved((was) => ({ ...was, [id]: to }))} onLost={setLost} />
      ) : <p className='Report521__pick'>Pick a report to read it.</p>}
      {lost && <p className='Report521__error Report521__lost' role='alert'>{lost} <button type='button' onClick={() => { setLost(null); (page.current.querySelector('h3') ?? page.current.querySelector('[aria-pressed=true]'))?.focus() }}>Dismiss</button></p>}
    </div>
  )
}
