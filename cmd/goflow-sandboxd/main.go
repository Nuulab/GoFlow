// Command goflow-sandboxd is GoFlow's sandbox driver daemon. Run it as its
// own account,
// the only one with access to the Docker socket; it serves sandbox.Server on
// a Unix socket (mode 0660, the runner's group) so the runner creates, drives
// and destroys hardened sandboxes through sandbox.Client without holding
// Docker access itself. Every create is checked against the allow-list policy
// before any Docker call and verified against the engine afterwards.
//
//	goflow-sandboxd -socket /run/goflow/sandbox.sock -config /etc/goflow/sandboxd.json
//	goflow-sandboxd -config /etc/goflow/sandboxd.json -check spec.json
package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/nuulab/goflow/pkg/factory/sandbox"
)

// config is the daemon's JSON configuration file.
type config struct {
	// Socket to listen on (the -socket flag overrides it).
	Socket string `json:"socket,omitempty"`
	// SocketGID is the socket's group id (the runner's group); 0 leaves it.
	SocketGID int `json:"socketGid,omitempty"`
	// AllowedUIDs admits only these peer uids (Linux).
	AllowedUIDs []int `json:"allowedUids,omitempty"`
	// Docker engine settings.
	Docker struct {
		Socket     string          `json:"socket,omitempty"`
		APIVersion string          `json:"apiVersion,omitempty"`
		Runtime    string          `json:"runtime,omitempty"`
		PullPolicy string          `json:"pullPolicy,omitempty"`
		Egress     *sandbox.Egress `json:"egress,omitempty"`
	} `json:"docker"`
	// Policy is the allow-list (deny by default).
	Policy *sandbox.Policy `json:"policy"`
	// ReapEvery runs Reap{Expired: true} on this interval (e.g. "1m"; empty: off).
	ReapEvery string `json:"reapEvery,omitempty"`
}

func loadConfig(path string) (*config, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var c config
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&c); err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	if c.Policy == nil {
		return nil, fmt.Errorf("%s: policy is required", path)
	}
	if err := c.Policy.Validate(); err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	return &c, nil
}

func main() {
	if err := run(context.Background(), os.Args[1:], os.Stdout, os.Stderr); err != nil {
		fmt.Fprintln(os.Stderr, "goflow-sandboxd:", err)
		os.Exit(1)
	}
}

func run(ctx context.Context, args []string, stdout, stderr io.Writer) error {
	fs := flag.NewFlagSet("goflow-sandboxd", flag.ContinueOnError)
	fs.SetOutput(stderr)
	socket := fs.String("socket", "", "Unix socket to listen on (default from config, else /run/goflow/sandbox.sock)")
	cfgPath := fs.String("config", "", "JSON config file with the allow-list policy (required)")
	dockerHost := fs.String("docker-host", "", "Docker socket: unix:///path or /path (default: config, DOCKER_HOST, /var/run/docker.sock)")
	check := fs.String("check", "", "check a sandbox spec JSON file against the policy and exit")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if *cfgPath == "" {
		return errors.New("-config is required (the policy denies everything without one)")
	}
	cfg, err := loadConfig(*cfgPath)
	if err != nil {
		return err
	}

	if *check != "" {
		data, err := os.ReadFile(*check)
		if err != nil {
			return err
		}
		spec, err := sandbox.DecodeSpec(data)
		if err == nil {
			err = cfg.Policy.Check(spec)
		}
		if err != nil {
			return err
		}
		fmt.Fprintln(stdout, "ok:", spec.Sandbox)
		return nil
	}

	dsock := cfg.Docker.Socket
	if *dockerHost != "" {
		dsock = *dockerHost
	}
	dsock = strings.TrimPrefix(dsock, "unix://")
	prov, err := sandbox.NewDockerProvider(sandbox.DockerConfig{
		Socket: dsock, APIVersion: cfg.Docker.APIVersion, Policy: cfg.Policy,
		Runtime: cfg.Docker.Runtime, Egress: cfg.Docker.Egress, PullPolicy: cfg.Docker.PullPolicy,
	})
	if err != nil {
		return err
	}

	sock := cfg.Socket
	if *socket != "" {
		sock = *socket
	}
	if sock == "" {
		sock = "/run/goflow/sandbox.sock"
	}
	log := slog.New(slog.NewJSONHandler(stderr, nil))
	srv, err := sandbox.NewServer(sandbox.ServerConfig{
		Socket: sock, Provider: prov, SocketGID: cfg.SocketGID, AllowedUIDs: cfg.AllowedUIDs, Logger: log,
	})
	if err != nil {
		return err
	}

	ctx, stop := signal.NotifyContext(ctx, os.Interrupt, syscall.SIGTERM)
	defer stop()
	if cfg.ReapEvery != "" {
		every, err := time.ParseDuration(cfg.ReapEvery)
		if err != nil || every < time.Second {
			return fmt.Errorf("reapEvery %q: want a duration of at least 1s", cfg.ReapEvery)
		}
		go func() {
			t := time.NewTicker(every)
			defer t.Stop()
			for {
				select {
				case <-ctx.Done():
					return
				case <-t.C:
					if ids, err := prov.Reap(ctx, sandbox.ReapOptions{Expired: true}); err != nil {
						log.Error("sandbox.reap_failed", "error", err)
					} else if len(ids) > 0 {
						log.Info("sandbox.reaped", "sandboxes", ids)
					}
				}
			}
		}()
	}
	log.Info("listening", "socket", sock, "docker", dsock)
	return srv.ListenAndServe(ctx)
}
