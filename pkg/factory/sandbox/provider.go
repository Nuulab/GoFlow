package sandbox

import (
	"context"
	"errors"
	"io"
	"io/fs"
	"strings"
	"time"
)

// Provider creates and drives sandboxes. Every method takes a context; ids
// are sandbox names (Spec.Sandbox), never raw container ids, and a provider
// only ever acts on sandboxes it created (labelled goflow.managed).
type Provider interface {
	// Name is the provider's name ("docker", "driver", "e2b", "memory").
	Name() string
	// Capabilities says what the provider enforces and supports.
	Capabilities() Capabilities

	// Create checks a Spec against the provider's policy before any
	// backend call, creates and starts the sandbox, verifies it against
	// that Spec and only then returns it with State StateStarted. A refusal
	// returns a *RefusedError and creates nothing; a verification failure
	// destroys the sandbox and returns a *MismatchError. Creating the same
	// key again returns the existing sandbox (after verifying it).
	Create(ctx context.Context, spec Spec) (*Sandbox, error)
	// Start runs cmd in the background in the sandbox as its user and
	// returns a process id. Its output goes to the sandbox's Logs.
	Start(ctx context.Context, id string, cmd []string, opts StartOptions) (string, error)
	// Exec runs cmd to completion as the sandbox's user, streaming stdout
	// and stderr to opts.Stdout/opts.Stderr and capturing them (capped) in
	// the result. On timeout the process tree is killed and TimedOut is set.
	Exec(ctx context.Context, id string, cmd []string, opts ExecOptions) (*ExecResult, error)
	// WriteFile writes one file inside the sandbox as its user (tar).
	WriteFile(ctx context.Context, id, path string, data []byte, mode fs.FileMode) error
	// ReadFile reads one file from inside the sandbox (tar), up to MaxFileSize.
	ReadFile(ctx context.Context, id, path string) ([]byte, error)
	// Logs streams the sandbox's output (stdout and stderr interleaved).
	Logs(ctx context.Context, id string, opts LogOptions) (io.ReadCloser, error)
	// Inspect returns the sandbox's current state.
	Inspect(ctx context.Context, id string) (*Sandbox, error)
	// Verify reads the sandbox back from the backend and returns a
	// *MismatchError listing every difference from spec.
	Verify(ctx context.Context, id string, spec Spec) error
	// Destroy removes the sandbox and what the provider created for it. It
	// is idempotent: destroying a missing sandbox is not an error.
	Destroy(ctx context.Context, id string) error
	// List returns the provider's sandboxes whose labels include every
	// label given (all of them for nil).
	List(ctx context.Context, labels map[string]string) ([]*Sandbox, error)
	// Reap destroys stale sandboxes and returns their ids.
	Reap(ctx context.Context, opts ReapOptions) ([]string, error)
}

// State is a sandbox's lifecycle state.
type State string

const (
	StateCreated State = "created" // exists, not running
	StateStarted State = "started" // running (and verified, when returned by Create)
	StateStopped State = "stopped" // exited or dead
	StateUnknown State = "unknown"
)

// Sandbox describes one sandbox.
type Sandbox struct {
	ID          string            `json:"id"` // Spec.Sandbox
	Key         string            `json:"key"`
	Provider    string            `json:"provider"`
	ContainerID string            `json:"containerId,omitempty"`
	Image       string            `json:"image"`
	State       State             `json:"state"`
	Network     string            `json:"network,omitempty"`
	Labels      map[string]string `json:"labels,omitempty"`
	CreatedAt   time.Time         `json:"createdAt,omitzero"`
	ExpiresAt   time.Time         `json:"expiresAt,omitzero"`
	Verified    bool              `json:"verified"`
}

// StartOptions configures a background process.
type StartOptions struct {
	Env     map[string]string `json:"env,omitempty"`
	WorkDir string            `json:"workDir,omitempty"`
}

// ExecOptions configures a command run to completion.
type ExecOptions struct {
	Env     map[string]string
	WorkDir string
	Stdin   io.Reader
	// Stdout and Stderr receive output as it is produced (optional).
	Stdout io.Writer
	Stderr io.Writer
	// Timeout bounds the command (DefaultExecTimeout when zero).
	Timeout time.Duration
	// MaxOutputBytes caps each captured stream in the result
	// (DefaultMaxOutputBytes when zero); streaming is not capped.
	MaxOutputBytes int
}

// ExecResult is the outcome of Exec.
type ExecResult struct {
	ExitCode  int           `json:"exitCode"`
	Stdout    []byte        `json:"stdout,omitempty"`
	Stderr    []byte        `json:"stderr,omitempty"`
	Truncated bool          `json:"truncated,omitempty"`
	TimedOut  bool          `json:"timedOut,omitempty"`
	Duration  time.Duration `json:"duration"`
}

// LogOptions configures Logs.
type LogOptions struct {
	Follow     bool      `json:"follow,omitempty"`
	Tail       int       `json:"tail,omitempty"` // 0 = all
	Since      time.Time `json:"since,omitzero"`
	Timestamps bool      `json:"timestamps,omitempty"`
}

// ReapOptions selects sandboxes to destroy. A sandbox is reaped when any
// selected condition holds.
type ReapOptions struct {
	// OlderThan reaps sandboxes created more than this long ago (0 = off).
	OlderThan time.Duration `json:"olderThan,omitempty"`
	// Expired reaps sandboxes past their spec's timeoutMs.
	Expired bool `json:"expired,omitempty"`
	// Orphans reaps every sandbox whose id is not in Live.
	Orphans bool     `json:"orphans,omitempty"`
	Live    []string `json:"live,omitempty"`
	// Labels limits reaping to sandboxes carrying these labels.
	Labels map[string]string `json:"labels,omitempty"`
}

// Limits.
const (
	DefaultExecTimeout    = 10 * time.Minute
	DefaultMaxOutputBytes = 1 << 20
	MaxFileSize           = 64 << 20
)

// VerifyLevel says how much of a Spec a provider can check after create.
type VerifyLevel string

const (
	VerifyFull    VerifyLevel = "full"    // every field, from the backend's own view
	VerifyLimited VerifyLevel = "limited" // existence and image only
	VerifySpec    VerifyLevel = "spec"    // the stored spec (simulation)
)

// Capabilities is one row of the provider capability matrix.
type Capabilities struct {
	Provider        string      `json:"provider"`
	Verify          VerifyLevel `json:"verify"`
	EnforcesUser    bool        `json:"enforcesUser"`
	EnforcesCaps    bool        `json:"enforcesCaps"`
	EnforcesLimits  bool        `json:"enforcesLimits"`
	EnforcesNetwork bool        `json:"enforcesNetwork"`
	HostMounts      bool        `json:"hostMounts"`
	ReadOnlyRootfs  bool        `json:"readOnlyRootfs"`
	Runtime         bool        `json:"runtime"` // gVisor runsc
	StreamingExec   bool        `json:"streamingExec"`
	Logs            bool        `json:"logs"`
	Reap            bool        `json:"reap"`
	Notes           []string    `json:"notes,omitempty"`
}

/* ───────────────────────── errors ───────────────────────── */

var (
	// ErrRefused matches every *RefusedError (spec or policy refusal).
	ErrRefused = errors.New("sandbox: refused")
	// ErrMismatch matches every *MismatchError (Verify found a difference).
	ErrMismatch = errors.New("sandbox: spec mismatch")
	// ErrNotFound: no managed sandbox with that id.
	ErrNotFound = errors.New("sandbox: not found")
	// ErrExists: the name is taken by another key or an unmanaged container.
	ErrExists = errors.New("sandbox: already exists")
	// ErrUnsupported: the provider cannot do this.
	ErrUnsupported = errors.New("sandbox: not supported by this provider")
)

// RefusedError lists every reason a spec was refused. Nothing was created.
type RefusedError struct{ Reasons []string }

func (e *RefusedError) Error() string {
	return "sandbox: refused: " + strings.Join(e.Reasons, "; ")
}
func (e *RefusedError) Is(target error) bool { return target == ErrRefused }

func refused(reasons ...string) error { return &RefusedError{Reasons: reasons} }

// MismatchError lists every difference Verify found between a sandbox and
// its spec.
type MismatchError struct {
	ID    string
	Diffs []string
}

func (e *MismatchError) Error() string {
	return "sandbox: " + e.ID + " does not match its spec: " + strings.Join(e.Diffs, "; ")
}
func (e *MismatchError) Is(target error) bool { return target == ErrMismatch }
