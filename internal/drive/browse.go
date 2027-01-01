package drive

import (
	"context"
	"errors"
	"net/url"
	"slices"
	"strings"
)

// Places to browse from.
const (
	SourceMine   = "mine"   // My Drive
	SourceShared = "shared" // Shared with me
	SourceDrives = "drives" // shared drives
)

// Query says which folders to show: a search, a folder, or the top of a source.
type Query struct {
	Source, Folder, ResourceKey, Search, Page string
}

// Folder is one folder that can be opened or chosen.
type Folder struct {
	ID, Name, ResourceKey string
}

// Listing is a page of folders.
type Listing struct {
	Current *Folder  // the open folder, which can be chosen; nil at the top
	Source  string   // which source the open folder is under
	Crumbs  []Folder // the folders above Current, outermost first
	Folders []Folder
	Next    string // page token
}

// ErrNotFolder means the ID names something else, or nothing this account sees.
var ErrNotFolder = errors.New("That folder is not there, or this account cannot open it")

// Resolve checks that id is a folder this account can open, following a
// shortcut, and returns it.
func (s *Service) Resolve(ctx context.Context, id, resourceKey string) (Folder, File, error) {
	f, err := s.file(ctx, id, resourceKey)
	if err == nil && f.MimeType == shortcutType && f.Shortcut.MimeType == folderType {
		resourceKey = f.Shortcut.ResourceKey
		f, err = s.file(ctx, f.Shortcut.ID, resourceKey)
	}
	var refused *apiError
	if errors.As(err, &refused) && (refused.status == 404 || refused.status == 400) {
		return Folder{}, f, ErrNotFolder
	} else if err != nil {
		return Folder{}, f, err
	}
	if f.MimeType != folderType || f.Trashed || !ValidID(f.ID) {
		return Folder{}, f, ErrNotFolder
	}
	if f.ResourceKey != "" {
		resourceKey = f.ResourceKey
	}
	name := f.Name
	// The top of a shared drive is a folder called "Drive".
	if f.DriveID != "" && f.DriveID == f.ID {
		if n, err := s.driveName(ctx, f.ID); err == nil {
			name = n
		}
	}
	return Folder{ID: f.ID, Name: name, ResourceKey: resourceKey}, f, nil
}

// crumbs walks up from f, returning its parents and the source it is under.
func (s *Service) crumbs(ctx context.Context, f File) (string, []Folder) {
	var out []Folder
	at := f
	for range 12 {
		if len(at.Parents) == 0 {
			break
		}
		up, err := s.file(ctx, at.Parents[0], "")
		if err != nil {
			break
		}
		at = up
		out = append(out, Folder{ID: up.ID, Name: up.Name, ResourceKey: up.ResourceKey})
	}
	slices.Reverse(out)
	switch {
	case at.DriveID != "":
		if len(out) > 0 && out[0].ID == at.DriveID {
			if n, err := s.driveName(ctx, at.DriveID); err == nil {
				out[0].Name = n
			}
		}
		return SourceDrives, out
	case len(at.Parents) == 0 && at.Name == "My Drive":
		if len(out) > 0 {
			out = out[1:] // the source link stands for it
		}
		return SourceMine, out
	}
	return SourceShared, out
}

// Browse lists folders.
func (s *Service) Browse(ctx context.Context, q Query) (out Listing, err error) {
	if len(q.Page) > 4096 || len(q.Search) > 400 {
		return out, errors.New("too long")
	}
	const folders = "(mimeType = '" + folderType + "' or mimeType = '" + shortcutType + "') and trashed = false"
	var search, key string
	order := "folder,name_natural"
	switch {
	case q.Search != "":
		search = "name contains " + quote(q.Search) + " and " + folders
		order = "" // Drive does not sort searches by name
	case q.Folder == "root" || q.Folder == "" && (q.Source == "" || q.Source == SourceMine):
		out.Source = SourceMine
		search = "'root' in parents and " + folders
	case q.Folder != "":
		current, f, err := s.Resolve(ctx, q.Folder, q.ResourceKey)
		if err != nil {
			return out, err
		}
		out.Current = &current
		switch {
		case f.DriveID != "" && f.DriveID == f.ID:
			out.Source = SourceDrives
		case len(f.Parents) == 0 && f.Name == "My Drive":
			out.Source = SourceMine
		default:
			out.Source, out.Crumbs = s.crumbs(ctx, f)
		}
		search = quote(current.ID) + " in parents and " + folders
		key = keys(current.ID, current.ResourceKey)
	case q.Source == SourceShared:
		out.Source = SourceShared
		search = "sharedWithMe = true and " + folders
	case q.Source == SourceDrives:
		out.Source = SourceDrives
		var d struct {
			Drives []Folder
			Next   string `json:"nextPageToken"`
		}
		v := url.Values{"pageSize": {"100"}, "fields": {"nextPageToken,drives(id,name)"}}
		if q.Page != "" {
			v.Set("pageToken", q.Page)
		}
		if err := s.api(ctx, "/drives", v, "", &d); err != nil {
			return out, err
		}
		out.Folders, out.Next = d.Drives, d.Next
		return out, nil
	default:
		return out, errors.New("unknown place")
	}
	p, err := s.list(ctx, search, q.Page, key, order, "100")
	if err != nil {
		return out, err
	}
	out.Next = p.Next
	for _, f := range p.Files {
		switch {
		case f.MimeType == folderType:
			out.Folders = append(out.Folders, Folder{f.ID, f.Name, f.ResourceKey})
		case f.MimeType == shortcutType && f.Shortcut.MimeType == folderType:
			out.Folders = append(out.Folders, Folder{f.Shortcut.ID, f.Name, f.Shortcut.ResourceKey})
		}
	}
	if order == "" {
		slices.SortFunc(out.Folders, func(a, b Folder) int { return strings.Compare(strings.ToLower(a.Name), strings.ToLower(b.Name)) })
	}
	return out, nil
}
