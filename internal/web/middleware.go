package web

import (
	"crypto/subtle"
	"net/http"
)

// basicAuthMiddleware implements basic authentication
func (s *Server) basicAuthMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		username, password, ok := r.BasicAuth()
		if !ok {
			s.unauthorized(w)
			return
		}

		// Constant-time comparison to prevent timing attacks
		usernameMatch := subtle.ConstantTimeCompare([]byte(username), []byte(s.cfg.Admin.Username)) == 1
		passwordMatch := subtle.ConstantTimeCompare([]byte(password), []byte(s.cfg.Admin.Password)) == 1

		if !usernameMatch || !passwordMatch {
			s.unauthorized(w)
			return
		}

		next.ServeHTTP(w, r)
	})
}

func (s *Server) unauthorized(w http.ResponseWriter) {
	w.Header().Set("WWW-Authenticate", `Basic realm="Email Relay Admin"`)
	http.Error(w, "Unauthorized", http.StatusUnauthorized)
}
