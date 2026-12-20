package middleware

import "net/http"

// SecurityHeaders sets response headers that keep other sites from framing Koito (clickjacking)
// and limit what the browser leaks or guesses. Koito is a public, stand-alone site: nothing is
// meant to embed it, so framing is refused outright.
func SecurityHeaders(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("Content-Security-Policy", "frame-ancestors 'none'")
		h.Set("X-Frame-Options", "DENY") // for browsers without CSP frame-ancestors
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("Referrer-Policy", "strict-origin-when-cross-origin")
		next.ServeHTTP(w, r)
	})
}
