package api

import (
	"errors"
	"log"
	"math"
	"net/http"
	"net/url"
	"os"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/521studios/report-service/internal/auth"
	"github.com/521studios/report-service/internal/images"
	"github.com/521studios/report-service/internal/store"
)

const (
	maxNote   = 5000
	maxMarks  = 100
	maxLabel  = 200
	maxDetail = 300 // version, page, screen, browser and the ids
	mineLimit = 50
	// The alarms' metric filters want each whole line as JSON ($.event), so
	// caller text quoted inside another log line can't raise one.
	dayLimitEvent = `{"event":"REPORT_DAILY_LIMIT"}`
	arrivedEvent  = `{"event":"REPORT_ARRIVED"}` // nothing about the report or its sender
)

var events = log.New(os.Stdout, "", 0)

var apps = []string{"lets-roll", "encounter-builder", "party-treasure", "monster-lab"}

type newReport struct {
	App         string       `json:"app"`
	Kind        string       `json:"kind"`
	Note        string       `json:"note"`
	Marks       []store.Mark `json:"marks"`
	ImageType   string       `json:"image_type"` // "" when there is no picture
	Version     string       `json:"version"`
	Page        string       `json:"page"`
	Screen      string       `json:"screen"`
	Browser     string       `json:"browser"`
	GameID      string       `json:"game_id"`
	EncounterID string       `json:"encounter_id"`
}

// problem says what is wrong with a report, or "".
func (n newReport) problem() string {
	switch {
	case !slices.Contains(apps, n.App):
		return "app must be one of " + strings.Join(apps, ", ")
	case n.Kind != "bug" && n.Kind != "feature":
		return "kind must be bug or feature"
	case strings.TrimSpace(n.Note) == "":
		return "note is required"
	case utf8.RuneCountInString(n.Note) > maxNote:
		return "note is over 5000 characters"
	case n.ImageType != "" && !slices.Contains(images.Types, n.ImageType):
		return "image_type must be " + strings.Join(images.Types, ", ")
	case len(n.Marks) > maxMarks:
		return "more than 100 marks"
	case !slices.ContainsFunc(n.Marks, func(m store.Mark) bool { return !drawable(m) }):
		return ""
	}
	return "a mark isn't a box, an arrow or a text label"
}

// drawable says whether a mark has exactly its type's fields.
func drawable(m store.Mark) bool {
	box, arrow := []*float64{m.X, m.Y, m.W, m.H}, []*float64{m.X1, m.Y1, m.X2, m.Y2}
	switch m.Type {
	case "box":
		return all(box) && none(arrow) && m.Text == nil
	case "arrow":
		return all(arrow) && none(box) && m.Text == nil
	case "text":
		return all(box[:2]) && none(box[2:]) && none(arrow) && m.Text != nil &&
			strings.TrimSpace(*m.Text) != "" && utf8.RuneCountInString(*m.Text) <= maxLabel
	}
	return false
}

// all wants every number set and within what DynamoDB can store: it refuses
// anything nearer zero than 1e-130.
func all(ns []*float64) bool {
	return !slices.ContainsFunc(ns, func(n *float64) bool { return n == nil || math.Abs(*n) > 1e6 || *n != 0 && math.Abs(*n) < 1e-100 })
}

func none(ns []*float64) bool {
	return !slices.ContainsFunc(ns, func(n *float64) bool { return n != nil })
}

func (s *server) create(w http.ResponseWriter, r *http.Request, u auth.User) {
	var n newReport
	if !readJSON(w, r, &n) {
		return
	}
	if why := n.problem(); why != "" {
		invalid(w, why)
		return
	}
	if n.Marks == nil {
		n.Marks = []store.Mark{}
	}
	now := s.now().UTC()
	rep := store.Report{
		Summary: store.Summary{
			ID: store.NewID(now), Sub: u.Sub, App: n.App, Kind: n.Kind,
			Title: store.Title(n.Note), Status: store.New, CreatedAt: now,
		},
		Note: strings.TrimSpace(n.Note), Marks: n.Marks,
		Version: detail(n.Version), Page: detail(pathOnly(n.Page)), Screen: detail(n.Screen), Browser: detail(n.Browser),
		GameID: detail(n.GameID), EncounterID: detail(n.EncounterID),
	}
	// The form first: it's made here without a call, so a report is never
	// stored and counted, then answered with an error.
	answer := map[string]any{"id": rep.ID, "upload": nil}
	if n.ImageType != "" {
		up, err := s.images.PresignUpload(r.Context(), rep.ID, n.ImageType)
		if err != nil {
			internal(w, err)
			return
		}
		rep.Image, answer["upload"] = images.Open, up
	}
	switch err := s.store.Create(r.Context(), rep); {
	case errors.Is(err, store.ErrBlocked):
		writeError(w, http.StatusForbidden, "blocked")
	case errors.Is(err, store.ErrPersonLimit):
		writeError(w, http.StatusTooManyRequests, "daily_limit")
	case errors.Is(err, store.ErrDayLimit):
		events.Print(dayLimitEvent)
		writeError(w, http.StatusTooManyRequests, "service_daily_limit")
	case err != nil:
		internal(w, err)
	default:
		events.Print(arrivedEvent)
		writeJSON(w, http.StatusCreated, answer)
	}
}

// pathOnly keeps a page's path, still escaped: a query string can hold tokens,
// and unescaping %3F would make one.
func pathOnly(page string) string {
	u, err := url.Parse(page)
	if err != nil {
		return ""
	}
	return u.EscapedPath()
}

func detail(s string) string {
	s = strings.TrimSpace(s)
	if r := []rune(s); len(r) > maxDetail {
		return string(r[:maxDetail])
	}
	return s
}

// summary is what the button shows: a dot for an unread answer and, for an
// admin, the number of new reports. Let's Roll's server never gets the number:
// its token says nothing about who is an admin.
func (s *server) summary(w http.ResponseWriter, r *http.Request, u auth.User) {
	unread, err := s.store.HasUnread(r.Context(), u.Sub)
	if err != nil {
		internal(w, err)
		return
	}
	answer := map[string]any{"unread": unread}
	if u.Admin {
		n, err := s.store.CountNew(r.Context())
		if err != nil {
			internal(w, err)
			return
		}
		answer["new"] = n
	}
	writeJSON(w, http.StatusOK, answer)
}

func (s *server) mine(w http.ResponseWriter, r *http.Request, u auth.User) {
	list, err := s.store.Mine(r.Context(), u.Sub, mineLimit)
	if err != nil {
		internal(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"reports": list})
}

func (s *server) seen(w http.ResponseWriter, r *http.Request, u auth.User) {
	var in struct {
		IDs []string `json:"ids"`
	}
	if !readJSON(w, r, &in) {
		return
	}
	if len(in.IDs) > mineLimit {
		invalid(w, "more than 50 ids")
		return
	}
	for _, id := range in.IDs {
		if err := s.store.Seen(r.Context(), u.Sub, id); err != nil {
			internal(w, err)
			return
		}
	}
	w.WriteHeader(http.StatusNoContent)
}
