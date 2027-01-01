// Package blobtest holds the storage fakes and fixtures used by tests.
package blobtest

import (
	"bytes"
	"context"
	"crypto/md5"
	"crypto/rand"
	"encoding/hex"
	"io"
	"os"
	"sync"
	"testing"
	"time"

	"github.com/minio/minio-go/v7"
	"github.com/minio/minio-go/v7/pkg/credentials"

	"travel-album/internal/blob"
)

type object struct {
	data []byte
	info blob.Info
}

// Memory is an in-memory blob.Store. Setting its error makes every call fail.
type Memory struct {
	mu      sync.Mutex
	objects map[string]object
	err     error
}

// Fail makes every later call return err.
func (m *Memory) Fail(err error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.err = err
}

// Len is the number of stored objects.
func (m *Memory) Len() int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return len(m.objects)
}

// Put implements blob.Store.
func (m *Memory) Put(ctx context.Context, name string, r io.Reader, size int64, contentType string) error {
	b, err := io.ReadAll(r)
	if err != nil {
		return err
	}
	if int64(len(b)) != size {
		return io.ErrUnexpectedEOF
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.err != nil {
		return m.err
	}
	if m.objects == nil {
		m.objects = map[string]object{}
	}
	sum := md5.Sum(b)
	m.objects[name] = object{b, blob.Info{Size: size, ETag: hex.EncodeToString(sum[:]), ModTime: time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)}}
	return nil
}

type reader struct{ *bytes.Reader }

func (reader) Close() error { return nil }

// Get implements blob.Store.
func (m *Memory) Get(ctx context.Context, name string) (io.ReadSeekCloser, blob.Info, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.err != nil {
		return nil, blob.Info{}, m.err
	}
	o, ok := m.objects[name]
	if !ok {
		return nil, blob.Info{}, blob.ErrNotFound
	}
	return reader{bytes.NewReader(o.data)}, o.info, nil
}

// Delete implements blob.Store. A cancelled context fails, as with real storage.
func (m *Memory) Delete(ctx context.Context, name string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.err != nil {
		return m.err
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	delete(m.objects, name)
	return nil
}

// Check implements blob.Store.
func (m *Memory) Check(context.Context) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.err
}

// S3Config returns the settings for a new, uniquely named bucket on the test
// server, removed with its contents when the test ends. It skips the test if
// TEST_S3_ENDPOINT is unset.
func S3Config(t *testing.T) blob.Config {
	t.Helper()
	endpoint := os.Getenv("TEST_S3_ENDPOINT")
	if endpoint == "" {
		t.Skip("TEST_S3_ENDPOINT is not set: skipping test that needs MinIO")
	}
	id := make([]byte, 8)
	rand.Read(id)
	env := map[string]string{
		"S3_ENDPOINT":          endpoint,
		"S3_BUCKET":            "ta-test-" + hex.EncodeToString(id),
		"S3_ACCESS_KEY_ID":     os.Getenv("TEST_S3_ACCESS_KEY_ID"),
		"S3_SECRET_ACCESS_KEY": os.Getenv("TEST_S3_SECRET_ACCESS_KEY"),
	}
	cfg, err := blob.FromEnv(func(k string) string { return env[k] })
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		ctx := context.Background()
		c := Client(t, cfg)
		if ok, err := c.BucketExists(ctx, cfg.Bucket); err != nil || !ok {
			if err != nil {
				t.Error(err)
			}
			return
		}
		for o := range c.ListObjects(ctx, cfg.Bucket, minio.ListObjectsOptions{Recursive: true}) {
			if o.Err != nil {
				t.Error(o.Err)
				return
			}
			if err := c.RemoveObject(ctx, cfg.Bucket, o.Key, minio.RemoveObjectOptions{}); err != nil {
				t.Error(err)
			}
		}
		if err := c.RemoveBucket(ctx, cfg.Bucket); err != nil {
			t.Error(err)
		}
	})
	return cfg
}

// Client is a plain client for inspecting the test server.
func Client(t *testing.T, cfg blob.Config) *minio.Client {
	t.Helper()
	c, err := minio.New(cfg.Endpoint, &minio.Options{
		Creds:  credentials.NewStaticV4(cfg.AccessKeyID, cfg.SecretAccessKey, ""),
		Secure: cfg.TLS, Region: cfg.Region,
	})
	if err != nil {
		t.Fatal(err)
	}
	return c
}

// Keys lists the object keys in the bucket.
func Keys(t *testing.T, cfg blob.Config) []string {
	t.Helper()
	var out []string
	for o := range Client(t, cfg).ListObjects(context.Background(), cfg.Bucket, minio.ListObjectsOptions{Recursive: true}) {
		if o.Err != nil {
			t.Fatal(o.Err)
		}
		out = append(out, o.Key)
	}
	return out
}
