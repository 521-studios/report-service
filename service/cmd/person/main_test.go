package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/521studios/report-service/internal/dynamotest"
	"github.com/521studios/report-service/internal/images"
	"github.com/521studios/report-service/internal/store"
)

func TestParseArgs(t *testing.T) {
	o, err := parseArgs(strings.Fields("-table report-service-staging -sub 7 -pictures p"))
	if err != nil || o != (options{"report-service-staging", "7", "p"}) || o.bucket() != "521studios-staging-report-images" {
		t.Errorf("%+v %v", o, err)
	}
	for _, a := range []string{"-table report-service-staging", "-sub 7", "-table t -sub 7", "-table report-service-staging -sub 7 x"} {
		if _, err := parseArgs(strings.Fields(a)); err == nil {
			t.Errorf("%s: no error", a)
		}
	}
}

type fake map[string]string // folder/id -> type; the bytes are the key

func (f fake) Read(_ context.Context, folder, id string) ([]byte, string, error) {
	switch kind := f[folder+"/"+id]; kind {
	case "":
		return nil, "", images.ErrNotFound
	case "down":
		return nil, "", errors.New("S3 is down")
	default:
		return []byte(folder + "/" + id), kind, nil
	}
}

func TestRun(t *testing.T) {
	db, table := dynamotest.New(t)
	st, day := &store.Store{DB: db, Table: table}, time.Date(2027, 1, 5, 12, 0, 0, 0, time.UTC)
	send := func(sub, note, image string) string {
		t.Helper()
		day = day.Add(time.Minute)
		r := store.Report{Summary: store.Summary{ID: store.NewID(day), Sub: sub, App: "lets-roll", Kind: "bug", Title: note, Status: store.New, CreatedAt: day}, Note: note, Marks: []store.Mark{}, Image: image}
		if err := st.Create(t.Context(), r); err != nil {
			t.Fatal(err)
		}
		return r.ID
	}
	png, jpg, never, none := send("7", "one", "open"), send("7", "two", "closed"), send("7", "three", "open"), send("7", "four", "")
	send("8", "theirs", "open")
	if err := st.Block(t.Context(), "7"); err != nil {
		t.Fatal(err)
	}
	pics := fake{"open/" + png: "image/png", "closed/" + jpg: "image/jpeg"}
	do := func(sub, dir string) (rows []map[string]any, stderr string, err error) {
		var out, errw bytes.Buffer
		if err = run(t.Context(), st, pics, options{table, sub, dir}, &out, &errw); err == nil {
			if err := json.Unmarshal(out.Bytes(), &rows); err != nil {
				t.Fatal(err)
			}
		}
		return rows, errw.String(), err
	}

	dir := filepath.Join(t.TempDir(), "new")
	rows, counts, err := do("7", dir)
	if err != nil || len(rows) != 4 || !strings.Contains(counts, "reports=4 with_picture=3 pictures_saved=2 blocked=true") {
		t.Fatalf("%d rows, %q, %v", len(rows), counts, err)
	}
	want := map[string]any{png: png + ".png", jpg: jpg + ".jpg", never: nil, none: nil}
	for _, r := range rows {
		id := r["id"].(string)
		if r["sub"] != "7" || r["note"] == "" || r["picture_file"] != want[id] {
			t.Errorf("row %v", r)
		}
	}
	files, _ := os.ReadDir(dir)
	if b, err := os.ReadFile(filepath.Join(dir, jpg+".jpg")); err != nil || string(b) != "closed/"+jpg || len(files) != 2 {
		t.Errorf("%d files, %q, %v", len(files), b, err)
	}
	if _, _, err := do("7", dir); err == nil {
		t.Error("an existing folder must be refused")
	}
	if rows, counts, err := do("7", ""); err != nil || len(rows) != 4 || !strings.Contains(counts, "pictures_saved=0") {
		t.Errorf("without -pictures: %q %v", counts, err)
	}
	if rows, counts, err := do("9", ""); err != nil || rows == nil || len(rows) != 0 || !strings.Contains(counts, "reports=0 with_picture=0 pictures_saved=0 blocked=false") {
		t.Errorf("nobody: %v %q %v", rows, counts, err)
	}
	pics["open/"+never] = "down"
	if _, _, err := do("7", filepath.Join(t.TempDir(), "x")); err == nil {
		t.Error("a picture that can't be read must fail the copy, not go missing from it")
	}
}
