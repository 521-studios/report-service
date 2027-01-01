package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/521studios/report-service/internal/auth"
	"github.com/521studios/report-service/internal/dynamotest"
	"github.com/521studios/report-service/internal/images"
	"github.com/521studios/report-service/internal/store"
)

// fakeIdentity reads "Bearer <sub>" or "Bearer admin:<sub>", and a service
// token that is just its scope.
type fakeIdentity struct{}

func (fakeIdentity) User(r *http.Request) (auth.User, error) {
	who := strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
	switch who {
	case "":
		return auth.User{}, auth.ErrUnauthorized
	case "down":
		return auth.User{}, auth.ErrUnavailable
	}
	sub, admin := strings.CutPrefix(who, "admin:")
	return auth.User{Sub: sub, Admin: admin}, nil
}

func (fakeIdentity) Service(r *http.Request, scope string) error {
	if r.Header.Get(auth.ServiceTokenHeader) != scope {
		return &auth.ScopeError{Scope: scope}
	}
	return nil
}

// fakeImages records what is in each folder, and the order of changes.
type fakeImages struct {
	have    map[string]bool // "open/<id>"
	log     []string
	err     error
	file    string // what the pictures hold
	stuck   string // DeleteAll fails for this id
	copied  func() // runs after a copy, before the record changes
	looking func() // runs as Link starts
	looked  func() // runs once Link has found nothing
}

func (f *fakeImages) PresignUpload(_ context.Context, id, typ string) (images.Upload, error) {
	return images.Upload{URL: "https://s3/", Fields: map[string]string{"key": "open/" + id, "Content-Type": typ}}, f.err
}
func (f *fakeImages) Link(_ context.Context, folder, id string) (images.Link, error) {
	if f.looking != nil {
		f.looking()
	}
	if f.err != nil {
		return images.Link{}, f.err
	}
	if !f.have[folder+"/"+id] {
		if f.looked != nil {
			f.looked()
		}
		return images.Link{}, images.ErrNotFound
	}
	return images.Link{URL: "https://s3/" + folder + "/" + id, DeletedOn: "2027-04-06", SHA256: "sum of " + f.file}, nil
}
func (f *fakeImages) CopyToClosed(_ context.Context, id string) error {
	f.log = append(f.log, "copy")
	if f.err != nil {
		return f.err
	}
	if !f.have["open/"+id] {
		return images.ErrNotFound
	}
	f.have["closed/"+id] = true
	if f.copied != nil {
		f.copied()
	}
	return nil
}
func (f *fakeImages) DeleteOpen(_ context.Context, id string) error {
	f.log = append(f.log, "delete")
	delete(f.have, "open/"+id)
	return f.err
}
func (f *fakeImages) DeleteAll(_ context.Context, id string) error {
	if id == f.stuck {
		return errors.New("S3 refuses this one")
	}
	delete(f.have, "open/"+id)
	delete(f.have, "closed/"+id)
	return f.err
}

type rig struct {
	t      *testing.T
	store  *store.Store
	h      http.Handler
	images *fakeImages
	now    time.Time
}

func newRig(t *testing.T) *rig {
	db, table := dynamotest.New(t)
	g := &rig{t: t, store: &store.Store{DB: db, Table: table}, images: &fakeImages{have: map[string]bool{}}, now: time.Date(2027, 1, 5, 12, 0, 0, 0, time.UTC)}
	s := &server{id: fakeIdentity{}, store: g.store, images: g.images, now: func() time.Time { return g.now }}
	g.h = noStore(requireOrigin([][]byte{[]byte("edge")}, s.routes()))
	return g
}

func ptr[T any](v T) *T { return &v }

const (
	submit = "svc:rpt:submit"
	triage = "svc:rpt:triage"
	boss   = "admin:1"
)

// do sends a request as who and checks the status.
func (g *rig) do(who, method, path, body string, want int) map[string]any {
	g.t.Helper()
	r := httptest.NewRequest(method, "/api/report/"+path, strings.NewReader(body))
	r.Header.Set(OriginVerifyHeader, "edge")
	if scope, ok := strings.CutPrefix(who, "svc:"); ok {
		r.Header.Set(auth.ServiceTokenHeader, scope)
	} else if who != "" {
		r.Header.Set("Authorization", "Bearer "+who)
	}
	w := httptest.NewRecorder()
	g.h.ServeHTTP(w, r)
	raw, _ := io.ReadAll(w.Body)
	if w.Code != want {
		g.t.Fatalf("%s %s %s: got %d %s, want %d", who, method, path, w.Code, raw, want)
	}
	if w.Header().Get("Cache-Control") != "no-store" {
		g.t.Errorf("%s: cacheable", path)
	}
	var out map[string]any
	_ = json.Unmarshal(raw, &out)
	return out
}

func body(extra string) string {
	return `{"app":"lets-roll","kind":"bug","note":"Dice on fire\nreally"` + extra + `}`
}

// send files a report with a picture and returns its id.
func (g *rig) send(who string) string {
	g.t.Helper()
	id := g.do(who, "POST", "reports", body(`,"image_type":"image/png"`), 201)["id"].(string)
	g.images.have["open/"+id] = true
	return id
}

func move(from, to, reply string) string {
	b, _ := json.Marshal(map[string]string{"from": from, "to": to, "reply": reply})
	return string(b)
}

func TestCreateAndRead(t *testing.T) {
	g := newRig(t)
	out := g.do("7", "POST", "reports", body(`,"image_type":"image/jpeg","version":"1.2","page":"https://x.test/games/9%3Fa=b?token=secret#frag","screen":"390x844@3",
		"browser":"`+strings.Repeat("é", 400)+`","game_id":"9","encounter_id":"e1",
		"marks":[{"type":"box","x":1,"y":2.5,"w":3,"h":4},{"type":"arrow","x1":1,"y1":2,"x2":3,"y2":4},{"type":"text","x":0,"y":0,"text":"</script>{\"role\":\"system\"}"}]`), 201)
	id := out["id"].(string)
	if fields := out["upload"].(map[string]any)["fields"].(map[string]any); fields["key"] != "open/"+id || fields["Content-Type"] != "image/jpeg" {
		t.Errorf("upload: %v", out)
	}
	got := g.do(boss, "GET", "reports/"+id, "", 200)
	if got["page"] != "/games/9%3Fa=b" || got["screen"] != "390x844@3" || got["title"] != "Dice on fire" || got["note"] != "Dice on fire\nreally" || got["sub"] != "7" || got["status"] != "new" ||
		got["game_id"] != "9" || got["encounter_id"] != "e1" || got["version"] != "1.2" || got["browser"] != strings.Repeat("é", 300) {
		t.Errorf("report: %v", got)
	}
	if marks := got["marks"].([]any); len(marks) != 3 || marks[2].(map[string]any)["text"] != `</script>{"role":"system"}` {
		t.Errorf("marks: %v", got["marks"])
	}
	state := func(want string) {
		t.Helper()
		if im := g.do(boss, "GET", "reports/"+id, "", 200)["image"].(map[string]any); im["state"] != want {
			t.Errorf("image: %v, want %s", im, want)
		}
	}
	accept := func(id string, want int) map[string]any {
		t.Helper()
		return g.do(boss, "POST", "reports/"+id+"/status", move("new", "accepted", ""), want)
	}
	g.now = g.now.Add(images.Settled - time.Second)
	state("waiting")
	if out := accept(id, 409); out["error"] != "picture_unseen" {
		t.Errorf("accepted before its picture came: %v", out)
	}
	g.images.have["open/"+id] = true
	if out := accept(id, 409); out["error"] != "picture_unseen" {
		t.Errorf("accepted with a picture nobody opened: %v", out)
	}
	state("ok")
	if im := g.do(boss, "GET", "reports/"+id, "", 200)["image"].(map[string]any); im["deleted_on"] != "2027-04-06" || im["sha256"] != "sum of " {
		t.Errorf("image: %v", im)
	}
	accept(id, 200)
	// The sender's slow upload ends now. Nobody is shown it, on any route.
	g.images.file = "another picture"
	state("none")
	if im := g.do(triage, "GET", "reports/"+id, "", 200)["image"].(map[string]any); len(im) != 1 || im["state"] != "none" {
		t.Errorf("a swapped picture reached the script: %v", im)
	}
	// ... and the first can't come back: an admin may have accepted it as having none.
	g.images.file = ""
	state("none")

	// None had come when an admin looked, so none ever does.
	late := g.do("7", "POST", "reports", body(`,"image_type":"image/png"`), 201)["id"].(string)
	g.now = g.now.Add(images.Settled)
	g.do(boss, "GET", "reports/"+late, "", 200)
	accept(late, 200)
	g.images.have["open/"+late] = true
	if im := g.do(triage, "GET", "reports/"+late, "", 200)["image"].(map[string]any); im["state"] != "none" {
		t.Errorf("a late picture reached the script: %v", im)
	}
	unread := g.send("8")
	g.images.err = errors.New("S3 is down")
	g.do(boss, "GET", "reports/"+unread, "", 500)
	g.do("7", "POST", "reports", body(`,"image_type":"image/png"`), 500)
	g.images.err = nil

	plain := g.do("7", "POST", "reports", body(""), 201)
	if plain["upload"] != nil {
		t.Errorf("no picture offered: %v", plain)
	}
	if got := g.do(boss, "GET", "reports/"+plain["id"].(string), "", 200); got["image"].(map[string]any)["state"] != "none" || got["marks"] == nil {
		t.Errorf("plain: %v", got)
	}
	unopened := g.do("7", "POST", "reports", body(""), 201)["id"].(string)
	accept(unopened, 200) // no picture to look at first
	// The 500 above stored nothing.
	if list := g.do("7", "GET", "mine", "", 200)["reports"].([]any); len(list) != 4 {
		t.Errorf("mine: %d", len(list))
	}
}

// Another admin closes a report while its first opening looks in open/: the
// picture is in closed/, so "none" must not be recorded.
func TestClosedWhileOpening(t *testing.T) {
	g := newRig(t)
	id := g.send("7")
	g.now = g.now.Add(images.Settled)
	g.images.looking = func() {
		g.images.looking = nil
		g.do(boss, "POST", "reports/"+id+"/status", move("new", "declined", "no"), 200)
	}
	for _, want := range []string{"waiting", "ok"} {
		if im := g.do(boss, "GET", "reports/"+id, "", 200)["image"].(map[string]any); im["state"] != want {
			t.Errorf("image: %v, want %s", im, want)
		}
	}
	// Two admins at once: one looks just before a late picture lands, the other
	// just after. The second one's stays.
	id = g.do("7", "POST", "reports", body(`,"image_type":"image/png"`), 201)["id"].(string)
	g.now = g.now.Add(images.Settled)
	g.images.looked = func() {
		g.images.looked = nil
		g.images.have["open/"+id] = true
		g.do(boss, "GET", "reports/"+id, "", 200)
	}
	for _, want := range []string{"waiting", "ok"} {
		if im := g.do(boss, "GET", "reports/"+id, "", 200)["image"].(map[string]any); im["state"] != want {
			t.Errorf("two at once: %v, want %s", im, want)
		}
	}
	// A picture that was seen and is gone isn't waited for.
	id = g.send("7")
	g.do(boss, "GET", "reports/"+id, "", 200)
	delete(g.images.have, "open/"+id)
	if im := g.do(boss, "GET", "reports/"+id, "", 200)["image"].(map[string]any); im["state"] != "none" {
		t.Errorf("gone: %v", im)
	}
}

func TestCreateRefuses(t *testing.T) {
	g := newRig(t)
	box := `{"type":"box","x":1,"y":1,"w":1,"h":1}`
	for name, b := range map[string]string{
		"not JSON":        `nope`,
		"unknown field":   body(`,"status":"accepted"`),
		"someone else":    body(`,"sub":"8"`),
		"app":             `{"app":"evil","kind":"bug","note":"x"}`,
		"kind":            `{"app":"lets-roll","kind":"rant","note":"x"}`,
		"blank note":      `{"app":"lets-roll","kind":"bug","note":" \n"}`,
		"long note":       `{"app":"lets-roll","kind":"bug","note":"` + strings.Repeat("é", maxNote+1) + `"}`,
		"image type":      body(`,"image_type":"image/svg+xml"`),
		"101 marks":       body(`,"marks":[` + strings.Repeat(box+",", 100) + box + `]`),
		"extra on a mark": body(`,"marks":[{"type":"box","x":1,"y":1,"w":1,"h":1,"onload":"x"}]`),
		"mixed mark":      body(`,"marks":[{"type":"box","x":1,"y":1,"w":1,"h":1,"text":"x"}]`),
		"short mark":      body(`,"marks":[{"type":"arrow","x1":1,"y1":1,"x2":1}]`),
		"huge number":     body(`,"marks":[{"type":"box","x":1e300,"y":1,"w":1,"h":1}]`),
		"mark type":       body(`,"marks":[{"type":"cover","x":1,"y":1,"w":1,"h":1}]`),
		"blank label":     body(`,"marks":[{"type":"text","x":1,"y":1,"text":" "}]`),
		"long label":      body(`,"marks":[{"type":"text","x":1,"y":1,"text":"` + strings.Repeat("a", 201) + `"}]`),
	} {
		if out := g.do("7", "POST", "reports", b, 400); out["error"] != "invalid_request" {
			t.Errorf("%s: %v", name, out)
		}
	}
	x, y := 1.0, -2.0
	for _, m := range []store.Mark{
		{Type: "box", X: &x, Y: &x, W: &x, H: &x, X1: &x}, {Type: "arrow", X1: &x, Y1: &x, X2: &x, Y2: &x, W: &x},
		{Type: "arrow", X1: &x, Y1: &x, X2: &x, Y2: &x, Text: new(string)}, {Type: "text", X: &x, Y: &x, W: &x, Text: ptr("a")},
		{Type: "text", X: &x, Y: &x, Y2: &x, Text: ptr("a")}, {Type: "text", X: &x, Y: &x}, {Type: "text", X: &x, Text: ptr("a")},
		{Type: "box", X: ptr(-1e7), Y: &x, W: &x, H: &x}, {Type: "box", X: ptr(1e-200), Y: &x, W: &x, H: &x},
	} {
		if drawable(m) {
			b, _ := json.Marshal(m)
			t.Errorf("drawable: %s", b)
		}
	}
	if !drawable(store.Mark{Type: "box", X: ptr(0.0), Y: &y, W: ptr(5e-17), H: ptr(1e6)}) {
		t.Error("a box dragged off the edge must be fine")
	}
	g.do("7", "POST", "reports", body(`,"version":"`+strings.Repeat("a", 320<<10)+`"`), 413)
	bad := g.do("7", "POST", "reports", `{"app":"monster-lab","kind":"feature","note":" x\n","page":"/a%zz?token=secret"}`, 201)
	if got := g.do(boss, "GET", "reports/"+bad["id"].(string), "", 200); got["note"] != "x" || got["page"] != nil && got["page"] != "" {
		t.Errorf("a page that doesn't parse is dropped, and the note trimmed: %v", got)
	}
	// The longest allowed report, every character escaped, still fits.
	label := `{"type":"text","x":1,"y":1,"text":"` + strings.Repeat(`\ud83d\ude00`, maxLabel) + `"}`
	g.do("7", "POST", "reports", `{"app":"lets-roll","kind":"bug","note":"`+strings.Repeat(`\ud83d\ude00`, maxNote)+`","marks":[`+strings.Repeat(label+",", 99)+label+`]}`, 201)
}

func TestLimitsAndBlock(t *testing.T) {
	g := newRig(t)
	for range store.PerPerson {
		g.do("7", "POST", "reports", body(""), 201)
	}
	if out := g.do("7", "POST", "reports", body(""), 429); out["error"] != "daily_limit" {
		t.Errorf("limit: %v", out)
	}
	var out strings.Builder
	events.SetOutput(&out)
	defer events.SetOutput(os.Stdout)
	for i := range store.PerDay - store.PerPerson {
		if err := g.store.Create(t.Context(), store.Report{Summary: store.Summary{ID: fmt.Sprint(i), Sub: fmt.Sprint("x", i), Status: store.New, CreatedAt: g.now}}); err != nil {
			t.Fatal(err)
		}
	}
	if out := g.do("8", "POST", "reports", body(""), 429); out["error"] != "service_daily_limit" {
		t.Errorf("everyone's limit: %v", out)
	}
	if out.String() != `{"event":"REPORT_DAILY_LIMIT"}`+"\n" { // terraform's filter matches this
		t.Errorf("the alarm's line: %q", out.String())
	}
	g.now = g.now.Add(24 * time.Hour)
	g.do("8", "PUT", "blocks/7", "", 403)
	g.do(boss, "PUT", "blocks/9", "", 204)
	if out := g.do("9", "POST", "reports", body(""), 403); out["error"] != "blocked" {
		t.Errorf("block: %v", out)
	}
	g.do(submit, "POST", "reports?on_behalf_of=9", body(""), 403)
	g.do(boss, "DELETE", "blocks/9", "", 204)
	g.do("9", "POST", "reports", body(""), 201)
}

func TestArrivedLine(t *testing.T) {
	g := newRig(t)
	var out strings.Builder
	events.SetOutput(&out)
	defer events.SetOutput(os.Stdout)
	g.do("7", "POST", "reports", body(""), 201)
	if out.String() != `{"event":"REPORT_ARRIVED"}`+"\n" { // terraform's filter matches this
		t.Errorf("a saved report logged %q", out.String())
	}
	out.Reset()
	g.do("", "POST", "reports", body(""), 401)
	g.do("7", "POST", "reports", `{"app":"lets-roll","kind":"bug","note":" "}`, 400)
	g.do(boss, "PUT", "blocks/9", "", 204)
	g.do("9", "POST", "reports", body(""), 403)
	g.store.Table = "missing"
	g.do("7", "POST", "reports", body(""), 500)
	if out.Len() != 0 {
		t.Errorf("a report that wasn't saved logged %q", out.String())
	}
}

func TestAnswer(t *testing.T) {
	g := newRig(t)
	id := g.send("7")
	if out := g.do(boss, "GET", "summary", "", 200); out["new"] != 1.0 || out["unread"] != false {
		t.Errorf("admin summary: %v", out)
	}
	for name, b := range map[string]string{
		"no from": move("", "fixed", "x"), "to new": move("new", "new", ""), "no reply": move("new", "declined", " "),
		"reply on accept": move("new", "accepted", "x"), "two lines": move("new", "fixed", "a\nb"), "tab": move("new", "fixed", "a\tb"), "long": move("new", "fixed", strings.Repeat("a", 501)),
	} {
		if out := g.do(boss, "POST", "reports/"+id+"/status", b, 400); out["error"] != "invalid_request" {
			t.Errorf("%s: %v", name, out)
		}
	}
	g.do(boss, "POST", "reports/nope/status", move("new", "accepted", ""), 404)
	g.do(boss, "GET", "reports/"+id, "", 200) // see its picture first
	g.do(boss, "POST", "reports/"+id+"/status", move("new", "accepted", ""), 200)
	if out := g.do(boss, "POST", "reports/"+id+"/status", move("new", "declined", "no"), 409); out["status"] != "accepted" {
		t.Errorf("conflict: %v", out)
	}
	if len(g.images.log) != 0 {
		t.Errorf("image touched before closing: %v", g.images.log)
	}
	g.do(boss, "POST", "reports/"+id+"/status", move("accepted", "fixed", " Fixed in 1.3 "), 200)
	if strings.Join(g.images.log, ",") != "copy,delete" || !g.images.have["closed/"+id] || g.images.have["open/"+id] {
		t.Errorf("image: %v %v", g.images.log, g.images.have)
	}
	if im := g.do(boss, "GET", "reports/"+id, "", 200)["image"].(map[string]any); im["url"] != "https://s3/closed/"+id {
		t.Errorf("after closing: %v", im)
	}

	if out := g.do("7", "GET", "summary", "", 200); out["unread"] != true || len(out) != 1 {
		t.Errorf("reporter's summary: %v", out)
	}
	mine := g.do("7", "GET", "mine", "", 200)["reports"].([]any)[0].(map[string]any)
	if mine["reply"] != "Fixed in 1.3" || mine["status"] != "fixed" || mine["unread"] != true || mine["note"] != nil {
		t.Errorf("mine: %v", mine)
	}
	seen := `{"ids":[` + strings.Repeat(`"x",`, 49) + `"` + id + `"]}`
	g.do("8", "POST", "mine/seen", seen, 204)
	if out := g.do("7", "GET", "summary", "", 200); out["unread"] != true {
		t.Error("someone else cleared the dot")
	}
	g.do("7", "POST", "mine/seen", seen, 204)
	if out := g.do("7", "GET", "summary", "", 200); out["unread"] != false {
		t.Error("the dot stayed")
	}
	g.do("7", "POST", "mine/seen", `{"ids":[`+strings.Repeat(`"x",`, 50)+`"x"]}`, 400)
}

func TestClosingImageEdges(t *testing.T) {
	g := newRig(t)
	id := g.send("7")
	g.images.err = errors.New("S3 is down")
	g.do(boss, "POST", "reports/"+id+"/status", move("new", "declined", "no"), 500)
	g.images.err = nil
	if out := g.do(boss, "GET", "reports/"+id, "", 200); out["status"] != "new" {
		t.Errorf("a failed copy must not close the report: %v", out["status"])
	}
	// The picture never arrived: closing still works.
	delete(g.images.have, "open/"+id)
	g.do(boss, "POST", "reports/"+id+"/status", move("new", "declined", "no"), 200)

	// Too old for closed/'s 90 days to end before open/'s year does.
	old := g.send("7")
	if lastMoveAge != (365-90)*24*time.Hour {
		t.Errorf("lastMoveAge: %v", lastMoveAge)
	}
	edge := g.send("7")
	g.now = g.now.Add(lastMoveAge)
	g.do(boss, "POST", "reports/"+edge+"/status", move("new", "declined", "no"), 200)
	if !g.images.have["closed/"+edge] {
		t.Error("at 275 days the image still moves")
	}
	g.now = g.now.Add(time.Second)
	g.images.log = nil
	g.do(boss, "POST", "reports/"+old+"/status", move("new", "declined", "no"), 200)
	if len(g.images.log) != 0 || !g.images.have["open/"+old] {
		t.Errorf("old image moved: %v", g.images.log)
	}
}

// Someone else changes the report between the copy and the update: the picture
// the record points at must survive.
func TestClosingLosesRace(t *testing.T) {
	g := newRig(t)
	id := g.send("7")
	g.images.copied = func() {
		if err := g.store.Move(t.Context(), id, store.New, store.Accepted, "", images.Open); err != nil {
			t.Error(err)
		}
	}
	if out := g.do(boss, "POST", "reports/"+id+"/status", move("new", "declined", "no"), 409); out["status"] != "accepted" {
		t.Errorf("conflict: %v", out)
	}
	if !g.images.have["open/"+id] {
		t.Error("the original was deleted")
	}

	g.images.copied = func() {
		if _, err := g.store.DeletePerson(t.Context(), "7", func(store.Summary) error { return nil }); err != nil {
			t.Error(err)
		}
	}
	g.do(boss, "POST", "reports/"+id+"/status", move("accepted", "declined", "no"), 404)

	id = g.send("8")
	ctx, cancel := context.WithCancel(t.Context())
	g.images.copied = cancel // the store call fails
	r := httptest.NewRequestWithContext(ctx, "POST", "/api/report/reports/"+id+"/status", strings.NewReader(move("new", "declined", "no")))
	r.Header.Set(OriginVerifyHeader, "edge")
	r.Header.Set("Authorization", "Bearer "+boss)
	w := httptest.NewRecorder()
	g.h.ServeHTTP(w, r)
	if w.Code != 500 || !g.images.have["open/"+id] {
		t.Errorf("store failure: %d, images %v", w.Code, g.images.have)
	}
}

// The PM's script sees accepted reports and nothing else.
func TestTriageScope(t *testing.T) {
	g := newRig(t)
	id := g.send("7")
	missing := g.do(triage, "GET", "reports/nope", "", 404)
	hidden := g.do(triage, "GET", "reports/"+id, "", 404)
	if fmt.Sprint(missing) != fmt.Sprint(hidden) {
		t.Errorf("a new report is told apart: %v %v", missing, hidden)
	}
	g.do(triage, "POST", "reports/"+id+"/status", move("new", "declined", "no"), 404)
	g.do(triage, "POST", "reports/"+id+"/status", move("new", "accepted", ""), 400)
	for _, status := range []string{"new", "fixed", "declined"} {
		g.do(triage, "GET", "reports?status="+status, "", 403)
	}
	g.do(boss, "GET", "reports/"+id, "", 200) // see its picture first
	g.do(boss, "POST", "reports/"+id+"/status", move("new", "accepted", ""), 200)
	if list := g.do(triage, "GET", "reports?status=accepted", "", 200)["reports"].([]any); len(list) != 1 {
		t.Errorf("accepted: %v", list)
	}
	if im := g.do(triage, "GET", "reports/"+id, "", 200)["image"].(map[string]any); im["state"] != "ok" {
		t.Errorf("evidence: %v", im)
	}
	g.do(triage, "POST", "reports/"+id+"/status", move("accepted", "fixed", "Done"), 200)
	g.do(triage, "GET", "reports/"+id, "", 404)
	g.do(triage, "POST", "reports/"+id+"/status", move("fixed", "declined", "no"), 404)
}

func TestWhoMayCall(t *testing.T) {
	g := newRig(t)
	id := g.send("8")
	for _, route := range []string{"GET reports?status=new", "GET reports/" + id, "POST reports/" + id + "/status", "DELETE people/8/reports", "PUT blocks/8", "DELETE blocks/8"} {
		method, path, _ := strings.Cut(route, " ")
		g.do("", method, path, "", 401)
		g.do("8", method, path, "", 403) // the reporter, not an admin
		g.do("down", method, path, "", 500)
		g.do(submit, method, path, "", map[bool]int{true: 403, false: 401}[strings.Contains(path, "reports?") || strings.HasPrefix(path, "reports/")])
	}
	g.do(triage, "DELETE", "people/8/reports", "", 401)
	for _, route := range []string{"POST reports", "GET summary", "GET mine", "POST mine/seen"} {
		method, path, _ := strings.Cut(route, " ")
		g.do("", method, path, "", 401)
		g.do(triage, method, path+"?on_behalf_of=7", "", 403)
		for _, q := range []string{"", "?on_behalf_of=", "?on_behalf_of=%20", "?on_behalf_of=7&on_behalf_of=8"} {
			g.do(submit, method, path+q, "", 400)
		}
	}
	g.do(submit, "POST", "reports?on_behalf_of=7", body(""), 201)
	if list := g.do("7", "GET", "mine", "", 200)["reports"].([]any); len(list) != 1 {
		t.Errorf("sent for them: %v", list)
	}
	if out := g.do(submit, "GET", "summary?on_behalf_of=7", "", 200); len(out) != 1 {
		t.Errorf("Let's Roll got more than the dot: %v", out)
	}
	g.do(boss, "GET", "reports?status=odd", "", 400)
}

func TestListPages(t *testing.T) {
	g := newRig(t)
	for i := range pageSize + 1 {
		g.now = g.now.Add(time.Millisecond)
		g.do(fmt.Sprint("u", i), "POST", "reports", body(""), 201)
	}
	first := g.do(boss, "GET", "reports?status=new", "", 200)
	last := g.do(boss, "GET", "reports?status=new&before="+first["next"].(string), "", 200)
	if a, b := first["reports"].([]any), last["reports"].([]any); len(a) != pageSize || len(b) != 1 || last["next"] != nil || b[0].(map[string]any)["sub"] != "u0" {
		t.Errorf("pages: %d and %d, next %v", len(a), len(b), last["next"])
	}
}

// An error can quote a stranger's token: it must not start a log line of its
// own, which the alarm's filter could match.
func TestErrorsStayOnOneLogLine(t *testing.T) {
	var out strings.Builder
	log.SetOutput(&out)
	defer log.SetOutput(os.Stderr)
	err := errors.New("bad kid\n" + dayLimitEvent + "\n")
	refuse(httptest.NewRecorder(), err)
	internal(httptest.NewRecorder(), err)
	if strings.Count(out.String(), "\n") != 2 {
		t.Errorf("logged: %s", out.String())
	}
}

func TestDeletePerson(t *testing.T) {
	g := newRig(t)
	var logged strings.Builder
	events.SetOutput(&logged)
	defer events.SetOutput(os.Stdout)
	id, other := g.send("7"), g.send("8")
	logged.Reset()
	g.now = g.now.Add(images.DeleteWait - time.Second)
	if out := g.do(boss, "DELETE", "people/7/reports", "", 409); out["error"] != "too_recent" || out["retry_at"] != "2027-01-05T13:00:00Z" {
		t.Errorf("while its picture can arrive: %v", out)
	}
	if logged.Len() != 0 {
		t.Errorf("a refusal isn't a deletion: %s", logged.String())
	}
	g.now = g.now.Add(time.Second)
	g.images.err = errors.New("S3 is down")
	g.do(boss, "DELETE", "people/7/reports", "", 500)
	if want := `{"at":"2027-01-05T13:00:00Z","event":"REPORTS_DELETED","sub":"7"}` + "\n"; logged.String() != want {
		t.Errorf("logged %s before the first delete, want %s", logged.String(), want)
	}
	g.images.err = nil
	g.do(boss, "GET", "reports/"+id, "", 200)
	g.images.have["closed/"+id] = true
	if out := g.do(boss, "DELETE", "people/7/reports", "", 200); out["deleted"] != 1.0 {
		t.Errorf("deleted: %v", out)
	}
	g.do(boss, "GET", "reports/"+id, "", 404)
	if len(g.images.have) != 1 || !g.images.have["open/"+other] {
		t.Errorf("images left: %v", g.images.have)
	}

	// One line a run, however many reports.
	logged.Reset()
	g.images.stuck = g.send("9")
	g.now = g.now.Add(time.Minute)
	g.send("9")
	g.now = g.now.Add(images.DeleteWait)
	g.do(boss, "DELETE", "people/9/reports", "", 500)
	if strings.Count(logged.String(), `"sub":"9"`) != 1 {
		t.Errorf("a half-done deletion logged %q", logged.String())
	}

	// Nothing here, but a backup may have it.
	g.do(boss, "DELETE", "people/10/reports", "", 200)
	if !strings.Contains(logged.String(), `"sub":"10"`) {
		t.Errorf("a deletion that found nothing logged %q", logged.String())
	}
}

func TestOriginGate(t *testing.T) {
	if _, err := New([]string{" "}, fakeIdentity{}, nil, nil); err == nil {
		t.Error("an empty secret must not start")
	}
	h, err := New([]string{"new", "old"}, fakeIdentity{}, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	for value, want := range map[string]int{"new": 200, "old": 200, "": 403, "wrong": 403} {
		r := httptest.NewRequest("GET", "/api/report/healthz", nil)
		r.Header.Set(OriginVerifyHeader, value)
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Code != want || w.Header().Get("Cache-Control") != "no-store" {
			t.Errorf("%q: %d %v, want %d", value, w.Code, w.Header(), want)
		}
	}
}
