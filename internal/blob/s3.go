package blob

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"time"

	"github.com/minio/minio-go/v7"
	"github.com/minio/minio-go/v7/pkg/credentials"
)

// S3 is a Store backed by a bucket on AWS S3 or a compatible server.
type S3 struct {
	client *minio.Client
	cfg    Config
}

// New builds a client. It does not use the network.
func New(cfg Config) (*S3, error) {
	creds := credentials.NewStaticV4(cfg.AccessKeyID, cfg.SecretAccessKey, "")
	if cfg.AccessKeyID == "" {
		creds = credentials.NewChainCredentials([]credentials.Provider{
			&credentials.EnvAWS{},
			&credentials.FileAWSCredentials{},
			&credentials.IAM{Client: &http.Client{Timeout: 10 * time.Second}},
		})
	}
	lookup := minio.BucketLookupDNS
	if cfg.PathStyle {
		lookup = minio.BucketLookupPath
	}
	client, err := minio.New(cfg.Endpoint, &minio.Options{
		Creds: creds, Secure: cfg.TLS, Region: cfg.Region, BucketLookup: lookup,
		MaxRetries: 3, // fail requests promptly when storage is down
	})
	if err != nil {
		return nil, fmt.Errorf("object storage: %w", err)
	}
	return &S3{client, cfg}, nil
}

// connectWait bounds how long Open waits for storage.
var connectWait = 60 * time.Second

// Open builds a client and makes sure the bucket is there, waiting for storage
// if need be. A missing bucket is created only on a custom endpoint.
func Open(ctx context.Context, cfg Config) (*S3, error) {
	s, err := New(cfg)
	if err != nil {
		return nil, err
	}
	wait, cancel := context.WithTimeout(ctx, connectWait)
	defer cancel()
	for {
		exists, err := s.client.BucketExists(wait, cfg.Bucket)
		switch {
		case err == nil && exists:
			return s, nil
		case err == nil && !cfg.Custom:
			return nil, fmt.Errorf("object storage: bucket %q does not exist; create it first", cfg.Bucket)
		case err == nil:
			err = s.client.MakeBucket(wait, cfg.Bucket, minio.MakeBucketOptions{Region: cfg.Region})
			if err == nil || minio.ToErrorResponse(err).Code == minio.BucketAlreadyOwnedByYou {
				return s, nil
			}
		}
		if code := minio.ToErrorResponse(err).StatusCode; code == http.StatusForbidden || code == http.StatusUnauthorized {
			return nil, fmt.Errorf("object storage: access to bucket %q denied; check S3_ACCESS_KEY_ID and S3_SECRET_ACCESS_KEY, or the IAM role: %w", cfg.Bucket, err)
		}
		select {
		case <-wait.Done():
			return nil, fmt.Errorf("object storage not reachable at %s: %w", cfg.Endpoint, err)
		case <-time.After(500 * time.Millisecond):
		}
	}
}

func (s *S3) key(name string) string { return s.cfg.Prefix + name }

// Put implements Store with a single request.
func (s *S3) Put(ctx context.Context, name string, r io.Reader, size int64, contentType string) error {
	_, err := s.client.PutObject(ctx, s.cfg.Bucket, s.key(name), r, size,
		minio.PutObjectOptions{ContentType: contentType, DisableMultipart: true})
	return err
}

// Get implements Store.
func (s *S3) Get(ctx context.Context, name string) (io.ReadSeekCloser, Info, error) {
	obj, err := s.client.GetObject(ctx, s.cfg.Bucket, s.key(name), minio.GetObjectOptions{})
	if err != nil {
		return nil, Info{}, err
	}
	st, err := obj.Stat()
	if err != nil {
		obj.Close()
		// A missing bucket can also look like a missing key, and is a fault.
		if minio.ToErrorResponse(err).Code == minio.NoSuchKey && s.Check(ctx) == nil {
			return nil, Info{}, ErrNotFound
		}
		return nil, Info{}, err
	}
	return obj, Info{Size: st.Size, ETag: st.ETag, ModTime: st.LastModified}, nil
}

// Delete implements Store.
func (s *S3) Delete(ctx context.Context, name string) error {
	return s.client.RemoveObject(ctx, s.cfg.Bucket, s.key(name), minio.RemoveObjectOptions{})
}

// Check implements Store.
func (s *S3) Check(ctx context.Context) error {
	ok, err := s.client.BucketExists(ctx, s.cfg.Bucket)
	if err == nil && !ok {
		err = errors.New("bucket does not exist")
	}
	return err
}
