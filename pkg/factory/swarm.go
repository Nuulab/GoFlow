package factory

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/nuulab/goflow/pkg/tools"
)

// SwarmPeer represents one peer agent participating in a mission swarm.
type SwarmPeer struct {
	ID        string    `json:"id"`
	Role      string    `json:"role"` // e.g. explorer, architect, implementer, debugger, reviewer
	Write     bool      `json:"write"`
	SpawnedBy string    `json:"spawned_by,omitempty"`
	Objective string    `json:"objective,omitempty"`
	Status    string    `json:"status"` // active, done
	CreatedAt time.Time `json:"created_at"`
}

// SwarmMessage is a peer-to-peer message posted on the SwarmBoard.
type SwarmMessage struct {
	Seq       int       `json:"seq"`
	Round     int       `json:"round"`
	From      string    `json:"from"`
	Role      string    `json:"role"`
	Kind      string    `json:"kind"` // finding, critique, proposal, decision, update
	Content   string    `json:"content"`
	CreatedAt time.Time `json:"created_at"`
}

// SwarmProposal is an approach proposed by a peer and voted on by the swarm.
type SwarmProposal struct {
	ID        string            `json:"id"`
	Author    string            `json:"author"`
	Summary   string            `json:"summary"`
	Votes     map[string]string `json:"votes"` // peerID -> approve | reject | abstain
	CreatedAt time.Time         `json:"created_at"`
}

// SwarmSubtask is a unit of work dynamically created and claimed by peers.
type SwarmSubtask struct {
	ID        string `json:"id"`
	Title     string `json:"title"`
	CreatedBy string `json:"created_by"`
	ClaimedBy string `json:"claimed_by,omitempty"`
	Status    string `json:"status"` // open, claimed, done
}

// SwarmSummary captures the complete collaboration record on a Mission.
type SwarmSummary struct {
	Rounds          int             `json:"rounds"`
	Peers           []SwarmPeer     `json:"peers"`
	Messages        []SwarmMessage  `json:"messages"`
	Proposals       []SwarmProposal `json:"proposals,omitempty"`
	Subtasks        []SwarmSubtask  `json:"subtasks,omitempty"`
	WinningProposal string          `json:"winning_proposal,omitempty"`
	Converged       bool            `json:"converged"`
}

// SwarmPeerOutput is the JSON response from one peer turn.
type SwarmPeerOutput struct {
	Summary         string `json:"summary"`
	Approach        string `json:"approach,omitempty"`
	Vote            string `json:"vote,omitempty"`
	ReadyToConverge bool   `json:"ready_to_converge"`
}

// SwarmBoard is the thread-safe shared collaboration board for peer-to-peer agents.
type SwarmBoard struct {
	mu         sync.Mutex
	maxPeers   int
	allowSpawn bool
	peers      []SwarmPeer
	messages   []SwarmMessage
	proposals  []SwarmProposal
	subtasks   []SwarmSubtask
	onSpawn    func(SwarmPeer)
	onMessage  func(SwarmMessage)
}

func newSwarmBoard(cfg SwarmConfig, onSpawn func(SwarmPeer), onMessage func(SwarmMessage)) *SwarmBoard {
	maxPeers := cfg.MaxPeers
	if maxPeers <= 0 {
		maxPeers = 6
	}
	allowSpawn := true
	if cfg.AllowDynamicSpawn != nil {
		allowSpawn = *cfg.AllowDynamicSpawn
	}
	return &SwarmBoard{
		maxPeers:   maxPeers,
		allowSpawn: allowSpawn,
		onSpawn:    onSpawn,
		onMessage:  onMessage,
	}
}

func (b *SwarmBoard) addPeer(role string, write bool, spawnedBy, objective string) (SwarmPeer, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if len(b.peers) >= b.maxPeers {
		return SwarmPeer{}, fmt.Errorf("swarm max_peers limit (%d) reached", b.maxPeers)
	}
	peer := SwarmPeer{
		ID:        fmt.Sprintf("peer-%d", len(b.peers)+1),
		Role:      strings.TrimSpace(role),
		Write:     write,
		SpawnedBy: spawnedBy,
		Objective: strings.TrimSpace(objective),
		Status:    "active",
		CreatedAt: time.Now().UTC(),
	}
	if peer.Role == "" {
		peer.Role = "specialist"
	}
	b.peers = append(b.peers, peer)
	if b.onSpawn != nil {
		b.onSpawn(peer)
	}
	return peer, nil
}

func (b *SwarmBoard) post(round int, from, role, kind, content string) SwarmMessage {
	b.mu.Lock()
	msg := SwarmMessage{
		Seq:       len(b.messages) + 1,
		Round:     round,
		From:      from,
		Role:      role,
		Kind:      firstNonEmpty(kind, "update"),
		Content:   strings.TrimSpace(content),
		CreatedAt: time.Now().UTC(),
	}
	b.messages = append(b.messages, msg)
	b.mu.Unlock()
	if b.onMessage != nil {
		b.onMessage(msg)
	}
	return msg
}

func (b *SwarmBoard) propose(author, summary string) SwarmProposal {
	b.mu.Lock()
	defer b.mu.Unlock()
	p := SwarmProposal{
		ID:        fmt.Sprintf("prop-%d", len(b.proposals)+1),
		Author:    author,
		Summary:   strings.TrimSpace(summary),
		Votes:     map[string]string{author: "approve"},
		CreatedAt: time.Now().UTC(),
	}
	b.proposals = append(b.proposals, p)
	return p
}

func (b *SwarmBoard) vote(peerID, proposalID, decision string) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	for i := range b.proposals {
		if b.proposals[i].ID == proposalID || (proposalID == "" && i == len(b.proposals)-1) {
			if b.proposals[i].Votes == nil {
				b.proposals[i].Votes = map[string]string{}
			}
			b.proposals[i].Votes[peerID] = strings.ToLower(strings.TrimSpace(decision))
			return nil
		}
	}
	return fmt.Errorf("proposal %q not found", proposalID)
}

func (b *SwarmBoard) createSubtask(author, title string) SwarmSubtask {
	b.mu.Lock()
	defer b.mu.Unlock()
	st := SwarmSubtask{
		ID:        fmt.Sprintf("sub-%d", len(b.subtasks)+1),
		Title:     strings.TrimSpace(title),
		CreatedBy: author,
		Status:    "open",
	}
	b.subtasks = append(b.subtasks, st)
	return st
}

func (b *SwarmBoard) claimSubtask(peerID, subtaskID string) (SwarmSubtask, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	for i := range b.subtasks {
		if b.subtasks[i].ID == subtaskID {
			if b.subtasks[i].ClaimedBy != "" && b.subtasks[i].ClaimedBy != peerID {
				return SwarmSubtask{}, fmt.Errorf("subtask %s already claimed by %s", subtaskID, b.subtasks[i].ClaimedBy)
			}
			b.subtasks[i].ClaimedBy = peerID
			b.subtasks[i].Status = "claimed"
			return b.subtasks[i], nil
		}
	}
	return SwarmSubtask{}, fmt.Errorf("subtask %q not found", subtaskID)
}

func (b *SwarmBoard) snapshotText() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	var sb strings.Builder
	sb.WriteString("Swarm Peers:\n")
	for _, p := range b.peers {
		fmt.Fprintf(&sb, "- %s (role=%s, write=%v, spawned_by=%s): %s\n", p.ID, p.Role, p.Write, p.SpawnedBy, p.Objective)
	}
	if len(b.proposals) > 0 {
		sb.WriteString("\nProposals:\n")
		for _, pr := range b.proposals {
			approvals := 0
			for _, v := range pr.Votes {
				if v == "approve" {
					approvals++
				}
			}
			fmt.Fprintf(&sb, "- %s by %s (approvals=%d/%d): %s\n", pr.ID, pr.Author, approvals, len(b.peers), pr.Summary)
		}
	}
	if len(b.subtasks) > 0 {
		sb.WriteString("\nSubtasks:\n")
		for _, st := range b.subtasks {
			fmt.Fprintf(&sb, "- %s [%s, claimed_by=%s]: %s\n", st.ID, st.Status, st.ClaimedBy, st.Title)
		}
	}
	if len(b.messages) > 0 {
		sb.WriteString("\nRecent Board Messages:\n")
		start := 0
		if len(b.messages) > 20 {
			start = len(b.messages) - 20
		}
		for _, m := range b.messages[start:] {
			fmt.Fprintf(&sb, "[r%d #%d %s/%s (%s)]: %s\n", m.Round, m.Seq, m.From, m.Role, m.Kind, m.Content)
		}
	}
	return sb.String()
}

func (b *SwarmBoard) winningProposal(threshold float64) (string, bool) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if len(b.proposals) == 0 || len(b.peers) == 0 {
		return "", false
	}
	bestID := ""
	bestApprovals := 0
	for _, pr := range b.proposals {
		approvals := 0
		for _, v := range pr.Votes {
			if v == "approve" {
				approvals++
			}
		}
		if approvals > bestApprovals {
			bestApprovals = approvals
			bestID = pr.ID
		}
	}
	ratio := float64(bestApprovals) / float64(len(b.peers))
	return bestID, ratio >= threshold
}

func (b *SwarmBoard) listPeers() []SwarmPeer {
	b.mu.Lock()
	defer b.mu.Unlock()
	return append([]SwarmPeer(nil), b.peers...)
}

func (b *SwarmBoard) summary(rounds int, winning string, converged bool) *SwarmSummary {
	b.mu.Lock()
	defer b.mu.Unlock()
	return &SwarmSummary{
		Rounds:          rounds,
		Peers:           append([]SwarmPeer(nil), b.peers...),
		Messages:        append([]SwarmMessage(nil), b.messages...),
		Proposals:       append([]SwarmProposal(nil), b.proposals...),
		Subtasks:        append([]SwarmSubtask(nil), b.subtasks...),
		WinningProposal: winning,
		Converged:       converged,
	}
}

func (b *SwarmBoard) registerTools(reg *tools.Registry, peer SwarmPeer, round int) {
	_ = reg.Register(tools.Build("board_read").
		Description("Read the shared SwarmBoard: active peers, proposals, subtasks, and recent messages").
		Handler(func(_ context.Context, _ string) (string, error) {
			return b.snapshotText(), nil
		}).Create())

	_ = reg.Register(tools.Build("board_post").
		Description("Post a finding, critique, or update to the shared SwarmBoard").
		Param("content", "string", "Message content").
		OptionalParam("kind", "string", "finding, critique, proposal, decision, or update").
		Handler(func(_ context.Context, input string) (string, error) {
			var p struct {
				Content string `json:"content"`
				Kind    string `json:"kind"`
			}
			if err := json.Unmarshal([]byte(input), &p); err != nil {
				p.Content = strings.TrimSpace(input)
			}
			msg := b.post(round, peer.ID, peer.Role, p.Kind, p.Content)
			return fmt.Sprintf("posted #%d", msg.Seq), nil
		}).Create())

	_ = reg.Register(tools.Build("propose_approach").
		Description("Submit a concrete technical approach proposal to the SwarmBoard for peer voting").
		Param("summary", "string", "Concise approach summary").
		Handler(func(_ context.Context, input string) (string, error) {
			var p struct {
				Summary string `json:"summary"`
			}
			if err := json.Unmarshal([]byte(input), &p); err != nil {
				p.Summary = strings.TrimSpace(input)
			}
			pr := b.propose(peer.ID, p.Summary)
			b.post(round, peer.ID, peer.Role, "proposal", fmt.Sprintf("%s: %s", pr.ID, pr.Summary))
			return pr.ID, nil
		}).Create())

	_ = reg.Register(tools.Build("vote_proposal").
		Description("Vote on a proposal on the SwarmBoard (approve, reject, abstain)").
		Param("decision", "string", "approve, reject, or abstain").
		OptionalParam("proposal_id", "string", "Proposal ID (defaults to latest)").
		Handler(func(_ context.Context, input string) (string, error) {
			var p struct {
				ProposalID string `json:"proposal_id"`
				Decision   string `json:"decision"`
			}
			if err := json.Unmarshal([]byte(input), &p); err != nil {
				p.Decision = strings.TrimSpace(input)
			}
			if err := b.vote(peer.ID, p.ProposalID, p.Decision); err != nil {
				return "", err
			}
			return "recorded vote: " + p.Decision, nil
		}).Create())

	_ = reg.Register(tools.Build("create_subtask").
		Description("Split work by posting a subtask on the SwarmBoard").
		Param("title", "string", "Subtask description").
		Handler(func(_ context.Context, input string) (string, error) {
			var p struct {
				Title string `json:"title"`
			}
			if err := json.Unmarshal([]byte(input), &p); err != nil {
				p.Title = strings.TrimSpace(input)
			}
			st := b.createSubtask(peer.ID, p.Title)
			return st.ID, nil
		}).Create())

	_ = reg.Register(tools.Build("claim_subtask").
		Description("Claim an open subtask from the SwarmBoard").
		Param("subtask_id", "string", "Subtask ID").
		Handler(func(_ context.Context, input string) (string, error) {
			var p struct {
				SubtaskID string `json:"subtask_id"`
			}
			if err := json.Unmarshal([]byte(input), &p); err != nil {
				p.SubtaskID = strings.TrimSpace(input)
			}
			st, err := b.claimSubtask(peer.ID, p.SubtaskID)
			if err != nil {
				return "", err
			}
			return "claimed " + st.ID + ": " + st.Title, nil
		}).Create())

	if b.allowSpawn {
		_ = reg.Register(tools.Build("spawn_peer").
			Description("Dynamically spawn a specialist peer agent to join the swarm").
			Param("role", "string", "Specialist role (e.g. debugger, security, tester, implementer)").
			Param("objective", "string", "What this peer should investigate or solve").
			OptionalParam("write", "boolean", "Whether this peer may edit workspace files").
			Handler(func(_ context.Context, input string) (string, error) {
				var p struct {
					Role      string `json:"role"`
					Objective string `json:"objective"`
					Write     bool   `json:"write"`
				}
				if err := json.Unmarshal([]byte(input), &p); err != nil {
					return "", err
				}
				spawned, err := b.addPeer(p.Role, p.Write, peer.ID, p.Objective)
				if err != nil {
					return "", err
				}
				b.post(round, peer.ID, peer.Role, "update", fmt.Sprintf("spawned %s (%s): %s", spawned.ID, spawned.Role, spawned.Objective))
				return spawned.ID, nil
			}).Create())
	}
}

// stageSwarm runs decentralized peer-to-peer swarm collaboration inside an Agent Harness.
func (f *Factory) stageSwarm(ctx context.Context, rc *runCtx) (stageOutcome, error) {
	m, p, wo := rc.mission, rc.project, rc.wo

	sc := SwarmConfig{
		InitialRoles:       []string{"explorer", "architect", "implementer"},
		MaxPeers:           6,
		MaxRounds:          4,
		ConsensusThreshold: 0.5,
	}
	if p.Settings.Swarm != nil {
		if len(p.Settings.Swarm.InitialRoles) > 0 {
			sc.InitialRoles = p.Settings.Swarm.InitialRoles
		}
		if p.Settings.Swarm.MaxPeers > 0 {
			sc.MaxPeers = p.Settings.Swarm.MaxPeers
		}
		if p.Settings.Swarm.MaxRounds > 0 {
			sc.MaxRounds = p.Settings.Swarm.MaxRounds
		}
		if p.Settings.Swarm.ConsensusThreshold > 0 {
			sc.ConsensusThreshold = p.Settings.Swarm.ConsensusThreshold
		}
		sc.AllowDynamicSpawn = p.Settings.Swarm.AllowDynamicSpawn
	}

	board := newSwarmBoard(sc,
		func(peer SwarmPeer) {
			f.emit(EventSwarmPeerSpawned, p.ID, wo.ID, m.ID, peer)
		},
		func(msg SwarmMessage) {
			f.emit(EventSwarmMessage, p.ID, wo.ID, m.ID, msg)
		},
	)

	for _, role := range sc.InitialRoles {
		canWrite := role == "implementer" || role == "coder" || role == "dev" || role == "fixer"
		_, _ = board.addPeer(role, canWrite, "system", fmt.Sprintf("Initial %s peer for %s", role, wo.Key))
	}

	harness := NewHarness(m.Workspace, m.BaseSHA, p.Settings.Harness, p.Settings.Checks)
	if fb := stringOf(rc.state, kFeedback); fb != "" {
		board.post(0, "system", "gate", "critique", "Previous gate failure:\n"+fb)
	}

	var (
		roundsRun  int
		converged  bool
		winningID  string
		lastChecks string
		stopReason = "max_rounds"
	)

	for round := 1; round <= sc.MaxRounds; round++ {
		if budget := harness.CheckBudget(); budget != "" {
			stopReason = budget
			break
		}
		roundsRun = round
		roundStart := time.Now()
		peers := board.listPeers()

		// Split read-only peers (run concurrently) and write-capable peers (run sequentially so edits don't collide).
		var readPeers, writePeers []SwarmPeer
		for _, peer := range peers {
			if peer.Write {
				writePeers = append(writePeers, peer)
			} else {
				readPeers = append(readPeers, peer)
			}
		}

		runPeer := func(peer SwarmPeer) (SwarmPeerOutput, int, error) {
			reg, err := harness.Tools(peer.Write, p.Settings.ShellAllow)
			if err != nil {
				return SwarmPeerOutput{}, 0, err
			}
			board.registerTools(reg, peer, round)

			var pb strings.Builder
			pb.WriteString(missionHeader(p, m, m.Workspace))
			fmt.Fprintf(&pb, "Execution mode: swarm (round %d/%d)\nPeer ID: %s\nPeer role: %s\nWrite access: %v\n",
				round, sc.MaxRounds, peer.ID, peer.Role, peer.Write)
			if peer.Objective != "" {
				fmt.Fprintf(&pb, "Objective: %s\n", peer.Objective)
			}
			pb.WriteString("\n" + workOrderBlock(wo))
			pb.WriteString("\nCurrent SwarmBoard:\n" + board.snapshotText() + "\n")
			if lastChecks != "" {
				pb.WriteString("\nBack-pressure check feedback:\n" + lastChecks + "\n")
			}

			res, err := f.runAgentWithTools(ctx, p, m.Workspace, reg, agentTask{
				Role:        RoleSwarmPeer,
				Prompt:      pb.String(),
				Write:       peer.Write,
				ExtraSystem: fmt.Sprintf("Swarm peer identity: %s (specialist role: %s).", peer.ID, peer.Role),
			})
			toks := 0
			if res != nil {
				f.addUsage(ctx, m.ID, res.Usage.InputTokens, res.Usage.OutputTokens)
				harness.RecordTokens(res.Usage.InputTokens, res.Usage.OutputTokens)
				toks = res.Usage.InputTokens + res.Usage.OutputTokens
			}
			if err != nil {
				return SwarmPeerOutput{}, toks, err
			}
			out, err := decodeOutput[SwarmPeerOutput](res)
			if err != nil {
				return SwarmPeerOutput{}, toks, err
			}
			if strings.TrimSpace(out.Summary) != "" {
				board.post(round, peer.ID, peer.Role, "update", out.Summary)
			}
			if strings.TrimSpace(out.Approach) != "" {
				board.propose(peer.ID, out.Approach)
			}
			if strings.TrimSpace(out.Vote) != "" {
				_ = board.vote(peer.ID, "", out.Vote)
			}
			return out, toks, nil
		}

		// Run read-only peers in parallel for exploratory research & debate.
		var (
			wg        sync.WaitGroup
			peerMu    sync.Mutex
			firstErr  error
			roundToks int
			readyCnt  int
		)
		for _, peer := range readPeers {
			wg.Add(1)
			go func(pr SwarmPeer) {
				defer wg.Done()
				out, toks, err := runPeer(pr)
				peerMu.Lock()
				defer peerMu.Unlock()
				roundToks += toks
				if err != nil && firstErr == nil {
					firstErr = err
					return
				}
				if out.ReadyToConverge {
					readyCnt++
				}
			}(peer)
		}
		wg.Wait()
		if firstErr != nil {
			return stageOutcome{}, firstErr
		}

		// Pick up any newly spawned write peers too before executing workspace edits.
		for _, peer := range board.listPeers() {
			if !peer.Write {
				continue
			}
			already := false
			for _, wp := range writePeers {
				if wp.ID == peer.ID {
					already = true
					break
				}
			}
			if !already {
				writePeers = append(writePeers, peer)
			}
		}

		for _, peer := range writePeers {
			out, toks, err := runPeer(peer)
			roundToks += toks
			if err != nil {
				return stageOutcome{}, err
			}
			if out.ReadyToConverge {
				readyCnt++
			}
		}

		verdict := harness.Evaluate(ctx, round, fmt.Sprintf("swarm round %d (%d peers)", round, len(board.listPeers())), roundToks, time.Since(roundStart))
		f.emit(EventHarnessIteration, p.ID, wo.ID, m.ID, verdict.Iteration)

		win, hasConsensus := board.winningProposal(sc.ConsensusThreshold)
		if win != "" {
			winningID = win
		}

		// Converge once harness back-pressure passes AND either consensus or majority readiness is reached.
		totalPeers := len(board.listPeers())
		diff := diffStatsFrom(ctx, m.Workspace, m.BaseSHA, true)
		if verdict.Iteration.Passed && diff.FilesChanged > 0 && (hasConsensus || readyCnt*2 >= totalPeers) {
			converged = true
			stopReason = "swarm_converged"
			break
		}
		lastChecks = verdict.Feedback
		if verdict.Feedback != "" {
			board.post(round, "system", "harness", "critique", "Back-pressure check failed:\n"+verdict.Feedback)
		}
		if verdict.Stalled {
			stopReason = "swarm_stalled"
			break
		}
	}

	commitMsg := fmt.Sprintf("%s: %s\n\nSwarm converged across %d round(s) with %d peer(s).\n\nFactory-Work-Order: %s\nFactory-Mission: %s\nFactory-Role: swarm",
		wo.Key, wo.Title, roundsRun, len(board.listPeers()), wo.Key, m.Key)
	head, changed, err := commitAll(ctx, m.Workspace, commitMsg)
	if err != nil {
		return stageOutcome{}, fmt.Errorf("commit: %w", err)
	}

	summary := board.summary(roundsRun, winningID, converged)
	report := harness.Report(ctx, ModeSwarm, converged, stopReason)
	diffStats := report.DiffStats
	if err := f.updateMission(ctx, m.ID, func(mm *Mission) error {
		mm.HeadSHA = head
		mm.SwarmSummary = summary
		mm.HarnessReport = report
		mm.DiffStats = &diffStats
		return nil
	}); err != nil {
		return stageOutcome{}, err
	}
	f.emit(EventSwarmConverged, p.ID, wo.ID, m.ID, summary)

	ahead := head != "" && m.BaseSHA != "" && head != m.BaseSHA
	if !changed && !ahead {
		return stageOutcome{
			passed:   false,
			summary:  fmt.Sprintf("swarm ended after %d round(s) with no workspace changes", roundsRun),
			feedback: firstNonEmpty(lastChecks, "Swarm peers must apply workspace edits before convergence."),
		}, nil
	}
	if !converged {
		return stageOutcome{
			passed:   false,
			summary:  fmt.Sprintf("swarm did not converge in %d round(s) (%s)", roundsRun, stopReason),
			feedback: lastChecks,
		}, nil
	}
	return stageOutcome{
		passed:  true,
		summary: fmt.Sprintf("swarm converged in %d round(s) with %d peer(s) at %s", roundsRun, len(summary.Peers), short(head)),
	}, nil
}
