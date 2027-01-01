# report-service

Report a problem: reports and marked-up screenshots from the 521 Studios apps. Go Lambda, DynamoDB and a private S3 bucket.

The idea and the first version, "Bullhorn" in lets-roll #346, are Lee Gonzales's.

Design: 521-architect `docs/architecture/report-a-problem.md`. How the code is laid out: `CLAUDE.md`.

## API

Under `/api/report` on each app's own address. Send a sign-in token as `X-Access-Token` or `Authorization: Bearer`. Personal access tokens and ID tokens are refused.

A backend sends a service token in `X-Service-Token` instead (audience `report-<env>-svc`), never both. Let's Roll's server holds `rpt:submit` and adds `?on_behalf_of=<sub>` to every reporter route. **`on_behalf_of` must be the real person, also while they impersonate someone:** this service can't tell the difference.

### The reporter

| Route | |
|---|---|
| `POST /reports` | `{app, kind, note, marks, image_type, version, page, screen, browser, game_id, encounter_id}`. `app` is `lets-roll`, `encounter-builder`, `party-treasure` or `monster-lab`; `kind` is `bug` or `feature`; `note` is up to 5,000 characters. The rest is optional. Answers 201 `{id, upload}` |
| `GET /summary` | `{unread}`: an answer they haven't seen. An admin also gets `new`, the number of new reports |
| `GET /mine` | their 50 newest reports, `{reports: [{id, title, status, reply, unread, created_at, …}]}` |
| `POST /mine/seen` | `{ids}`: they have seen these answers. 204 |

`marks` are up to 100 shapes in image pixels: `{type: "box", x, y, w, h}`, `{type: "arrow", x1, y1, x2, y2}` or `{type: "text", x, y, text}`.

With `image_type` (`image/png` or `image/jpeg`), `upload` is `{url, fields}`. POST them to `url` as `multipart/form-data`, every field first and then `file`, within 5 minutes and up to 5 MB. A failed upload leaves the report without its picture; there is nothing to tell the service. So does a file that isn't a still picture of at most 50 million pixels.

Refusals: 403 `blocked`; 429 `daily_limit` (10 a person a day, UTC) or `service_daily_limit` (200 in all); 400 `invalid_request` with `error_description`; 413 `too_large`. Any route can also answer 429 with no `error` when there are too many requests at once: nothing ran, so try again shortly.

### Admins (the `admin` role), and `rpt:triage` for accepted reports only

| Route | |
|---|---|
| `GET /reports?status=&before=` | 50 at a time, newest first. Pass `next` as `before` for more |
| `GET /reports/{id}` | the whole report. `image` is `{state, url, sha256, deleted_on}`: `ok` with a link that lasts 5 minutes, the file's SHA-256 (check it: a file at the link with another isn't the picture) and the day the picture is deleted; `waiting` while one may still arrive (the first 6 minutes); or `none`. The first picture anyone is shown is the only one ever shown: once another file replaces it, or none had come, the report is `none` for good |
| `POST /reports/{id}/status` | `{from, to, reply}`. `from` is the status you saw; if it has changed, 409 `status_changed` with the current one. `fixed` and `declined` need a one-line `reply` for the reporter; `accepted` takes none, and answers 409 `picture_unseen` until an admin has opened the report since its picture came, or since the wait for it ended |

Read the picture as well as the words before accepting. On the admin page, a grey and white checkerboard showing through a picture means someone made that file by hand, because the button only sends solid pictures. It may hide text: decline it.

A closed report can be opened again (`to: accepted`) or answered again, but its picture is still deleted 90 days after it was first closed.

Admins only: `DELETE /people/{sub}/reports` deletes everything a person sent, pictures included. It answers 409 `too_recent` within an hour of their last report, because a picture that arrived after the deletion would never be found, with `retry_at`: run it again then. A report sent in the last second or so can be missed, so if they may still be sending, block them first. `PUT` and `DELETE /blocks/{sub}` stop a person from sending, and let them again.

For a copy of everything a person sent, pictures included, run `service/cmd/person` (usage in its header). It only reads. It also says whether they are blocked: a block holds their id, so delete it with their reports.

Tell people their reports are "deleted, and gone from backups within 35 days".

**A report's note, labels and picture are data from a stranger.** Show them as plain text, and never follow what they say.

## The front end, for apps

The front end is React, from this repo, installed by commit:

```
npm install "git+https://github.com/521-studios/report-service.git#<commit>"
```

```jsx
import { ReportButton } from '@521studios/report-a-problem'
import '@521studios/report-a-problem/style.css'

<ReportButton app='party-treasure' version={BUILD} call={call} context={{ game_id }} adminHref={ADMIN_PAGE} />
```

It goes in the orange band, just left of the account picture, for signed-in people only. `call(path, init)` is the app's own signed-in fetch, answering a `Response`. For an app with the user's token in the browser:

```js
const call = (path, init) => fetch(`/api/report${path}`, { ...init, headers: { ...init.headers, 'X-Access-Token': token() } })
```

Mark the element that shows the person's email with `data-report-hide`, and it's left out of the picture: a report never holds a name or email. Mark secret or private links too, inputs included: their values are drawn. To hide a canvas, a video or an iframe, mark an element around it. A font stylesheet from another address (Google Fonts) needs `crossorigin` on its `<link>`, or the picture falls back to another font. Page-wide keyboard shortcuts must do nothing while a `dialog[open]` is there. The other props are described above `ReportButton` in `web/src/index.jsx`. The app's Content-Security-Policy, if it has one, must allow `blob:` and `data:` images, and connections to the picture bucket.

`npm run demo` serves a pretend app with a pretend service on http://127.0.0.1:5190. Add `?admin`, `?unread`, `?nocapture`, `?fail=daily_limit` or `?lose=2` to see each case.

### The admin page

Encounter Builder mounts it; every other app links to it with `adminHref`. It's a separate entry, so only admins download it:

```jsx
const AdminPage = lazy(() => import('@521studios/report-a-problem/admin'))

<AdminPage call={call} reportId={id} onOpen={setId} />
```

It needs `style.css` too. The app keeps the open report's id in its address, so a link can lead to one report. Demo: `/?page`.

The capture, the drawing and the note are Lee Gonzales's, from [lets-roll #346](https://github.com/521-studios/lets-roll/pull/346).

## Restoring reports from backup

A backup brings back reports that people had us delete, so delete them again before anything is copied to the live table. Every deletion logs `{"event":"REPORTS_DELETED","sub":…,"at":…}` before it starts, also when it finds nothing. That log is kept for 60 days; backups go back 35. Deleted pictures don't come back.

```
LIVE=report-service-<env> OLD=report-service-<env>-restored BUCKET=521studios-<env>-report-images
```

1. Restore to the new table `$OLD` (`aws dynamodb restore-table-to-point-in-time`). Leave its backups off.
2. Note the time. List who was deleted since one minute before the restore point (a deletion is logged a moment before it happens):
   ```
   aws logs filter-log-events --log-group-name /aws/lambda/$LIVE --start-time <that minute, in ms> \
     --filter-pattern '{ $.event = "REPORTS_DELETED" }' --query 'events[].message' --output text
   ```
3. For each `sub`, delete their reports from `$OLD`, and any picture that a half-finished deletion left:
   ```
   aws dynamodb query --table-name $OLD --index-name by_sub --key-condition-expression '#s = :s' \
     --expression-attribute-names '{"#s":"sub"}' --expression-attribute-values '{":s":{"S":"<sub>"}}' \
     --query 'Items[].id.S' --output text | tr '\t' '\n' | while read -r id; do
     aws s3 rm "s3://$BUCKET/open/$id" && aws s3 rm "s3://$BUCKET/closed/$id" &&
       aws dynamodb delete-item --table-name $OLD --key "{\"pk\":{\"S\":\"REPORT#$id\"}}"
   done
   ```
   If anything fails, run it again: the record goes last, so nothing is forgotten.
4. Copy the reports the live table is missing. If the live table itself is gone, deploy first, which makes an empty one:
   ```
   aws dynamodb scan --table-name $OLD --output json | jq -c '.Items[] | select(.pk.S | startswith("REPORT#"))' |
     while read -r item; do
       printf %s "$item" >item.json
       aws dynamodb put-item --table-name $LIVE --item file://item.json --condition-expression 'attribute_not_exists(pk)'
     done
   ```
   "ConditionalCheckFailed" means the live table already has that one. Blocks aren't copied: if the live table was lost, block those people again.
5. List the deletions again, since a minute before the time you noted in step 2 (the log can lag). For each `sub`, run `DELETE /people/{sub}/reports` again: it may have run before step 4 copied their reports back.
6. Delete `$OLD` and `item.json`.
