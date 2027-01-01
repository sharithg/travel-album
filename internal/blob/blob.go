// Package blob stores the uploaded image files in S3-compatible object storage.
package blob

import (
	"context"
	"errors"
	"io"
	"path"
	"regexp"
	"time"
)

// ErrNotFound means there is no object under that name. Any other error means
// storage could not answer.
var ErrNotFound = errors.New("object not found")

// Info describes a stored object.
type Info struct {
	Size    int64
	ETag    string // without quotes
	ModTime time.Time
}

// Store holds objects by name.
type Store interface {
	// Put stores exactly size bytes from r under name.
	Put(ctx context.Context, name string, r io.Reader, size int64, contentType string) error
	// Get opens an object for reading. The caller closes it. The reader uses ctx.
	Get(ctx context.Context, name string) (io.ReadSeekCloser, Info, error)
	// Delete removes an object. Deleting a missing one is not an error.
	Delete(ctx context.Context, name string) error
	// Check reports whether storage is usable.
	Check(ctx context.Context) error
}

var validName = regexp.MustCompile(`^[0-9a-f]{32}\.(jpg|png|webp|gif)$`)

// ValidName reports whether name is one the app generates for an upload. Nothing
// else is ever read or written on a user's behalf.
func ValidName(name string) bool { return validName.MatchString(name) }

// ContentType is the media type of a valid name.
func ContentType(name string) string {
	return map[string]string{".jpg": "image/jpeg", ".png": "image/png", ".webp": "image/webp", ".gif": "image/gif"}[path.Ext(name)]
}
