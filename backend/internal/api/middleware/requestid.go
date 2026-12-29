package middleware

import (
	"context"
	"net/http"

	"github.com/verspaetungsbegleiter/backend/internal/reqid"
)

func RequestID(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		id := reqid.New()
		w.Header().Set("X-Request-Id", id)
		next.ServeHTTP(w, r.WithContext(reqid.Set(r.Context(), id)))
	})
}

// GetRequestID retrieves the request ID from ctx.
func GetRequestID(ctx context.Context) string {
	return reqid.Get(ctx)
}
