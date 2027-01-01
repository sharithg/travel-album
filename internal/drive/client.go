package drive

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math/rand/v2"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

var (
	// ErrNotConnected means no Google account is connected.
	ErrNotConnected = errors.New("Google Drive is not connected")
	// ErrReconnect means the grant expired, was revoked or lacks the permission.
	ErrReconnect = errors.New("Google Drive access has ended. Connect it again")
)

// APIDisabledError means the Google project has the Drive API switched off.
type APIDisabledError struct{ URL string }

func (e *APIDisabledError) Error() string {
	return "The Google Drive API is not enabled for your Google Cloud project. Enable it at " + e.URL + " and try again."
}

// apiError is a refusal from Google. It holds no request details.
type apiError struct {
	status     int
	reason     string
	retryAfter time.Duration
}

func (e *apiError) Error() string {
	switch {
	case e.status == http.StatusNotFound:
		return "Not found in Drive, or this account cannot open it"
	case e.status == http.StatusTooManyRequests || strings.Contains(e.reason, "ateLimit"):
		return "Google Drive is limiting requests; it will be tried again"
	case e.status >= 500:
		return "Google Drive had a temporary problem; it will be tried again"
	case e.reason == "cannotDownloadFile" || e.reason == "insufficientFilePermissions":
		return "The owner does not allow this file to be downloaded"
	}
	return fmt.Sprintf("Google Drive refused the request (%d)", e.status)
}

func (e *apiError) temporary() bool {
	return e.status == http.StatusTooManyRequests || e.status == http.StatusRequestTimeout || e.status >= 500 ||
		e.status == http.StatusForbidden && (e.reason == "rateLimitExceeded" || e.reason == "userRateLimitExceeded")
}

var errUnreachable = errors.New("Google could not be reached")

var errUntrusted = errors.New("Drive gave an address that is not Google's")

var errTooLarge = errors.New("The file is larger than 25 MB")

// readError turns a failed response into an error.
func readError(resp *http.Response) error {
	var body struct {
		Error struct {
			Errors  []struct{ Reason string }
			Details []struct {
				Reason   string
				Metadata struct {
					ActivationURL string `json:"activationUrl"`
				}
			}
		}
	}
	json.NewDecoder(io.LimitReader(resp.Body, 1<<16)).Decode(&body)
	e := &apiError{status: resp.StatusCode}
	if s, err := strconv.Atoi(resp.Header.Get("Retry-After")); err == nil && s > 0 {
		e.retryAfter = time.Duration(min(s, 60)) * time.Second
	}
	if len(body.Error.Errors) > 0 {
		e.reason = body.Error.Errors[0].Reason
	}
	if resp.StatusCode == http.StatusForbidden {
		activation, disabled := "", e.reason == "accessNotConfigured"
		for _, d := range body.Error.Details {
			switch d.Reason {
			case "SERVICE_DISABLED":
				disabled, activation = true, d.Metadata.ActivationURL
			case "ACCESS_TOKEN_SCOPE_INSUFFICIENT":
				return ErrReconnect
			}
		}
		if disabled {
			return &APIDisabledError{consoleLink(activation)}
		}
		if e.reason == "insufficientPermissions" {
			return ErrReconnect
		}
	}
	return e
}

// consoleLink keeps Google's own link to enable the API, if that is what it is.
func consoleLink(s string) string {
	u, err := url.Parse(s)
	if err == nil && u.Scheme == "https" && (u.Host == "console.developers.google.com" || u.Host == "console.cloud.google.com") {
		return u.String()
	}
	return ConsoleURL
}

// attempts is how often a request is tried before giving up.
const attempts = 5

// retry runs fn until it succeeds, fails for good or has been tried enough,
// waiting longer each time.
func (s *Service) retry(ctx context.Context, fn func() error) error {
	wait := s.Backoff
	for n := 1; ; n++ {
		err := fn()
		var refused *apiError
		again := errors.Is(err, errUnreachable) || errors.As(err, &refused) && refused.temporary()
		if !again || n == attempts {
			return err
		}
		d := wait/2 + rand.N(wait+1)
		if refused != nil && refused.retryAfter > d && s.Backoff >= time.Second {
			d = refused.retryAfter
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(d):
		}
		wait *= 2
	}
}

// get fetches a Google address with the access token and returns the body, which
// may be at most limit bytes. The address must be a trusted one.
func (s *Service) get(ctx context.Context, address, keys string, limit int64) ([]byte, error) {
	u, err := url.Parse(address)
	if err != nil || !s.cfg.Endpoints.Trusted(u) {
		return nil, errUntrusted
	}
	var out []byte
	renewed := false
	var once func() error
	once = func() error {
		token, err := s.accessToken(ctx)
		if err != nil {
			return err
		}
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
		if err != nil {
			return errUnreachable
		}
		req.Header.Set("Authorization", "Bearer "+token)
		if keys != "" {
			req.Header.Set("X-Goog-Drive-Resource-Keys", keys)
		}
		resp, err := s.client.Do(req)
		if err != nil {
			return unreachable(ctx)
		}
		defer resp.Body.Close()
		if resp.StatusCode == http.StatusUnauthorized {
			// The access token may just have expired early.
			s.forgetToken()
			if !renewed {
				renewed = true
				return once()
			}
			return ErrReconnect
		}
		if resp.StatusCode != http.StatusOK {
			return readError(resp)
		}
		b, err := io.ReadAll(io.LimitReader(resp.Body, limit+1))
		if err != nil {
			return unreachable(ctx)
		}
		if int64(len(b)) > limit {
			return errTooLarge
		}
		out = b
		return nil
	}
	err = s.retry(ctx, once)
	return out, err
}

// unreachable hides the transport error, which would name the address.
func unreachable(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	return errUnreachable
}
