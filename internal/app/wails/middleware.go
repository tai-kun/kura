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

type wailsErrorPayload struct {
	Code   string         `json:"code"`
	Params map[string]any `json:"params,omitempty"`
}

// MarshalWailsError serializes errors into redacted JSON payloads so the frontend can localize codes and inspect details.
func MarshalWailsError(err error) []byte {
	if err == nil {
		return nil
	}
	var ce *domain.CodedError
	if errors.As(err, &ce) {
		params := domain.RedactErrorParams(ce.Params)
		if ce.Cause != nil {
			if params == nil {
				params = make(map[string]any, 1)
			}
			if existing, ok := params["detail"].(string); !ok || existing == "" {
				params["detail"] = domain.RedactSecrets(ce.Cause.Error())
			}
		}
		if encoded, mErr := json.Marshal(wailsErrorPayload{Code: ce.Code, Params: params}); mErr == nil {
			return encoded
		}
		return nil
	}
	payload := wailsErrorPayload{
		Code: domain.ErrCodeEngineFailed,
		Params: map[string]any{
			"detail": domain.RedactSecrets(err.Error()),
		},
	}
	if encoded, mErr := json.Marshal(payload); mErr == nil {
		return encoded
	}
	return nil
}
