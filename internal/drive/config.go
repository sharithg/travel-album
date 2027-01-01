// Package drive copies photos from Google Drive folders into trips. It only ever
// reads from Drive.
package drive

import (
	"encoding/base64"
	"net/url"
	"strings"
)

// Scope is the only permission asked for: reading files.
const Scope = "https://www.googleapis.com/auth/drive.readonly"

// ConsoleURL is where the Drive API is switched on.
const ConsoleURL = "https://console.cloud.google.com/apis/library/drive.googleapis.com"

// Endpoints are Google's addresses. Only code can change them, never
// configuration; tests point them at a fake.
type Endpoints struct {
	Auth, Token, Revoke string
	API                 string // base of the Drive v3 API
	// Trusted reports whether the access token may be sent to u.
	Trusted func(u *url.URL) bool
}

// Google returns the real endpoints.
func Google() Endpoints {
	return Endpoints{
		Auth:    "https://accounts.google.com/o/oauth2/v2/auth",
		Token:   "https://oauth2.googleapis.com/token",
		Revoke:  "https://oauth2.googleapis.com/revoke",
		API:     "https://www.googleapis.com/drive/v3",
		Trusted: googleHost,
	}
}

func googleHost(u *url.URL) bool {
	if u.Scheme != "https" || u.User != nil || (u.Port() != "" && u.Port() != "443") {
		return false
	}
	h := strings.ToLower(u.Hostname())
	for _, domain := range []string{".googleusercontent.com", ".googleapis.com", ".google.com"} {
		if strings.HasSuffix(h, domain) {
			return true
		}
	}
	return false
}

// Config is the Google sign-in settings.
type Config struct {
	ClientID, ClientSecret string
	RedirectURL            *url.URL
	Key                    []byte // 32 bytes; encrypts the stored refresh token
	Endpoints              Endpoints
	// Unavailable says why Drive cannot be used; "" means it can.
	Unavailable string
}

// FromEnv reads GOOGLE_CLIENT_ID, GOOGLE_CLIENT_SECRET, GOOGLE_REDIRECT_URL and
// TOKEN_KEY. It never fails: without them Drive is just unavailable.
func FromEnv(getenv func(string) string) Config {
	c := Config{ClientID: getenv("GOOGLE_CLIENT_ID"), ClientSecret: getenv("GOOGLE_CLIENT_SECRET"), Endpoints: Google()}
	redirect := getenv("GOOGLE_REDIRECT_URL")
	var missing []string
	for _, v := range []struct{ name, value string }{
		{"GOOGLE_CLIENT_ID", c.ClientID}, {"GOOGLE_CLIENT_SECRET", c.ClientSecret}, {"GOOGLE_REDIRECT_URL", redirect},
	} {
		if v.value == "" {
			missing = append(missing, v.name)
		}
	}
	if len(missing) == 0 && getenv("TOKEN_KEY") == "" {
		missing = append(missing, "TOKEN_KEY")
	}
	if len(missing) > 0 {
		c.Unavailable = "Not set: " + strings.Join(missing, ", ") + ". Add them to .env and restart the app."
		return c
	}
	u, err := url.Parse(redirect)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" || u.User != nil ||
		u.RawQuery != "" || u.Fragment != "" || !callbackPath(u.EscapedPath()) {
		c.Unavailable = "GOOGLE_REDIRECT_URL must be an http or https address with a path of its own, such as http://localhost:8080/api/v1/auth/google/callback."
		return c
	}
	c.RedirectURL = u
	key, err := base64.StdEncoding.DecodeString(getenv("TOKEN_KEY"))
	if err != nil || len(key) != 32 {
		c.Unavailable = "TOKEN_KEY must be 32 random bytes in base64 (openssl rand -base64 32)."
		return c
	}
	c.Key = key
	return c
}

// callbackPath reports whether the callback can be served at p without clashing
// with the app's own pages.
func callbackPath(p string) bool {
	if len(p) < 2 || p[0] != '/' || strings.ContainsAny(p, "{}% ") || strings.Contains(p, "//") || strings.Contains(p, "/.") || strings.HasSuffix(p, "/") {
		return false
	}
	first, _, _ := strings.Cut(p[1:], "/")
	switch first {
	case "trips", "static", "uploads", "healthz", "drive":
		return false
	}
	return true
}
