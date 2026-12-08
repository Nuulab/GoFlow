package sandbox

import (
	"context"
	"strings"

	"github.com/nuulab/goflow/pkg/trace"
)

// Span attribute keys.
const (
	AttrSandboxID = "sandbox_id"
	AttrImage     = "image"
	AttrCommand   = "command"
	AttrProvider  = "sandbox_provider"
)

// startSpan starts a span for one sandbox operation: kind "internal" for
// lifecycle calls and "tool" for exec. Nothing is built when tracing is off.
func startSpan(ctx context.Context, kind trace.Kind, name, provider, id, image string, cmd []string) (context.Context, *trace.Span) {
	if !trace.Enabled(ctx) {
		return ctx, nil
	}
	attrs := map[string]any{AttrSandboxID: id, AttrProvider: provider}
	if image != "" {
		attrs[AttrImage] = image
	}
	if len(cmd) > 0 {
		attrs[AttrCommand] = strings.Join(cmd, " ")
	}
	return trace.Start(ctx, kind, name, trace.WithAttrs(attrs))
}
