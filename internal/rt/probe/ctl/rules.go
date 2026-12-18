package ctl

import (
	"encoding/json/v2"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/ekesti/etch/internal/rt/probe"
)

const (
	ruleHistoryCap    = 64
	ruleJobQueueCap   = 32
	defaultRuleWaitMS = 10000
	maxRuleWaitMS     = 120000
	defaultRulePollMS = 250
	minRulePollMS     = 50
)

type activeRule struct {
	spec     RuleSpec
	pred     *CompiledRulePred
	needMask probe.Mask

	hasState   atomic.Bool // consec > 0 || pendingPost > 0 (lock-free fast check)
	hasPending atomic.Bool // pendingPost > 0 (lock-free fast check)

	mu            sync.Mutex
	enabled       bool
	consec        int
	pendingPost   int
	pendingFrame  uint64
	pendingSeq    uint64
	pendingSum    RuleEventSummary
	fires         uint64
	dropped       uint64
	lastFireNS    int64
	lastFireFrame uint64
}

type compiledRuleSet struct {
	frame []*activeRule
	input []*activeRule
	scope []*activeRule
	poll  []*activeRule
}

type ruleJob struct {
	rule    *activeRule
	hit     uint64
	event   string
	tsNS    int64
	frame   uint64
	seq     uint64
	summary RuleEventSummary
	actions []ChainStep
	stopErr *bool
	doneCh  chan RuleFireRecord
}

type ruleEngine struct {
	s *Server

	hot atomic.Pointer[compiledRuleSet]

	mu       sync.Mutex
	nextID   uint64
	rules    []*activeRule
	obsUnsub func()

	workerRunning bool
	jobCh         chan ruleJob
	workerStop    chan struct{}
	workerDone    chan struct{}

	pollRunning bool
	pollStop    chan struct{}
	pollDone    chan struct{}

	fireSeq atomic.Uint64

	histMu    sync.Mutex
	hist      [ruleHistoryCap]RuleFireRecord
	histHead  int
	histCount int
	waiters   map[string][]chan RuleFireRecord
}

func newRuleEngine(s *Server) *ruleEngine {
	return &ruleEngine{
		s:       s,
		waiters: make(map[string][]chan RuleFireRecord),
	}
}

func (s *Server) getOrCreateRuleEngine() *ruleEngine {
	s.rulesMu.Lock()
	if s.rules == nil {
		s.rules = newRuleEngine(s)
	}
	e := s.rules
	s.rulesMu.Unlock()
	return e
}

func (s *Server) ruleEngine() *ruleEngine {
	if s == nil {
		return nil
	}
	s.rulesMu.Lock()
	e := s.rules
	s.rulesMu.Unlock()
	return e
}

// HasActiveRules reports whether at least one trigger rule is currently enabled.
func (s *Server) HasActiveRules() bool {
	return s != nil && s.hasActiveRules.Load()
}

// NotifyFrame evaluates active frame rules against rec on hosts without a direct
// local probe.Recorder (or fed via a remote telemetry stream).
func (s *Server) NotifyFrame(rec probe.FrameRecord) {
	if !s.HasActiveRules() {
		return
	}
	if e := s.ruleEngine(); e != nil {
		e.onFrame(rec)
	}
}

// NotifyInput evaluates active input rules against rec.
func (s *Server) NotifyInput(rec probe.InputRecord) {
	if !s.HasActiveRules() {
		return
	}
	if e := s.ruleEngine(); e != nil {
		e.onInput(rec)
	}
}

// NotifyScope evaluates active scope attribution rules against attr.
func (s *Server) NotifyScope(attr probe.ScopeAttribution) {
	if !s.HasActiveRules() {
		return
	}
	if e := s.ruleEngine(); e != nil {
		e.onScope(attr)
	}
}

func (s *Server) closeRules() {
	s.rulesMu.Lock()
	e := s.rules
	s.rules = nil
	s.hasActiveRules.Store(false)
	s.rulesMu.Unlock()
	if e != nil {
		e.close()
	}
}

func (s *Server) handleRule(args []string, rawArgs string) (any, error) {
	sub := "list"
	if len(args) > 0 {
		sub = strings.ToLower(args[0])
	}
	switch sub {
	case "list":
		e := s.ruleEngine()
		if e == nil {
			return []RuleStatus{}, nil
		}
		return e.list(), nil

	case "add":
		payload := trimSubcommandPayload(rawArgs, args[0])
		if payload == "" {
			return nil, errors.New("usage: rule add <json RuleSpec>")
		}
		var spec RuleSpec
		if err := json.Unmarshal([]byte(payload), &spec); err != nil {
			return nil, fmt.Errorf("rule add: invalid JSON: %w", err)
		}
		return s.getOrCreateRuleEngine().add(spec)

	case "get":
		if len(args) < 2 {
			return nil, errors.New("usage: rule get <id>")
		}
		e := s.ruleEngine()
		if e == nil {
			return nil, fmt.Errorf("rule %q not found", args[1])
		}
		return e.get(args[1])

	case "enable":
		if len(args) < 2 {
			return nil, errors.New("usage: rule enable <id>")
		}
		e := s.ruleEngine()
		if e == nil {
			return nil, fmt.Errorf("rule %q not found", args[1])
		}
		return e.setEnabled(args[1], true)

	case "disable":
		if len(args) < 2 {
			return nil, errors.New("usage: rule disable <id>")
		}
		e := s.ruleEngine()
		if e == nil {
			return nil, fmt.Errorf("rule %q not found", args[1])
		}
		return e.setEnabled(args[1], false)

	case "remove", "rm", "del", "delete":
		if len(args) < 2 {
			return nil, errors.New("usage: rule remove <id>")
		}
		e := s.ruleEngine()
		if e == nil {
			return nil, fmt.Errorf("rule %q not found", args[1])
		}
		return e.remove(args[1])

	case "clear":
		e := s.ruleEngine()
		if e == nil {
			return map[string]any{"cleared": true, "removed": 0}, nil
		}
		n := e.clear()
		return map[string]any{"cleared": true, "removed": n}, nil

	case "history":
		var id string
		limit := 20
		for _, a := range args[1:] {
			if n, err := strconv.Atoi(a); err == nil && n >= 0 {
				limit = n
			} else if id == "" {
				id = a
			}
		}
		e := s.ruleEngine()
		if e == nil {
			return []RuleFireRecord{}, nil
		}
		return e.history(id, limit), nil

	case "test", "fire":
		if len(args) < 2 {
			return nil, errors.New("usage: rule test <id>")
		}
		e := s.ruleEngine()
		if e == nil {
			return nil, fmt.Errorf("rule %q not found", args[1])
		}
		return e.testFire(args[1])

	case "wait":
		if len(args) < 2 {
			return nil, errors.New("usage: rule wait <id> [timeout_ms]")
		}
		timeoutMS := defaultRuleWaitMS
		if len(args) > 2 {
			v, err := strconv.Atoi(args[2])
			if err != nil || v <= 0 {
				return nil, fmt.Errorf("rule wait: invalid timeout_ms %q", args[2])
			}
			timeoutMS = min(v, maxRuleWaitMS)
		}
		e := s.ruleEngine()
		if e == nil {
			return nil, fmt.Errorf("rule %q not found", args[1])
		}
		return e.waitNext(args[1], time.Duration(timeoutMS)*time.Millisecond)

	default:
		return nil, fmt.Errorf("unknown rule subcommand %q", sub)
	}
}

func trimSubcommandPayload(rawArgs, firstWord string) string {
	idx := strings.Index(strings.ToLower(rawArgs), strings.ToLower(firstWord))
	if idx < 0 {
		return ""
	}
	return strings.TrimSpace(rawArgs[idx+len(firstWord):])
}

func (e *ruleEngine) add(spec RuleSpec) (RuleStatus, error) {
	if len(spec.Actions) == 0 {
		return RuleStatus{}, errors.New("rule add: actions cannot be empty")
	}
	if spec.PollMS < 0 || spec.PostFrames < 0 || spec.DebounceFrames < 0 || spec.CooldownMS < 0 || spec.CooldownFrames < 0 || spec.MaxFires < 0 {
		return RuleStatus{}, errors.New("rule add: timing/count options must be non-negative")
	}
	eventHint := strings.ToLower(strings.TrimSpace(spec.Event))
	if eventHint == "" && strings.TrimSpace(spec.PollCmd) != "" {
		eventHint = "poll"
	}
	pred, err := CompileRulePred(eventHint, spec.When)
	if err != nil {
		return RuleStatus{}, err
	}
	spec.Event = pred.EventKind()
	if spec.Event == "poll" {
		if strings.TrimSpace(spec.PollCmd) == "" {
			return RuleStatus{}, errors.New("rule add: poll event requires poll_cmd")
		}
		if spec.PollMS == 0 {
			spec.PollMS = defaultRulePollMS
		} else if spec.PollMS < minRulePollMS {
			spec.PollMS = minRulePollMS
		}
	}

	ar := &activeRule{
		spec:     spec,
		pred:     pred,
		needMask: pred.RequiredMask(),
		enabled:  !spec.Disabled,
	}

	var stopPollCh, donePollCh chan struct{}
	var needCallback bool
	var cbActive bool
	var cbMask probe.Mask

	e.mu.Lock()
	if spec.ID == "" {
		for {
			e.nextID++
			cand := fmt.Sprintf("r%d", e.nextID)
			if e.findIndexLocked(cand) < 0 {
				ar.spec.ID = cand
				break
			}
		}
	} else if e.findIndexLocked(spec.ID) >= 0 {
		e.mu.Unlock()
		return RuleStatus{}, fmt.Errorf("rule %q already exists", spec.ID)
	}
	e.rules = append(e.rules, ar)
	e.ensureWorkerLocked()
	stopPollCh, donePollCh, needCallback, cbActive, cbMask = e.rebuildLocked()
	st := ar.status(false)
	e.mu.Unlock()

	finishPollStop(stopPollCh, donePollCh)
	if needCallback && e.s.onRulesChanged != nil {
		e.s.onRulesChanged(cbActive, cbMask)
	}
	return st, nil
}

func (e *ruleEngine) list() []RuleStatus {
	e.mu.Lock()
	out := make([]RuleStatus, len(e.rules))
	for i, ar := range e.rules {
		out[i] = ar.status(false)
	}
	e.mu.Unlock()
	return out
}

func (e *ruleEngine) get(id string) (RuleStatus, error) {
	e.mu.Lock()
	idx := e.findIndexLocked(id)
	var ar *activeRule
	if idx >= 0 {
		ar = e.rules[idx]
	}
	e.mu.Unlock()
	if ar == nil {
		return RuleStatus{}, fmt.Errorf("rule %q not found", id)
	}
	return ar.status(true), nil
}

func (e *ruleEngine) setEnabled(id string, on bool) (RuleStatus, error) {
	e.mu.Lock()
	idx := e.findIndexLocked(id)
	if idx < 0 {
		e.mu.Unlock()
		return RuleStatus{}, fmt.Errorf("rule %q not found", id)
	}
	ar := e.rules[idx]
	ar.mu.Lock()
	ar.enabled = on
	if !on {
		ar.consec = 0
		ar.pendingPost = 0
		ar.hasState.Store(false)
		ar.hasPending.Store(false)
	}
	ar.mu.Unlock()
	st := ar.status(false)
	stopPollCh, donePollCh, needCallback, cbActive, cbMask := e.rebuildLocked()
	e.mu.Unlock()

	finishPollStop(stopPollCh, donePollCh)
	if needCallback && e.s.onRulesChanged != nil {
		e.s.onRulesChanged(cbActive, cbMask)
	}
	return st, nil
}

func (e *ruleEngine) remove(id string) (map[string]any, error) {
	e.mu.Lock()
	idx := e.findIndexLocked(id)
	if idx < 0 {
		e.mu.Unlock()
		return nil, fmt.Errorf("rule %q not found", id)
	}
	e.rules = slices.Delete(e.rules, idx, idx+1)
	stopPollCh, donePollCh, needCallback, cbActive, cbMask := e.rebuildLocked()
	e.mu.Unlock()

	finishPollStop(stopPollCh, donePollCh)
	if needCallback && e.s.onRulesChanged != nil {
		e.s.onRulesChanged(cbActive, cbMask)
	}
	e.closeWaiters(id)
	return map[string]any{"removed": id}, nil
}

func (e *ruleEngine) clear() int {
	e.mu.Lock()
	n := len(e.rules)
	e.rules = nil
	stopPollCh, donePollCh, needCallback, cbActive, cbMask := e.rebuildLocked()
	wStop, wDone := e.detachWorkerLocked()
	e.mu.Unlock()

	finishPollStop(stopPollCh, donePollCh)
	finishWorkerStop(wStop, wDone)
	if needCallback && e.s.onRulesChanged != nil {
		e.s.onRulesChanged(cbActive, cbMask)
	}
	e.histMu.Lock()
	e.histHead, e.histCount = 0, 0
	for k, list := range e.waiters {
		for _, ch := range list {
			close(ch)
		}
		delete(e.waiters, k)
	}
	e.histMu.Unlock()
	return n
}

func (e *ruleEngine) close() {
	e.mu.Lock()
	e.rules = nil
	stopPollCh, donePollCh, needCallback, cbActive, cbMask := e.rebuildLocked()
	wStop, wDone := e.detachWorkerLocked()
	e.mu.Unlock()

	finishPollStop(stopPollCh, donePollCh)
	finishWorkerStop(wStop, wDone)
	if needCallback && e.s.onRulesChanged != nil {
		e.s.onRulesChanged(cbActive, cbMask)
	}
	e.histMu.Lock()
	for k, list := range e.waiters {
		for _, ch := range list {
			close(ch)
		}
		delete(e.waiters, k)
	}
	e.histMu.Unlock()
}

func (e *ruleEngine) findIndexLocked(id string) int {
	for i, r := range e.rules {
		if r.spec.ID == id {
			return i
		}
	}
	return -1
}

func (e *ruleEngine) ensureWorkerLocked() {
	if e.workerRunning {
		return
	}
	e.jobCh = make(chan ruleJob, ruleJobQueueCap)
	e.workerStop = make(chan struct{})
	e.workerDone = make(chan struct{})
	e.workerRunning = true
	go e.workerLoop(e.jobCh, e.workerStop, e.workerDone)
}

func (e *ruleEngine) detachWorkerLocked() (stopCh, doneCh chan struct{}) {
	if !e.workerRunning {
		return nil, nil
	}
	stopCh = e.workerStop
	doneCh = e.workerDone
	e.workerRunning = false
	e.workerStop = nil
	e.workerDone = nil
	e.jobCh = nil
	return stopCh, doneCh
}

func finishWorkerStop(stopCh, doneCh chan struct{}) {
	if stopCh != nil {
		close(stopCh)
	}
	if doneCh != nil {
		<-doneCh
	}
}

func finishPollStop(stopCh, doneCh chan struct{}) {
	if stopCh != nil {
		close(stopCh)
	}
	if doneCh != nil {
		<-doneCh
	}
}

func (e *ruleEngine) rebuildLocked() (stopPollCh, donePollCh chan struct{}, needCallback, cbActive bool, cbMask probe.Mask) {
	rs := &compiledRuleSet{}
	var unionMask probe.Mask
	enabledCount := 0
	eventCount := 0

	for _, ar := range e.rules {
		ar.mu.Lock()
		en := ar.enabled
		ar.mu.Unlock()
		if !en {
			continue
		}
		enabledCount++
		switch ar.spec.Event {
		case "frame":
			rs.frame = append(rs.frame, ar)
			unionMask |= ar.needMask
			eventCount++
		case "input":
			rs.input = append(rs.input, ar)
			unionMask |= ar.needMask
			eventCount++
		case "scope":
			rs.scope = append(rs.scope, ar)
			unionMask |= ar.needMask
			eventCount++
		case "poll":
			rs.poll = append(rs.poll, ar)
		}
	}

	e.hot.Store(rs)
	active := enabledCount > 0
	e.s.hasActiveRules.Store(active)

	if e.s.rec != nil {
		if e.obsUnsub != nil {
			e.obsUnsub()
			e.obsUnsub = nil
		}
		if eventCount > 0 {
			hasF := len(rs.frame) > 0
			hasI := len(rs.input) > 0
			hasS := len(rs.scope) > 0
			var obs probe.EventObserver
			obs.Mask = unionMask
			if hasF {
				obs.OnFrame = e.onFrame
			}
			if hasI {
				obs.OnInput = e.onInput
			}
			if hasS {
				obs.OnScope = e.onScope
			}
			e.obsUnsub = e.s.rec.Observe(obs)
		}
	}

	// Manage lazy poll goroutine (stopped outside e.mu).
	if len(rs.poll) > 0 && !e.pollRunning {
		e.pollStop = make(chan struct{})
		e.pollDone = make(chan struct{})
		e.pollRunning = true
		go e.pollLoop(e.pollStop, e.pollDone)
	} else if len(rs.poll) == 0 && e.pollRunning {
		stopPollCh = e.pollStop
		donePollCh = e.pollDone
		e.pollRunning = false
		e.pollStop = nil
		e.pollDone = nil
	}

	return stopPollCh, donePollCh, e.s.onRulesChanged != nil, active && eventCount > 0, unionMask
}

func (e *ruleEngine) syncAfterAutoDisable() {
	e.mu.Lock()
	stopPollCh, donePollCh, needCallback, cbActive, cbMask := e.rebuildLocked()
	e.mu.Unlock()
	finishPollStop(stopPollCh, donePollCh)
	if needCallback && e.s.onRulesChanged != nil {
		e.s.onRulesChanged(cbActive, cbMask)
	}
}

func (e *ruleEngine) enqueue(job ruleJob) bool {
	e.mu.Lock()
	ch := e.jobCh
	running := e.workerRunning
	if running && ch != nil {
		select {
		case ch <- job:
			e.mu.Unlock()
			return true
		default:
			e.mu.Unlock()
			job.rule.mu.Lock()
			job.rule.dropped++
			job.rule.mu.Unlock()
			return false
		}
	}
	e.mu.Unlock()
	return false
}

func (e *ruleEngine) workerLoop(jobCh <-chan ruleJob, stopCh, doneCh chan struct{}) {
	defer close(doneCh)
	for {
		select {
		case <-stopCh:
			return
		case <-e.s.done:
			return
		case job, ok := <-jobCh:
			if !ok {
				return
			}
			e.executeJob(job)
		}
	}
}

func (e *ruleEngine) executeJob(job ruleJob) {
	trigCtx := TemplateContext{
		Frame:   job.frame,
		Seq:     job.seq,
		TSNS:    job.tsNS,
		RuleID:  job.rule.spec.ID,
		Hit:     job.hit,
		Trigger: job.summary,
	}
	chainRes, err := e.s.runChain(ChainSpec{
		Steps:     job.actions,
		StopOnErr: job.stopErr,
	}, &trigCtx, 1, true)
	if err != nil {
		chainRes = ChainResult{OK: false, Error: err.Error()}
	}
	rec := RuleFireRecord{
		FireID:      e.fireSeq.Add(1),
		RuleID:      job.rule.spec.ID,
		RuleName:    job.rule.spec.Name,
		Hit:         job.hit,
		Event:       job.event,
		TimestampNS: job.tsNS,
		Frame:       job.frame,
		Seq:         job.seq,
		Summary:     job.summary,
		Chain:       chainRes,
	}

	e.histMu.Lock()
	e.hist[e.histHead] = rec
	e.histHead = (e.histHead + 1) & (ruleHistoryCap - 1)
	if e.histCount < ruleHistoryCap {
		e.histCount++
	}
	for _, key := range []string{job.rule.spec.ID, ""} {
		if list := e.waiters[key]; len(list) > 0 {
			for _, wch := range list {
				select {
				case wch <- rec:
				default:
				}
			}
			delete(e.waiters, key)
		}
	}
	e.histMu.Unlock()

	if job.doneCh != nil {
		job.doneCh <- rec
	}
}

func (e *ruleEngine) onFrame(rec probe.FrameRecord) {
	rs := e.hot.Load()
	if rs == nil || len(rs.frame) == 0 {
		return
	}
	autoDisableNeeded := false
	for _, ar := range rs.frame {
		if !ar.spec.IncludeCold && rec.Flags&probe.FrameFlagColdResume != 0 && !ar.hasPending.Load() {
			continue
		}
		matched := ar.pred.EvalFrame(&rec)
		if !matched && !ar.hasState.Load() {
			continue
		}

		var fireJob *ruleJob
		ar.mu.Lock()
		if !ar.enabled {
			ar.consec = 0
			ar.pendingPost = 0
			ar.hasState.Store(false)
			ar.hasPending.Store(false)
			ar.mu.Unlock()
			continue
		}

		// Handle pending post_frames countdown first.
		if ar.pendingPost > 0 {
			ar.pendingPost--
			if ar.pendingPost == 0 {
				ar.fires++
				hit := ar.fires
				nowNS := time.Now().UnixNano()
				ar.lastFireNS = nowNS
				ar.lastFireFrame = rec.Frame
				if ar.spec.MaxFires > 0 && ar.fires >= uint64(ar.spec.MaxFires) {
					ar.enabled = false
					autoDisableNeeded = true
				}
				ar.hasPending.Store(false)
				ar.hasState.Store(ar.consec > 0)
				fireJob = &ruleJob{
					rule:    ar,
					hit:     hit,
					event:   "frame",
					tsNS:    nowNS,
					frame:   rec.Frame,
					seq:     rec.Seq,
					summary: ar.pendingSum,
					actions: ar.spec.Actions,
					stopErr: ar.spec.StopOnErr,
				}
				ar.mu.Unlock()
				if fireJob != nil {
					e.enqueue(*fireJob)
				}
				continue
			}
			ar.hasPending.Store(ar.pendingPost > 0)
			ar.hasState.Store(ar.consec > 0 || ar.pendingPost > 0)
			ar.mu.Unlock()
			continue
		}

		if !matched {
			ar.consec = 0
			ar.hasState.Store(false)
			ar.mu.Unlock()
			continue
		}

		// Cold resume frame should not start a fresh trigger unless explicitly opted in.
		if !ar.spec.IncludeCold && rec.Flags&probe.FrameFlagColdResume != 0 {
			ar.mu.Unlock()
			continue
		}

		nowNS := time.Now().UnixNano()
		if !ar.cooldownReadyLocked(nowNS, rec.Frame) {
			ar.consec = 0
			ar.hasState.Store(false)
			ar.mu.Unlock()
			continue
		}

		needConsec := max(ar.spec.DebounceFrames, 1)
		ar.consec++
		if ar.consec < needConsec {
			ar.hasState.Store(true)
			ar.mu.Unlock()
			continue
		}
		ar.consec = 0
		ar.hasState.Store(false)

		sum := frameSummary(rec)
		if ar.spec.PostFrames > 0 {
			ar.pendingPost = ar.spec.PostFrames
			ar.pendingFrame = rec.Frame
			ar.pendingSeq = rec.Seq
			ar.pendingSum = sum
			ar.hasPending.Store(true)
			ar.hasState.Store(true)
			ar.mu.Unlock()
			continue
		}

		ar.fires++
		hit := ar.fires
		ar.lastFireNS = nowNS
		ar.lastFireFrame = rec.Frame
		if ar.spec.MaxFires > 0 && ar.fires >= uint64(ar.spec.MaxFires) {
			ar.enabled = false
			autoDisableNeeded = true
		}
		fireJob = &ruleJob{
			rule:    ar,
			hit:     hit,
			event:   "frame",
			tsNS:    nowNS,
			frame:   rec.Frame,
			seq:     rec.Seq,
			summary: sum,
			actions: ar.spec.Actions,
			stopErr: ar.spec.StopOnErr,
		}
		ar.mu.Unlock()
		e.enqueue(*fireJob)
	}
	if autoDisableNeeded {
		e.syncAfterAutoDisable()
	}
}

func (e *ruleEngine) onInput(rec probe.InputRecord) {
	rs := e.hot.Load()
	if rs == nil || len(rs.input) == 0 {
		return
	}
	autoDisableNeeded := false
	for _, ar := range rs.input {
		if !ar.pred.EvalInput(&rec) {
			continue
		}
		nowNS := time.Now().UnixNano()
		ar.mu.Lock()
		if !ar.enabled || !ar.cooldownReadyLocked(nowNS, 0) {
			ar.mu.Unlock()
			continue
		}
		ar.fires++
		hit := ar.fires
		ar.lastFireNS = nowNS
		if ar.spec.MaxFires > 0 && ar.fires >= uint64(ar.spec.MaxFires) {
			ar.enabled = false
			autoDisableNeeded = true
		}
		job := ruleJob{
			rule:  ar,
			hit:   hit,
			event: "input",
			tsNS:  nowNS,
			seq:   rec.Seq,
			summary: RuleEventSummary{
				InputKind: rec.Kind,
				HitNode:   rec.HitNodeID,
			},
			actions: ar.spec.Actions,
			stopErr: ar.spec.StopOnErr,
		}
		ar.mu.Unlock()
		e.enqueue(job)
	}
	if autoDisableNeeded {
		e.syncAfterAutoDisable()
	}
}

func (e *ruleEngine) onScope(attr probe.ScopeAttribution) {
	rs := e.hot.Load()
	if rs == nil || len(rs.scope) == 0 {
		return
	}
	autoDisableNeeded := false
	for _, ar := range rs.scope {
		if !ar.pred.EvalScope(&attr) {
			continue
		}
		nowNS := time.Now().UnixNano()
		ar.mu.Lock()
		if !ar.enabled || !ar.cooldownReadyLocked(nowNS, attr.Frame) {
			ar.mu.Unlock()
			continue
		}
		ar.fires++
		hit := ar.fires
		ar.lastFireNS = nowNS
		ar.lastFireFrame = attr.Frame
		if ar.spec.MaxFires > 0 && ar.fires >= uint64(ar.spec.MaxFires) {
			ar.enabled = false
			autoDisableNeeded = true
		}
		job := ruleJob{
			rule:  ar,
			hit:   hit,
			event: "scope",
			tsNS:  nowNS,
			frame: attr.Frame,
			seq:   attr.Seq,
			summary: RuleEventSummary{
				ScopeID:     attr.ScopeID,
				ScopeReason: attributionReasonString(attr.Reason),
			},
			actions: ar.spec.Actions,
			stopErr: ar.spec.StopOnErr,
		}
		ar.mu.Unlock()
		e.enqueue(job)
	}
	if autoDisableNeeded {
		e.syncAfterAutoDisable()
	}
}

func (e *ruleEngine) pollLoop(stopCh, doneCh chan struct{}) {
	defer close(doneCh)
	lastPolled := make(map[string]time.Time)
	ticker := time.NewTicker(time.Duration(minRulePollMS) * time.Millisecond)
	defer ticker.Stop()

	for {
		select {
		case <-stopCh:
			return
		case <-e.s.done:
			return
		case now := <-ticker.C:
			rs := e.hot.Load()
			if rs == nil || len(rs.poll) == 0 {
				continue
			}
			autoDisableNeeded := false
			for _, ar := range rs.poll {
				interval := time.Duration(max(ar.spec.PollMS, minRulePollMS)) * time.Millisecond
				if prev, ok := lastPolled[ar.spec.ID]; ok && now.Sub(prev) < interval {
					continue
				}
				lastPolled[ar.spec.ID] = now

				resp := e.s.execLine(ar.spec.PollCmd, 1)
				if !resp.OK || !ar.pred.EvalPollJSON(resp.Data) {
					continue
				}
				nowNS := now.UnixNano()
				ar.mu.Lock()
				if !ar.enabled || !ar.cooldownReadyLocked(nowNS, 0) {
					ar.mu.Unlock()
					continue
				}
				ar.fires++
				hit := ar.fires
				ar.lastFireNS = nowNS
				if ar.spec.MaxFires > 0 && ar.fires >= uint64(ar.spec.MaxFires) {
					ar.enabled = false
					autoDisableNeeded = true
				}
				job := ruleJob{
					rule:    ar,
					hit:     hit,
					event:   "poll",
					tsNS:    nowNS,
					summary: RuleEventSummary{PollMatched: true},
					actions: ar.spec.Actions,
					stopErr: ar.spec.StopOnErr,
				}
				ar.mu.Unlock()
				e.enqueue(job)
			}
			if autoDisableNeeded {
				e.syncAfterAutoDisable()
			}
		}
	}
}

func (ar *activeRule) cooldownReadyLocked(nowNS int64, frame uint64) bool {
	if ar.fires == 0 {
		return true
	}
	if ar.spec.CooldownMS > 0 && nowNS-ar.lastFireNS < int64(ar.spec.CooldownMS)*int64(time.Millisecond) {
		return false
	}
	if ar.spec.CooldownFrames > 0 && frame > 0 && ar.lastFireFrame > 0 && frame < ar.lastFireFrame+uint64(ar.spec.CooldownFrames) {
		return false
	}
	return true
}

func (ar *activeRule) status(includeSpec bool) RuleStatus {
	ar.mu.Lock()
	st := RuleStatus{
		ID:             ar.spec.ID,
		Name:           ar.spec.Name,
		Event:          ar.spec.Event,
		When:           ar.spec.When,
		PollCmd:        ar.spec.PollCmd,
		PollMS:         ar.spec.PollMS,
		Enabled:        ar.enabled,
		PostFrames:     ar.spec.PostFrames,
		DebounceFrames: ar.spec.DebounceFrames,
		CooldownMS:     ar.spec.CooldownMS,
		CooldownFrames: ar.spec.CooldownFrames,
		MaxFires:       ar.spec.MaxFires,
		Fires:          ar.fires,
		Dropped:        ar.dropped,
		PendingPost:    ar.pendingPost,
		LastFireNS:     ar.lastFireNS,
		ActionCount:    len(ar.spec.Actions),
	}
	ar.mu.Unlock()
	if includeSpec {
		cp := ar.spec
		cp.Actions = slices.Clone(ar.spec.Actions)
		st.Spec = &cp
	}
	return st
}

func (e *ruleEngine) history(ruleID string, limit int) []RuleFireRecord {
	e.histMu.Lock()
	defer e.histMu.Unlock()
	if e.histCount == 0 {
		return []RuleFireRecord{}
	}
	start := (e.histHead - e.histCount) & (ruleHistoryCap - 1)
	out := make([]RuleFireRecord, 0, min(e.histCount, max(limit, 1)))
	for i := range e.histCount {
		rec := e.hist[(start+i)&(ruleHistoryCap-1)]
		if ruleID == "" || rec.RuleID == ruleID {
			out = append(out, rec)
		}
	}
	if limit > 0 && len(out) > limit {
		out = out[len(out)-limit:]
	}
	return out
}

func (e *ruleEngine) testFire(id string) (RuleFireRecord, error) {
	e.mu.Lock()
	idx := e.findIndexLocked(id)
	if idx < 0 {
		e.mu.Unlock()
		return RuleFireRecord{}, fmt.Errorf("rule %q not found", id)
	}
	ar := e.rules[idx]
	e.ensureWorkerLocked()
	e.mu.Unlock()

	ar.mu.Lock()
	ar.fires++
	hit := ar.fires
	nowNS := time.Now().UnixNano()
	ar.lastFireNS = nowNS
	doneCh := make(chan RuleFireRecord, 1)
	job := ruleJob{
		rule:    ar,
		hit:     hit,
		event:   "manual",
		tsNS:    nowNS,
		summary: RuleEventSummary{Manual: true},
		actions: ar.spec.Actions,
		stopErr: ar.spec.StopOnErr,
		doneCh:  doneCh,
	}
	ar.mu.Unlock()

	if !e.enqueue(job) {
		return RuleFireRecord{}, fmt.Errorf("rule test %q: action queue full or closed", id)
	}
	select {
	case rec := <-doneCh:
		return rec, nil
	case <-e.s.done:
		return RuleFireRecord{}, errors.New("rule test: server closed")
	}
}

func (e *ruleEngine) waitNext(id string, timeout time.Duration) (RuleFireRecord, error) {
	e.mu.Lock()
	if id != "" && e.findIndexLocked(id) < 0 {
		e.mu.Unlock()
		return RuleFireRecord{}, fmt.Errorf("rule %q not found", id)
	}
	e.mu.Unlock()

	ch := make(chan RuleFireRecord, 1)
	e.histMu.Lock()
	e.waiters[id] = append(e.waiters[id], ch)
	e.histMu.Unlock()

	defer func() {
		e.histMu.Lock()
		list := e.waiters[id]
		for i, w := range list {
			if w == ch {
				list = slices.Delete(list, i, i+1)
				break
			}
		}
		if len(list) == 0 {
			delete(e.waiters, id)
		} else {
			e.waiters[id] = list
		}
		e.histMu.Unlock()
	}()

	timer := time.NewTimer(timeout)
	defer timer.Stop()
	select {
	case rec, ok := <-ch:
		if !ok {
			return RuleFireRecord{}, fmt.Errorf("rule wait %q: rule removed or cleared", id)
		}
		return rec, nil
	case <-e.s.done:
		return RuleFireRecord{}, errors.New("rule wait: server closed")
	case <-timer.C:
		return RuleFireRecord{}, fmt.Errorf("rule wait %q: timed out after %v", id, timeout)
	}
}

func (e *ruleEngine) closeWaiters(id string) {
	e.histMu.Lock()
	if list := e.waiters[id]; len(list) > 0 {
		for _, ch := range list {
			close(ch)
		}
		delete(e.waiters, id)
	}
	e.histMu.Unlock()
}

func attributionReasonString(r probe.AttributionReason) string {
	switch r {
	case probe.ReasonDirtyScope:
		return "dirty_scope"
	case probe.ReasonEnvChange:
		return "env_change"
	case probe.ReasonStateMutation:
		return "state_mutation"
	case probe.ReasonStructuralWatch:
		return "structural_watch"
	case probe.ReasonRootFallback:
		return "root_fallback"
	default:
		return fmt.Sprintf("reason(%d)", r)
	}
}

func frameSummary(rec probe.FrameRecord) RuleEventSummary {
	var wake string
	if rec.Wake != probe.WakeNone {
		wake = rec.Wake.String()
	}
	return RuleEventSummary{
		TotalMS:     float64(rec.Total) / 1e6,
		Jank:        rec.Flags&probe.FrameFlagJank != 0,
		RootRebuild: rec.RootRebuild,
		FullDamage:  rec.FullDamage,
		Wake:        wake,
		Draws:       rec.Draws,
		Instances:   rec.Instances,
	}
}
