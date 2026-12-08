// Command goflow-runner is GoFlow's runner. It pulls factory.run jobs from the queue and runs each one in a
// sandbox created through the sandbox driver (goflow-sandboxd), with the
// agent host inside, the egress proxy's registration, the push gate and the
// control plane's tokens and leases.
//
//	goflow-runner -config /etc/goflow/runner.json
//
// The configuration is JSON (unknown fields are refused); see runnerConfig.
// With "controlPlane" empty the runner uses a local control plane that mints
// random tokens and writes results to "resultsDir" (single-host development).
package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"log/slog"
	"net/netip"
	"os"
	"os/signal"
	"sync"
	"syscall"

	"github.com/nuulab/goflow/pkg/factory/blob"
	"github.com/nuulab/goflow/pkg/factory/egress"
	"github.com/nuulab/goflow/pkg/factory/runner"
	"github.com/nuulab/goflow/pkg/factory/sandbox"
	"github.com/nuulab/goflow/pkg/queue"
)

type runnerConfig struct {
	// SandboxSocket is goflow-sandboxd's socket.
	SandboxSocket string `json:"sandboxSocket"`
	// Queue: Redis/Dragonfly address and queue name; empty address uses an
	// in-memory queue fed by -job files.
	QueueAddress string `json:"queueAddress,omitempty"`
	QueueName    string `json:"queueName,omitempty"`
	// ControlPlane is the control plane's base URL; RunnerTokenFile holds the
	// runner's own bearer token for it.
	ControlPlane    string `json:"controlPlane,omitempty"`
	RunnerTokenFile string `json:"runnerTokenFile,omitempty"`
	ResultsDir      string `json:"resultsDir,omitempty"`
	EvidenceDir     string `json:"evidenceDir,omitempty"`
	// EgressControl is goflow-egress's control socket (optional) and
	// EgressSubnetPool the /28s handed to sandbox networks (the sandbox
	// driver's network for <prefix><sandbox> must use the same subnet).
	EgressControl string            `json:"egressControl,omitempty"`
	EgressSubnets []string          `json:"egressSubnets,omitempty"`
	Roots         runner.Roots      `json:"roots"`
	Images        map[string]string `json:"images"`
	GatewayURL    string            `json:"gatewayUrl"`
	OpenAIURL     string            `json:"openaiGatewayUrl,omitempty"`
	MCPURL        string            `json:"mcpUrl,omitempty"`
	LayaURL       string            `json:"layaUrl,omitempty"`
	Env           map[string]string `json:"env,omitempty"`
	Slots         int               `json:"slots,omitempty"`
	SandboxUID    int               `json:"sandboxUid"`
	SandboxGID    int               `json:"sandboxGid"`
	// Push gate.
	GateImage string `json:"gateImage,omitempty"`
	RepoDir   string `json:"repoDir,omitempty"`
	PushURL   string `json:"pushRemote,omitempty"`
}

func main() {
	cfgPath := flag.String("config", "/etc/goflow/runner.json", "runner configuration")
	jobFile := flag.String("job", "", "run one job from a JSON file (in-memory queue) and exit")
	flag.Parse()
	log := slog.New(slog.NewJSONHandler(os.Stdout, nil))
	if err := run(*cfgPath, *jobFile, log); err != nil {
		log.Error("goflow-runner", "error", err.Error())
		os.Exit(1)
	}
}

func load(path string) (*runnerConfig, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	c := runnerConfig{SandboxUID: -1, SandboxGID: -1}
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&c); err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	if c.SandboxSocket == "" {
		return nil, errors.New("sandboxSocket is required")
	}
	return &c, nil
}

// pooledEgress hands each sandbox one subnet from a pool and returns it when
// the sandbox is unregistered.
type pooledEgress struct {
	*egress.ControlClient
	mu    sync.Mutex
	free  []string
	inUse map[string]string
}

func (p *pooledEgress) identity(_ context.Context, sb *sandbox.Sandbox) (egress.Registration, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if s, ok := p.inUse[sb.ID]; ok {
		return egress.Registration{Subnets: []string{s}}, nil
	}
	if len(p.free) == 0 {
		return egress.Registration{}, errors.New("no free egress subnet")
	}
	s := p.free[0]
	p.free = p.free[1:]
	p.inUse[sb.ID] = s
	return egress.Registration{Subnets: []string{s}}, nil
}

// Unregister implements runner.Egress and frees the subnet.
func (p *pooledEgress) Unregister(ctx context.Context, sb string) error {
	err := p.ControlClient.Unregister(ctx, sb)
	p.mu.Lock()
	if s, ok := p.inUse[sb]; ok {
		delete(p.inUse, sb)
		p.free = append(p.free, s)
	}
	p.mu.Unlock()
	return err
}

func run(path, jobFile string, log *slog.Logger) error {
	c, err := load(path)
	if err != nil {
		return err
	}
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	prov := sandbox.NewClient(c.SandboxSocket)
	cfg := runner.Config{
		Provider: prov, Roots: c.Roots, Images: c.Images, GatewayURL: c.GatewayURL, OpenAIGatewayURL: c.OpenAIURL,
		MCPURL: c.MCPURL, LayaURL: c.LayaURL, Env: c.Env, Slots: c.Slots, SandboxUID: c.SandboxUID, SandboxGID: c.SandboxGID,
		Logger: log,
	}
	if c.ControlPlane != "" {
		cp := &runner.HTTPControlPlane{BaseURL: c.ControlPlane}
		if c.RunnerTokenFile != "" {
			cp.AuthHeader = func(context.Context) (string, error) {
				b, err := os.ReadFile(c.RunnerTokenFile)
				if err != nil {
					return "", err
				}
				return "Bearer " + string(bytes.TrimSpace(b)), nil
			}
		}
		cfg.Tokens, cfg.Lease, cfg.Results = cp, cp, cp
	} else {
		lp := &runner.LocalControlPlane{ResultsDir: c.ResultsDir}
		cfg.Tokens, cfg.Lease, cfg.Results = lp, lp, lp
	}
	if c.EvidenceDir != "" {
		fs, err := blob.NewFS(c.EvidenceDir, blob.FSOptions{})
		if err != nil {
			return err
		}
		cfg.Evidence = runner.BlobEvidence{Store: fs}
	}
	if c.EgressControl != "" {
		if len(c.EgressSubnets) == 0 {
			return errors.New("egressSubnets is required with egressControl")
		}
		pe := &pooledEgress{ControlClient: egress.NewControlClient(c.EgressControl), inUse: map[string]string{}}
		for _, s := range c.EgressSubnets {
			if _, err := netip.ParsePrefix(s); err != nil {
				return fmt.Errorf("egressSubnets: %w", err)
			}
			pe.free = append(pe.free, s)
		}
		cfg.Egress, cfg.EgressIdentity = pe, pe.identity
	}
	if c.GateImage != "" && c.RepoDir != "" && c.PushURL != "" {
		cfg.PushGate = &runner.PushGate{Provider: prov, Image: c.GateImage, RepoDir: c.RepoDir,
			Pusher: &runner.GitPusher{Remote: c.PushURL}, Rules: runner.PushRules{RequireCoAuthoredBy: true}}
	}
	var q queue.Queue
	if c.QueueAddress != "" {
		qc := queue.DefaultConfig()
		qc.Address = c.QueueAddress
		if c.QueueName != "" {
			qc.QueueName = c.QueueName
		}
		dq, err := queue.NewDragonflyQueue(qc)
		if err != nil {
			return err
		}
		q = dq
	} else {
		q = queue.NewMemoryQueue(queue.Config{})
	}
	defer q.Close()
	cfg.Queue = q
	r, err := runner.New(cfg)
	if err != nil {
		return err
	}
	if jobFile != "" {
		data, err := os.ReadFile(jobFile)
		if err != nil {
			return err
		}
		var job runner.Job
		if err := json.Unmarshal(data, &job); err != nil {
			return fmt.Errorf("%s: %w", jobFile, err)
		}
		res := r.Handle(ctx, &job)
		out, _ := json.MarshalIndent(res, "", "  ")
		fmt.Println(string(out))
		if res.Status != runner.StatusSucceeded {
			return fmt.Errorf("job %s: %s (%s)", job.ID, res.Status, res.Cause)
		}
		return nil
	}
	if _, err := r.Reconcile(ctx); err != nil {
		log.Warn("startup reconcile", "error", err.Error())
	}
	log.Info("runner started", "slots", c.Slots, "queue", c.QueueName)
	return r.Serve(ctx)
}
