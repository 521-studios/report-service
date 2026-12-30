package store

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/521studios/report-service/internal/dynamotest"
	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb/types"
)

var day = time.Date(2027, 1, 5, 12, 0, 0, 0, time.UTC)

func newStore(t *testing.T) *Store {
	db, table := dynamotest.New(t)
	return &Store{DB: db, Table: table}
}

func report(sub string, at time.Time) Report {
	x := 1.5
	return Report{
		Summary: Summary{ID: NewID(at), Sub: sub, App: "lets-roll", Kind: "bug", Title: "Broken", Status: New, CreatedAt: at},
		Note:    "Broken", Marks: []Mark{{Type: "box", X: &x, Y: &x, W: &x, H: &x}}, Image: "open",
	}
}

func create(t *testing.T, s *Store, r Report) Report {
	t.Helper()
	if err := s.Create(t.Context(), r); err != nil {
		t.Fatalf("create: %v", err)
	}
	return r
}

func TestRoundTripAndLists(t *testing.T) {
	s, ctx := newStore(t), t.Context()
	var made []Report
	for i := range 3 {
		made = append(made, create(t, s, report("7", day.Add(time.Duration(i)*time.Minute))))
	}
	create(t, s, report("8", day))

	got, err := s.Get(ctx, made[0].ID)
	if err != nil || got.Note != "Broken" || !got.CreatedAt.Equal(day) || got.Image != "open" || len(got.Marks) != 1 || *got.Marks[0].X != 1.5 || got.Marks[0].Text != nil {
		t.Fatalf("get: %+v %v", got, err)
	}
	if _, err := s.Get(ctx, "nope"); !errors.Is(err, ErrNotFound) {
		t.Errorf("missing: %v", err)
	}

	mine, err := s.Mine(ctx, "7", 2)
	if err != nil || len(mine) != 2 || mine[0].ID != made[2].ID || mine[1].ID != made[1].ID {
		t.Fatalf("mine: %+v %v", mine, err)
	}
	// Every field of the lists is projected into both indexes.
	if mine[0] != made[2].Summary {
		t.Errorf("by_sub: got %+v, want %+v", mine[0], made[2].Summary)
	}
	page, err := s.List(ctx, New, made[2].ID, 10)
	if err != nil || len(page) != 3 {
		t.Fatalf("list: %+v %v", page, err)
	}
	if page[0] != made[1].Summary {
		t.Errorf("by_status: got %+v, want %+v", page[0], made[1].Summary)
	}
	if n, err := s.CountNew(ctx); n != 4 || err != nil {
		t.Errorf("new: %d %v", n, err)
	}
}

func TestPersonLimit(t *testing.T) {
	s, ctx := newStore(t), t.Context()
	for range PerPerson {
		create(t, s, report("7", day))
	}
	if err := s.Create(ctx, report("7", day)); !errors.Is(err, ErrPersonLimit) {
		t.Errorf("11th: %v", err)
	}
	create(t, s, report("8", day))                   // someone else
	create(t, s, report("7", day.Add(12*time.Hour))) // the next UTC day
}

// Parallel sends can't pass the limit, and a refused one stores nothing.
func TestPersonLimitInParallel(t *testing.T) {
	s, ctx := newStore(t), t.Context()
	var wg sync.WaitGroup
	for range PerPerson * 2 {
		wg.Go(func() { _ = s.Create(ctx, report("7", day)) })
	}
	wg.Wait()
	if n, err := s.CountNew(ctx); err != nil || n > PerPerson || n == 0 {
		t.Errorf("%d stored (%v), limit %d", n, err, PerPerson)
	}
}

// scripted is a store whose every call gets the next answer, and the last one
// again after that. It counts the calls.
func scripted(t *testing.T, answers ...string) (*Store, *int) {
	calls := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		a := answers[min(calls, len(answers)-1)]
		calls++
		w.Header().Set("Content-Type", "application/x-amz-json-1.0")
		if strings.Contains(a, "__type") {
			w.WriteHeader(http.StatusBadRequest)
		}
		io.WriteString(w, a)
	}))
	t.Cleanup(srv.Close)
	return &Store{Table: "t", DB: dynamodb.New(dynamodb.Options{
		BaseEndpoint: &srv.URL, Region: "us-east-2", RetryMaxAttempts: 1,
		Credentials: aws.CredentialsProviderFunc(func(context.Context) (aws.Credentials, error) {
			return aws.Credentials{AccessKeyID: "a", SecretAccessKey: "s"}, nil
		}),
	})}, &calls
}

const (
	busy    = `{"__type":"com.amazonaws.dynamodb.v20120810#TransactionCanceledException","CancellationReasons":[{"Code":"None"},{"Code":"None"},{"Code":"TransactionConflict"},{"Code":"None"}]}`
	refused = `{"__type":"com.amazon.coral.service#AccessDeniedException","message":"no"}`
)

func TestCreateRetriesOnlyConflicts(t *testing.T) {
	s, calls := scripted(t, busy, busy, "{}")
	if err := s.Create(t.Context(), report("7", day)); err != nil || *calls != 3 {
		t.Errorf("two conflicts: %v after %d calls", err, *calls)
	}
	s, calls = scripted(t, busy)
	if err := s.Create(t.Context(), report("7", day)); !errors.Is(err, errTransactBusy) || *calls != 5 {
		t.Errorf("always busy: %v after %d calls", err, *calls)
	}
	s, calls = scripted(t, refused)
	if err := s.Create(t.Context(), report("7", day)); err == nil || *calls != 1 {
		t.Errorf("refused: %v after %d calls", err, *calls)
	}
}

// DynamoDB answers a long query in pages.
func TestReadsEveryPage(t *testing.T) {
	const more = `{"Count":2,"Items":[],"LastEvaluatedKey":{"pk":{"S":"REPORT#a"}}}`
	s, calls := scripted(t, more, `{"Count":3,"Items":[]}`)
	if n, err := s.CountNew(t.Context()); err != nil || n != 5 || *calls != 2 {
		t.Errorf("count: %d, %v after %d calls", n, err, *calls)
	}
	s, calls = scripted(t, more, `{"Count":0,"Items":[]}`)
	if _, err := s.DeletePerson(t.Context(), "7", func(Summary) error { return nil }); err != nil || *calls != 2 {
		t.Errorf("delete person: %v after %d calls", err, *calls)
	}
	s, _ = scripted(t, `{"Count":1,"Items":[{"pk":{"S":"REPORT#a"},"id":{"S":"a"}}]}`, refused)
	if n, err := s.DeletePerson(t.Context(), "7", func(Summary) error { return nil }); err == nil || n != 0 {
		t.Errorf("a refused delete: %d, %v", n, err)
	}
}

// A database error must reach the caller from every method.
func TestErrorsSurface(t *testing.T) {
	s, _ := scripted(t, refused)
	ctx := t.Context()
	_, get := s.Get(ctx, "a")
	_, list := s.List(ctx, New, "", 1)
	_, count := s.CountNew(ctx)
	_, unread := s.HasUnread(ctx, "7")
	_, person := s.DeletePerson(ctx, "7", func(Summary) error { return nil })
	for name, err := range map[string]error{
		"get": get, "list": list, "count": count, "unread": unread, "delete person": person, "seen": s.Seen(ctx, "7", "a"),
		"move": s.Move(ctx, "a", New, Accepted, "", ""), "block": s.Block(ctx, "7"), "unblock": s.Unblock(ctx, "7"),
	} {
		if err == nil || errors.Is(err, ErrNotFound) {
			t.Errorf("%s: %v", name, err)
		}
	}
}

func TestDayLimit(t *testing.T) {
	s, ctx := newStore(t), t.Context()
	for i := range PerDay {
		create(t, s, report(fmt.Sprint("u", i), day))
	}
	if err := s.Create(ctx, report("new", day)); !errors.Is(err, ErrDayLimit) {
		t.Errorf("201st: %v", err)
	}
	if n, _ := s.CountNew(ctx); n != PerDay {
		t.Errorf("%d stored", n)
	}
	count, err := s.DB.GetItem(ctx, &dynamodb.GetItemInput{TableName: &s.Table, Key: key("LIMIT#" + day.UTC().Format(time.DateOnly))})
	if want := fmt.Sprint(day.Add(72 * time.Hour).Unix()); err != nil || count.Item["ttl"].(*types.AttributeValueMemberN).Value != want {
		t.Errorf("the count expires at %v, %v, want %s", count, err, want)
	}
	// The refused report didn't use up its sender's own count.
	out, err := s.Mine(ctx, "new", 5)
	if len(out) != 0 || err != nil {
		t.Errorf("refused report is listed: %v %v", out, err)
	}
}

func TestBlock(t *testing.T) {
	s, ctx := newStore(t), t.Context()
	if err := s.Block(ctx, "7"); err != nil {
		t.Fatal(err)
	}
	if err := s.Create(ctx, report("7", day)); !errors.Is(err, ErrBlocked) {
		t.Errorf("blocked: %v", err)
	}
	create(t, s, report("8", day))
	if err := s.Unblock(ctx, "7"); err != nil {
		t.Fatal(err)
	}
	create(t, s, report("7", day))
}

func TestMoveAndSeen(t *testing.T) {
	s, ctx := newStore(t), t.Context()
	r := create(t, s, report("7", day))
	unread := func(want bool) {
		t.Helper()
		if got, err := s.HasUnread(ctx, "7"); got != want || err != nil {
			t.Errorf("unread: %v %v, want %v", got, err, want)
		}
	}
	unread(false)
	if err := s.Move(ctx, r.ID, New, Accepted, "", "open"); err != nil {
		t.Fatal(err)
	}
	unread(false)
	var changed *ConflictError
	if err := s.Move(ctx, r.ID, New, Declined, "no", "open"); !errors.As(err, &changed) || changed.Status != Accepted {
		t.Errorf("stale from: %v", err)
	}
	if err := s.Move(ctx, "nope", New, Accepted, "", ""); !errors.Is(err, ErrNotFound) {
		t.Errorf("missing: %v", err)
	}
	if err := s.Move(ctx, r.ID, Accepted, Fixed, "Fixed in 1.2", "closed"); err != nil {
		t.Fatal(err)
	}
	unread(true)
	got, _ := s.Get(ctx, r.ID)
	if got.Status != Fixed || got.Reply != "Fixed in 1.2" || got.Image != "closed" || got.Note != "Broken" {
		t.Errorf("after fix: %+v", got)
	}
	if err := s.Seen(ctx, "8", r.ID); err != nil {
		t.Errorf("someone else's: %v", err)
	}
	unread(true)
	if err := s.Seen(ctx, "7", "nope"); err != nil {
		t.Errorf("missing: %v", err)
	}
	if err := s.Seen(ctx, "7", r.ID); err != nil {
		t.Fatal(err)
	}
	unread(false)
	// Reopened by mistake's owner: the old answer goes.
	if err := s.Move(ctx, r.ID, Fixed, Accepted, "", "closed"); err != nil {
		t.Fatal(err)
	}
	if got, _ := s.Get(ctx, r.ID); got.Reply != "" || got.Unread {
		t.Errorf("reopened: %+v", got)
	}
}

func TestPin(t *testing.T) {
	s := newStore(t)
	r := report("7", time.Now())
	r.Image = "open"
	create(t, s, r)
	if _, err := s.Pin(t.Context(), r.ID, "closed", NoPicture); !errors.Is(err, ErrMoved) {
		t.Errorf("another folder: %v", err)
	}
	for _, picture := range []string{"first", "second", NoPicture} {
		if got, err := s.Pin(t.Context(), r.ID, "open", picture); err != nil || got != "first" {
			t.Errorf("pin %s: %q %v", picture, got, err)
		}
	}
	if got, err := s.Get(t.Context(), r.ID); err != nil || got.Picture != "first" || got.Note != r.Note {
		t.Errorf("after: %+v %v", got, err)
	}
	for _, c := range [][2]string{{"closed", "first"}, {"open", "second"}} {
		if err := s.Unpin(t.Context(), r.ID, c[0], c[1]); !errors.Is(err, ErrMoved) {
			t.Errorf("unpin %v: %v", c, err)
		}
	}
	if err := s.Unpin(t.Context(), r.ID, "open", "first"); err != nil {
		t.Error(err)
	}
	if got, err := s.Pin(t.Context(), r.ID, "open", "first"); err != nil || got != NoPicture {
		t.Errorf("pinned again: %q %v", got, err)
	}
	if _, err := s.Pin(t.Context(), "nope", "open", "x"); !errors.Is(err, ErrNotFound) {
		t.Errorf("no such report: %v", err)
	}
	if _, err := s.Get(t.Context(), "nope"); !errors.Is(err, ErrNotFound) {
		t.Errorf("pinning made a report: %v", err)
	}
}

func TestDeletePerson(t *testing.T) {
	s, ctx := newStore(t), t.Context()
	create(t, s, report("7", day))
	create(t, s, report("7", day))
	other := create(t, s, report("8", day))
	boom := errors.New("boom")
	if n, err := s.DeletePerson(ctx, "7", func(Summary) error { return boom }); n != 0 || !errors.Is(err, boom) {
		t.Errorf("image failure: %d %v", n, err)
	}
	var images []string
	n, err := s.DeletePerson(ctx, "7", func(r Summary) error { images = append(images, r.ID); return nil })
	if n != 2 || err != nil || len(images) != 2 {
		t.Errorf("got %d %v %v, want 2", n, err, images)
	}
	if left, _ := s.Mine(ctx, "7", 5); len(left) != 0 {
		t.Errorf("left: %v", left)
	}
	if _, err := s.Get(ctx, other.ID); err != nil {
		t.Errorf("someone else's report: %v", err)
	}
}

func TestTitleAndID(t *testing.T) {
	for note, want := range map[string]string{
		"\n one \ntwo": "one", "one\r\ntwo": "one", strings.Repeat("é", 300): strings.Repeat("é", 200),
	} {
		if got := Title(note); got != want {
			t.Errorf("Title(%q) = %q", note, got)
		}
	}
	if a, b := NewID(day), NewID(day.Add(time.Millisecond)); len(a) != 32 || a >= b {
		t.Errorf("ids don't sort: %s %s", a, b)
	}
}
