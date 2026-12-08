// Package egress is GoFlow's egress proxy for sandboxes. Every networked
// sandbox sits on an
// internal network whose only way out is this proxy, so this is where the
// per-sandbox allow-list is enforced.
//
//   - Proxy is a forward and CONNECT proxy in net/http. A CONNECT is allowed
//     only to a host and port on the sandbox's egress profile; after the 200
//     the proxy peeks the TLS ClientHello and requires its SNI to equal the
//     CONNECT host (no domain fronting) before it dials upstream. Plain HTTP
//     forwarding is allowed only for entries that name port 80.
//   - Deny by default: a sandbox the Registry does not know, a host no entry
//     allows, and every private, loopback, link-local, CGNAT, multicast and
//     metadata address (also after DNS resolution, so DNS rebinding cannot
//     reach them) unless an AllowCIDRs entry names it explicitly.
//   - A new allow-list entry starts in report mode: listed under a profile's
//     "report" it is allowed but logged as would_deny, and a whole profile in
//     mode "report" allows everything it would deny (still never a private
//     address).
//   - The sandbox is identified by what it cannot forge: the listener
//     address it arrived on (one per sandbox network), its source IP within
//     the registered subnet, or a Proxy-Authorization token the runner
//     registered.
//   - Profiles (allowlist.yaml): named hosts, profiles with
//     "extends", a "setup" list used only while the runner's setup step runs
//     (the only time package registries are reachable), per-job hosts,
//     deny_hosts and deny_cidrs, a per-job byte cap, and the service listeners
//     each profile may use.
//   - Service is a reverse proxy for one fixed upstream (the model gateway,
//     the MCP gatekeeper): it strips client x-goflow-* headers, adds
//     the sandbox header from the identification, and connects upstream with
//     its own tls.Config (mTLS with the egress certificate).
//   - ControlHandler is the runner's control API on a Unix socket: register,
//     switch phase, unregister.
//
// One JSON log line (log/slog) per connection and request: time, sandbox,
// hire, team, role, target, SNI, bytes, duration, decision and rule; and one
// pkg/trace span. A DenyWatcher reports a sandbox that keeps hitting denies.
package egress
