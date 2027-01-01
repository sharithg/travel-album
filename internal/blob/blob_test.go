package blob_test

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"travel-album/internal/blob"
	"travel-album/internal/blob/blobtest"
)

var ctx = context.Background()

const name = "0123456789abcdef0123456789abcdef.png"

func env(m map[string]string) func(string) string { return func(k string) string { return m[k] } }

func TestAWSConfig(t *testing.T) {
	c, err := blob.FromEnv(env(map[string]string{"S3_BUCKET": "photos", "S3_REGION": "eu-west-1", "S3_PREFIX": "/album/"}))
	if err != nil {
		t.Fatal(err)
	}
	if c.Custom || c.Endpoint != "s3.amazonaws.com" || !c.TLS || c.PathStyle || c.Prefix != "album/" || c.AccessKeyID != "" {
		t.Fatalf("%+v", c)
	}
	if _, err := blob.New(c); err != nil { // no network
		t.Fatal(err)
	}
	c, err = blob.FromEnv(env(map[string]string{"S3_BUCKET": "photos", "AWS_REGION": "us-east-2"}))
	if err != nil || c.Region != "us-east-2" {
		t.Fatal(c, err)
	}
}

func TestCustomConfig(t *testing.T) {
	for endpoint, tls := range map[string]bool{"http://localhost:9000": false, "https://s3.example.com": true, "minio:9000": true} {
		c, err := blob.FromEnv(env(map[string]string{"S3_BUCKET": "b", "S3_ENDPOINT": endpoint}))
		if err != nil || c.TLS != tls || !c.Custom || !c.PathStyle || c.Region != "us-east-1" {
			t.Fatal(endpoint, c, err)
		}
	}
	c, err := blob.FromEnv(env(map[string]string{"S3_BUCKET": "b", "S3_ENDPOINT": "minio:9000", "S3_USE_TLS": "false", "S3_PATH_STYLE": "false"}))
	if err != nil || c.TLS || c.PathStyle {
		t.Fatal(c, err)
	}
}

func TestConfigErrors(t *testing.T) {
	for want, vars := range map[string]map[string]string{
		"S3_BUCKET":            {"S3_REGION": "r"},
		"S3_REGION":            {"S3_BUCKET": "b"},
		"S3_SECRET_ACCESS_KEY": {"S3_BUCKET": "b", "S3_REGION": "r", "S3_ACCESS_KEY_ID": "hunter2"},
		"S3_ACCESS_KEY_ID":     {"S3_BUCKET": "b", "S3_REGION": "r", "S3_SECRET_ACCESS_KEY": "hunter2"},
		"S3_ENDPOINT":          {"S3_BUCKET": "b", "S3_ENDPOINT": "ftp://user:hunter2@host"},
		"S3_USE_TLS":           {"S3_BUCKET": "b", "S3_ENDPOINT": "h:1", "S3_USE_TLS": "maybe"},
	} {
		_, err := blob.FromEnv(env(vars))
		if err == nil || !strings.Contains(err.Error(), want) || strings.Contains(err.Error(), "hunter2") {
			t.Errorf("%s: %v", want, err)
		}
	}
	if s := (blob.Config{AccessKeyID: "hunter2", SecretAccessKey: "hunter2"}).String(); strings.Contains(s, "hunter2") {
		t.Error("keys printed")
	}
}

func TestValidName(t *testing.T) {
	for _, bad := range []string{"", "a.jpg", "../" + name, name + "/x", "album.json", strings.ToUpper(name), name + ".svg"} {
		if blob.ValidName(bad) {
			t.Error(bad)
		}
	}
	if !blob.ValidName(name) || blob.ContentType(name) != "image/png" {
		t.Error("good name rejected")
	}
}

func dirWithUploads(t *testing.T) string {
	dir := t.TempDir()
	for f, data := range map[string]string{name: "one", strings.Replace(name, "0", "f", 1): "second", "notes.txt": "x"} {
		if err := os.WriteFile(filepath.Join(dir, f), []byte(data), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	os.Symlink(filepath.Join(dir, "notes.txt"), filepath.Join(dir, strings.Replace(name, "0", "e", 1)))
	return dir
}

func importTwice(t *testing.T, s blob.Store) {
	t.Helper()
	dir := dirWithUploads(t)
	for _, want := range []blob.ImportReport{{Copied: 2, Ignored: 2}, {Present: 2, Ignored: 2}} {
		got, err := blob.Import(ctx, s, dir)
		if err != nil || got != want {
			t.Fatal(got, err)
		}
	}
	if left, _ := os.ReadDir(dir); len(left) != 4 {
		t.Fatal("originals touched")
	}
	// A different size is reported and the stored object left alone.
	os.WriteFile(filepath.Join(dir, name), []byte("changed!"), 0o600)
	got, err := blob.Import(ctx, s, dir)
	if err == nil || got.Failed != 1 || got.Present != 1 {
		t.Fatal(got, err)
	}
	if body := read(t, s, name); body != "one" {
		t.Fatal(body)
	}
}

func read(t *testing.T, s blob.Store, name string) string {
	t.Helper()
	r, _, err := s.Get(ctx, name)
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	b, err := io.ReadAll(r)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func TestImportFake(t *testing.T) { importTwice(t, &blobtest.Memory{}) }

func TestImportStorageDown(t *testing.T) {
	m := &blobtest.Memory{}
	m.Fail(errors.New("down"))
	got, err := blob.Import(ctx, m, dirWithUploads(t))
	if err == nil || got.Failed != 2 || got.Copied != 0 {
		t.Fatal(got, err)
	}
}

func TestS3(t *testing.T) {
	cfg := blobtest.S3Config(t)
	cfg.Prefix = "pre/"
	s, err := blob.Open(ctx, cfg) // creates the bucket
	if err != nil {
		t.Fatal(err)
	}
	if _, err := blob.Open(ctx, cfg); err != nil { // and accepts an existing one
		t.Fatal(err)
	}
	if err := s.Check(ctx); err != nil {
		t.Fatal(err)
	}
	if _, _, err := s.Get(ctx, name); !errors.Is(err, blob.ErrNotFound) {
		t.Fatal("missing object:", err)
	}
	data := bytes.Repeat([]byte("0123456789"), 2<<20) // 20 MiB, still one PUT
	if err := s.Put(ctx, name, bytes.NewReader(data), int64(len(data)), "image/png"); err != nil {
		t.Fatal(err)
	}
	if keys := blobtest.Keys(t, cfg); len(keys) != 1 || keys[0] != "pre/"+name {
		t.Fatal(keys)
	}
	r, info, err := s.Get(ctx, name)
	if err != nil || info.Size != int64(len(data)) || info.ETag == "" || info.ModTime.IsZero() {
		t.Fatal(info, err)
	}
	defer r.Close()
	all, err := io.ReadAll(r)
	if err != nil || !bytes.Equal(all, data) {
		t.Fatal("read back differs", len(all), err)
	}
	if _, err := r.Seek(13, io.SeekStart); err != nil {
		t.Fatal(err)
	}
	part := make([]byte, 5)
	if _, err := io.ReadFull(r, part); err != nil || string(part) != "34567" {
		t.Fatal(string(part), err)
	}
	if err := s.Delete(ctx, name); err != nil {
		t.Fatal(err)
	}
	if err := s.Delete(ctx, name); err != nil {
		t.Fatal("deleting a missing object:", err)
	}
	if len(blobtest.Keys(t, cfg)) != 0 {
		t.Fatal("not deleted")
	}
}

func TestS3Import(t *testing.T) {
	s, err := blob.Open(ctx, blobtest.S3Config(t))
	if err != nil {
		t.Fatal(err)
	}
	importTwice(t, s)
}

// A missing bucket is a fault, not a missing object.
func TestS3MissingBucket(t *testing.T) {
	s, err := blob.New(blobtest.S3Config(t))
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := s.Get(ctx, name); err == nil || errors.Is(err, blob.ErrNotFound) {
		t.Fatal(err)
	}
	if s.Check(ctx) == nil {
		t.Fatal("check passed")
	}
}

func TestStorageDown(t *testing.T) {
	s, err := blob.New(blob.Config{Endpoint: "127.0.0.1:1", Custom: true, Region: "us-east-1", Bucket: "b", PathStyle: true, AccessKeyID: "a", SecretAccessKey: "b"})
	if err != nil {
		t.Fatal(err)
	}
	short, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	if _, _, err := s.Get(short, name); err == nil || errors.Is(err, blob.ErrNotFound) {
		t.Fatal(err)
	}
	if s.Check(short) == nil {
		t.Fatal("check passed")
	}
	if s.Put(short, name, strings.NewReader("x"), 1, "image/png") == nil {
		t.Fatal("put passed")
	}
}
