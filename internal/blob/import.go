package blob

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
)

// ImportReport counts what an import did with the files of a directory.
type ImportReport struct {
	Copied  int
	Present int // already stored with the same size
	Ignored int // not an upload: other name, directory or link
	Failed  int
}

func (r ImportReport) String() string {
	return fmt.Sprintf("copied %d, already stored %d, ignored %d, failed %d", r.Copied, r.Present, r.Ignored, r.Failed)
}

// Import copies the upload files in dir into store. It is safe to run again,
// never changes or removes the originals, and never overwrites an object. The
// error joins every failure.
func Import(ctx context.Context, store Store, dir string) (ImportReport, error) {
	var rep ImportReport
	entries, err := os.ReadDir(dir)
	if err != nil {
		return rep, err
	}
	var failures []error
	for _, e := range entries {
		if !e.Type().IsRegular() || !ValidName(e.Name()) {
			rep.Ignored++
			continue
		}
		copied, err := importFile(ctx, store, dir, e)
		switch {
		case err != nil:
			rep.Failed++
			failures = append(failures, fmt.Errorf("%s: %w", e.Name(), err))
		case copied:
			rep.Copied++
		default:
			rep.Present++
		}
	}
	return rep, errors.Join(failures...)
}

// storedSize is the size of an object, or ErrNotFound.
func storedSize(ctx context.Context, store Store, name string) (int64, error) {
	obj, info, err := store.Get(ctx, name)
	if err != nil {
		return 0, err
	}
	obj.Close()
	return info.Size, nil
}

func importFile(ctx context.Context, store Store, dir string, e fs.DirEntry) (copied bool, err error) {
	f, err := os.Open(filepath.Join(dir, e.Name()))
	if err != nil {
		return false, err
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		return false, err
	}
	size, err := storedSize(ctx, store, e.Name())
	switch {
	case err == nil && size == st.Size():
		return false, nil
	case err == nil:
		return false, fmt.Errorf("already stored with %d bytes, but the file has %d; left as it is", size, st.Size())
	case !errors.Is(err, ErrNotFound):
		return false, err
	}
	if err := store.Put(ctx, e.Name(), f, st.Size(), ContentType(e.Name())); err != nil {
		return false, err
	}
	if size, err = storedSize(ctx, store, e.Name()); err != nil {
		return false, err
	} else if size != st.Size() {
		return false, fmt.Errorf("stored %d of %d bytes", size, st.Size())
	}
	return true, nil
}
