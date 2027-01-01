package intake

import (
	"context"
	"errors"
	"io"
	"log"
	"strings"
	"time"

	"travel-album/internal/album"
	"travel-album/internal/blob"
	"travel-album/internal/match"
)

// Backfill fingerprints the photos that were in the album before duplicates
// were looked for, one at a time, and suggests look-alikes among them. It never
// removes anything. What is done stays done, so a stopped run carries on at the
// next start, as does a photo that could not be read just now.
func Backfill(ctx context.Context, store *album.Store, blobs blob.Store, pause time.Duration) {
	var trip, id string
	done := 0
	defer func() {
		if done > 0 {
			log.Printf("duplicates: fingerprinted %d existing photos", done)
		}
	}()
	for {
		list, err := store.Unprinted(ctx, trip, id, 100)
		if err != nil {
			if ctx.Err() == nil {
				log.Print("duplicates backfill: ", err)
			}
			return
		}
		if len(list) == 0 {
			return
		}
		for _, u := range list {
			trip, id = u.TripID, u.ID
			if err := backfillOne(ctx, store, blobs, u); err != nil {
				if ctx.Err() != nil {
					return
				}
				log.Printf("duplicates backfill of photo %s: %v", u.ID, err)
			} else {
				done++
			}
			select {
			case <-ctx.Done():
				return
			case <-time.After(pause):
			}
		}
	}
}

func backfillOne(ctx context.Context, store *album.Store, blobs blob.Store, u album.Unprinted) error {
	name, ok := strings.CutPrefix(u.URL, "/uploads/")
	if !ok || !blob.ValidName(name) {
		return store.Index(ctx, u, match.Print{})
	}
	obj, _, err := blobs.Get(ctx, name)
	if errors.Is(err, blob.ErrNotFound) {
		return store.Index(ctx, u, match.Print{})
	} else if err != nil {
		return err
	}
	defer obj.Close()
	data, err := io.ReadAll(obj)
	if err != nil {
		return err
	}
	in := Image{Data: data, MD5: u.MD5, SrcWidth: u.Width, SrcHeight: u.Height, SrcBytes: u.Size}
	if u.Drive {
		in.DriveID = u.ID // any value: says Data may be a smaller copy
	}
	print, _, err := fingerprint(ctx, in, u.TakenAt)
	if err != nil {
		return err
	}
	return store.Index(ctx, u, print)
}
