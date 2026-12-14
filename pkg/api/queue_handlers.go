package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/nuulab/goflow/pkg/queue"
	"github.com/nuulab/goflow/pkg/queue/pgqueue"
)

// maxJobRecords caps how many job records the server keeps in memory; the
// oldest are dropped first.
const maxJobRecords = 10000

// Job statuses reported by the API (queue.JobStatus values).
const (
	jobPending   = string(queue.JobStatusPending)
	jobScheduled = string(queue.JobStatusScheduled)
	jobRunning   = string(queue.JobStatusRunning)
	jobCompleted = string(queue.JobStatusCompleted)
	jobFailed    = string(queue.JobStatusFailed)
)

// JobRecord represents a job exposed via the API for both UI and SDK.
type JobRecord struct {
	ID          string            `json:"id"`
	Type        string            `json:"type"`
	Name        string            `json:"name"`
	Payload     any               `json:"payload"`
	Priority    int               `json:"priority"`
	CreatedAt   time.Time         `json:"created_at"`
	RunAt       time.Time         `json:"run_at,omitzero"`
	StartedAt   time.Time         `json:"started_at,omitzero"`
	CompletedAt time.Time         `json:"completed_at,omitzero"`
	UpdatedAt   time.Time         `json:"updated_at,omitzero"`
	Attempts    int               `json:"attempts"`
	MaxRetries  int               `json:"max_retries"`
	Metadata    map[string]string `json:"metadata"`
	// Status is pending, scheduled, running, completed or failed.
	Status     string `json:"status"`
	DurationMS int64  `json:"duration_ms,omitempty"`
	WorkerID   string `json:"worker_id,omitempty"`
	Result     any    `json:"result,omitempty"`
	Error      string `json:"error,omitempty"`
}

// DLQRecord represents a dead-letter queue entry for both UI and CLI.
type DLQRecord struct {
	ID       string     `json:"id"`
	Name     string     `json:"name"`
	Job      *JobRecord `json:"job"`
	Error    string     `json:"error"`
	FailedAt time.Time  `json:"failed_at"`
	Attempts int        `json:"attempts"`
	WorkerID string     `json:"worker_id,omitempty"`
}

// EventRecord represents an event in the API event feed.
type EventRecord struct {
	ID         string         `json:"id"`
	Type       string         `json:"type"`
	JobID      string         `json:"job_id"`
	JobType    string         `json:"job_type"`
	Timestamp  time.Time      `json:"timestamp"`
	Data       map[string]any `json:"data,omitempty"`
	WorkerID   string         `json:"worker_id,omitempty"`
	Error      string         `json:"error,omitempty"`
	DurationMS int64          `json:"duration_ms,omitempty"`
}

func jobRecordFromJob(job *queue.Job, status string) *JobRecord {
	var payload any
	if len(job.Payload) > 0 {
		_ = json.Unmarshal(job.Payload, &payload)
	}
	meta := make(map[string]string, len(job.Metadata))
	for k, v := range job.Metadata {
		meta[k] = v
	}
	return &JobRecord{
		ID:         job.ID,
		Type:       job.Type,
		Name:       job.Type,
		Payload:    payload,
		Priority:   job.Priority,
		CreatedAt:  job.CreatedAt,
		RunAt:      job.RunAt,
		Attempts:   job.Attempts,
		MaxRetries: job.MaxRetries,
		Metadata:   meta,
		Status:     status,
	}
}

// putJobLocked stores rec, keeping at most maxJobRecords. Caller holds s.mu.
func (s *Server) putJobLocked(rec *JobRecord) {
	if _, ok := s.jobs[rec.ID]; !ok {
		s.jobOrder = append(s.jobOrder, rec.ID)
	}
	s.jobs[rec.ID] = rec
	if over := len(s.jobOrder) - maxJobRecords; over > 0 {
		for _, id := range s.jobOrder[:over] {
			delete(s.jobs, id)
		}
		s.jobOrder = append([]string(nil), s.jobOrder[over:]...)
	}
}

func (s *Server) removeJobLocked(id string) {
	delete(s.jobs, id)
	for i, v := range s.jobOrder {
		if v == id {
			s.jobOrder = append(s.jobOrder[:i:i], s.jobOrder[i+1:]...)
			return
		}
	}
}

func (s *Server) recordEvent(ev EventRecord) {
	if ev.ID == "" {
		ev.ID = nextID("evt")
	}
	if ev.Timestamp.IsZero() {
		ev.Timestamp = time.Now()
	}

	s.mu.Lock()
	s.events = append(s.events, ev)
	if len(s.events) > 1000 {
		s.events = append([]EventRecord(nil), s.events[len(s.events)-1000:]...)
	}
	s.mu.Unlock()

	if s.eventStore != nil {
		_ = s.eventStore.Append(context.Background(), queue.Event{
			ID:        ev.ID,
			Type:      queue.EventType(ev.Type),
			JobID:     ev.JobID,
			JobType:   ev.JobType,
			Timestamp: ev.Timestamp,
			Data:      ev.Data,
			WorkerID:  ev.WorkerID,
			Error:     ev.Error,
			Duration:  time.Duration(ev.DurationMS) * time.Millisecond,
		})
	}

	s.hub.Broadcast(recordTopicsEvent(ev))
}

func eventRecordFromQueue(e queue.Event) EventRecord {
	return EventRecord{
		ID:         e.ID,
		Type:       string(e.Type),
		JobID:      e.JobID,
		JobType:    e.JobType,
		Timestamp:  e.Timestamp,
		Data:       e.Data,
		WorkerID:   e.WorkerID,
		Error:      e.Error,
		DurationMS: e.Duration.Milliseconds(),
	}
}

// ============ Worker integration ============

// workerSource is an attached worker's stats function.
type workerSource struct {
	stats func() queue.WorkerStats
}

// AttachWorker connects a queue worker to the API: its status changes update
// job records and are recorded as events (EventStore and WebSocket), and
// GET /api/queue/stats reports its counters (workers_active, throughput,
// completed/failed totals and 24h windows). Several workers may be attached;
// their stats are summed. Call it before or after the worker starts.
func (s *Server) AttachWorker(w *queue.Worker) {
	w.OnStatus(s.RecordJobStatus)
	s.addWorkerSource(w.Stats)
}

// AttachPartitionedWorker is AttachWorker for a queue.PartitionedWorker.
func (s *Server) AttachPartitionedWorker(w *queue.PartitionedWorker) {
	w.OnStatus(s.RecordJobStatus)
	s.addWorkerSource(w.Stats)
}

// AttachBatchProcessor is AttachWorker for a queue.BatchProcessor.
func (s *Server) AttachBatchProcessor(bp *queue.BatchProcessor) {
	bp.OnStatus(s.RecordJobStatus)
	s.addWorkerSource(bp.Stats)
}

func (s *Server) addWorkerSource(stats func() queue.WorkerStats) {
	s.workersMu.Lock()
	s.workers = append(s.workers, workerSource{stats: stats})
	s.workersMu.Unlock()
}

// workerStats sums the stats of every attached worker; n is how many there are.
func (s *Server) workerStats() (agg queue.WorkerStats, n int) {
	s.workersMu.RLock()
	sources := append([]workerSource(nil), s.workers...)
	s.workersMu.RUnlock()
	for _, src := range sources {
		st := src.stats()
		agg.Workers += st.Workers
		agg.Active += st.Active
		agg.Processed += st.Processed
		agg.Completed += st.Completed
		agg.Failed += st.Failed
		agg.Retried += st.Retried
		agg.Completed24h += st.Completed24h
		agg.Failed24h += st.Failed24h
		agg.Throughput += st.Throughput
	}
	return agg, len(sources)
}

// RecordJobStatus applies a worker status change to the job records and
// records the matching event (job.started, job.completed, job.retried,
// job.dlq). AttachWorker registers it; call it directly to feed status from
// workers running elsewhere.
func (s *Server) RecordJobStatus(ev queue.StatusEvent) {
	if ev.Job == nil {
		return
	}
	ts := ev.Timestamp
	if ts.IsZero() {
		ts = time.Now()
	}
	status := string(ev.Status)
	dur := ev.Duration.Milliseconds()

	s.mu.Lock()
	rec := s.jobs[ev.Job.ID]
	if rec == nil {
		rec = jobRecordFromJob(ev.Job, status)
		s.putJobLocked(rec)
	}
	rec.Status = status
	rec.Attempts = ev.Attempts
	rec.UpdatedAt = ts
	if ev.WorkerID != "" {
		rec.WorkerID = ev.WorkerID
	}
	switch ev.Status {
	case queue.JobStatusRunning:
		s.metrics.JobsDequeued.Inc()
	case queue.JobStatusCompleted:
		s.metrics.JobsCompleted.Inc()
		s.metrics.JobDuration.Observe(float64(dur) / 1000)
	case queue.JobStatusFailed:
		s.metrics.JobsFailed.Inc()
	case queue.JobStatusPending:
		if ev.Retrying {
			s.metrics.JobsRetried.Inc()
		}
	}
	switch ev.Status {
	case queue.JobStatusRunning:
		rec.StartedAt = ts
		rec.CompletedAt = time.Time{}
	case queue.JobStatusCompleted:
		rec.CompletedAt = ts
		rec.DurationMS = dur
		rec.Error = ""
	case queue.JobStatusFailed:
		rec.CompletedAt = ts
		rec.DurationMS = dur
		rec.Error = ev.Error
		if s.dlq == nil {
			s.addMemoryDLQLocked(rec, ev, ts)
		}
	case queue.JobStatusPending:
		if ev.Retrying {
			rec.DurationMS = dur
			rec.Error = ev.Error
		}
	case queue.JobStatusScheduled:
		rec.RunAt = ev.Job.RunAt
	}
	jobType := rec.Type
	s.mu.Unlock()

	s.recordEvent(EventRecord{
		Type:       string(ev.EventType()),
		JobID:      ev.Job.ID,
		JobType:    jobType,
		Timestamp:  ts,
		WorkerID:   ev.WorkerID,
		Error:      ev.Error,
		DurationMS: dur,
		Data: map[string]any{
			"status":   status,
			"attempts": ev.Attempts,
			"retrying": ev.Retrying,
		},
	})
}

// addMemoryDLQLocked records a failed job in the in-memory DLQ (used when no
// Redis DLQ is configured). Caller holds s.mu.
func (s *Server) addMemoryDLQLocked(rec *JobRecord, ev queue.StatusEvent, ts time.Time) {
	cp := *rec
	entry := &DLQRecord{
		ID:       rec.ID,
		Name:     rec.Type,
		Job:      &cp,
		Error:    ev.Error,
		FailedAt: ts,
		Attempts: ev.Attempts,
		WorkerID: ev.WorkerID,
	}
	for i, e := range s.dlqEntries {
		if e.ID == rec.ID {
			s.dlqEntries[i] = entry
			return
		}
	}
	s.dlqEntries = append(s.dlqEntries, entry)
	if len(s.dlqEntries) > maxJobRecords {
		s.dlqEntries = append([]*DLQRecord(nil), s.dlqEntries[len(s.dlqEntries)-maxJobRecords:]...)
	}
}

// ============ Handlers ============

func (s *Server) handleQueueStats(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}

	since := time.Now().Add(-24 * time.Hour)
	var pending, scheduled, running, completed, failed, completed24h, failed24h int64
	s.mu.RLock()
	for _, j := range s.jobs {
		switch j.Status {
		case jobPending:
			pending++
		case jobScheduled:
			scheduled++
		case jobRunning:
			running++
		case jobCompleted:
			completed++
			if j.CompletedAt.After(since) {
				completed24h++
			}
		case jobFailed:
			failed++
			if j.CompletedAt.After(since) {
				failed24h++
			}
		}
	}
	dlqSize := int64(len(s.dlqEntries))
	s.mu.RUnlock()

	if s.queue != nil {
		if qLen, err := s.queue.Len(r.Context()); err == nil {
			pending = qLen
		}
		if sc, ok := s.queue.(queue.ScheduledCounter); ok {
			if n, err := sc.ScheduledLen(r.Context()); err == nil {
				scheduled = n
			}
		}
	}
	if s.dlq != nil {
		if dLen, err := s.dlq.Len(r.Context()); err == nil {
			dlqSize = dLen
		}
	}

	var workersActive int
	var throughput float64
	var retried int64
	if agg, n := s.workerStats(); n > 0 {
		workersActive = agg.Workers
		throughput = agg.Throughput
		running = int64(agg.Active)
		completed = agg.Completed
		failed = agg.Failed
		completed24h = agg.Completed24h
		failed24h = agg.Failed24h
		retried = agg.Retried
	}

	if pg, ok := s.queue.(*pgqueue.Queue); ok {
		stats, err := pg.Stats(r.Context())
		if err != nil {
			writeError(w, 502, "queue stats unavailable")
			return
		}
		pending, scheduled, running, completed, failed, dlqSize = stats.Queued, stats.Scheduled, stats.Leased, stats.Succeeded, stats.Dead, stats.Dead
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"pending":        pending,
		"scheduled":      scheduled,
		"running":        running,
		"processing":     running,
		"completed":      completed,
		"completed_24h":  completed24h,
		"failed":         failed,
		"failed_24h":     failed24h,
		"retried":        retried,
		"dlq_size":       dlqSize,
		"workers_active": workersActive,
		"throughput":     throughput,
	})
}

// EnqueueRequest is the body of POST /api/queue/enqueue.
type EnqueueRequest struct {
	Name       string            `json:"name"`
	Type       string            `json:"type"`
	Data       any               `json:"data"`
	Payload    any               `json:"payload"`
	Priority   int               `json:"priority"`
	MaxRetries int               `json:"max_retries"`
	Metadata   map[string]string `json:"metadata"`
	// DelayMS holds the job for this many milliseconds before it can run.
	DelayMS int64 `json:"delay_ms"`
}

func (s *Server) handleQueueEnqueue(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}

	var req EnqueueRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid request body")
		return
	}

	jobType := req.Name
	if jobType == "" {
		jobType = req.Type
	}
	if jobType == "" {
		writeError(w, http.StatusBadRequest, "job name or type is required")
		return
	}
	if req.DelayMS < 0 {
		writeError(w, http.StatusBadRequest, "delay_ms must not be negative")
		return
	}

	payload := req.Data
	if payload == nil {
		payload = req.Payload
	}
	if payload == nil {
		payload = map[string]any{}
	}

	maxRetries := req.MaxRetries
	if maxRetries <= 0 {
		maxRetries = 3
	}

	qJob, err := queue.NewJob(jobType, payload)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	qJob.WithPriority(req.Priority).WithMaxRetries(maxRetries)
	for k, v := range req.Metadata {
		qJob.WithMetadata(k, v)
	}
	delay := time.Duration(req.DelayMS) * time.Millisecond

	status := jobPending
	if delay > 0 {
		status = jobScheduled
	}
	rec := jobRecordFromJob(qJob, status)
	rec.Payload = payload
	if delay > 0 {
		rec.RunAt = qJob.CreatedAt.Add(delay)
	}

	// Store the record first so a fast worker's status updates apply to it.
	s.mu.Lock()
	s.putJobLocked(rec)
	s.mu.Unlock()

	if delay > 0 {
		err = queue.EnqueueDelayed(r.Context(), s.queue, qJob, delay)
	} else {
		err = s.queue.Enqueue(r.Context(), qJob)
	}
	if err != nil {
		s.mu.Lock()
		s.removeJobLocked(rec.ID)
		s.mu.Unlock()
		if errors.Is(err, queue.ErrDelayNotSupported) {
			writeError(w, http.StatusNotImplemented, "delay_ms is not supported by the configured queue")
			return
		}
		writeError(w, http.StatusInternalServerError, fmt.Sprintf("enqueue failed: %v", err))
		return
	}

	s.mu.Lock()
	s.metrics.JobsEnqueued.Inc()
	if !qJob.RunAt.IsZero() && rec.Status == jobScheduled {
		rec.RunAt = qJob.RunAt
	}
	out := *rec
	s.mu.Unlock()

	data := map[string]any{"priority": out.Priority}
	if delay > 0 {
		data["delay_ms"] = req.DelayMS
		data["run_at"] = out.RunAt
	}
	s.recordEvent(EventRecord{
		Type:    string(queue.EventJobQueued),
		JobID:   out.ID,
		JobType: out.Type,
		Data:    data,
	})

	writeJSON(w, http.StatusCreated, &out)
}

func (s *Server) handleJobs(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet:
		statusFilter := r.URL.Query().Get("status")
		limit := 0
		if lStr := r.URL.Query().Get("limit"); lStr != "" {
			if l, err := strconv.Atoi(lStr); err == nil && l > 0 {
				limit = l
			}
		}

		if pg, ok := s.queue.(*pgqueue.Queue); ok {
			rows, err := pg.Recent(r.Context(), "", statusFilter, limit)
			if err != nil {
				writeError(w, 502, "queue unavailable")
				return
			}
			result := make([]*JobRecord, 0, len(rows))
			for _, row := range rows {
				result = append(result, postgresJob(row))
			}
			writeJSON(w, 200, result)
			return
		}
		s.mu.RLock()
		result := make([]JobRecord, 0, len(s.jobOrder))
		for i := len(s.jobOrder) - 1; i >= 0; i-- {
			j := s.jobs[s.jobOrder[i]]
			if j == nil {
				continue
			}
			if statusFilter != "" && statusFilter != "all" && j.Status != statusFilter {
				continue
			}
			result = append(result, *j)
			if limit > 0 && len(result) >= limit {
				break
			}
		}
		s.mu.RUnlock()

		writeJSON(w, http.StatusOK, result)
	case http.MethodPost:
		s.handleQueueEnqueue(w, r)
	default:
		writeError(w, http.StatusMethodNotAllowed, "method not allowed")
	}
}

func (s *Server) handleJob(w http.ResponseWriter, r *http.Request) {
	path := r.URL.Path
	path = strings.TrimPrefix(path, "/api/queue/jobs/")
	path = strings.TrimPrefix(path, "/api/jobs/")
	parts := strings.Split(strings.Trim(path, "/"), "/")
	if len(parts) == 0 || parts[0] == "" {
		writeError(w, http.StatusBadRequest, "job ID required")
		return
	}

	jobID := parts[0]
	action := ""
	if len(parts) > 1 {
		action = parts[1]
	}

	switch action {
	case "":
		if r.Method != http.MethodGet {
			writeError(w, http.StatusMethodNotAllowed, "method not allowed")
			return
		}
		if pg, ok := s.queue.(*pgqueue.Queue); ok {
			rows, err := pg.Recent(r.Context(), jobID, "", 1)
			if err != nil {
				writeError(w, 502, "queue unavailable")
				return
			}
			if len(rows) == 0 {
				writeError(w, 404, "job not found")
				return
			}
			writeJSON(w, 200, postgresJob(rows[0]))
			return
		}
		s.mu.RLock()
		j, ok := s.jobs[jobID]
		var out JobRecord
		if ok {
			out = *j
		}
		s.mu.RUnlock()
		if !ok {
			writeError(w, http.StatusNotFound, "job not found")
			return
		}
		writeJSON(w, http.StatusOK, &out)

	case "retry":
		if r.Method != http.MethodPost {
			writeError(w, http.StatusMethodNotAllowed, "method not allowed")
			return
		}
		s.writeRetry(w, r.Context(), jobID, "job not found")

	default:
		writeError(w, http.StatusNotFound, "unknown job action")
	}
}

var (
	errRetryNotFound = errors.New("job not found")
	errRetryActive   = errors.New("job is still pending or running")
)

func (s *Server) writeRetry(w http.ResponseWriter, ctx context.Context, id, notFoundMsg string) {
	if pg, ok := s.queue.(*pgqueue.Queue); ok {
		if err := pg.RetryDead(ctx, id); err != nil {
			writeError(w, 409, "job is not available for retry")
			return
		}
		writeJSON(w, 200, map[string]string{"id": id, "status": "retried"})
		return
	}
	rec, err := s.retryJob(ctx, id)
	switch {
	case errors.Is(err, errRetryNotFound):
		writeError(w, http.StatusNotFound, notFoundMsg)
	case errors.Is(err, errRetryActive):
		writeError(w, http.StatusConflict, err.Error())
	case err != nil:
		writeError(w, http.StatusInternalServerError, "retry failed: "+err.Error())
	default:
		writeJSON(w, http.StatusOK, map[string]any{"status": "retried", "id": id, "job": rec})
	}
}

// retryJob re-enqueues a job found in the Redis DLQ, the in-memory DLQ or
// the job records (completed or failed jobs only). The job keeps its ID and
// its attempts are reset.
func (s *Server) retryJob(ctx context.Context, id string) (*JobRecord, error) {
	s.mu.RLock()
	var rec JobRecord
	j, hasRec := s.jobs[id]
	if hasRec {
		rec = *j
	}
	var memEntry *DLQRecord
	for _, e := range s.dlqEntries {
		if e.ID == id || (e.Job != nil && e.Job.ID == id) {
			memEntry = e
			break
		}
	}
	s.mu.RUnlock()
	if hasRec && memEntry == nil {
		switch rec.Status {
		case jobPending, jobScheduled, jobRunning:
			return nil, errRetryActive
		}
	}

	var source *JobRecord
	retried := false
	if s.dlq != nil {
		idx, entry, err := s.findRedisDLQ(ctx, id)
		if err != nil {
			return nil, err
		}
		if entry != nil {
			if err := s.dlq.Retry(ctx, s.queue, idx); err != nil {
				return nil, err
			}
			source = jobRecordFromJob(entry.Job, jobPending)
			retried = true
		}
	}

	if !retried {
		switch {
		case memEntry != nil && memEntry.Job != nil:
			source = memEntry.Job
		case hasRec:
			source = &rec
		default:
			return nil, errRetryNotFound
		}
		qJob, err := queue.NewJob(source.Type, source.Payload)
		if err != nil {
			return nil, err
		}
		qJob.ID = source.ID
		qJob.Priority = source.Priority
		qJob.MaxRetries = source.MaxRetries
		for k, v := range source.Metadata {
			qJob.WithMetadata(k, v)
		}
		if err := s.queue.Enqueue(ctx, qJob); err != nil {
			return nil, err
		}
	}

	out := s.markRetried(id, source)
	s.recordEvent(EventRecord{
		Type:    string(queue.EventJobRetried),
		JobID:   out.ID,
		JobType: out.Type,
	})
	return out, nil
}

// findRedisDLQ returns the Redis list index of the DLQ entry for job id, or
// a nil entry when there is none. DLQ.Get skips entries it cannot decode, so
// positions in its result can be lower than the real list index; the index
// is confirmed by reading single positions from there on.
func (s *Server) findRedisDLQ(ctx context.Context, id string) (int64, *queue.DLQEntry, error) {
	entries, err := s.dlq.Get(ctx, 0, -1)
	if err != nil {
		return 0, nil, err
	}
	start := -1
	for i, e := range entries {
		if e.Job != nil && e.Job.ID == id {
			start = i
			break
		}
	}
	if start < 0 {
		return 0, nil, nil
	}
	n, err := s.dlq.Len(ctx)
	if err != nil {
		return 0, nil, err
	}
	for idx := int64(start); idx < n; idx++ {
		one, err := s.dlq.Get(ctx, idx, idx)
		if err != nil {
			return 0, nil, err
		}
		if len(one) == 1 && one[0].Job != nil && one[0].Job.ID == id {
			return idx, &one[0], nil
		}
	}
	return 0, nil, nil
}

// markRetried resets the record of a re-enqueued job (creating it from
// source if needed) and drops it from the in-memory DLQ.
func (s *Server) markRetried(id string, source *JobRecord) *JobRecord {
	s.mu.Lock()
	defer s.mu.Unlock()
	j, ok := s.jobs[id]
	if !ok {
		cp := *source
		j = &cp
		s.putJobLocked(j)
	}
	j.Status = jobPending
	j.Attempts = 0
	j.Error = ""
	j.StartedAt = time.Time{}
	j.CompletedAt = time.Time{}
	j.UpdatedAt = time.Now()
	filtered := s.dlqEntries[:0]
	for _, e := range s.dlqEntries {
		if e.ID == id || (e.Job != nil && e.Job.ID == id) {
			continue
		}
		filtered = append(filtered, e)
	}
	s.dlqEntries = filtered
	out := *j
	return &out
}

func dlqRecordFromEntry(e queue.DLQEntry) *DLQRecord {
	job := jobRecordFromJob(e.Job, jobFailed)
	job.Error = e.Error
	return &DLQRecord{
		ID:       e.Job.ID,
		Name:     e.Job.Type,
		Error:    e.Error,
		FailedAt: e.FailedAt,
		Attempts: e.Attempts,
		WorkerID: e.WorkerID,
		Job:      job,
	}
}

func (s *Server) handleDLQ(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet:
		limit := 100
		if lStr := r.URL.Query().Get("limit"); lStr != "" {
			if l, err := strconv.Atoi(lStr); err == nil && l > 0 {
				limit = l
			}
		}
		if pg, ok := s.queue.(*pgqueue.Queue); ok {
			entries, err := pg.DeadJobs(r.Context(), min(limit, maxJobRecords))
			if err != nil {
				writeError(w, 502, "dead letters unavailable")
				return
			}
			result := make([]DLQRecord, 0, len(entries))
			for _, d := range entries {
				record := DLQRecord{ID: d.ID, Name: d.Type, FailedAt: d.FailedAt, Attempts: d.Attempts, Error: d.Reason, WorkerID: d.Worker}
				var job queue.Job
				if json.Unmarshal(d.Job, &job) == nil {
					record.Job = jobRecordFromJob(&job, jobFailed)
				}
				result = append(result, record)
			}
			writeJSON(w, 200, result)
			return
		}
		if s.dlq != nil {
			entries, err := s.dlq.Get(r.Context(), 0, int64(limit-1))
			if err != nil {
				writeError(w, http.StatusBadGateway, "read DLQ: "+err.Error())
				return
			}
			out := make([]*DLQRecord, 0, len(entries))
			for _, e := range entries {
				if e.Job != nil {
					out = append(out, dlqRecordFromEntry(e))
				}
			}
			writeJSON(w, http.StatusOK, out)
			return
		}

		s.mu.RLock()
		out := make([]*DLQRecord, 0, len(s.dlqEntries))
		for i := len(s.dlqEntries) - 1; i >= 0 && len(out) < limit; i-- {
			out = append(out, s.dlqEntries[i])
		}
		s.mu.RUnlock()
		writeJSON(w, http.StatusOK, out)

	case http.MethodDelete:
		if err := s.purgeDLQ(r.Context()); err != nil {
			writeError(w, http.StatusInternalServerError, "purge failed: "+err.Error())
			return
		}
		writeJSON(w, http.StatusOK, map[string]string{"status": "purged"})

	default:
		writeError(w, http.StatusMethodNotAllowed, "method not allowed")
	}
}

func (s *Server) handleDLQAction(w http.ResponseWriter, r *http.Request) {
	path := r.URL.Path
	path = strings.TrimPrefix(path, "/api/queue/dlq/")
	path = strings.TrimPrefix(path, "/api/dlq/")
	parts := strings.Split(strings.Trim(path, "/"), "/")
	if len(parts) == 0 || parts[0] == "" {
		s.handleDLQ(w, r)
		return
	}

	if r.Method != http.MethodPost {
		writeError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}

	switch parts[0] {
	case "purge":
		if err := s.purgeDLQ(r.Context()); err != nil {
			writeError(w, http.StatusInternalServerError, "purge failed: "+err.Error())
			return
		}
		writeJSON(w, http.StatusOK, map[string]string{"status": "purged"})
	case "retry-all":
		count, err := s.retryAllDLQ(r.Context())
		if err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "retry failed: " + err.Error(), "count": count})
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"status": "retried", "count": count})
	default:
		if len(parts) > 1 && parts[1] == "retry" {
			s.writeRetry(w, r.Context(), parts[0], "DLQ entry not found")
			return
		}
		writeError(w, http.StatusNotFound, "unknown DLQ action")
	}
}

func (s *Server) purgeDLQ(ctx context.Context) error {
	if pg, ok := s.queue.(*pgqueue.Queue); ok {
		return pg.PurgeDead(ctx)
	}
	var err error
	if s.dlq != nil {
		err = s.dlq.Purge(ctx)
	}
	s.mu.Lock()
	s.dlqEntries = make([]*DLQRecord, 0)
	s.mu.Unlock()
	return err
}

func (s *Server) retryAllDLQ(ctx context.Context) (int, error) {
	if pg, ok := s.queue.(*pgqueue.Queue); ok {
		rows, err := pg.DeadJobs(ctx, maxJobRecords)
		if err != nil {
			return 0, err
		}
		for i, row := range rows {
			if err := pg.RetryDead(ctx, row.ID); err != nil {
				return i, err
			}
		}
		return len(rows), nil
	}
	count := 0
	if s.dlq != nil {
		entries, err := s.dlq.Get(ctx, 0, -1)
		if err != nil {
			return 0, err
		}
		n, err := s.dlq.RetryAll(ctx, s.queue)
		// RetryAll pops from the tail of the list, i.e. the end of entries.
		for i := 0; i < n && i < len(entries); i++ {
			e := entries[len(entries)-1-i]
			if e.Job == nil {
				continue
			}
			out := s.markRetried(e.Job.ID, jobRecordFromJob(e.Job, jobPending))
			s.recordEvent(EventRecord{Type: string(queue.EventJobRetried), JobID: out.ID, JobType: out.Type})
		}
		count += n
		if err != nil {
			return count, err
		}
	}

	s.mu.RLock()
	ids := make([]string, 0, len(s.dlqEntries))
	for _, entry := range s.dlqEntries {
		ids = append(ids, entry.ID)
	}
	s.mu.RUnlock()

	for _, id := range ids {
		if _, err := s.retryJob(ctx, id); err != nil {
			if errors.Is(err, errRetryNotFound) {
				continue
			}
			return count, err
		}
		count++
	}
	return count, nil
}

func (s *Server) handleEvents(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}

	jobID := r.URL.Query().Get("job_id")
	limit := 50
	if lStr := r.URL.Query().Get("limit"); lStr != "" {
		if l, err := strconv.Atoi(lStr); err == nil && l > 0 {
			limit = l
		}
	}

	if s.eventStore != nil {
		var evts []queue.Event
		var err error
		if jobID != "" {
			evts, err = s.eventStore.GetJobEvents(r.Context(), jobID)
		} else {
			evts, err = s.eventStore.GetRecentEvents(r.Context(), int64(limit))
		}
		if err == nil {
			out := make([]EventRecord, 0, len(evts))
			for _, e := range evts {
				out = append(out, eventRecordFromQueue(e))
			}
			if len(out) > limit {
				out = out[len(out)-limit:]
			}
			writeJSON(w, http.StatusOK, out)
			return
		}
	}

	s.mu.RLock()
	out := make([]EventRecord, 0, limit)
	for i := len(s.events) - 1; i >= 0 && len(out) < limit; i-- {
		e := s.events[i]
		if jobID != "" && e.JobID != jobID {
			continue
		}
		out = append(out, e)
	}
	s.mu.RUnlock()

	writeJSON(w, http.StatusOK, out)
}

// handleQueueScheduled lists delayed jobs, soonest first:
// GET /api/queue/scheduled?limit=N. It reads the queue when it can list
// delayed jobs and otherwise falls back to the server's job records.
func (s *Server) handleQueueScheduled(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	limit := 100
	if v, err := strconv.Atoi(r.URL.Query().Get("limit")); err == nil && v > 0 {
		limit = min(v, 1000)
	}
	var out []*JobRecord
	if sl, ok := s.queue.(queue.ScheduledLister); ok {
		jobs, err := sl.ListScheduled(r.Context(), limit)
		if err != nil {
			writeError(w, http.StatusBadGateway, "list scheduled jobs: "+err.Error())
			return
		}
		out = make([]*JobRecord, 0, len(jobs))
		for _, j := range jobs {
			out = append(out, jobRecordFromJob(j, jobScheduled))
		}
	} else {
		s.mu.RLock()
		for _, j := range s.jobs {
			if j.Status == jobScheduled {
				c := *j
				out = append(out, &c)
			}
		}
		s.mu.RUnlock()
		sort.SliceStable(out, func(i, k int) bool { return out[i].RunAt.Before(out[k].RunAt) })
		if len(out) > limit {
			out = out[:limit]
		}
	}
	if out == nil {
		out = []*JobRecord{}
	}
	writeJSON(w, http.StatusOK, map[string]any{"jobs": out})
}

func postgresJob(info pgqueue.JobInfo) *JobRecord {
	record := jobRecordFromJob(info.Job, info.Status)
	record.Error = info.LastError
	record.WorkerID = info.LeasedBy
	return record
}
