package api

import (
	"context"
	"encoding/json"
	"errors"
	"log"
	"net/http"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/521studios/report-service/internal/images"
	"github.com/521studios/report-service/internal/store"
)

const (
	pageSize = 50
	maxReply = 500
	// Past this age, open/'s one-year rule deletes an image sooner than 90
	// days in closed/ would, so it stays where it is.
	lastMoveAge = 275 * 24 * time.Hour
)

// list pages through one status. The script's token lists accepted only.
func (s *server) list(w http.ResponseWriter, r *http.Request, acceptedOnly bool) {
	status := store.Status(r.URL.Query().Get("status"))
	if !status.Valid() {
		invalid(w, "status must be new, accepted, fixed or declined")
		return
	}
	if acceptedOnly && status != store.Accepted {
		writeError(w, http.StatusForbidden, "accepted_only")
		return
	}
	list, err := s.store.List(r.Context(), status, r.URL.Query().Get("before"), pageSize)
	if err != nil {
		internal(w, err)
		return
	}
	answer := map[string]any{"reports": list}
	if len(list) == pageSize {
		answer["next"] = list[len(list)-1].ID // pass as before
	}
	writeJSON(w, http.StatusOK, answer)
}

// load finds a report the caller may see. To the script, one that isn't
// accepted looks the same as one that doesn't exist.
func (s *server) load(w http.ResponseWriter, r *http.Request, acceptedOnly bool) (store.Report, bool) {
	rep, err := s.store.Get(r.Context(), r.PathValue("id"))
	switch {
	case errors.Is(err, store.ErrNotFound), err == nil && acceptedOnly && rep.Status != store.Accepted:
		writeError(w, http.StatusNotFound, "report_not_found")
	case err != nil:
		internal(w, err)
	default:
		return rep, true
	}
	return store.Report{}, false
}

type image struct {
	State string `json:"state"` // ok, waiting (it may still arrive) or none
	URL   string `json:"url,omitempty"`
	// SHA256 is the picture's. A file at the link with another is not it.
	SHA256 string `json:"sha256,omitempty"`
	// DeletedOn is the day the picture goes, also if the report is reopened.
	DeletedOn string `json:"deleted_on,omitempty"`
}

func (s *server) get(w http.ResponseWriter, r *http.Request, acceptedOnly bool) {
	rep, ok := s.load(w, r, acceptedOnly)
	if !ok {
		return
	}
	im, err := s.picture(r.Context(), rep)
	if errors.Is(err, store.ErrNotFound) {
		writeError(w, http.StatusNotFound, "report_not_found")
		return
	}
	if err != nil {
		internal(w, err)
		return
	}
	writeJSON(w, http.StatusOK, struct {
		store.Report
		Image image `json:"image"`
	}{rep, im})
}

// picture shows a report's picture and pins it: the first one seen is the only
// one ever shown. The sender's upload can still finish minutes after an admin
// has accepted the report, and would otherwise swap what they approved. Once
// another file has been in its place the report has no picture for good, or the
// first could come back after an admin accepted it as having none.
// The link can still hold another file for a moment, so whoever opens it checks
// SHA256: the admin page before it shows the picture, and bin/triage.
func (s *server) picture(ctx context.Context, rep store.Report) (image, error) {
	none, waiting := image{State: "none"}, image{State: "waiting"}
	if rep.Image == "" || rep.Picture == store.NoPicture {
		return none, nil
	}
	link, err := s.images.Link(ctx, rep.Image, rep.ID)
	found := link.SHA256
	switch {
	case errors.Is(err, images.ErrNotFound) && rep.Picture == "" && s.now().Before(rep.CreatedAt.Add(images.Settled)):
		return waiting, nil
	case errors.Is(err, images.ErrNotFound):
		found, err = store.NoPicture, nil
	case err != nil:
		return image{}, err
	}
	was := rep.Picture
	switch {
	case was == "":
		// Someone else opening it at this moment may have found another: ask again.
		if was, err = s.store.Pin(ctx, rep.ID, rep.Image, found); err == nil && was != found {
			return waiting, nil
		}
	case was != found:
		found, err = store.NoPicture, s.store.Unpin(ctx, rep.ID, rep.Image, was)
	}
	switch {
	case errors.Is(err, store.ErrMoved): // changed since we read it
		return waiting, nil
	case err != nil:
		return image{}, err
	case found == store.NoPicture:
		return none, nil
	}
	return image{State: "ok", URL: link.URL, SHA256: found, DeletedOn: link.DeletedOn}, nil
}

// move changes a report's status. The caller names the status it saw, so two
// people deciding at once can't silently overwrite each other. The script may
// only close an accepted report.
func (s *server) move(w http.ResponseWriter, r *http.Request, acceptedOnly bool) {
	var in struct {
		From  store.Status `json:"from"`
		To    store.Status `json:"to"`
		Reply string       `json:"reply"`
	}
	if !readJSON(w, r, &in) {
		return
	}
	in.Reply = strings.TrimSpace(in.Reply)
	switch {
	case !in.From.Valid():
		invalid(w, "from must be the report's status now")
		return
	case !in.To.Closed() && (in.To != store.Accepted || acceptedOnly):
		invalid(w, "to isn't a status you can set")
		return
	case in.To.Closed() && in.Reply == "":
		invalid(w, "fixed and declined need a reply for the reporter")
		return
	case !in.To.Closed() && in.Reply != "":
		invalid(w, "accepted takes no reply")
		return
	case utf8.RuneCountInString(in.Reply) > maxReply || strings.ContainsFunc(in.Reply, unicode.IsControl):
		invalid(w, "reply must be one line of at most 500 characters")
		return
	}
	rep, ok := s.load(w, r, acceptedOnly)
	if !ok {
		return
	}
	if rep.Status != in.From {
		conflict(w, rep.Status)
		return
	}
	if in.To == store.Accepted && rep.Image != "" && rep.Picture == "" {
		writeError(w, http.StatusConflict, "picture_unseen")
		return
	}
	// Copy, update the record, then delete the original (images.CopyToClosed).
	folder := rep.Image
	if in.To.Closed() && rep.Image == images.Open && s.now().Sub(rep.CreatedAt) <= lastMoveAge {
		// ponytail: an image that arrives after its report is closed (within the
		// form's 5 minutes) stays in open/, so it lasts up to a year, not 90 days.
		switch err := s.images.CopyToClosed(r.Context(), rep.ID); {
		case err == nil:
			folder = images.Closed
		case !errors.Is(err, images.ErrNotFound):
			internal(w, err)
			return
		}
	}
	var changed *store.ConflictError
	switch err := s.store.Move(r.Context(), rep.ID, in.From, in.To, in.Reply, folder); {
	case errors.As(err, &changed):
		conflict(w, changed.Status)
		return
	case errors.Is(err, store.ErrNotFound):
		writeError(w, http.StatusNotFound, "report_not_found")
		return
	case err != nil:
		internal(w, err)
		return
	}
	if folder != rep.Image {
		if err := s.images.DeleteOpen(r.Context(), rep.ID); err != nil {
			log.Printf("report %s: the spare open/ image wasn't deleted; it expires with its year: %v", rep.ID, err)
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"status": in.To})
}

func conflict(w http.ResponseWriter, now store.Status) {
	writeJSON(w, http.StatusConflict, map[string]any{"error": "status_changed", "status": now})
}

var errTooRecent = errors.New("a report's picture may still arrive")

// deletePerson is for someone who asks. It refuses while their newest report's
// picture can still arrive, because a picture arriving after the delete would
// have no record left to find it by. The log line lets the deletion be done
// again on a table restored from backup (README). It comes before the first
// delete, so a run cut short can't have deleted anything unlogged, and also
// when nothing was found: a backup may still have it.
func (s *server) deletePerson(w http.ResponseWriter, r *http.Request) {
	sub := r.PathValue("sub")
	var retryAt time.Time
	logOnce := sync.OnceFunc(func() {
		line, _ := json.Marshal(map[string]any{"event": "REPORTS_DELETED", "sub": sub, "at": s.now().UTC()}) // can't fail
		events.Print(string(line))
	})
	n, err := s.store.DeletePerson(r.Context(), sub, func(rep store.Summary) error {
		if at := rep.CreatedAt.Add(images.DeleteWait); s.now().Before(at) {
			retryAt = at
			return errTooRecent
		}
		logOnce()
		return s.images.DeleteAll(r.Context(), rep.ID)
	})
	if errors.Is(err, errTooRecent) {
		writeJSON(w, http.StatusConflict, map[string]any{"error": "too_recent", "retry_at": retryAt})
		return
	}
	if err != nil {
		internal(w, err)
		return
	}
	logOnce()
	writeJSON(w, http.StatusOK, map[string]int{"deleted": n})
}

func (s *server) block(w http.ResponseWriter, r *http.Request) {
	if err := s.store.Block(r.Context(), r.PathValue("sub")); err != nil {
		internal(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *server) unblock(w http.ResponseWriter, r *http.Request) {
	if err := s.store.Unblock(r.Context(), r.PathValue("sub")); err != nil {
		internal(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
