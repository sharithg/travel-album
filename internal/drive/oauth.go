package drive

import (
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"

	"travel-album/internal/album"
)

// seal encrypts b with TOKEN_KEY. purpose keeps one kind of value from being
// used as another.
func (s *Service) seal(purpose string, b []byte) ([]byte, error) {
	gcm, err := s.gcm()
	if err != nil {
		return nil, err
	}
	nonce := make([]byte, gcm.NonceSize())
	rand.Read(nonce)
	return gcm.Seal(nonce, nonce, b, []byte(purpose)), nil
}

func (s *Service) unseal(purpose string, b []byte) ([]byte, error) {
	gcm, err := s.gcm()
	if err != nil {
		return nil, err
	}
	if len(b) < gcm.NonceSize() {
		return nil, errors.New("sealed value too short")
	}
	return gcm.Open(nil, b[:gcm.NonceSize()], b[gcm.NonceSize():], []byte(purpose))
}

func (s *Service) gcm() (cipher.AEAD, error) {
	block, err := aes.NewCipher(s.cfg.Key)
	if err != nil {
		return nil, err
	}
	return cipher.NewGCM(block)
}

const (
	purposeToken = "drive refresh token"
	purposeFlow  = "drive sign-in"
)

// FlowLife is how long a sign-in may take.
const FlowLife = 10 * time.Minute

type flow struct {
	State, Verifier, Return string
	Expires                 time.Time
}

func random() string {
	b := make([]byte, 32)
	rand.Read(b)
	return base64.RawURLEncoding.EncodeToString(b)
}

// Begin starts a sign-in. Send the browser to address, keeping cookie in it;
// returnTo is handed back by Finish.
func (s *Service) Begin(returnTo string) (address, cookie string, err error) {
	f := flow{State: random(), Verifier: random(), Return: returnTo, Expires: time.Now().Add(FlowLife)}
	b, err := json.Marshal(f)
	if err != nil {
		return "", "", err
	}
	sealed, err := s.seal(purposeFlow, b)
	if err != nil {
		return "", "", err
	}
	challenge := sha256.Sum256([]byte(f.Verifier))
	q := url.Values{
		"client_id":             {s.cfg.ClientID},
		"redirect_uri":          {s.cfg.RedirectURL.String()},
		"response_type":         {"code"},
		"scope":                 {Scope},
		"access_type":           {"offline"},
		"prompt":                {"consent select_account"}, // always gives a refresh token
		"state":                 {f.State},
		"code_challenge":        {base64.RawURLEncoding.EncodeToString(challenge[:])},
		"code_challenge_method": {"S256"},
	}
	return s.cfg.Endpoints.Auth + "?" + q.Encode(), base64.RawURLEncoding.EncodeToString(sealed), nil
}

// Outcomes of a sign-in that did not connect.
var (
	ErrState    = errors.New("sign-in did not start in this browser, or took too long")
	ErrDenied   = errors.New("access was not given")
	ErrNoScope  = errors.New("the permission to read Drive was not given")
	ErrNoToken  = errors.New("Google sent no lasting access")
	ErrExchange = errors.New("Google did not accept the sign-in")
)

// Finish completes a sign-in from the callback's query and the cookie Begin gave.
// returnTo is set whenever the cookie is genuine.
func (s *Service) Finish(ctx context.Context, cookie string, q url.Values) (returnTo string, err error) {
	raw, err := base64.RawURLEncoding.DecodeString(cookie)
	if err != nil {
		return "", ErrState
	}
	b, err := s.unseal(purposeFlow, raw)
	if err != nil {
		return "", ErrState
	}
	var f flow
	if err := json.Unmarshal(b, &f); err != nil {
		return "", ErrState
	}
	if time.Now().After(f.Expires) || subtle.ConstantTimeCompare([]byte(f.State), []byte(q.Get("state"))) != 1 {
		return "", ErrState
	}
	if q.Get("error") != "" {
		return f.Return, ErrDenied
	}
	if q.Get("code") == "" {
		return f.Return, ErrExchange
	}
	t, err := s.tokenRequest(ctx, url.Values{
		"grant_type": {"authorization_code"}, "code": {q.Get("code")}, "code_verifier": {f.Verifier},
		"redirect_uri": {s.cfg.RedirectURL.String()},
	})
	if err != nil {
		return f.Return, ErrExchange
	}
	if !slices.Contains(strings.Fields(t.Scope), Scope) {
		s.revoke(ctx, cmpOr(t.Refresh, t.Access))
		return f.Return, ErrNoScope
	}
	if t.Refresh == "" {
		s.revoke(ctx, t.Access)
		return f.Return, ErrNoToken
	}
	sealed, err := s.seal(purposeToken, []byte(t.Refresh))
	if err != nil {
		return f.Return, err
	}
	if err := s.store.SaveDriveAccount(ctx, "", sealed); err != nil {
		return f.Return, err
	}
	s.cache(sealed, t)
	// This also finds out early that the Drive API is off.
	if err := s.learnAccount(ctx); err != nil {
		s.note(ctx, sealed, err)
	}
	s.Wake()
	return f.Return, nil
}

func cmpOr(a, b string) string {
	if a != "" {
		return a
	}
	return b
}

// learnAccount stores the address of the connected account.
func (s *Service) learnAccount(ctx context.Context) error {
	var about struct {
		User struct {
			Email string `json:"emailAddress"`
			Name  string `json:"displayName"`
		}
	}
	if err := s.api(ctx, "/about", url.Values{"fields": {"user(emailAddress,displayName)"}}, "", &about); err != nil {
		return err
	}
	return s.store.SetDriveEmail(ctx, cmpOr(about.User.Email, about.User.Name))
}

type tokens struct {
	Access  string `json:"access_token"`
	Refresh string `json:"refresh_token"`
	Expires int    `json:"expires_in"`
	Scope   string `json:"scope"`
	Error   string `json:"error"`
}

// tokenRequest calls the token endpoint. Its errors never carry what was sent or
// received.
func (s *Service) tokenRequest(ctx context.Context, form url.Values) (t tokens, err error) {
	form.Set("client_id", s.cfg.ClientID)
	form.Set("client_secret", s.cfg.ClientSecret)
	err = s.retry(ctx, func() error {
		t = tokens{}
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, s.cfg.Endpoints.Token, strings.NewReader(form.Encode()))
		if err != nil {
			return errUnreachable
		}
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		resp, err := s.noRedirect.Do(req)
		if err != nil {
			return unreachable(ctx)
		}
		defer resp.Body.Close()
		decodeErr := json.NewDecoder(io.LimitReader(resp.Body, 1<<16)).Decode(&t)
		switch {
		case resp.StatusCode == http.StatusTooManyRequests || resp.StatusCode >= 500:
			return &apiError{status: resp.StatusCode}
		case t.Error == "invalid_grant":
			return ErrReconnect
		case t.Error == "invalid_client" || t.Error == "unauthorized_client" || t.Error == "deleted_client":
			return errBadClient
		case resp.StatusCode != http.StatusOK || decodeErr != nil || t.Access == "":
			return &apiError{status: resp.StatusCode}
		}
		return nil
	})
	return t, err
}

var errBadClient = errors.New("Google rejected the client ID or secret. Check them in .env")

type cached struct {
	sealed  []byte // the refresh token it came from
	access  string
	expires time.Time
}

func (s *Service) cache(sealed []byte, t tokens) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.token = cached{sealed, t.Access, time.Now().Add(time.Duration(t.Expires)*time.Second - time.Minute)}
}

func (s *Service) forgetToken() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.token = cached{}
}

// accessToken returns a token for the connected account. The stored account is
// read each time, so a disconnection elsewhere takes effect at once.
func (s *Service) accessToken(ctx context.Context) (string, error) {
	s.refreshing.Lock()
	defer s.refreshing.Unlock()
	a, err := s.store.DriveAccount(ctx)
	if errors.Is(err, album.ErrNotFound) {
		return "", ErrNotConnected
	} else if err != nil {
		return "", err
	}
	s.mu.Lock()
	c := s.token
	s.mu.Unlock()
	if slices.Equal(c.sealed, a.Token) && time.Now().Before(c.expires) {
		return c.access, nil
	}
	refresh, err := s.unseal(purposeToken, a.Token)
	if err != nil {
		// TOKEN_KEY changed: the stored token cannot be read.
		s.note(ctx, a.Token, ErrReconnect)
		return "", ErrReconnect
	}
	t, err := s.tokenRequest(ctx, url.Values{"grant_type": {"refresh_token"}, "refresh_token": {string(refresh)}})
	if err != nil {
		if errors.Is(err, ErrReconnect) {
			s.note(ctx, a.Token, err)
		}
		return "", err
	}
	s.cache(a.Token, t)
	return t.Access, nil
}

func (s *Service) revoke(ctx context.Context, token string) error {
	if token == "" {
		return nil
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, s.cfg.Endpoints.Revoke, strings.NewReader(url.Values{"token": {token}}.Encode()))
	if err != nil {
		return errUnreachable
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	resp, err := s.noRedirect.Do(req)
	if err != nil {
		return unreachable(ctx)
	}
	defer resp.Body.Close()
	// 400 means the token was already dead.
	if resp.StatusCode != http.StatusOK && resp.StatusCode != http.StatusBadRequest {
		return &apiError{status: resp.StatusCode}
	}
	return nil
}

// Disconnect revokes and deletes the token. Synced photos and folder links stay.
// revoked is false if Google could not be told; the token is deleted anyway.
func (s *Service) Disconnect(ctx context.Context) (revoked bool, err error) {
	a, err := s.store.DriveAccount(ctx)
	if errors.Is(err, album.ErrNotFound) {
		return true, nil
	} else if err != nil {
		return false, err
	}
	if refresh, err := s.unseal(purposeToken, a.Token); err == nil {
		revoked = s.revoke(ctx, string(refresh)) == nil
	}
	s.forgetToken()
	return revoked, s.store.DeleteDriveAccount(ctx)
}
