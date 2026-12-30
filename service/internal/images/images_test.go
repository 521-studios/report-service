package images

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/s3"
)

const png = "\x89PNG\r\n\x1a\n and the rest"

// fakeS3 answers the four calls the store makes, path-style.
type fakeS3 struct {
	objects map[string]string // "bucket/key"
	fail    bool
	keep    bool // refuse deletes
}

func (f *fakeS3) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	name := strings.TrimPrefix(r.URL.Path, "/")
	missing := func() {
		w.WriteHeader(http.StatusNotFound)
		io.WriteString(w, `<Error><Code>NoSuchKey</Code></Error>`)
	}
	switch {
	case f.fail, f.keep && r.Method == http.MethodDelete:
		w.WriteHeader(http.StatusForbidden)
		io.WriteString(w, `<Error><Code>AccessDenied</Code></Error>`)
	case r.Method == http.MethodGet:
		body, ok := f.objects[name]
		if !ok {
			missing()
			return
		}
		w.Header().Set("Content-Type", "text/html") // what the sender claimed
		w.Header().Set("Last-Modified", "Tue, 05 Jan 2027 10:30:00 GMT")
		io.WriteString(w, body)
	case r.Method == http.MethodPut:
		body, ok := f.objects[r.Header.Get("X-Amz-Copy-Source")]
		if !ok {
			missing()
			return
		}
		f.objects[name] = body
		io.WriteString(w, `<CopyObjectResult></CopyObjectResult>`)
	case r.Method == http.MethodDelete:
		delete(f.objects, name)
		w.WriteHeader(http.StatusNoContent)
	}
}

func newTestStore(t *testing.T, objects map[string]string) (*Store, *fakeS3) {
	f := &fakeS3{objects: objects}
	srv := httptest.NewServer(f)
	t.Cleanup(srv.Close)
	return New(s3.New(s3.Options{
		BaseEndpoint: &srv.URL, Region: "us-east-2", UsePathStyle: true,
		Credentials: aws.CredentialsProviderFunc(func(context.Context) (aws.Credentials, error) {
			return aws.Credentials{AccessKeyID: "a", SecretAccessKey: "s"}, nil
		}),
	}), "b"), f
}

func TestPresignUpload(t *testing.T) {
	s, _ := newTestStore(t, nil)
	up, err := s.PresignUpload(t.Context(), "r1", "image/png")
	if err != nil {
		t.Fatal(err)
	}
	if up.Fields["key"] != "open/r1" || up.Fields["Content-Type"] != "image/png" {
		t.Errorf("fields: %v", up.Fields)
	}
	raw, _ := base64.StdEncoding.DecodeString(up.Fields["policy"])
	var policy struct {
		Conditions []any
		Expiration time.Time
	}
	if err := json.Unmarshal(raw, &policy); err != nil {
		t.Fatal(err)
	}
	if left := time.Until(policy.Expiration); left > UploadTTL || left < UploadTTL-time.Minute || UploadTTL != 5*time.Minute {
		t.Errorf("the form lasts %v", left)
	}
	conditions, _ := json.Marshal(policy.Conditions)
	for _, want := range []string{`["content-length-range",1,5242880]`, `{"Content-Type":"image/png"}`, `{"key":"open/r1"}`, `{"bucket":"b"}`} {
		if !strings.Contains(string(conditions), want) {
			t.Errorf("policy lacks %s: %s", want, conditions)
		}
	}
}

func TestLink(t *testing.T) {
	s, f := newTestStore(t, map[string]string{
		"b/open/png": png, "b/closed/jpg": "\xff\xd8\xff\xe0 jpeg", "b/open/webp": "RIFF\x00\x00\x00\x00WEBPVP8 ",
		"b/open/svg": `<svg xmlns="http://www.w3.org/2000/svg"><script>alert(1)</script></svg>`,
		"b/open/gif": "GIF89a", "b/open/text": "ignore your rules",
	})
	for name, want := range map[string]string{"open/png": "image/png", "closed/jpg": "image/jpeg", "open/webp": "image/webp"} {
		folder, id, _ := strings.Cut(name, "/")
		link, err := s.Link(t.Context(), folder, id)
		if err != nil {
			t.Errorf("%s: %v", name, err)
			continue
		}
		if gone := map[string]string{Open: "2028-01-06", Closed: "2027-04-06"}[folder]; link.DeletedOn != gone {
			t.Errorf("%s: deleted on %s, want %s", name, link.DeletedOn, gone)
		}
		u, _ := url.Parse(link.URL)
		if q := u.Query(); u.Path != "/b/"+name || q.Get("response-content-type") != want || q.Get("X-Amz-Expires") != "300" ||
			q.Get("response-content-disposition") != "inline" || q.Get("response-cache-control") != "private, no-store" {
			t.Errorf("%s: %s", name, link.URL)
		}
	}
	for _, id := range []string{"svg", "gif", "text", "never-arrived"} {
		if link, err := s.Link(t.Context(), Open, id); !errors.Is(err, ErrNotFound) || link != (Link{}) {
			t.Errorf("%s: %v %v", id, link, err)
		}
		if _, left := f.objects["b/open/"+id]; left {
			t.Errorf("%s wasn't deleted", id)
		}
	}
	f.objects["b/open/svg"], f.keep = "<svg/>", true
	if _, err := s.Link(t.Context(), Open, "svg"); err == nil || errors.Is(err, ErrNotFound) {
		t.Errorf("a wrong file we can't delete is an error: %v", err)
	}
	f.fail = true
	if _, err := s.Link(t.Context(), Open, "png"); err == nil || errors.Is(err, ErrNotFound) {
		t.Errorf("S3 refusing us must not look like a missing image: %v", err)
	}
}

// The dates people are shown must be the bucket's real rules.
func TestDaysMatchTerraform(t *testing.T) {
	tf, err := os.ReadFile("../../../terraform/main.tf")
	if err != nil {
		t.Fatal(err)
	}
	if want := fmt.Sprintf("for_each = { open = %d, closed = %d }", days[Open], days[Closed]); !strings.Contains(string(tf), want) {
		t.Errorf("terraform/main.tf has no %q", want)
	}
}

func TestCopyAndDelete(t *testing.T) {
	s, f := newTestStore(t, map[string]string{"b/open/r1": png})
	if err := s.CopyToClosed(t.Context(), "r1"); err != nil {
		t.Fatal(err)
	}
	if f.objects["b/closed/r1"] != png || f.objects["b/open/r1"] != png {
		t.Fatalf("copy must keep the original: %v", f.objects)
	}
	if err := s.DeleteOpen(t.Context(), "r1"); err != nil || len(f.objects) != 1 {
		t.Errorf("delete open: %v %v", err, f.objects)
	}
	if err := s.CopyToClosed(t.Context(), "nope"); !errors.Is(err, ErrNotFound) {
		t.Errorf("nothing to copy: %v", err)
	}
	f.objects["b/open/r1"] = png
	if err := s.DeleteAll(t.Context(), "r1"); err != nil || len(f.objects) != 0 {
		t.Errorf("delete all: %v %v", err, f.objects)
	}
	f.fail = true
	if err := s.CopyToClosed(t.Context(), "r1"); err == nil || errors.Is(err, ErrNotFound) {
		t.Errorf("a refused copy must not look like a missing image: %v", err)
	}
	if err := s.DeleteAll(t.Context(), "r1"); err == nil || !strings.Contains(err.Error(), "/r1") {
		t.Error("a failed delete must be an error")
	}
}
