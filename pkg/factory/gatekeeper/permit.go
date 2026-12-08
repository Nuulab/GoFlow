package gatekeeper

import (
	"context"
	"crypto/hmac"
	"encoding/base64"
	"errors"
	"fmt"
	"strconv"
	"sync"
	"time"
)

// PermitLabel is the domain label the permit key is derived under.
const PermitLabel = "goflow-permit-mcp-v1"

// DefaultPermitTTL is how long a permit lives.
const DefaultPermitTTL = 60 * time.Second

// ErrPermitInvalid is the refusal of a call whose permit does not match.
var ErrPermitInvalid = errors.New("permit_invalid")

// Permit is a per-call permit: proof that the grant check passed for one
// run, one tool and one decision, for a short time. It is single use.
type Permit struct {
	ID       string `json:"id"`
	Run      string `json:"run"`
	Tool     string `json:"tool"`
	Decision string `json:"decision"`
	Expires  int64  `json:"expires"`
	MAC      string `json:"mac"`
}

func (p Permit) message() string {
	return p.ID + "\x00" + p.Run + "\x00" + p.Tool + "\x00" + p.Decision + "\x00" + strconv.FormatInt(p.Expires, 10)
}

// Permits mints and checks permits: HMAC-SHA256 under a key derived from a
// master key with PermitLabel.
type Permits struct {
	key []byte
	ttl time.Duration
	now func() time.Time

	mu   sync.Mutex
	used map[string]int64 // permit id → expiry, pruned as they lapse
}

// NewPermits returns a permit authority. ttl <= 0 uses DefaultPermitTTL.
func NewPermits(master []byte, ttl time.Duration, now func() time.Time) (*Permits, error) {
	if len(master) < 32 {
		return nil, errors.New("gatekeeper: the permit key must be at least 32 bytes")
	}
	if ttl <= 0 {
		ttl = DefaultPermitTTL
	}
	if now == nil {
		now = time.Now
	}
	return &Permits{key: deriveKey(master, PermitLabel), ttl: ttl, now: now, used: map[string]int64{}}, nil
}

// Mint returns a permit bound to run, tool and decision.
func (p *Permits) Mint(run, tool, decision string) Permit {
	pm := Permit{ID: randomID(), Run: run, Tool: tool, Decision: decision, Expires: p.now().Add(p.ttl).Unix()}
	pm.MAC = base64.RawURLEncoding.EncodeToString(mac(p.key, pm.message()))
	return pm
}

// Check verifies pm for run and tool and spends it: its MAC, its binding,
// its expiry, and that it was not used before.
func (p *Permits) Check(pm Permit, run, tool string) error {
	got, err := base64.RawURLEncoding.DecodeString(pm.MAC)
	if err != nil || !hmac.Equal(got, mac(p.key, pm.message())) {
		return fmt.Errorf("%w: bad MAC", ErrPermitInvalid)
	}
	if pm.Run != run || pm.Tool != tool {
		return fmt.Errorf("%w: bound to %s/%s, not %s/%s", ErrPermitInvalid, pm.Run, pm.Tool, run, tool)
	}
	now := p.now().Unix()
	if now >= pm.Expires {
		return fmt.Errorf("%w: expired", ErrPermitInvalid)
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	for id, exp := range p.used {
		if now >= exp {
			delete(p.used, id)
		}
	}
	if _, spent := p.used[pm.ID]; spent {
		return fmt.Errorf("%w: already used", ErrPermitInvalid)
	}
	p.used[pm.ID] = pm.Expires
	return nil
}

type permitKey struct{}

// PermitFromContext returns the permit the gatekeeper attached to a tool
// call's context. An in-process tool can refuse to run without one.
func PermitFromContext(ctx context.Context) (Permit, bool) {
	pm, ok := ctx.Value(permitKey{}).(Permit)
	return pm, ok
}

func withPermit(ctx context.Context, pm Permit) context.Context {
	return context.WithValue(ctx, permitKey{}, pm)
}
