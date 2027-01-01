package httpapi

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/sajad-ahmadi-s/manabi-backend/internal/auth"
)

func TestClientSessionTransport(t *testing.T) {
	now := time.Now().UTC().Truncate(time.Second)
	session := auth.Session{AccessToken: "access", RefreshToken: "refresh", ExpiresAt: now.Add(time.Minute), RefreshExpiresAt: now.Add(time.Hour)}
	handlers := authenticationHandlers{secureCookies: true, refreshCookieSameSite: "strict"}
	for _, client := range []string{"web", "native"} {
		t.Run(client, func(t *testing.T) {
			request := httptest.NewRequest(http.MethodPost, "/v1/auth/login", nil)
			next := httptest.NewRequest(http.MethodPost, "/v1/auth/refresh", nil)
			if client == "native" {
				request.Header.Set("X-Client-Type", "native")
				next = httptest.NewRequest(http.MethodPost, "/v1/auth/refresh", strings.NewReader(`{"refresh_token":"refresh"}`))
				next.Header.Set("Content-Type", "application/json")
				next.Header.Set("X-Client-Type", "native")
			}
			recorder := httptest.NewRecorder()
			handlers.writeSession(recorder, request, session, http.StatusOK)
			response := recorder.Result()
			defer func() {
				if err := response.Body.Close(); err != nil {
					t.Error(err)
				}
			}()
			var body sessionResponse
			if err := json.NewDecoder(response.Body).Decode(&body); err != nil {
				t.Fatal(err)
			}
			if body.AccessToken != "access" || !body.ExpiresAt.Equal(session.ExpiresAt) {
				t.Fatal("wrong access session")
			}
			cookies := response.Cookies()
			if client == "web" {
				if len(cookies) != 1 || body.RefreshToken != "" {
					t.Fatal("expected cookie-only refresh")
				}
				c := cookies[0]
				if !c.HttpOnly || !c.Secure || c.SameSite != http.SameSiteStrictMode || c.Path != "/v1/auth" || !c.Expires.Equal(session.RefreshExpiresAt) || c.MaxAge <= 60 {
					t.Fatal("incorrect refresh cookie scope or lifetime")
				}
				next.AddCookie(c)
			} else if len(cookies) != 0 || body.RefreshToken != "refresh" {
				t.Fatal("expected native response token")
			}
			token, native, err := refreshTokenFromRequest(next)
			if err != nil || token != "refresh" || native != (client == "native") {
				t.Fatal("refresh request did not round-trip")
			}
		})
	}
}

func TestCredentialedBrowserPreflight(t *testing.T) {
	const origin = "https://app.example.com"
	req := httptest.NewRequest(http.MethodOptions, "/v1/auth/login", nil)
	req.Header.Set("Origin", origin)
	req.Header.Set("Access-Control-Request-Method", "POST")
	req.Header.Set("Access-Control-Request-Headers", "content-type, authorization")
	rec := httptest.NewRecorder()
	cors([]string{origin}, http.NotFoundHandler()).ServeHTTP(rec, req)
	h := rec.Header()
	if rec.Code != http.StatusNoContent || h.Get("Access-Control-Allow-Origin") != origin || h.Get("Access-Control-Allow-Credentials") != "true" {
		t.Fatal("credentialed preflight failed")
	}
	headers := strings.ToLower(h.Get("Access-Control-Allow-Headers"))
	if !strings.Contains(headers, "authorization") || !strings.Contains(headers, "content-type") || strings.Contains(headers, "x-client-type") {
		t.Fatal("unexpected browser headers")
	}
}
