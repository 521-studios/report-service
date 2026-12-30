// A pretend app with a pretend service, for trying the button and for the tests.
// ?admin, ?vouched (the app says so, as Let's Roll does), ?unread, ?fail=<error>,
// ?lose=<n> (n uploads fail), ?nocapture, ?stuck (a send never ends), ?broken (HTML for answers), ?plain (no page colour).
import { StrictMode } from 'react'
import { createRoot } from 'react-dom/client'
import { ReportButton } from '../src/index.jsx'
import './demo.css'

const ask = new URLSearchParams(window.location.search)
const seen = window.demo = { calls: [], uploads: [] }
let unread = ask.has('unread')
let lose = Number(ask.get('lose'))
const reports = [
  { id: 'c', title: 'Dark mode for the item list', status: 'new', created_at: '2026-12-29T18:00:00Z' },
  { id: 'b', title: 'Rolling with disadvantage adds the modifier twice', status: 'fixed', reply: 'Fixed in the update on December 28. Thank you!', created_at: '2026-12-26T18:00:00Z', unread },
  { id: 'a', title: 'Let me rename a coin', status: 'declined', reply: 'Coins keep the names the books print.', created_at: '2026-12-20T18:00:00Z' },
]
const answer = (body, status = 200) => new Response(body === null ? null : JSON.stringify(body), { status })

async function call(path, init) {
  const body = init.body && JSON.parse(init.body)
  seen.calls.push({ path, body })
  if (ask.has('broken')) return new Response('<html>')
  if (path === '/summary') return answer({ unread, ...(ask.has('admin') && { new: 3 }) })
  if (path === '/mine') return answer({ reports: reports.map((r) => ({ ...r, unread: r.unread && unread })) })
  if (path === '/mine/seen') { unread = false; return answer(null, 204) }
  await new Promise((done) => ask.has('stuck') || setTimeout(done, 300))
  if (ask.has('fail')) return answer({ error: ask.get('fail') }, 429)
  return answer({ id: 'd', upload: body.image_type ? { url: '/upload', fields: { key: 'open/d', 'Content-Type': body.image_type } } : null }, 201)
}

const realFetch = window.fetch
window.fetch = async (url, init) => {
  if (url !== '/upload') return realFetch(url, init)
  if (lose-- > 0) return new Response(null, { status: 503 })
  seen.uploads.push([...init.body.entries()])
  return new Response(null, { status: 204 })
}
if (ask.has('nocapture')) HTMLCanvasElement.prototype.toBlob = function (done) { done(null) }

if (ask.has('plain')) document.body.style.background = 'none'

const rows = Array.from({ length: 60 }, (_, i) => i + 1)
createRoot(document.getElementById('app')).render(
  <StrictMode>
    <header className='band'>
      <h1>Pretend App&nbsp;<small>(Demo)</small></h1>
      <span>
        <ReportButton app='party-treasure' version='demo' call={call} context={{ game_id: 42, encounter_id: null }} adminHref='#admin' admin={ask.has('vouched')} />
        <span id='email' data-report-hide>dm@example.com</span>
        <b className='avatar'>D</b>
      </span>
    </header>
    <div className='bar'>Abomination Vaults</div>
    <main>
      <p id='secret'>The innkeeper is a dragon</p>
      <ul>{rows.map((n) => <li key={n}>Goblin warrior {n}<i>HP {n + 6}</i></li>)}</ul>
    </main>
  </StrictMode>,
)
