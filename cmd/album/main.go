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
	h, err := web.New(store, blobs)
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
	log.Printf("listening on http://%s", *addr)
	if err := srv.ListenAndServe(); !errors.Is(err, http.ErrServerClosed) {
		log.Fatal(err)
	}
	<-done
}
