// Talks to report-service through `call`, the app's own signed-in fetch:
// call(path, init) gets '/reports' and the like, and answers a fetch Response.

const SAYS = {
  blocked: "You can't send reports.",
  daily_limit: "You've sent 10 reports today, which is the most we take. Try again tomorrow.",
  service_daily_limit: "We've had too many reports today. Try again tomorrow.",
  admin_only: 'Only 521 app admins can read these.',
  invalid_token: 'Your sign-in has run out. Reload the page.',
  picture_unseen: 'Its picture came after you opened this. Look at it, then try again.',
  report_not_found: "That report isn't there. It may have been deleted.",
}

async function ask(call, path, body) {
  const init = body && { method: 'POST', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify(body) }
  let response
  try {
    response = await call(path, init ?? {})
  } catch (error) {
    throw new Error("We couldn't reach the server. Check your connection and try again.", { cause: error })
  }
  const answer = response.status === 204 ? null : await response.json().catch(() => null)
  if (!response.ok || (response.status !== 204 && !answer)) {
    throw new Error(SAYS[answer?.error] ?? 'Something went wrong. Try again in a minute.', { cause: answer ?? response.status })
  }
  return answer
}

export const getSummary = (call) => ask(call, '/summary')
export const getMine = async (call) => (await ask(call, '/mine')).reports
export const markSeen = (call, ids) => ask(call, '/mine/seen', { ids })

// For admins.
export const getReports = (call, status, before) => ask(call, `/reports?${new URLSearchParams({ status, ...(before && { before }) })}`)
export const getReport = (call, id) => ask(call, `/reports/${encodeURIComponent(id)}`)
export const moveReport = (call, id, change) => ask(call, `/reports/${encodeURIComponent(id)}/status`, change)

// A report's picture, only if it's the file the service recorded.
export async function getPicture({ url, sha256 }) {
  const response = await fetch(url, { referrerPolicy: 'no-referrer' }).catch((cause) => { throw new Error("The picture didn't load.", { cause }) })
  if (!response.ok) throw new Error("The picture didn't load.", { cause: response.status })
  const file = await response.blob()
  const hash = Array.from(new Uint8Array(await crypto.subtle.digest('SHA-256', await file.arrayBuffer())), (b) => b.toString(16).padStart(2, '0')).join('')
  if (hash !== sha256) throw new Error("This isn't the picture the service recorded, so it isn't shown.")
  return file
}

async function upload({ url, fields }, blob) {
  const form = new FormData()
  for (const [name, value] of Object.entries(fields)) form.append(name, value)
  form.append('file', blob) // S3 ignores fields after the file
  const response = await fetch(url, { method: 'POST', body: form })
  if (!response.ok) throw new Error(`The picture was refused: ${response.status}`)
}

// Sends a report. Answers whether its picture arrived: the report is stored
// before the picture is, so a lost picture must not look like a lost report,
// or people would send it twice.
export async function sendReport(call, { app, version, context, kind, note, marks, picture }) {
  const { upload: form } = await ask(call, '/reports', {
    ...Object.fromEntries(Object.entries(context ?? {}).filter(([, id]) => id != null).map(([name, id]) => [name, String(id)])), // the service takes text ids
    app, version, kind, note,
    marks: picture ? marks : [],
    image_type: picture?.blob.type ?? '',
    page: window.location.pathname, // never the query: it can hold tokens
    screen: `${window.innerWidth}x${window.innerHeight} @${window.devicePixelRatio}`,
    browser: navigator.userAgent,
  })
  if (!picture) return true
  try {
    await upload(form, picture.blob).catch(() => upload(form, picture.blob)) // once more, for a phone's bad moment
    return true
  } catch (error) {
    console.error('report a problem: the picture did not upload', error)
    return false
  }
}
