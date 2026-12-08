package recorder

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/chromedp/cdproto/cdp"
	"github.com/chromedp/cdproto/network"
	"github.com/chromedp/cdproto/page"
	"github.com/chromedp/cdproto/runtime"
	"github.com/chromedp/chromedp"
)

// Options configure a recording run.
type Options struct {
	// OutDir receives the evidence (required).
	OutDir string
	// ExecPath is the Chrome or Chromium binary (default: found on PATH and
	// the usual install locations).
	ExecPath string
	// Visible shows the browser window instead of running headless.
	Visible bool
	// NoSandbox disables Chrome's sandbox (needed as root in some containers;
	// the recorder's own sandbox is the boundary then).
	NoSandbox bool
	// Width and Height of the viewport (default 1280×800).
	Width, Height int
	// StepTimeout bounds each step without its own timeout (default 15 s).
	StepTimeout time.Duration
	// Screencast settings: JPEG quality (default 60), every nth frame
	// (default 1) and the frame cap (default 3000). NoScreencast turns it off.
	FrameQuality  int
	EveryNthFrame int
	MaxFrames     int
	NoScreencast  bool
	// Flags are extra Chrome command-line flags.
	Flags map[string]any
	// Logf receives progress lines (nil: silent).
	Logf func(format string, a ...any)
}

func (o *Options) defaults() {
	if o.Width <= 0 {
		o.Width = 1280
	}
	if o.Height <= 0 {
		o.Height = 800
	}
	if o.StepTimeout <= 0 {
		o.StepTimeout = 15 * time.Second
	}
	if o.FrameQuality <= 0 || o.FrameQuality > 100 {
		o.FrameQuality = 60
	}
	if o.EveryNthFrame <= 0 {
		o.EveryNthFrame = 1
	}
	if o.Logf == nil {
		o.Logf = func(string, ...any) {}
	}
}

// Run drives a browser through the plan and writes the acceptance evidence
// to opts.OutDir. It stops at the first failing step (later steps are
// skipped, and their criteria are missing). The returned summary says
// whether every step passed and every criterion was captured; err is set
// only when the run could not happen at all (no browser, bad plan, output
// directory not writable).
func Run(ctx context.Context, plan *Plan, opts Options) (*Summary, error) {
	if plan == nil {
		return nil, errors.New("recorder: nil plan")
	}
	if err := plan.Validate(); err != nil {
		return nil, err
	}
	if opts.OutDir == "" {
		return nil, errors.New("recorder: OutDir is required")
	}
	opts.defaults()
	asm, err := NewAssembler(opts.OutDir, plan, opts.MaxFrames)
	if err != nil {
		return nil, err
	}

	allocOpts := append([]chromedp.ExecAllocatorOption{}, chromedp.DefaultExecAllocatorOptions[:]...)
	allocOpts = append(allocOpts, chromedp.WindowSize(opts.Width, opts.Height))
	if opts.ExecPath != "" {
		allocOpts = append(allocOpts, chromedp.ExecPath(opts.ExecPath))
	}
	if opts.Visible {
		allocOpts = append(allocOpts, chromedp.Flag("headless", false))
	}
	if opts.NoSandbox {
		allocOpts = append(allocOpts, chromedp.NoSandbox)
	}
	for k, v := range opts.Flags {
		allocOpts = append(allocOpts, chromedp.Flag(k, v))
	}
	allocCtx, cancelAlloc := chromedp.NewExecAllocator(ctx, allocOpts...)
	defer cancelAlloc()
	bctx, cancelBrowser := chromedp.NewContext(allocCtx)
	defer cancelBrowser()

	r := &run{plan: plan, opts: opts, asm: asm, ctx: bctx, frames: make(chan *page.EventScreencastFrame, 64)}
	if err := chromedp.Do(bctx); err != nil {
		s, _ := asm.Finish(fmt.Errorf("start browser: %w", err))
		return s, fmt.Errorf("recorder: start browser: %w", err)
	}
	if err := chromedp.Listen(bctx, r.onEvent); err != nil {
		s, _ := asm.Finish(err)
		return s, err
	}
	if err := r.enable(); err != nil {
		s, _ := asm.Finish(err)
		return s, err
	}
	var frameWG sync.WaitGroup
	if !opts.NoScreencast {
		frameWG.Add(1)
		go func() {
			defer frameWG.Done()
			r.saveFrames()
		}()
		if _, err := chromedp.Call(bctx, page.StartScreencast, page.StartScreencastParams{
			Format: page.StartScreencastFormatJpeg, Quality: ptr(int64(opts.FrameQuality)),
			MaxWidth: int64(opts.Width), MaxHeight: int64(opts.Height), EveryNthFrame: int64(opts.EveryNthFrame),
		}); err != nil {
			opts.Logf("screencast unavailable: %v", err)
		}
	}

	r.runSteps()

	if !opts.NoScreencast {
		_, _ = chromedp.Call(bctx, page.StopScreencast, cdp.Empty{})
		r.stopFrames()
		frameWG.Wait()
	}
	return asm.Finish(nil)
}

func ptr[T any](v T) *T { return &v }

type run struct {
	plan   *Plan
	opts   Options
	asm    *Assembler
	ctx    context.Context
	frames chan *page.EventScreencastFrame
	mu     sync.Mutex
	closed bool
}

func (r *run) enable() error {
	if _, err := chromedp.Call(r.ctx, network.Enable, network.EnableParams{}); err != nil {
		return fmt.Errorf("enable network: %w", err)
	}
	if _, err := chromedp.Call(r.ctx, runtime.Enable, cdp.Empty{}); err != nil {
		return fmt.Errorf("enable runtime: %w", err)
	}
	if _, err := chromedp.Call(r.ctx, page.Enable, page.EnableParams{}); err != nil {
		return fmt.Errorf("enable page: %w", err)
	}
	return nil
}

// onEvent runs on chromedp's reader goroutine: it must be fast and must not
// call the browser, so frames go to a channel for saveFrames.
func (r *run) onEvent(ev any) {
	switch e := ev.(type) {
	case *runtime.EventConsoleAPICalled:
		var parts []string
		for _, a := range e.Args {
			parts = append(parts, remoteText(a))
		}
		entry := ConsoleEntry{Time: epochMs(float64(e.Timestamp)), Level: consoleLevel(string(e.Type)), Text: strings.Join(parts, " "), Source: "console"}
		if e.StackTrace != nil && len(e.StackTrace.CallFrames) > 0 {
			entry.URL = e.StackTrace.CallFrames[0].URL
			entry.Line = e.StackTrace.CallFrames[0].LineNumber + 1
		}
		r.asm.Console(entry)
	case *runtime.EventExceptionThrown:
		if d := e.ExceptionDetails; d != nil {
			text := d.Text
			if d.Exception != nil && d.Exception.Description != "" {
				text = d.Exception.Description
			}
			r.asm.Console(ConsoleEntry{Time: epochMs(float64(e.Timestamp)), Level: "exception", Text: text, URL: d.URL, Line: d.LineNumber + 1, Source: "exception"})
		}
	case *network.EventRequestWillBeSent:
		if e.Request == nil {
			return
		}
		u := e.Request.URL
		if strings.HasPrefix(u, "data:") && len(u) > 200 {
			u = u[:200] + "…"
		}
		r.asm.RequestStarted(string(e.RequestID), e.Request.Method, u, string(e.Type), headerMap(e.Request.Headers), epochS(float64(e.WallTime)))
	case *network.EventResponseReceived:
		if e.Response == nil {
			return
		}
		r.asm.ResponseReceived(string(e.RequestID), e.Response.Status, e.Response.StatusText, e.Response.Protocol, e.Response.MimeType, e.Response.RemoteIPAddress, headerMap(e.Response.Headers), time.Time{})
	case *network.EventLoadingFinished:
		r.asm.RequestFinished(string(e.RequestID), int64(e.EncodedDataLength), time.Time{})
	case *network.EventLoadingFailed:
		r.asm.RequestFailed(string(e.RequestID), e.ErrorText, e.Canceled, time.Time{})
	case *page.EventScreencastFrame:
		r.mu.Lock()
		defer r.mu.Unlock()
		if r.closed {
			return
		}
		select {
		case r.frames <- e:
		default: // the writer is behind: drop this frame (it is still acked below)
			go r.ack(e.SessionID)
		}
	}
}

func (r *run) ack(session int64) {
	_, _ = chromedp.Call(r.ctx, page.ScreencastFrameAck, page.ScreencastFrameAckParams{SessionID: session})
}

func (r *run) saveFrames() {
	for f := range r.frames {
		at := time.Time{}
		if f.Metadata != nil && f.Metadata.Timestamp > 0 {
			at = epochS(float64(f.Metadata.Timestamp))
		}
		r.asm.Frame(f.Data, at)
		r.ack(f.SessionID)
	}
}

func (r *run) stopFrames() {
	r.mu.Lock()
	defer r.mu.Unlock()
	if !r.closed {
		r.closed = true
		close(r.frames)
	}
}

func (r *run) runSteps() {
	for i, st := range r.plan.Steps {
		n := i + 1
		r.asm.SetStep(n)
		r.opts.Logf("step %d: %s", n, st.Describe())
		start := time.Now()
		err := r.runStep(st)
		res := StepResult{Index: n, Action: st.Action, Describe: st.Describe(), Status: StatusPassed, DurationMs: time.Since(start).Milliseconds(), Criterion: st.Criterion}
		if err == nil && st.Criterion != "" {
			err = r.captureCriterion(st, n)
		}
		if err != nil {
			res.Status = StatusFailed
			res.Error = err.Error()
			if png, serr := r.screenshot(5 * time.Second); serr == nil {
				res.Screenshot = r.asm.FailureShot(n, png)
			}
			r.asm.StepDone(res)
			r.opts.Logf("step %d failed: %v", n, err)
			return
		}
		r.asm.StepDone(res)
	}
}

func (r *run) runStep(st Step) error {
	timeout := r.opts.StepTimeout
	if st.Timeout > 0 {
		timeout = time.Duration(st.Timeout)
	}
	ctx, cancel := context.WithTimeout(r.ctx, timeout)
	defer cancel()
	var err error
	switch st.Action {
	case ActionNavigate:
		err = chromedp.Do(ctx, chromedp.Navigate(r.plan.ResolveURL(st.URL)))
	case ActionClick:
		sel := chromedp.CSS(st.Selector)
		err = chromedp.Do(ctx, chromedp.WaitVisible(sel), chromedp.Click(sel))
	case ActionFill:
		sel := chromedp.CSS(st.Selector)
		err = chromedp.Do(ctx, chromedp.WaitVisible(sel))
		if err == nil {
			err = clearField(ctx, st.Selector)
		}
		if err == nil && st.Value != "" {
			err = chromedp.Do(ctx, chromedp.SendKeys(sel, st.Value))
		}
	case ActionWait:
		if st.Selector != "" {
			err = chromedp.Do(ctx, chromedp.WaitVisible(chromedp.CSS(st.Selector)))
		} else {
			select {
			case <-time.After(time.Duration(st.Duration)):
			case <-ctx.Done():
				err = ctx.Err()
			}
		}
	case ActionAssertText:
		err = r.assertText(ctx, st)
	case ActionScreenshot:
		// The capture happens in captureCriterion.
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return fmt.Errorf("timed out after %s", timeout)
	}
	return err
}

// assertText polls the element's text until it contains the expected text.
func (r *run) assertText(ctx context.Context, st Step) error {
	sel := chromedp.CSS(st.Selector)
	last := ""
	for {
		txt, err := chromedp.Run(ctx, chromedp.Text(sel))
		if err == nil {
			last = txt
			if strings.Contains(txt, st.Text) {
				return nil
			}
		}
		select {
		case <-ctx.Done():
			if last == "" {
				return fmt.Errorf("element %s not found or empty while waiting for %q", st.Selector, st.Text)
			}
			return fmt.Errorf("element %s has text %q, which does not contain %q", st.Selector, truncate(last, 200), st.Text)
		case <-time.After(100 * time.Millisecond):
		}
	}
}

const clearJS = `(function(sel){
  var e = document.querySelector(sel);
  if (!e || !('value' in e)) return false;
  e.focus();
  e.value = '';
  e.dispatchEvent(new Event('input', {bubbles: true}));
  return true;
})(%s)`

// clearField empties an input or textarea and fires an input event, so
// frameworks that track the value see the change.
func clearField(ctx context.Context, selector string) error {
	arg, _ := json.Marshal(selector)
	ok, err := chromedp.Run(ctx, chromedp.Evaluate[bool](fmt.Sprintf(clearJS, arg)))
	if err != nil {
		return err
	}
	if !ok {
		return fmt.Errorf("element %s has no value to fill", selector)
	}
	return nil
}

func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n] + "…"
}

const captionJS = `(function(text){
  var d = document.getElementById('__goflow_caption');
  if (!d) { d = document.createElement('div'); d.id = '__goflow_caption'; document.documentElement.appendChild(d); }
  d.setAttribute('style', 'position:fixed;left:0;right:0;bottom:0;z-index:2147483647;padding:10px 16px;' +
    'background:rgba(17,17,17,.88);color:#fff;font:600 15px/1.4 -apple-system,Segoe UI,Roboto,sans-serif;' +
    'border-top:3px solid #f5a623;pointer-events:none;white-space:pre-wrap');
  d.textContent = text;
  return true;
})(%s)`

const uncaptionJS = `(function(){ var d = document.getElementById('__goflow_caption'); if (d) d.remove(); return true; })()`

// captureCriterion overlays the caption on the page, takes the screenshot
// and removes the overlay.
func (r *run) captureCriterion(st Step, n int) error {
	caption := captionFor(st.Criterion, r.plan.criterionText(st.Criterion), st.Caption)
	ctx, cancel := context.WithTimeout(r.ctx, 10*time.Second)
	defer cancel()
	arg, _ := json.Marshal(caption)
	if _, err := chromedp.Run(ctx, chromedp.Evaluate[bool](fmt.Sprintf(captionJS, arg))); err != nil {
		return fmt.Errorf("caption overlay: %w", err)
	}
	png, err := chromedp.Run(ctx, chromedp.CaptureScreenshot())
	_, _ = chromedp.Run(ctx, chromedp.Evaluate[bool](uncaptionJS))
	if err != nil {
		return fmt.Errorf("screenshot: %w", err)
	}
	loc, _ := chromedp.Run(ctx, chromedp.Location())
	return r.asm.CriterionShot(st.Criterion, st.Caption, png, n, loc)
}

func (r *run) screenshot(timeout time.Duration) ([]byte, error) {
	ctx, cancel := context.WithTimeout(r.ctx, timeout)
	defer cancel()
	return chromedp.Run(ctx, chromedp.CaptureScreenshot())
}

func remoteText(o *runtime.RemoteObject) string {
	if o == nil {
		return ""
	}
	if len(o.Value) > 0 {
		var s string
		if json.Unmarshal(o.Value, &s) == nil {
			return s
		}
		return string(o.Value)
	}
	if o.UnserializableValue != "" {
		return string(o.UnserializableValue)
	}
	if o.Description != "" {
		return o.Description
	}
	return string(o.Type)
}

func consoleLevel(t string) string {
	switch t {
	case "warning":
		return "warning"
	case "error", "assert":
		return t
	case "debug", "info":
		return t
	}
	return "log"
}

func headerMap(h network.Headers) map[string]string {
	out := make(map[string]string, len(h))
	for k, v := range h {
		out[k] = fmt.Sprint(v)
	}
	return out
}

// epochMs converts milliseconds since the epoch; epochS seconds.
func epochMs(v float64) time.Time {
	if v <= 0 {
		return time.Time{}
	}
	return time.UnixMilli(int64(v))
}

func epochS(v float64) time.Time {
	if v <= 0 {
		return time.Time{}
	}
	return time.Unix(0, int64(v*1e9))
}
