// Package sandbox is GoFlow's Go-native sandbox: the security boundary for AI
// agents that run unattended. It is built from these parts:
//
//   - A Spec describes one sandbox. The caller decides it; nothing in it is
//     trusted.
//   - A Policy checks a Spec before any Docker call: schema validation
//     (Spec.Validate), then allow-lists for images (approved
//     digests or registries), bind-mount sources (under allowed roots,
//     symlinks resolved, no ".."), environment names and resource ceilings.
//     Anything not allowed is refused. The zero Policy refuses every image
//     and every bind mount.
//   - DockerProvider talks to the Docker Engine API over its Unix socket with
//     net/http (no Docker SDK). Every container it creates is hardened: a
//     non-root user, all capabilities dropped, no-new-privileges, a read-only
//     root filesystem with tmpfs scratch, memory, CPU, pids and ulimit
//     limits, no network or a per-sandbox internal network whose only route
//     out is the egress proxy, Docker's default seccomp profile (or a named
//     host profile), an optional gVisor runtime, and never privileged mode,
//     host namespaces, devices, published ports or volumes.
//   - Verify, don't trust: after creating a container the provider reads it
//     back through the Docker API and compares it with its Spec field by
//     field. Create runs Verify before it reports a sandbox as started, and
//     destroys the container when anything differs.
//   - Server and Client split the driver into its own process: Server serves
//     a JSON API on a Unix socket (mode 0660) on behalf of an account that
//     holds the Docker socket, and Client implements Provider against it, so
//     a runner never needs Docker access itself (cmd/goflow-sandboxd).
//   - E2BProvider wraps hosted E2B sandboxes behind the same interface, with a
//     capability matrix that says what it cannot enforce, and MemoryProvider
//     is an in-process fake for tests and the factory's simulated mode.
//
// Every create, start, exec, verify and destroy is traced with pkg/trace.
package sandbox
