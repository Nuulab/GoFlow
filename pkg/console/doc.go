// Package console serves the GoFlow Console: the operator web UI for a GoFlow
// server, plus the small session API the UI uses to sign in.
//
// The UI is a React single-page app built by Vite. Its production build is
// embedded into the Go binary from pkg/console/dist, so a GoFlow server needs
// no extra files on disk to serve it. To rebuild the UI:
//
//	cd ui && npm run build   # writes into pkg/console/dist
//
// and then rebuild the Go binary. There is no go:generate step; the dist
// directory is checked in (a placeholder index.html is enough to compile).
//
// # Routes
//
// With the default prefix "/console":
//
//	GET    /console                 redirect to /console/
//	GET    /console/api/session     {"mode","authenticated","password_configured"}
//	POST   /console/api/session     sign in with {"password": "..."}
//	DELETE /console/api/session     sign out
//	GET    /console/...             static UI files, with SPA fallback to index.html
//
// # Authentication
//
// The console is secure by default. It is configured from the environment by
// [ConfigFromEnv]:
//
//	GOFLOW_CONSOLE_AUTH      "password" (default) or "off". Only the exact word
//	                         "off" (case-insensitive) disables authentication;
//	                         any other value means "password".
//	GOFLOW_CONSOLE_PASSWORD  The console password. In password mode with no
//	                         password set, the console is locked: nobody can
//	                         sign in and the UI shows a locked screen.
//	GOFLOW_CONSOLE_SECRET    Key used to sign session cookies. When empty, a
//	                         random key is generated per process, so sessions do
//	                         not survive a restart and are not shared between
//	                         replicas.
//
// A successful sign-in sets an HttpOnly, SameSite=Strict cookie named
// "goflow_console" with Path "/", so it also reaches the GoFlow REST API. The
// cookie is an HMAC-signed expiry, bound to the configured password: changing
// GOFLOW_CONSOLE_PASSWORD (or the secret) invalidates every existing session.
// Failed sign-ins are rate limited per client IP.
//
// # Mounting
//
//	c := console.New(console.ConfigFromEnv())
//	mux.Handle("/console/", c.Handler())
//	mux.Handle("/console", c.Handler())
//
//	// In the API auth middleware, accept a console session as well as API keys:
//	if c.Authenticated(r) {
//		next.ServeHTTP(w, r)
//		return
//	}
package console
