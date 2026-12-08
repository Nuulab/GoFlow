// Command receipt-only is adoption path 1, "take one piece": it uses only the
// factory's QA receipt functions to sign a receipt for one head commit and
// verify it offline, the way a CI job, a deploy gate or an auditor would.
//
//	go run ./playbooks/factory/examples/receipt-only
//	go run ./playbooks/factory/examples/receipt-only -key ./receipt.ed25519 -out receipt.json
//
// The functions live in the root package github.com/nuulab/goflow/pkg/factory
// today (Signer, VerifyReceipt, ReceiptStatement, CanonicalJSON); the
// standalone pkg/factory/receipt package keeps the same format.
package main

import (
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"time"

	"github.com/nuulab/goflow/pkg/factory"
)

func main() {
	keyPath := flag.String("key", "", "PKCS#8 PEM Ed25519 key; created if missing (default: a temporary key)")
	out := flag.String("out", "", "also write the signed receipt JSON here")
	flag.Parse()
	if err := run(os.Stdout, *keyPath, *out); err != nil {
		fmt.Fprintln(os.Stderr, "receipt-only:", err)
		os.Exit(1)
	}
}

func run(w io.Writer, keyPath, out string) error {
	if keyPath == "" {
		dir, err := os.MkdirTemp("", "goflow-receipt-")
		if err != nil {
			return err
		}
		defer os.RemoveAll(dir)
		keyPath = filepath.Join(dir, "receipt.ed25519")
	}
	signer, err := factory.LoadOrCreateSigner(keyPath)
	if err != nil {
		return err
	}
	info := signer.Info()
	fmt.Fprintf(w, "key      %s (%s)\n", info.KeyID, info.Algorithm)

	// 1. The QA gate ran the checks at one head commit; record what each found.
	head := "8d41e07c2b9a6f5e4d3c2b1a0f9e8d7c6b5a4f3e"
	r := &factory.Receipt{
		ID:        "rcpt-0001",
		MissionID: "mission-0001",
		Repo:      "acme/app",
		Branch:    "factory/GF-12-1",
		HeadSHA:   head,
		Checks: []factory.CheckResult{
			{Name: "vet", Status: factory.CheckPass, DurationMs: 812, OutputTail: ""},
			{Name: "test", Status: factory.CheckPass, DurationMs: 1520, OutputTail: "ok  github.com/acme/app 1.2s"},
		},
		Verdict:   factory.VerdictPass,
		CreatedAt: time.Date(2026, 12, 7, 10, 0, 0, 0, time.UTC),
	}

	// 2. Sign: Ed25519 over the domain tag and the canonical JSON.
	if err := signer.Sign(r); err != nil {
		return err
	}
	stmt, err := factory.ReceiptStatement(r)
	if err != nil {
		return err
	}
	fmt.Fprintf(w, "signed   %d-byte statement, signature %.16s…\n", len(stmt), r.Signature)
	if out != "" {
		b, _ := json.MarshalIndent(r, "", "  ")
		if err := os.WriteFile(out, append(b, '\n'), 0o644); err != nil {
			return err
		}
		fmt.Fprintf(w, "wrote    %s\n", out)
	}

	// 3. Verify offline with the public key only, then for the exact head.
	if err := factory.VerifyReceipt(r, signer.PublicKey()); err != nil {
		return fmt.Errorf("a fresh receipt must verify: %w", err)
	}
	fmt.Fprintln(w, "verify   ok: signature")
	if err := signer.VerifyFor(r, head); err != nil {
		return fmt.Errorf("a fresh receipt must verify for its head: %w", err)
	}
	fmt.Fprintln(w, "verify   ok: head", head[:12])

	// 4. What a verifier refuses.
	refusals := []struct {
		what string
		err  error
		want error
	}{
		{"another head (stale)", signer.VerifyFor(r, "0000000000000000000000000000000000000000"), factory.ErrReceiptStale},
		{"a relabelled verdict", tamper(r, func(c *factory.Receipt) { c.Checks[1].Status = factory.CheckFail; c.Verdict = factory.VerdictFail }, signer), factory.ErrReceiptBadSig},
		{"another key", otherKey(r), factory.ErrReceiptUnknownKey},
	}
	for _, x := range refusals {
		if !errors.Is(x.err, x.want) {
			return fmt.Errorf("%s: got %v, want %v", x.what, x.err, x.want)
		}
		fmt.Fprintf(w, "refused  %-22s %v\n", x.what+":", x.err)
	}
	return nil
}

// tamper edits a copy of r after signing and verifies it.
func tamper(r *factory.Receipt, edit func(*factory.Receipt), s *factory.Signer) error {
	c := *r
	c.Checks = append([]factory.CheckResult(nil), r.Checks...)
	edit(&c)
	return factory.VerifyReceipt(&c, s.PublicKey())
}

// otherKey verifies r against a key that did not sign it.
func otherKey(r *factory.Receipt) error {
	dir, err := os.MkdirTemp("", "goflow-receipt-other-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(dir)
	other, err := factory.LoadOrCreateSigner(filepath.Join(dir, "k"))
	if err != nil {
		return err
	}
	return factory.VerifyReceipt(r, other.PublicKey())
}
