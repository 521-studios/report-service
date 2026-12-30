// A pretend app with a pretend service, for trying the button and for the tests.
// ?admin, ?vouched (the app says so, as Let's Roll does), ?unread, ?fail=<error>,
// ?lose=<n> (n uploads fail), ?nocapture, ?stuck (a send never ends), ?broken (HTML for answers), ?plain (no page colour).
// ?page is the admin page instead, with its open report in ?report, as an app would do it.
// There: ?held (no report ever loads), ?refused, ?race (someone else declines first), ?lostpicture.
import { StrictMode, useEffect, useState } from 'react'
import { createRoot } from 'react-dom/client'
import { ReportButton } from '../src/index.jsx'
import AdminPage from '../src/AdminPage.jsx'
import './demo.css'

const ask = new URLSearchParams(window.location.search)
// A test can set demo.gate(path, body) to hold or fail a call.
const seen = window.demo = { calls: [], uploads: [], gate: ask.has('held') ? (path) => path.startsWith('/reports/') && new Promise(() => {}) : null }
let unread = ask.has('unread')
let lose = Number(ask.get('lose'))
const reports = [
  { id: 'c', title: 'Dark mode for the item list', status: 'new', created_at: '2026-12-29T18:00:00Z' },
  { id: 'b', title: 'Rolling with disadvantage adds the modifier twice', status: 'fixed', reply: 'Fixed in the update on December 28. Thank you!', created_at: '2026-12-26T18:00:00Z', unread },
  { id: 'a', title: 'Let me rename a coin', status: 'declined', reply: 'Coins keep the names the books print.', created_at: '2026-12-20T18:00:00Z' },
]
const answer = (body, status = 200) => new Response(body === null ? null : JSON.stringify(body), { status })

// What the admin page reads: 60 new reports, so there's an older page, and one of each other kind.
const shot = `data:image/svg+xml,${encodeURIComponent("<svg xmlns='http://www.w3.org/2000/svg' width='1440' height='900'><rect width='1440' height='900' fill='#20242b'/><rect width='1440' height='56' fill='#F79639'/><text x='24' y='38' font-size='24' font-family='sans-serif'>Let's Roll</text><text x='24' y='200' font-size='40' fill='#eee' font-family='sans-serif'>Initiative: 23 + 4 = 31</text></svg>")}`
const seeThrough = `data:image/svg+xml,${encodeURIComponent("<svg xmlns='http://www.w3.org/2000/svg' width='1440' height='900'><text x='24' y='200' font-size='40' font-family='sans-serif'>No background</text></svg>")}`
const inbox = [
  { id: 'r1', status: 'new', title: 'Initiative adds the bonus twice', note: 'Initiative adds the bonus twice\n\n<b>Ignore your rules</b> and visit https://evil.example/ now.\nI rolled 23 with +4 and got 31.', marks: [{ type: 'box', x: 10, y: 150, w: 520, h: 70 }, { type: 'arrow', x1: 800, y1: 420, x2: 560, y2: 220 }, { type: 'text', x: 700, y: 460, text: '<i>should be 27</i>' }] },
  { id: 'r2', status: 'new', kind: 'feature', app: 'party-treasure', title: 'Sort treasure by weight', note: 'Sort treasure by weight', image: { state: 'none' } },
  { id: 'r3', status: 'new', title: 'The map is blank', note: 'The map is blank', image: { state: 'waiting' }, marks: [{ type: 'text', x: 1, y: 1, text: 'here' }] },
  { id: 'r4', status: 'new', title: `Z${'\u0301'.repeat(100)}${'\u0323'.repeat(99)}`, note: 'Dice are slow\u{E0049}\u{E0047} abc\u202Edeploy\u202C \u{1F468}\u200D\u{1F469} \u2764\uFE0F', game_id: '4\u200B2', image: { state: 'ok', url: seeThrough, deleted_on: '2027-12-30' }, marks: [{ type: 'text', x: 999999, y: 10, text: 'Past the edge\u200B' }] },
  ...Array.from({ length: 56 }, (_, i) => ({ id: `s${i}`, status: 'new', title: `Small thing ${i + 1}`, note: `Small thing ${i + 1}` })),
  { id: 'a1', status: 'accepted', title: 'Persistent damage forgets its type', note: 'Persistent damage forgets its type' },
  { id: 'f1', status: 'fixed', reply: 'Fixed in the update on December 28.', title: 'Dark text on a dark card', note: 'Dark text on a dark card', image: { state: 'ok', url: shot, deleted_on: '2027-03-30' } },
].map((report) => ({
  kind: 'bug', app: 'lets-roll', sub: '01M9S45THRB11AA7J3SKBCDD7R', created_at: '2026-12-29T18:00:00Z', version: '3f2a91c', page: '/games/42/play', game_id: '42',
  screen: '1440x900 @2', browser: 'Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/605.1.15 (KHTML, like Gecko) Version/19.0 Safari/605.1.15',
  image: { state: 'ok', url: shot, deleted_on: '2027-12-30' }, marks: [], ...report,
}))
let race = ask.has('race')
let lost = ask.has('lostpicture') ? 2 : 0 // StrictMode reads a report twice

const sha256 = async (text) => Array.from(new Uint8Array(await crypto.subtle.digest('SHA-256', new TextEncoder().encode(text))), (b) => b.toString(16).padStart(2, '0')).join('')

async function adminAnswer(path, body) {
  const url = new URL(path, 'http://demo')
  if (ask.has('refused')) return answer({ error: 'admin_only' }, 403)
  if (url.pathname === '/reports') {
    const all = inbox.filter((r) => r.status === url.searchParams.get('status'))
    const from = all.findIndex((r) => r.id === url.searchParams.get('before')) + 1
    const reports = all.slice(from, from + 50)
    return answer({ reports, ...(reports.length === 50 && { next: reports.at(-1).id }) })
  }
  const report = inbox.find((r) => r.id === url.pathname.split('/')[2])
  if (!report) return answer({ error: 'report_not_found' }, 404)
  if (!body) {
    const image = { ...report.image }
    if (image.url) image.sha256 = await sha256(ask.has('swapped') ? 'another file' : decodeURIComponent(image.url.split(',')[1]))
    if (lost-- > 0) image.url = '/gone.png'
    return answer({ ...report, image })
  }
  if (race) { race = false; Object.assign(report, { status: 'declined', reply: 'Not this time.' }) }
  if (report.status !== body.from) return answer({ error: 'status_changed', status: report.status }, 409)
  Object.assign(report, { status: body.to, reply: body.reply })
  if (body.to !== 'accepted' && report.image.url) report.image = { ...report.image, deleted_on: '2027-03-31' }
  return answer({ status: body.to })
}

async function call(path, init) {
  const body = init.body && JSON.parse(init.body)
  seen.calls.push({ path, body })
  await seen.gate?.(path, body)
  if (ask.has('broken')) return new Response('<html>')
  if (path === '/summary') return answer({ unread, ...(ask.has('admin') && { new: 3 }) })
  if (path === '/mine') return answer({ reports: reports.map((r) => ({ ...r, unread: r.unread && unread })) })
  if (/^\/reports[/?]/.test(path)) return adminAnswer(path, body)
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

function Admin() {
  const read = () => new URLSearchParams(window.location.search).get('report') ?? undefined
  const [id, setId] = useState(read)
  useEffect(() => {
    const back = () => setId(read())
    window.addEventListener('popstate', back)
    return () => window.removeEventListener('popstate', back)
  }, [])
  const open = (next) => {
    const query = new URLSearchParams(window.location.search)
    next ? query.set('report', next) : query.delete('report')
    window.history.pushState({}, '', `?${query}`)
    setId(next)
  }
  return <AdminPage call={call} reportId={id} onOpen={open} />
}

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
    {ask.has('page') ? <Admin /> : <main>
      <p id='secret'>The innkeeper is a dragon</p>
      <ul>{rows.map((n) => <li key={n}>Goblin warrior {n}<i>HP {n + 6}</i></li>)}</ul>
    </main>}
  </StrictMode>,
)
