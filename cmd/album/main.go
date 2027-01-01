// Command album serves the travel photo album.
package main

import (
	"cmp"
	"context"
	"errors"
	"flag"
	"log"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"travel-album/internal/album"
	"travel-album/internal/blob"
	"travel-album/internal/drive"
	"travel-album/internal/intake"
	"travel-album/internal/web"
)

func main() {
	addr := flag.String("addr", "127.0.0.1:8080", "listen address")
	// No flag default: usage output must not print a password.
	database := flag.String("database", "", "Postgres URL (default $DATABASE_URL)")
	importDir := flag.String("import-uploads", "", "copy the upload files in this directory to object storage, then exit")
	flag.Parse()

	// S3_* settings are checked first: a missing one should be reported at once.
	cfg, err := blob.FromEnv(os.Getenv)
	if err != nil {
		log.Fatal(err)
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if *importDir != "" {
		blobs, err := blob.Open(ctx, cfg)
		if err != nil {
			log.Fatal(err)
		}
		report, err := blob.Import(ctx, blobs, *importDir)
		log.Printf("import of %s into bucket %s: %s", *importDir, cfg.Bucket, report)
		if err != nil {
			log.Fatal(err)
		}
		return
	}

	url := cmp.Or(*database, os.Getenv("DATABASE_URL"))
	if url == "" {
		log.Fatal("no database: set DATABASE_URL or pass -database (see .env.example and README.md)")
	}
	blobs, err := blob.Open(ctx, cfg)
	if err != nil {
		log.Fatal(err)
	}
	store, err := album.Open(ctx, url)
	if err != nil {
		log.Fatal(err)
	}
	defer store.Close()
	google := drive.FromEnv(os.Getenv)
	if google.Unavailable != "" {
		log.Print("Google Drive sync is off. ", google.Unavailable)
	}
	sync := drive.New(google, store, blobs)
	h, err := web.New(store, blobs, sync)
	if err != nil {
		log.Fatal(err)
	}
	srv := &http.Server{
		Addr:              *addr,
		Handler:           h,
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       5 * time.Minute,
		WriteTimeout:      5 * time.Minute,
		IdleTimeout:       2 * time.Minute,
	}
	done := make(chan struct{})
	go func() {
		defer close(done)
		<-ctx.Done()
		shutdown, cancel := context.WithTimeout(context.Background(), 8*time.Second)
		defer cancel()
		if err := srv.Shutdown(shutdown); err != nil {
			log.Print(err)
		}
	}()
	// Runs stop with ctx; wait for them before the database closes.
	synced := make(chan struct{})
	go func() {
		defer close(synced)
		sync.Run(ctx)
	}()
	// Photos from before duplicates were looked for are fingerprinted quietly,
	// one at a time; nothing waits for it.
	indexed := make(chan struct{})
	go func() {
		defer close(indexed)
		intake.Backfill(ctx, store, blobs, 100*time.Millisecond)
	}()
	// Titles made before they named places are renamed once, while serving.
	go func() {
		if err := store.UpgradeTitles(ctx); err != nil && ctx.Err() == nil {
			log.Print("renaming moments; it is tried again at the next start: ", err)
		}
	}()
	log.Printf("listening on http://%s", *addr)
	if err := srv.ListenAndServe(); !errors.Is(err, http.ErrServerClosed) {
		log.Fatal(err)
	}
	<-done
	select {
	case <-indexed:
	case <-time.After(8 * time.Second):
		log.Print("duplicate backfill did not stop in time; it resumes at the next start")
	}
	select {
	case <-synced:
	case <-time.After(8 * time.Second):
		log.Print("Google Drive sync did not stop in time; it resumes at the next start")
	}
}
