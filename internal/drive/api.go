package drive

import (
	"context"
	"encoding/json"
	"errors"
	"net/url"
	"regexp"
	"strings"
)

const (
	folderType   = "application/vnd.google-apps.folder"
	shortcutType = "application/vnd.google-apps.shortcut"
)

// File is what we read about a Drive file.
type File struct {
	ID          string   `json:"id"`
	Name        string   `json:"name"`
	MimeType    string   `json:"mimeType"`
	Size        int64    `json:"size,string"`
	MD5         string   `json:"md5Checksum"`
	Thumbnail   string   `json:"thumbnailLink"`
	ResourceKey string   `json:"resourceKey"`
	Parents     []string `json:"parents"`
	DriveID     string   `json:"driveId"`
	Trashed     bool     `json:"trashed"`
	Shortcut    struct {
		ID          string `json:"targetId"`
		MimeType    string `json:"targetMimeType"`
		ResourceKey string `json:"targetResourceKey"`
	} `json:"shortcutDetails"`
	Image struct {
		Time     string `json:"time"`
		Width    int    `json:"width"`
		Height   int    `json:"height"`
		Location struct {
			Lat *float64 `json:"latitude"`
			Lng *float64 `json:"longitude"`
		} `json:"location"`
	} `json:"imageMediaMetadata"`
}

const fileFields = "id,name,mimeType,size,md5Checksum,thumbnailLink,resourceKey,parents,driveId,trashed," +
	"shortcutDetails(targetId,targetMimeType,targetResourceKey),imageMediaMetadata(time,width,height,location)"

const listFields = "id,name,mimeType,size,md5Checksum,resourceKey,shortcutDetails(targetId,targetMimeType,targetResourceKey),imageMediaMetadata(time,width,height)"

var validID = regexp.MustCompile(`^[A-Za-z0-9_-]{1,200}$`)

// ValidID reports whether id can be a Drive ID or resource key.
func ValidID(id string) bool { return validID.MatchString(id) }

// quote writes s as a string in a Drive search query.
func quote(s string) string {
	return "'" + strings.NewReplacer(`\`, `\\`, `'`, `\'`).Replace(s) + "'"
}

// keys is the resource key header for link-shared items: pairs of ID and key.
func keys(pairs ...string) string {
	var out []string
	for i := 0; i+1 < len(pairs); i += 2 {
		if ValidID(pairs[i]) && ValidID(pairs[i+1]) {
			out = append(out, pairs[i]+"/"+pairs[i+1])
		}
	}
	return strings.Join(out, ",")
}

func (s *Service) api(ctx context.Context, path string, q url.Values, key string, into any) error {
	b, err := s.get(ctx, s.cfg.Endpoints.API+path+"?"+q.Encode(), key, 16<<20)
	if err != nil {
		return err
	}
	if err := json.Unmarshal(b, into); err != nil {
		return errors.New("Google Drive sent an answer that could not be read")
	}
	return nil
}

func (s *Service) file(ctx context.Context, id, key string) (f File, err error) {
	if !ValidID(id) {
		return f, errors.New("not a Drive ID")
	}
	err = s.api(ctx, "/files/"+id, url.Values{"fields": {fileFields}, "supportsAllDrives": {"true"}}, keys(id, key), &f)
	return f, err
}

type page struct {
	Files []File `json:"files"`
	Next  string `json:"nextPageToken"`
}

// list is one page of files matching q.
func (s *Service) list(ctx context.Context, q, token, key, order, size string) (p page, err error) {
	v := url.Values{
		"q": {q}, "fields": {"nextPageToken,files(" + listFields + ")"}, "pageSize": {size},
		"supportsAllDrives": {"true"}, "includeItemsFromAllDrives": {"true"},
	}
	if order != "" {
		v.Set("orderBy", order)
	}
	if token != "" {
		v.Set("pageToken", token)
	}
	err = s.api(ctx, "/files", v, key, &p)
	return p, err
}

func (s *Service) driveName(ctx context.Context, id string) (string, error) {
	var d struct{ Name string }
	err := s.api(ctx, "/drives/"+id, url.Values{"fields": {"name"}}, "", &d)
	return d.Name, err
}

// ParseFolder reads a folder link, or a bare ID, as pasted by the user.
func ParseFolder(input string) (id, resourceKey string, ok bool) {
	input = strings.TrimSpace(input)
	if len(input) >= 10 && ValidID(input) {
		return input, "", true
	}
	u, err := url.Parse(input)
	if err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Host != "drive.google.com" {
		return "", "", false
	}
	parts := strings.Split(strings.Trim(u.Path, "/"), "/")
	for i, p := range parts {
		if p == "folders" && i+1 < len(parts) {
			id = parts[i+1]
		}
	}
	if id == "" && (u.Path == "/open" || u.Path == "/folderview" || u.Path == "/drive/folders") {
		id = u.Query().Get("id")
	}
	resourceKey = u.Query().Get("resourcekey")
	if !ValidID(id) || resourceKey != "" && !ValidID(resourceKey) {
		return "", "", false
	}
	return id, resourceKey, true
}
