// Package api is the report service's HTTP surface under /api/report
// (521-architect report-a-problem.md). People send reports and read the
// answers to their own; admins read and answer all of them; the PM's script
// reads and closes accepted ones. A report's text, labels and picture are data
// from strangers: nothing here interprets them.
package api

import (
	"context"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"log"
	"net/http"
	"strings"
	"time"

	"github.com/521studios/report-service/internal/auth"
	"github.com/521studios/report-service/internal/images"
	"github.com/521studios/report-service/internal/store"
)

// OriginVerifyHeader carries the shared secret CloudFront adds to every
// origin request. The Function URL is auth NONE, so a request without it
// didn't come through CloudFront and gets a 403.
const OriginVerifyHeader = "X-Origin-Verify"

// maxBody fits the longest note and 100 labels, with every character escaped.
const maxBody = 320 << 10

const (
	scopeSubmit = "rpt:submit" // Let's Roll's server, on behalf of its users
	scopeTriage = "rpt:triage" // the PM's script: accepted reports only
)

// Store is what the handlers need from store.Store.
type Store interface {
	Create(ctx context.Context, r store.Report) error
	Get(ctx context.Context, id string) (store.Report, error)
	List(ctx context.Context, status store.Status, before string, limit int32) ([]store.Summary, error)
	Mine(ctx context.Context, sub string, limit int32) ([]store.Summary, error)
	CountNew(ctx context.Context) (int, error)
	HasUnread(ctx context.Context, sub string) (bool, error)
	Move(ctx context.Context, id string, from, to store.Status, reply, image string) error
	Pin(ctx context.Context, id, folder, picture string) (string, error)
	Unpin(ctx context.Context, id, folder, picture string) error
	Seen(ctx context.Context, sub, id string) error
	DeletePerson(ctx context.Context, sub string, before func(store.Summary) error) (int, error)
	Block(ctx context.Context, sub string) error
	Unblock(ctx context.Context, sub string) error
}

// Images is what the handlers need from images.Store.
type Images interface {
	PresignUpload(ctx context.Context, id, contentType string) (images.Upload, error)
	Link(ctx context.Context, folder, id string) (images.Link, error)
	CopyToClosed(ctx context.Context, id string) error
	DeleteOpen(ctx context.Context, id string) error
	DeleteAll(ctx context.Context, id string) error
}

// Identifier is what the handlers need from auth.Identifier.
type Identifier interface {
	User(r *http.Request) (auth.User, error)
	Service(r *http.Request, scope string) error
}

type server struct {
	id     Identifier
	store  Store
	images Images
	now    func() time.Time
}

// New returns the deployed handler behind the origin gate. originVerify
// holds every accepted value: the secret's AWSCURRENT and, during a
// rotation, its AWSPREVIOUS. Empty values are ignored; at least one must be
// set.
func New(originVerify []string, id Identifier, st Store, im Images) (http.Handler, error) {
	var accepted [][]byte
	for _, v := range originVerify {
		if v = strings.TrimSpace(v); v != "" {
			accepted = append(accepted, []byte(v))
		}
	}
	if len(accepted) == 0 {
		return nil, errors.New("origin-verify secret is empty")
	}
	return noStore(requireOrigin(accepted, (&server{id: id, store: st, images: im, now: time.Now}).routes())), nil
}

func (s *server) routes() http.Handler {
	mux := http.NewServeMux()
	// The reporter: a signed-in person, or Let's Roll for one of its users.
	mux.HandleFunc("POST /api/report/reports", s.reporter(s.create))
	mux.HandleFunc("GET /api/report/summary", s.reporter(s.summary))
	mux.HandleFunc("GET /api/report/mine", s.reporter(s.mine))
	mux.HandleFunc("POST /api/report/mine/seen", s.reporter(s.seen))
	// Admins, and the PM's script for accepted reports.
	mux.HandleFunc("GET /api/report/reports", s.reader(s.list))
	mux.HandleFunc("GET /api/report/reports/{id}", s.reader(s.get))
	mux.HandleFunc("POST /api/report/reports/{id}/status", s.reader(s.move))
	// Admins only.
	mux.HandleFunc("DELETE /api/report/people/{sub}/reports", s.admin(s.deletePerson))
	mux.HandleFunc("PUT /api/report/blocks/{sub}", s.admin(s.block))
	mux.HandleFunc("DELETE /api/report/blocks/{sub}", s.admin(s.unblock))
	mux.HandleFunc("GET /api/report/healthz", func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
	})
	return mux
}

// noStore marks every answer uncacheable, the 403s and 404s included.
func noStore(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		next.ServeHTTP(w, r)
	})
}

// requireOrigin runs before routing, with a constant-time compare against
// every accepted value so timing doesn't tell which one matched.
func requireOrigin(accepted [][]byte, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got, ok := []byte(r.Header.Get(OriginVerifyHeader)), 0
		for _, want := range accepted {
			ok |= subtle.ConstantTimeCompare(got, want)
		}
		if ok != 1 {
			// A wrong value, not a missing one, means CloudFront and the secret
			// disagree (a rotation gone wrong). Never log the value.
			if len(got) > 0 {
				log.Printf("origin gate: X-Origin-Verify did not match (%q)", r.URL.Path)
			}
			http.Error(w, "forbidden", http.StatusForbidden)
			return
		}
		next.ServeHTTP(w, r)
	})
}

// ─── who is calling ──────────────────────────────────────────────────────────

// reporter resolves the person a request is for: the signed-in user, or, with
// Let's Roll's service token, on_behalf_of.
func (s *server) reporter(next func(http.ResponseWriter, *http.Request, auth.User)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if !auth.HasService(r) {
			if u, err := s.id.User(r); err != nil {
				refuse(w, err)
			} else {
				next(w, r, u)
			}
			return
		}
		if err := s.id.Service(r, scopeSubmit); err != nil {
			refuse(w, err)
			return
		}
		v := r.URL.Query()["on_behalf_of"]
		if len(v) != 1 || strings.TrimSpace(v[0]) == "" {
			writeError(w, http.StatusBadRequest, "on_behalf_of_required")
			return
		}
		next(w, r, auth.User{Sub: v[0]})
	}
}

// reader lets in an admin, who may read everything, or the PM's script, which
// may only see accepted reports.
func (s *server) reader(next func(w http.ResponseWriter, r *http.Request, acceptedOnly bool)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if !auth.HasService(r) {
			s.admin(func(w http.ResponseWriter, r *http.Request) { next(w, r, false) })(w, r)
			return
		}
		if err := s.id.Service(r, scopeTriage); err != nil {
			refuse(w, err)
			return
		}
		next(w, r, true)
	}
}

func (s *server) admin(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		u, err := s.id.User(r)
		if err != nil {
			refuse(w, err)
			return
		}
		if !u.Admin {
			writeError(w, http.StatusForbidden, "admin_only")
			return
		}
		next(w, r)
	}
}

// refuse writes a 401 for a bad token, a 403 for a missing scope, and a 500
// if the issuer's keys couldn't be fetched. Never 502/503/504: lets-roll's
// CloudFront swaps those for its HTML maintenance page.
func refuse(w http.ResponseWriter, err error) {
	log.Printf("auth: %q", err.Error()) // it can quote the caller's token
	var se *auth.ScopeError
	switch {
	case errors.Is(err, auth.ErrUnavailable):
		writeError(w, http.StatusInternalServerError, "auth_unavailable")
	case errors.As(err, &se):
		w.Header().Set("WWW-Authenticate", `Bearer error="insufficient_scope", scope="`+se.Scope+`"`)
		writeJSON(w, http.StatusForbidden, map[string]string{"error": "insufficient_scope", "scope": se.Scope})
	default:
		w.Header().Set("WWW-Authenticate", `Bearer error="invalid_token"`)
		writeError(w, http.StatusUnauthorized, "invalid_token")
	}
}

// ─── answers ─────────────────────────────────────────────────────────────────

func readJSON(w http.ResponseWriter, r *http.Request, into any) bool {
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxBody))
	dec.DisallowUnknownFields()
	err := dec.Decode(into)
	var tooBig *http.MaxBytesError
	switch {
	case errors.As(err, &tooBig):
		writeError(w, http.StatusRequestEntityTooLarge, "too_large")
	case err != nil:
		invalid(w, "the body isn't the JSON this route takes")
	default:
		return true
	}
	return false
}

func writeJSON(w http.ResponseWriter, status int, body any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	if err := json.NewEncoder(w).Encode(body); err != nil {
		log.Printf("write: %v", err)
	}
}

func writeError(w http.ResponseWriter, status int, code string) {
	writeJSON(w, status, map[string]string{"error": code})
}

func invalid(w http.ResponseWriter, why string) {
	writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid_request", "error_description": why})
}

func internal(w http.ResponseWriter, err error) {
	log.Printf("error: %q", err.Error())
	writeError(w, http.StatusInternalServerError, "internal")
}
