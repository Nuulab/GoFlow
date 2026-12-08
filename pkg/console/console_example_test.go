package console_test

import (
	"net/http"

	"github.com/nuulab/goflow/pkg/console"
)

func ExampleNew() {
	c := console.New(console.ConfigFromEnv())

	mux := http.NewServeMux()
	mux.Handle("/console/", c.Handler())
	mux.Handle("/console", c.Handler())

	// Accept a console session in the REST API's auth middleware, alongside
	// API keys, so the UI can call /api/* with its cookie.
	requireAuth := func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if c.Authenticated(r) {
				next.ServeHTTP(w, r)
				return
			}
			// ... check API keys here ...
			http.Error(w, "unauthorized", http.StatusUnauthorized)
		})
	}
	mux.Handle("/api/", requireAuth(http.NotFoundHandler()))

	_ = http.ListenAndServe // e.g. http.ListenAndServe(":8080", mux)
}
