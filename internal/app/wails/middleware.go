package wailsapp

import (
	"encoding/json"
	"errors"
	"net/http"

	"github.com/tai-kun/kura/internal/core/domain"
)

// SecurityHeadersMiddleware attaches strict CSP and security headers to every WebView asset response.
func SecurityHeadersMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Security-Policy",
			"default-src 'self'; script-src 'self'; style-src 'self' 'unsafe-inline'; img-src 'self' data:; font-src 'self'; connect-src 'self'; object-src 'none'; base-uri 'none'; frame-ancestors 'none'; form-action 'none'")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("X-Frame-Options", "DENY")
		w.Header().Set("Referrer-Policy", "no-referrer")
		w.Header().Set("Permissions-Policy", "camera=(), microphone=(), geolocation=()")
		next.ServeHTTP(w, r)
	})
}

// MarshalWailsError serializes domain.CodedError values into JSON so the frontend can localize errors with params.
func MarshalWailsError(err error) []byte {
	var ce *domain.CodedError
	if errors.As(err, &ce) {
		if encoded, mErr := json.Marshal(ce); mErr == nil {
			return encoded
		}
	}
	return nil
}
