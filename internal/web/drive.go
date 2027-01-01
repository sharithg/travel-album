package web

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"

	"travel-album/internal/album"
	"travel-album/internal/drive"
	"travel-album/internal/intake"
)

const flowCookie = "drive_flow"

func (s *server) driveRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /drive", s.driveAccount)
	mux.HandleFunc("GET /drive/connect", s.driveConnect)
	mux.HandleFunc("POST /drive/disconnect", s.driveDisconnect)
	mux.HandleFunc("GET /drive/folders", s.driveFolders)
	mux.HandleFunc("GET /trips/{trip}/drive", s.driveTrip)
	mux.HandleFunc("GET /trips/{trip}/drive/status", s.driveStatus)
	mux.HandleFunc("POST /trips/{trip}/drive/link", s.driveLink)
	mux.HandleFunc("POST /trips/{trip}/drive/sync", s.driveSync)
	mux.HandleFunc("POST /trips/{trip}/drive/unlink", s.driveUnlink)
	if s.drive.Available() {
		mux.HandleFunc("GET "+s.drive.Config().RedirectURL.EscapedPath(), s.driveCallback)
	}
}

// driveMessages are shown after a redirect; the address only names one.
var driveMessages = map[string]struct {
	Text    string
	Problem bool
}{
	"connected":    {"Google Drive is connected.", false},
	"denied":       {"Access was not given, so nothing was connected.", true},
	"state":        {"That sign-in did not start in this browser, or took too long. Try connecting again.", true},
	"noscope":      {"The permission to see your Drive files was not ticked. Connect again and allow it.", true},
	"notoken":      {"Google gave no lasting access. Connect again.", true},
	"failed":       {"Google did not accept the sign-in. Check the client ID, secret and redirect URL, then try again.", true},
	"disconnected": {"Google Drive is disconnected. Your photos are still here.", false},
	"unrevoked":    {"The connection was deleted here, but Google could not be told. Remove the app at myaccount.google.com/permissions.", true},
	"queued":       {"Sync started.", false},
	"linked":       {"Folder linked. Photos are copied and put on the timeline.", false},
	"unlinked":     {"Folder unlinked. The photos already synced are still here.", false},
	"badlink":      {"That is not a Google Drive folder link.", true},
	"notfolder":    {"That folder is not there, or this account cannot open it.", true},
}

// DriveState is the connection as every Drive page shows it.
type DriveState struct {
	Unavailable string // why Drive is not set up
	Connected   bool
	NeedsAgain  bool // access ended
	Email       string
	Since       string
	APIOff      string // link to switch the Drive API on
	ConnectURL  string
	Notice      string
	Problem     bool // the notice is bad news
}

// Ready reports whether folders can be read.
func (d DriveState) Ready() bool { return d.Unavailable == "" && d.Connected && !d.NeedsAgain }

func connectURL(back string) string { return "/drive/connect?" + url.Values{"return": {back}}.Encode() }

func foldersURL(trip string) string { return "/drive/folders?" + url.Values{"trip": {trip}}.Encode() }

func (s *server) driveState(r *http.Request, back string) (DriveState, error) {
	d := DriveState{Unavailable: s.drive.Config().Unavailable, ConnectURL: connectURL(back)}
	if m, ok := driveMessages[r.URL.Query().Get("msg")]; ok {
		d.Notice, d.Problem = m.Text, m.Problem
	}
	a, err := s.store.DriveAccount(r.Context())
	if errors.Is(err, album.ErrNotFound) {
		return d, nil
	} else if err != nil {
		return d, err
	}
	d.Connected, d.Email, d.Since = true, a.Email, a.ConnectedAt.Format("2 January 2006")
	d.NeedsAgain = a.Problem == album.ProblemReconnect
	if a.Problem == album.ProblemAPIDisabled {
		d.APIOff = a.ProblemURL
	}
	return d, nil
}

func ago(t time.Time) string {
	switch d := time.Since(t); {
	case d < time.Minute:
		return "just now"
	case d < time.Hour:
		return plural(int(d.Minutes()), "minute") + " ago"
	case d < 24*time.Hour:
		return plural(int(d.Hours()), "hour") + " ago"
	}
	return t.Format("2 January at 15:04")
}

// SyncStatus is a linked trip's progress; the JSON feeds the live page.
type SyncStatus struct {
	Status  string `json:"status"` // queued, running, done, error, or waiting
	Label   string `json:"label"`
	Running bool   `json:"running"`
	Found   int    `json:"found"`
	Added   int    `json:"added"`
	Present int    `json:"present"`
	Skipped string `json:"skipped"`
	Failed  int    `json:"failed"`
	Done    int    `json:"done"` // photos dealt with, out of Found
	Last    string `json:"last"`
}

// skippedText reads like "2 videos, 1 other file".
func skippedText(skips map[string]int) string {
	var out []string
	reasons := make([]string, 0, len(skips))
	for reason := range skips {
		reasons = append(reasons, reason)
	}
	slices.Sort(reasons)
	for _, reason := range reasons {
		switch n := skips[reason]; {
		case n == 0, reason == album.SkipImproved: // replaced, not left out
		case reason == album.SkipDuplicate:
			out = append(out, plural(n, "duplicate"))
		case reason == intake.SkipVideo:
			out = append(out, plural(n, "video"))
		case reason == intake.SkipNotPhoto:
			out = append(out, plural(n, "other file"))
		default:
			out = append(out, fmt.Sprintf("%d %s", n, reason))
		}
	}
	if len(out) == 0 {
		return "0"
	}
	return strings.Join(out, ", ")
}

func syncStatus(l album.DriveLink, d DriveState) SyncStatus {
	v := SyncStatus{
		Status: l.Status, Found: l.Found, Added: l.Added, Present: l.Present, Failed: l.Failed,
		Skipped: skippedText(l.Skips), Last: "Not yet",
		Running: l.Status == "queued" || l.Status == "running",
	}
	v.Done = l.Present + l.Added + l.Failed
	for reason, n := range l.Skips {
		if reason != intake.SkipVideo && reason != intake.SkipNotPhoto {
			v.Done += n
		}
	}
	v.Done = min(v.Done, l.Found)
	if v.Running && !l.Listed {
		v.Done = 0
	}
	if l.LastSuccess != nil {
		v.Last = ago(*l.LastSuccess)
	}
	switch {
	case !d.Ready():
		v.Status, v.Label, v.Running = "waiting", "Waiting for Google Drive to be connected", false
	case l.Status == "queued":
		v.Label = "Waiting to start"
	case l.Status == "running" && !l.Listed:
		v.Label = "Looking through the folder"
	case l.Status == "running":
		v.Label = fmt.Sprintf("Copying photos, %d of %d", v.Done, l.Found)
	case l.Status == "error":
		v.Label = "The last sync did not finish"
	case l.Failed > 0:
		v.Label = "Synced, with some files left over"
	default:
		v.Label = "Up to date"
	}
	return v
}

// ---- account ----

// DriveTripRow is a linked trip on the account page.
type DriveTripRow struct{ Name, Folder, URL, Label string }

// DriveAccountView is GET /drive.
type DriveAccountView struct {
	Page
	Drive DriveState
	Trips []DriveTripRow
}

func (s *server) drivePage(template, title string) Page {
	p := s.page(template, title)
	p.Name, p.Script = "drive", s.script["drive"] // one stylesheet and script
	return p
}

func (s *server) driveAccount(w http.ResponseWriter, r *http.Request) {
	d, err := s.driveState(r, "/drive")
	if err != nil {
		s.fail(w, err)
		return
	}
	v := DriveAccountView{Page: s.drivePage("driveaccount", "Google Drive"), Drive: d}
	all, err := s.store.DriveLinks(r.Context())
	if err != nil {
		s.fail(w, err)
		return
	}
	for _, l := range all {
		v.Trips = append(v.Trips, DriveTripRow{l.TripName, l.FolderName, tripURL(l.TripID) + "/drive", syncStatus(l, d).Label})
	}
	s.render(w, http.StatusOK, "driveaccount", v)
}

// localReturn keeps redirects after sign-in inside the app.
func localReturn(to string) string {
	u, err := url.Parse(to)
	if err != nil || u.IsAbs() || u.Host != "" || strings.Contains(to, `\`) ||
		u.Path != "/drive" && !strings.HasPrefix(u.Path, "/drive/") && !strings.HasPrefix(u.Path, "/trips/") {
		return "/drive"
	}
	return u.String()
}

func withMessage(to, msg string) string {
	u, err := url.Parse(to)
	if err != nil {
		return "/drive"
	}
	q := u.Query()
	q.Set("msg", msg)
	u.RawQuery = q.Encode()
	return u.String()
}

// driveConnect sends the browser to Google. The sign-in cookie must be set on
// the host Google sends the browser back to, so it moves there first: 127.0.0.1
// and localhost do not share cookies.
func (s *server) driveConnect(w http.ResponseWriter, r *http.Request) {
	if !s.drive.Available() {
		redirect(w, r, "/drive")
		return
	}
	to := s.drive.Config().RedirectURL
	back := localReturn(r.URL.Query().Get("return"))
	if !strings.EqualFold(r.Host, to.Host) {
		if r.URL.Query().Has("moved") {
			http.Error(w, "Open the album at "+to.Scheme+"://"+to.Host+" to connect Google Drive.", http.StatusBadRequest)
			return
		}
		redirect(w, r, to.Scheme+"://"+to.Host+"/drive/connect?"+url.Values{"return": {back}, "moved": {"1"}}.Encode())
		return
	}
	address, cookie, err := s.drive.Begin(back)
	if err != nil {
		s.fail(w, err)
		return
	}
	http.SetCookie(w, &http.Cookie{
		Name: flowCookie, Value: cookie, Path: to.EscapedPath(), MaxAge: int(drive.FlowLife.Seconds()),
		HttpOnly: true, SameSite: http.SameSiteLaxMode, Secure: to.Scheme == "https",
	})
	w.Header().Set("Cache-Control", "no-store")
	redirect(w, r, address)
}

func (s *server) driveCallback(w http.ResponseWriter, r *http.Request) {
	var value string
	if c, err := r.Cookie(flowCookie); err == nil {
		value = c.Value
	}
	to := s.drive.Config().RedirectURL
	http.SetCookie(w, &http.Cookie{Name: flowCookie, Path: to.EscapedPath(), MaxAge: -1, HttpOnly: true, SameSite: http.SameSiteLaxMode})
	w.Header().Set("Cache-Control", "no-store")
	// Finish even if the browser gives up: the code can be used only once.
	ctx, cancel := context.WithTimeout(context.WithoutCancel(r.Context()), time.Minute)
	defer cancel()
	back, err := s.drive.Finish(ctx, value, r.URL.Query())
	msg := "connected"
	switch {
	case errors.Is(err, drive.ErrState):
		msg = "state"
	case errors.Is(err, drive.ErrDenied):
		msg = "denied"
	case errors.Is(err, drive.ErrNoScope):
		msg = "noscope"
	case errors.Is(err, drive.ErrNoToken):
		msg = "notoken"
	case errors.Is(err, drive.ErrExchange):
		msg = "failed"
	case err != nil:
		s.fail(w, err)
		return
	}
	redirect(w, r, withMessage(localReturn(back), msg))
}

func (s *server) driveDisconnect(w http.ResponseWriter, r *http.Request) {
	revoked, err := s.drive.Disconnect(r.Context())
	if err != nil {
		s.fail(w, err)
		return
	}
	msg := "disconnected"
	if !revoked {
		msg = "unrevoked"
	}
	redirect(w, r, "/drive?msg="+msg)
}

// ---- a trip's folder ----

// DriveTripView is GET /trips/{trip}/drive.
type DriveTripView struct {
	Page
	Trip                                   TripLinks
	Head                                   AlbumHead
	Drive                                  DriveState
	Linked                                 bool
	Folder                                 string
	Review                                 Review
	FolderLink                             string // the folder in Drive
	Sync                                   SyncStatus
	Error                                  string
	Failures                               []album.DriveFailure
	MoreFailed                             int
	FoldersURL, SyncURL, UnlinkURL, Status string
}

const shownFailures = 8

// tripName is the trip's ID, name and accent, without its moments and photos.
func (s *server) tripName(r *http.Request, id string) (album.Trip, error) {
	d, err := s.store.AlbumIndex(r.Context(), id, album.Where{})
	return album.Trip{ID: id, Name: d.Name, Accent: d.Accent}, err
}

// driveTrip reads the header only, not the trip's moments and photos.
func (s *server) driveTrip(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("trip")
	index, err := s.store.AlbumIndex(r.Context(), id, positionOf(r))
	if err != nil {
		s.fail(w, err)
		return
	}
	t := album.Trip{ID: id, Name: index.Name, Accent: index.Accent}
	self := tripURL(t.ID) + "/drive"
	d, err := s.driveState(r, self)
	if err != nil {
		s.fail(w, err)
		return
	}
	v := DriveTripView{
		Page: s.drivePage("drive", t.Name+": Google Drive"), Trip: links(t), Drive: d,
		FoldersURL: foldersURL(t.ID), SyncURL: self + "/sync", UnlinkURL: self + "/unlink", Status: self + "/status",
	}
	v.Album = true
	v.Head = albumHead(t.ID, index, "Drive")
	l, err := s.store.DriveLink(r.Context(), t.ID)
	if errors.Is(err, album.ErrNotFound) {
		s.render(w, http.StatusOK, "drive", v)
		return
	} else if err != nil {
		s.fail(w, err)
		return
	}
	v.Linked, v.Folder, v.Sync = true, l.FolderName, syncStatus(l, d)
	if v.Review, err = s.review(r.Context(), t.ID); err != nil {
		s.fail(w, err)
		return
	}
	v.FolderLink = "https://drive.google.com/drive/folders/" + url.PathEscape(l.FolderID)
	// A problem with the connection has its own notice.
	if l.Status == "error" && d.APIOff == "" && !d.NeedsAgain {
		v.Error = l.Error
	}
	if l.Failed > 0 && l.RunStarted != nil {
		v.Failures, err = s.store.DriveFailures(r.Context(), t.ID, *l.RunStarted, shownFailures)
		if err != nil {
			s.fail(w, err)
			return
		}
		v.MoreFailed = max(0, l.Failed-len(v.Failures))
	}
	s.render(w, http.StatusOK, "drive", v)
}

func (s *server) driveStatus(w http.ResponseWriter, r *http.Request) {
	l, err := s.store.DriveLink(r.Context(), r.PathValue("trip"))
	if err != nil {
		s.fail(w, err)
		return
	}
	d, err := s.driveState(r, "")
	if err != nil {
		s.fail(w, err)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	json.NewEncoder(w).Encode(syncStatus(l, d))
}

func (s *server) driveSync(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("trip")
	if _, err := s.tripName(r, id); err != nil {
		s.fail(w, err)
		return
	}
	if err := s.drive.SyncNow(r.Context(), id); err != nil {
		s.fail(w, err)
		return
	}
	redirect(w, r, tripURL(id)+"/drive?msg=queued")
}

func (s *server) driveUnlink(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("trip")
	if _, err := s.tripName(r, id); err != nil {
		s.fail(w, err)
		return
	}
	if err := s.store.UnlinkDrive(r.Context(), id); err != nil {
		s.fail(w, err)
		return
	}
	redirect(w, r, tripURL(id)+"/drive?msg=unlinked")
}

// driveLink links the trip to a folder chosen in the browser ("folder", "rk") or
// pasted as a link ("link").
func (s *server) driveLink(w http.ResponseWriter, r *http.Request) {
	t, err := s.tripName(r, r.PathValue("trip"))
	if err != nil {
		s.fail(w, err)
		return
	}
	cleanup, err := parseForm(w, r)
	defer cleanup()
	if err != nil {
		s.fail(w, err)
		return
	}
	id, key := r.PostForm.Get("folder"), r.PostForm.Get("rk")
	if pasted := r.PostForm.Get("link"); pasted != "" {
		var ok bool
		if id, key, ok = drive.ParseFolder(pasted); !ok {
			redirect(w, r, withMessage(foldersURL(t.ID), "badlink"))
			return
		}
	}
	if !s.drive.Available() || !drive.ValidID(id) || key != "" && !drive.ValidID(key) {
		s.fail(w, badRequest("that is not a Drive folder"))
		return
	}
	folder, _, err := s.drive.Resolve(r.Context(), id, key)
	if errors.Is(err, drive.ErrNotFolder) {
		redirect(w, r, withMessage(foldersURL(t.ID), "notfolder"))
		return
	} else if err != nil {
		// The folder page explains what is wrong with Drive.
		redirect(w, r, foldersURL(t.ID))
		return
	}
	if err := s.store.LinkDrive(r.Context(), t.ID, folder.ID, folder.Name, folder.ResourceKey); err != nil {
		s.fail(w, err)
		return
	}
	s.drive.Wake()
	redirect(w, r, tripURL(t.ID)+"/drive?msg=linked")
}

// ---- choosing a folder ----

// FolderRow is a folder in the browser.
type FolderRow struct{ ID, Name, ResourceKey, URL string }

// DriveFoldersView is GET /drive/folders?trip=.
type DriveFoldersView struct {
	Page
	Trip         TripLinks
	Drive        DriveState
	BackURL      string
	LinkURL      string
	Tabs         []Tab
	Search       string
	Crumbs       []Tab
	Current      *FolderRow
	Folders      []FolderRow
	Empty        string
	NextURL      string
	Error        string
	HiddenTripID string
}

var driveSources = []struct{ key, label string }{
	{drive.SourceMine, "My Drive"}, {drive.SourceShared, "Shared with me"}, {drive.SourceDrives, "Shared drives"},
}

func (s *server) driveFolders(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	t, err := s.tripName(r, q.Get("trip"))
	if err != nil {
		s.fail(w, err)
		return
	}
	self := foldersURL(t.ID)
	d, err := s.driveState(r, self)
	if err != nil {
		s.fail(w, err)
		return
	}
	v := DriveFoldersView{
		Page: s.drivePage("drivefolders", "Choose a folder"), Trip: links(t), Drive: d,
		BackURL: tripURL(t.ID) + "/drive", LinkURL: tripURL(t.ID) + "/drive/link",
		Search: strings.TrimSpace(q.Get("q")), HiddenTripID: t.ID,
	}
	if !d.Ready() {
		s.render(w, http.StatusOK, "drivefolders", v)
		return
	}
	at := func(params ...string) string {
		u := url.Values{"trip": {t.ID}}
		for i := 0; i < len(params); i += 2 {
			if params[i+1] != "" {
				u.Set(params[i], params[i+1])
			}
		}
		return "/drive/folders?" + u.Encode()
	}
	query := drive.Query{Source: q.Get("source"), Folder: q.Get("parent"), ResourceKey: q.Get("rk"), Search: v.Search, Page: q.Get("page")}
	listing, err := s.drive.Browse(r.Context(), query)
	if err != nil {
		v.Error = drive.Explain(err)
		var off *drive.APIDisabledError
		if errors.As(err, &off) {
			v.Drive.APIOff, v.Error = off.URL, ""
		}
		if errors.Is(err, drive.ErrReconnect) {
			v.Drive.NeedsAgain, v.Error = true, ""
		}
	}
	if v.Drive.APIOff != "" && err == nil {
		v.Drive.APIOff = "" // it has since been switched on
	}
	for _, src := range driveSources {
		v.Tabs = append(v.Tabs, Tab{Label: src.label, URL: at("source", src.key), Active: v.Search == "" && listing.Source == src.key})
		if listing.Source == src.key && listing.Current != nil {
			v.Crumbs = append(v.Crumbs, Tab{Label: src.label, URL: at("source", src.key)})
		}
	}
	for _, c := range listing.Crumbs {
		v.Crumbs = append(v.Crumbs, Tab{Label: c.Name, URL: at("parent", c.ID, "rk", c.ResourceKey)})
	}
	if c := listing.Current; c != nil {
		v.Current = &FolderRow{ID: c.ID, Name: c.Name, ResourceKey: c.ResourceKey}
	}
	for _, f := range listing.Folders {
		v.Folders = append(v.Folders, FolderRow{f.ID, f.Name, f.ResourceKey, at("parent", f.ID, "rk", f.ResourceKey)})
	}
	switch {
	case err != nil:
	case v.Search != "":
		v.Empty = "No folder has that in its name."
	case v.Current != nil:
		v.Empty = "There are no folders inside this one."
	default:
		v.Empty = "There are no folders here."
	}
	if listing.Next != "" {
		v.NextURL = at("source", query.Source, "parent", query.Folder, "rk", query.ResourceKey, "q", query.Search, "page", listing.Next)
	}
	s.render(w, http.StatusOK, "drivefolders", v)
}
