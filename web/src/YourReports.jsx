import { useEffect, useState } from 'react'
import { getMine, markSeen } from './service.js'

const STATUS = { new: 'Waiting', accepted: 'Accepted', fixed: 'Fixed', declined: 'Declined' }
const day = new Intl.DateTimeFormat(undefined, { dateStyle: 'medium' })

// The reader's own reports, newest first, with the answers. Showing an answer marks it seen.
export default function YourReports({ call, onNew, onClose, onSeen }) {
  const [reports, setReports] = useState(null)
  const [error, setError] = useState(null)

  useEffect(() => {
    let gone = false
    getMine(call).then(async (all) => {
      if (gone) return
      setReports(all)
      const unread = all.filter((report) => report.unread).map((report) => report.id)
      if (!unread.length) return
      await markSeen(call, unread).then(onSeen, (failure) => console.error('report a problem: could not mark answers seen', failure))
    }, (failure) => {
      console.error('report a problem: could not load your reports', failure)
      if (!gone) setError(failure.message)
    })
    return () => { gone = true }
  }, [])

  return (
    <div className='Report521__reports'>
      <div className='Report521__top'>
        <h2>Your reports</h2>
        <button type='button' className='Report521__main' autoFocus onClick={onNew}>New report</button>
        <button type='button' onClick={onClose}>Close</button>
      </div>
      {error && <p className='Report521__error' role='alert'>{error}</p>}
      {!reports && !error && <p role='status'>Loading…</p>}
      {reports?.length === 0 && <p>You haven't sent any reports yet.</p>}
      <ul>
        {reports?.map((report) => (
          <li key={report.id} data-unread={report.unread || undefined}>
            <span className='Report521__title'>{report.title}</span>
            <span className='Report521__when'>{day.format(new Date(report.created_at))}</span>
            <span className='Report521__status' data-status={report.status}>{STATUS[report.status] ?? report.status}</span>
            {report.reply && <span className='Report521__reply'>{report.reply}</span>}
          </li>
        ))}
      </ul>
    </div>
  )
}
