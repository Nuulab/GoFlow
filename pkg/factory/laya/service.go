package laya

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"os"
	"sort"
	"sync"
	"time"
)

// Error values of an answer.
const (
	ErrModelNotLoaded = "model_not_loaded" // no prediction (no model, no rule)
	ErrEngine         = "engine_error"     // the backend failed on this call
	ErrBusy           = "busy"             // queue wait exceeded
	ErrParityFailed   = "parity_failed"    // the runtime has not passed parity
)

// Config configures a Service.
type Config struct {
	// Catalogue is the question catalogue (default: Starter()).
	Catalogue *Catalogue
	// Backend produces predictions (default: NewRulesBackend()).
	Backend Backend
	// Calibration maps a question key to its temperature, applied to the
	// backend's output before thresholds (1 or unset: none).
	Calibration map[string]float64
	// Concurrency is how many decide calls run at once (default 2), and
	// QueueWait how long a call may wait for a slot before every answer is
	// its fallback with error busy (default 2 s).
	Concurrency int
	QueueWait   time.Duration
	// Cache holds predictions by question and input hash (nil: no cache).
	Cache *Cache
	// Log receives one Decision per answer (nil: none).
	Log DecisionLog
	// ParityFailed makes every answer its fallback with error
	// parity_failed (the runtime has not reproduced the reference model).
	ParityFailed bool
	// MaxBatch bounds the states of one batch call (default 64).
	MaxBatch int
}

// Service answers decide calls against the catalogue.
type Service struct {
	cfg Config
	sem chan struct{}
}

// New returns a Service.
func New(cfg Config) *Service {
	if cfg.Catalogue == nil {
		cfg.Catalogue = Starter()
	}
	if cfg.Backend == nil {
		cfg.Backend = NewRulesBackend()
	}
	if cfg.Concurrency <= 0 {
		cfg.Concurrency = 2
	}
	if cfg.QueueWait <= 0 {
		cfg.QueueWait = 2 * time.Second
	}
	if cfg.MaxBatch <= 0 {
		cfg.MaxBatch = 64
	}
	return &Service{cfg: cfg, sem: make(chan struct{}, cfg.Concurrency)}
}

// Catalogue returns the loaded catalogue.
func (s *Service) Catalogue() *Catalogue { return s.cfg.Catalogue }

// DecideRequest is the body of POST /v1/decide.
type DecideRequest struct {
	Area    string         `json:"area"`
	Group   string         `json:"group"`
	Inputs  map[string]any `json:"inputs"`
	Context map[string]any `json:"context,omitempty"`
}

// BatchRequest is the body of POST /v1/decide/batch.
type BatchRequest struct {
	Area   string `json:"area"`
	Group  string `json:"group"`
	States []struct {
		Inputs  map[string]any `json:"inputs"`
		Context map[string]any `json:"context,omitempty"`
	} `json:"states"`
}

// Usage reports the size of the rendered state.
type Usage struct {
	InputTokens int `json:"input_tokens"`
}

// Answer is one question's routed answer.
type Answer struct {
	Type          string             `json:"type"`
	PTrue         *float64           `json:"p_true,omitempty"`
	Answer        string             `json:"answer,omitempty"`
	Probabilities map[string]float64 `json:"probabilities,omitempty"`
	Confidence    float64            `json:"confidence"`
	Threshold     any                `json:"threshold"`
	RoutedTo      string             `json:"routed_to"`
	Effective     string             `json:"effective"`
	DecisionID    string             `json:"decision_id"`
	Error         string             `json:"error,omitempty"`
	Enabled       bool               `json:"enabled"`
	Cached        bool               `json:"cached,omitempty"`
}

// DecideResponse is the answer to one state.
type DecideResponse struct {
	BatchID            string            `json:"batch_id"`
	ModelVersion       string            `json:"model_version"`
	Runtime            string            `json:"runtime"`
	QuestionSetVersion string            `json:"question_set_version"`
	LatencyMs          int64             `json:"latency_ms"`
	Usage              Usage             `json:"usage"`
	Answers            map[string]Answer `json:"answers"`
}

// BatchResponse is the answer to a batch: one response per state, in order.
type BatchResponse struct {
	Responses []*DecideResponse `json:"responses"`
}

// Decide answers every question of one group about one state.
func (s *Service) Decide(ctx context.Context, req DecideRequest) (*DecideResponse, error) {
	br := BatchRequest{Area: req.Area, Group: req.Group}
	br.States = append(br.States, struct {
		Inputs  map[string]any `json:"inputs"`
		Context map[string]any `json:"context,omitempty"`
	}{req.Inputs, req.Context})
	res, err := s.DecideBatch(ctx, br)
	if err != nil {
		return nil, err
	}
	return res.Responses[0], nil
}

// RequestError is a caller error (unknown area or group, bad input, batch
// too large); the HTTP handler answers it with 400.
type RequestError struct{ Msg string }

func (e *RequestError) Error() string { return e.Msg }

// DecideBatch answers many states of one group with one backend call.
func (s *Service) DecideBatch(ctx context.Context, req BatchRequest) (*BatchResponse, error) {
	start := time.Now()
	area, group, err := s.cfg.Catalogue.Lookup(req.Area, req.Group)
	if err != nil {
		return nil, &RequestError{err.Error()}
	}
	if len(req.States) == 0 {
		return nil, &RequestError{"states is empty"}
	}
	if len(req.States) > s.cfg.MaxBatch {
		return nil, &RequestError{fmt.Sprintf("at most %d states per batch", s.cfg.MaxBatch)}
	}
	questions := make([]*Question, 0, len(group.Questions))
	for _, k := range group.Questions {
		questions = append(questions, area.Questions[k])
	}
	states := make([]State, len(req.States))
	for i, st := range req.States {
		text, clean, err := Render(group, st.Inputs)
		if err != nil {
			var ie *InputError
			if errors.As(err, &ie) {
				return nil, &RequestError{fmt.Sprintf("state %d: %v", i, err)}
			}
			return nil, err
		}
		states[i] = State{Area: area.Area, Group: req.Group, Text: text, Inputs: clean, Questions: questions}
	}

	preds := make([]map[string]Prediction, len(states))
	cached := make([]map[string]bool, len(states))
	errCode := ""
	switch {
	case s.cfg.ParityFailed:
		errCode = ErrParityFailed
	default:
		errCode = s.predict(ctx, area, states, preds, cached)
	}

	b := s.cfg.Backend
	out := &BatchResponse{}
	var decisions []Decision
	latency := time.Since(start).Milliseconds()
	for i, st := range states {
		resp := &DecideResponse{
			BatchID:            newID(),
			ModelVersion:       b.ModelVersion(),
			Runtime:            b.Runtime(),
			QuestionSetVersion: s.cfg.Catalogue.AreaVersion(area.Area),
			LatencyMs:          latency,
			Usage:              Usage{InputTokens: estimateTokens(st.Text)},
			Answers:            map[string]Answer{},
		}
		for _, q := range questions {
			var p *Prediction
			if preds[i] != nil {
				if v, ok := preds[i][q.Key]; ok {
					p = &v
				}
			}
			ans := s.route(q, p, errCode)
			ans.Cached = cached[i] != nil && cached[i][q.Key]
			resp.Answers[q.Key] = ans
			decisions = append(decisions, Decision{
				Time: start.UTC(), BatchID: resp.BatchID, DecisionID: ans.DecisionID,
				Area: area.Area, Group: req.Group, Question: q.Key, QuestionSetVersion: resp.QuestionSetVersion,
				Runtime: resp.Runtime, ModelVersion: resp.ModelVersion, State: st.Text,
				Answer: ans, Context: req.States[i].Context,
			})
		}
		out.Responses = append(out.Responses, resp)
	}
	if s.cfg.Log != nil {
		// The log is for labelling candidates; a failed write never
		// changes an answer.
		_ = s.cfg.Log.Record(ctx, decisions)
	}
	return out, nil
}

// predict fills preds from the cache and one backend call for the rest. It
// returns an error code for the whole batch, or "".
func (s *Service) predict(ctx context.Context, area *Area, states []State, preds []map[string]Prediction, cached []map[string]bool) string {
	b := s.cfg.Backend
	var pending []State
	var pendingIdx []int
	for i, st := range states {
		preds[i] = map[string]Prediction{}
		cached[i] = map[string]bool{}
		var need []*Question
		for _, q := range st.Questions {
			if s.cfg.Cache != nil {
				if p, ok := s.cfg.Cache.get(cacheKey(b, area.Area, area.Version, q, st.Text)); ok {
					preds[i][q.Key] = p
					cached[i][q.Key] = true
					continue
				}
			}
			need = append(need, q)
		}
		if len(need) > 0 {
			sub := st
			sub.Questions = need
			pending = append(pending, sub)
			pendingIdx = append(pendingIdx, i)
		}
	}
	if len(pending) == 0 {
		return ""
	}
	// Concurrency slot with a bounded wait.
	timer := time.NewTimer(s.cfg.QueueWait)
	defer timer.Stop()
	select {
	case s.sem <- struct{}{}:
	case <-timer.C:
		return ErrBusy
	case <-ctx.Done():
		return ErrBusy
	}
	defer func() { <-s.sem }()

	res, err := safePredict(ctx, b, pending)
	if err != nil || len(res) != len(pending) {
		return ErrEngine
	}
	for j, i := range pendingIdx {
		for _, q := range pending[j].Questions {
			p, ok := res[j][q.Key]
			if !ok || !validPrediction(q, p) {
				continue
			}
			preds[i][q.Key] = p
			if s.cfg.Cache != nil {
				s.cfg.Cache.put(cacheKey(b, area.Area, area.Version, q, states[i].Text), p)
			}
		}
	}
	return ""
}

func safePredict(ctx context.Context, b Backend, states []State) (out []map[string]Prediction, err error) {
	defer func() {
		if r := recover(); r != nil {
			err = fmt.Errorf("backend panic: %v", r)
		}
	}()
	return b.Predict(ctx, states)
}

func validPrediction(q *Question, p Prediction) bool {
	if q.Type == TypeNoul {
		return !math.IsNaN(p.PTrue) && p.PTrue >= 0 && p.PTrue <= 1
	}
	if len(p.Probabilities) == 0 {
		return false
	}
	for _, o := range q.Options() {
		v := p.Probabilities[o]
		if math.IsNaN(v) || v < 0 || v > 1 {
			return false
		}
	}
	return true
}

// route turns a prediction into an answer: calibrate, pick, check the
// threshold and the enabled flag, and fall back otherwise.
func (s *Service) route(q *Question, p *Prediction, errCode string) Answer {
	ans := Answer{Type: q.Type, DecisionID: newID(), Enabled: q.Enabled, Error: errCode}
	if q.Type == TypeNoul {
		ans.Threshold = thresholdView(q)
	} else {
		ans.Threshold = q.ThresholdFor("")
	}
	if p == nil && errCode == "" {
		ans.Error = ErrModelNotLoaded
	}
	if p != nil && errCode == "" {
		temp := s.cfg.Calibration[q.Key]
		if q.Type == TypeNoul {
			pt := calibrateP(p.PTrue, temp)
			ans.PTrue = &pt
			if pt >= 0.5 {
				ans.Answer, ans.Confidence = q.Labels.True, pt
			} else {
				ans.Answer, ans.Confidence = q.Labels.False, 1-pt
			}
		} else {
			probs := calibrateChoice(p.Probabilities, q.Options(), temp)
			ans.Probabilities = probs
			for _, o := range q.Options() { // sorted, so ties pick the first
				if probs[o] > ans.Confidence {
					ans.Answer, ans.Confidence = o, probs[o]
				}
			}
		}
		ans.Confidence = round4(ans.Confidence)
	}
	if ans.Error == "" && q.Enabled && ans.Answer != "" && ans.Confidence >= q.ThresholdFor(ans.Answer) {
		ans.RoutedTo = RoutedAct
		ans.Effective = ans.Answer
		return ans
	}
	ans.RoutedTo = q.Fallback.RoutedTo
	ans.Effective = q.Fallback.Effective
	return ans
}

func thresholdView(q *Question) any {
	if len(q.Thresholds) > 0 {
		return q.Thresholds
	}
	if q.Threshold != nil {
		return *q.Threshold
	}
	return nil
}

// calibrateP applies temperature scaling to a probability: sigmoid(logit(p)/T).
func calibrateP(p, temp float64) float64 {
	if temp <= 0 || temp == 1 {
		return round4(p)
	}
	p = math.Min(math.Max(p, 1e-6), 1-1e-6)
	logit := math.Log(p/(1-p)) / temp
	return round4(1 / (1 + math.Exp(-logit)))
}

// calibrateChoice applies temperature scaling to option probabilities.
func calibrateChoice(probs map[string]float64, opts []string, temp float64) map[string]float64 {
	out := make(map[string]float64, len(opts))
	if temp <= 0 {
		temp = 1
	}
	sum := 0.0
	for _, o := range opts {
		v := math.Exp(math.Log(math.Max(probs[o], 1e-9)) / temp)
		out[o] = v
		sum += v
	}
	for _, o := range opts {
		out[o] = round4(out[o] / sum)
	}
	return out
}

func round4(v float64) float64 { return math.Round(v*10000) / 10000 }

func estimateTokens(s string) int { return (len(s) + 3) / 4 }

func newID() string {
	var b [16]byte
	_, _ = rand.Read(b[:])
	return hex.EncodeToString(b[:])
}

// ---------- decision log ----------

// Decision is one logged answer (a laya_decision row candidate).
type Decision struct {
	Time               time.Time      `json:"time"`
	BatchID            string         `json:"batch_id"`
	DecisionID         string         `json:"decision_id"`
	Area               string         `json:"area"`
	Group              string         `json:"group"`
	Question           string         `json:"question"`
	QuestionSetVersion string         `json:"question_set_version"`
	Runtime            string         `json:"runtime"`
	ModelVersion       string         `json:"model_version"`
	State              string         `json:"state"`
	Answer             Answer         `json:"answer"`
	Context            map[string]any `json:"context,omitempty"`
}

// DecisionLog records decisions (for example spooled as JSONL for the
// runner to post).
type DecisionLog interface {
	Record(ctx context.Context, ds []Decision) error
}

// JSONLLog appends decisions to a JSONL file, one per line.
type JSONLLog struct {
	mu   sync.Mutex
	path string
}

// NewJSONLLog returns a log that appends to path (created mode 0600).
func NewJSONLLog(path string) *JSONLLog { return &JSONLLog{path: path} }

func (l *JSONLLog) Record(ctx context.Context, ds []Decision) error {
	if len(ds) == 0 {
		return nil
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	f, err := os.OpenFile(l.path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		return err
	}
	defer f.Close()
	enc := json.NewEncoder(f)
	for _, d := range ds {
		if err := enc.Encode(d); err != nil {
			return err
		}
	}
	return nil
}

// MemoryLog keeps decisions in memory (tests, embedding).
type MemoryLog struct {
	mu        sync.Mutex
	Decisions []Decision
}

func (l *MemoryLog) Record(ctx context.Context, ds []Decision) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.Decisions = append(l.Decisions, ds...)
	return nil
}

// ---------- catalogue view ----------

// CatalogueView is the body of GET /v1/catalogue.
type CatalogueView struct {
	Version string     `json:"question_set_version"`
	Areas   []AreaView `json:"areas"`
}

// AreaView describes one loaded area.
type AreaView struct {
	Area      string                  `json:"area"`
	Version   int                     `json:"version"`
	Owner     string                  `json:"owner"`
	Groups    map[string][]string     `json:"groups"`
	Questions map[string]QuestionView `json:"questions"`
}

// QuestionView describes one question's routing settings.
type QuestionView struct {
	Type      string   `json:"type"`
	Options   []string `json:"options"`
	Threshold any      `json:"threshold"`
	Enabled   bool     `json:"enabled"`
	Fallback  Fallback `json:"fallback"`
	UsedBy    string   `json:"used_by"`
}

// View returns the catalogue description.
func (c *Catalogue) View() CatalogueView {
	v := CatalogueView{Version: c.Version()}
	names := make([]string, 0, len(c.Areas))
	for n := range c.Areas {
		names = append(names, n)
	}
	sort.Strings(names)
	for _, n := range names {
		a := c.Areas[n]
		av := AreaView{Area: a.Area, Version: a.Version, Owner: a.Owner, Groups: map[string][]string{}, Questions: map[string]QuestionView{}}
		for g, grp := range a.Groups {
			av.Groups[g] = grp.Questions
		}
		for k, q := range a.Questions {
			th := thresholdView(q)
			av.Questions[k] = QuestionView{Type: q.Type, Options: q.Options(), Threshold: th, Enabled: q.Enabled, Fallback: q.Fallback, UsedBy: q.UsedBy}
		}
		v.Areas = append(v.Areas, av)
	}
	return v
}
