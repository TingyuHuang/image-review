package api

import (
	"crypto/subtle"
	"encoding/json"
	"net/http"
	"strings"

	"golang.org/x/crypto/bcrypt"
)

// authMiddleware enforces a bearer token when auth is enabled.
func (s *Server) authMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !s.cfg.Auth.Enabled {
			next.ServeHTTP(w, r)
			return
		}
		// Allow the login endpoint and static assets through.
		if r.URL.Path == "/api/v1/auth/login" || !strings.HasPrefix(r.URL.Path, "/api/") {
			next.ServeHTTP(w, r)
			return
		}
		tok := bearerToken(r)
		if tok == "" || !s.validToken(tok) {
			writeError(w, http.StatusUnauthorized, "unauthorized")
			return
		}
		next.ServeHTTP(w, r)
	})
}

func bearerToken(r *http.Request) string {
	h := r.Header.Get("Authorization")
	if strings.HasPrefix(h, "Bearer ") {
		return strings.TrimPrefix(h, "Bearer ")
	}
	if c, err := r.Cookie("cull_token"); err == nil {
		return c.Value
	}
	return ""
}

func (s *Server) validToken(tok string) bool {
	if s.cfg.Auth.Token == "" {
		return false
	}
	return subtle.ConstantTimeCompare([]byte(tok), []byte(s.cfg.Auth.Token)) == 1
}

// handleLogin verifies a password (bcrypt) or static token and returns the token.
func (s *Server) handleLogin(w http.ResponseWriter, r *http.Request) {
	if !s.cfg.Auth.Enabled {
		writeJSON(w, http.StatusOK, map[string]string{"token": ""})
		return
	}
	var req struct {
		Password string `json:"password"`
	}
	_ = json.NewDecoder(r.Body).Decode(&req)

	ok := false
	if s.cfg.Auth.PasswordHash != "" {
		ok = bcrypt.CompareHashAndPassword([]byte(s.cfg.Auth.PasswordHash), []byte(req.Password)) == nil
	} else if s.cfg.Auth.Token != "" {
		ok = subtle.ConstantTimeCompare([]byte(req.Password), []byte(s.cfg.Auth.Token)) == 1
	}
	if !ok {
		writeError(w, http.StatusUnauthorized, "invalid credentials")
		return
	}
	http.SetCookie(w, &http.Cookie{Name: "cull_token", Value: s.cfg.Auth.Token, Path: "/", HttpOnly: true})
	writeJSON(w, http.StatusOK, map[string]string{"token": s.cfg.Auth.Token})
}
