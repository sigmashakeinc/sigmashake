package flow

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"
)

type Node interface {
	Name() string
	Run(ctx context.Context, st *State) (Outcome, error)
}

type NodeFunc func(ctx context.Context, st *State) (Outcome, error)

type funcNode struct {
	name string
	fn   NodeFunc
}

func (f *funcNode) Name() string { return f.name }

func (f *funcNode) Run(ctx context.Context, st *State) (Outcome, error) {
	return f.fn(ctx, st)
}

func Func(name string, fn NodeFunc) Node {
	return &funcNode{name: name, fn: fn}
}

const (
	DefaultMaxSteps         = 10_000
	DefaultMaxVisitsPerNode = 1_000
	DefaultTimeout          = 300 * time.Second
)

type RunOptions struct {
	MaxSteps         int
	MaxVisitsPerNode int
	Timeout          time.Duration

	RunID        string
	Checkpointer Checkpointer
	Interrupt    *Interrupt
}

func (o RunOptions) normalize() RunOptions {
	if o.MaxSteps <= 0 {
		o.MaxSteps = DefaultMaxSteps
	}
	if o.MaxVisitsPerNode <= 0 {
		o.MaxVisitsPerNode = DefaultMaxVisitsPerNode
	}
	if o.Timeout <= 0 {
		o.Timeout = DefaultTimeout
	}
	return o
}

type Status string

const (
	StatusCompleted        Status = "completed"
	StatusStepBudget       Status = "step_budget_exceeded"
	StatusVisitBudget      Status = "node_visit_budget_exceeded"
	StatusDeadlineExceeded Status = "deadline_exceeded"
	StatusNodeError        Status = "node_error"
	StatusInterrupted      Status = "interrupted"
	StatusCheckpointError  Status = "checkpoint_error"
)

type StepRecord struct {
	Node     string
	Visit    int
	Outcome  Outcome
	Err      error
	Duration time.Duration
}

type Result struct {
	Status Status
	State  *State
	Steps  []StepRecord
	Err    error
	RunID  string
}

var (
	ErrNoStart        = errors.New("flow: graph has no start node")
	ErrStepBudget     = errors.New("flow: run exceeded max steps")
	ErrVisitBudget    = errors.New("flow: node exceeded max visits")
	ErrDeadline       = errors.New("flow: run exceeded deadline")
	ErrUnknownTarget  = errors.New("flow: router named an unregistered node")
	ErrUnnamedChannel = errors.New("flow: schema channel has no ChannelSpec.Name")
)

type Graph struct {
	schema      Schema
	nodes       map[string]Node
	static      map[string][]string
	dispatch    map[string]Router
	conditional map[string]bool
	start       []string
}

func NewGraph(schema Schema) *Graph {
	return &Graph{
		schema:      schema,
		nodes:       map[string]Node{},
		static:      map[string][]string{},
		dispatch:    map[string]Router{},
		conditional: map[string]bool{},
	}
}

func (g *Graph) AddNode(n Node) error {
	name := n.Name()
	if name == "" || name == End {
		return fmt.Errorf("flow: node name %q is empty or reserved", name)
	}
	if _, exists := g.nodes[name]; exists {
		return fmt.Errorf("flow: duplicate node %q", name)
	}
	g.nodes[name] = n
	return nil
}

func (g *Graph) mustHaveNode(name string) error {
	if _, ok := g.nodes[name]; !ok {
		return fmt.Errorf("flow: unknown node %q", name)
	}
	return nil
}

func (g *Graph) AddEdge(from, to string) error {
	if g.conditional[from] {
		return fmt.Errorf("flow: node %q already has a conditional edge; cannot also add a static edge", from)
	}
	if err := g.mustHaveNode(from); err != nil {
		return err
	}
	if to != End {
		if err := g.mustHaveNode(to); err != nil {
			return err
		}
	}
	g.static[from] = append(g.static[from], to)
	g.dispatch[from] = Static(g.static[from]...)
	return nil
}

func (g *Graph) AddConditionalEdge(from string, r Router) error {
	if len(g.static[from]) > 0 {
		return fmt.Errorf("flow: node %q already has a static edge; cannot also add a conditional edge", from)
	}
	if err := g.mustHaveNode(from); err != nil {
		return err
	}
	if r == nil {
		return fmt.Errorf("flow: nil router for node %q", from)
	}
	g.conditional[from] = true
	g.dispatch[from] = r
	return nil
}

func (g *Graph) SetStart(names ...string) error {
	for _, n := range names {
		if err := g.mustHaveNode(n); err != nil {
			return err
		}
	}
	g.start = append([]string(nil), names...)
	return nil
}

func (g *Graph) staticIndegree() map[string]int {
	indeg := make(map[string]int, len(g.nodes))
	for name := range g.nodes {
		indeg[name] = 0
	}
	for _, tos := range g.static {
		for _, to := range tos {
			if to != End {
				indeg[to]++
			}
		}
	}
	return indeg
}

func (g *Graph) startNodes(indeg map[string]int) []string {
	if len(g.start) > 0 {
		return append([]string(nil), g.start...)
	}
	var out []string
	for name, d := range indeg {
		if d == 0 {
			out = append(out, name)
		}
	}
	sort.Strings(out)
	return out
}

func (g *Graph) Validate() error {
	if len(g.nodes) == 0 {
		return errors.New("flow: graph has no nodes")
	}
	if err := g.checkChannelNames(); err != nil {
		return err
	}
	indeg := g.staticIndegree()
	starts := g.startNodes(indeg)
	if len(starts) == 0 {
		return fmt.Errorf("%w: every node has an incoming static edge, and no SetStart override was given", ErrNoStart)
	}

	visited := g.walkStatic(indeg, starts)

	var unreached []string
	for name := range g.nodes {
		participates := indeg[name] > 0 || len(g.static[name]) > 0
		if participates && !visited[name] {
			unreached = append(unreached, name)
		}
	}
	if len(unreached) > 0 {
		sort.Strings(unreached)
		return fmt.Errorf("flow: static edge skeleton has a cycle or an unreachable node: %s", strings.Join(unreached, ", "))
	}
	return nil
}

func (g *Graph) checkChannelNames() error {
	for name, spec := range g.schema {
		if spec.Name == "" {
			return fmt.Errorf("%w: channel %q", ErrUnnamedChannel, name)
		}
	}
	return nil
}

func (g *Graph) walkStatic(indeg map[string]int, starts []string) map[string]bool {
	remaining := make(map[string]int, len(indeg))
	for k, v := range indeg {
		remaining[k] = v
	}
	ready := append([]string(nil), starts...)
	sort.Strings(ready)

	visited := map[string]bool{}
	for len(ready) > 0 {
		id := ready[0]
		ready = ready[1:]
		visited[id] = true
		for _, to := range g.static[id] {
			if to == End {
				continue
			}
			remaining[to]--
			if remaining[to] == 0 {
				ready = insertSorted(ready, to)
			}
		}
	}
	return visited
}

func insertSorted(ready []string, name string) []string {
	pos := sort.SearchStrings(ready, name)
	if pos < len(ready) && ready[pos] == name {
		return ready
	}
	ready = append(ready, "")
	copy(ready[pos+1:], ready[pos:])
	ready[pos] = name
	return ready
}

func (g *Graph) Run(ctx context.Context, initial map[string]any, opts RunOptions) (*Result, error) {
	opts = opts.normalize()
	if err := g.Validate(); err != nil {
		return nil, err
	}
	if interruptWithoutCheckpointer(opts) {
		return nil, ErrInterruptNeedsCheckpointer
	}
	if opts.Checkpointer != nil && opts.RunID == "" {
		opts.RunID = newRunID()
	}

	st := NewState(g.schema)
	for ch, v := range initial {
		if err := st.Write(ch, v); err != nil {
			return nil, fmt.Errorf("flow: seeding initial state: %w", err)
		}
	}

	indeg := g.staticIndegree()
	remaining := make(map[string]int, len(indeg))
	for k, v := range indeg {
		remaining[k] = v
	}

	ready := g.startNodes(indeg)
	sort.Strings(ready)

	return g.execute(ctx, st, ready, remaining, map[string]int{}, nil, 0, opts)
}

func interruptWithoutCheckpointer(opts RunOptions) bool {
	if opts.Interrupt == nil || opts.Checkpointer != nil {
		return false
	}
	return len(opts.Interrupt.Before) > 0 || len(opts.Interrupt.After) > 0
}

func (g *Graph) execute(ctx context.Context, st *State, ready []string, remaining, visits map[string]int, steps []StepRecord, totalSteps int, opts RunOptions) (*Result, error) {
	deadline := time.Now().Add(opts.Timeout)
	runCtx, cancel := context.WithDeadline(ctx, deadline)
	defer cancel()

	indeg := g.staticIndegree()

	var before, after []string
	if opts.Interrupt != nil {
		before, after = opts.Interrupt.Before, opts.Interrupt.After
	}

	x := &execution{
		g:               g,
		ctx:             ctx,
		runCtx:          runCtx,
		st:              st,
		ready:           ready,
		remaining:       remaining,
		visits:          visits,
		steps:           steps,
		totalSteps:      totalSteps,
		opts:            opts,
		indeg:           indeg,
		interruptBefore: nameSet(before),
		interruptAfter:  nameSet(after),
	}

	for len(x.ready) > 0 {
		if done, res, err := x.step(); done {
			return res, err
		}
	}

	return x.result(StatusCompleted, nil), nil
}

type execution struct {
	g      *Graph
	ctx    context.Context
	runCtx context.Context

	st         *State
	ready      []string
	remaining  map[string]int
	visits     map[string]int
	steps      []StepRecord
	totalSteps int
	opts       RunOptions

	indeg           map[string]int
	interruptBefore map[string]bool
	interruptAfter  map[string]bool
}

func (x *execution) result(status Status, err error) *Result {
	return &Result{Status: status, State: x.st, Steps: x.steps, Err: err, RunID: x.opts.RunID}
}

func (x *execution) step() (done bool, res *Result, err error) {
	if res, err := x.checkBudgets(); res != nil {
		return true, res, err
	}

	name := x.ready[0]

	if x.opts.Checkpointer != nil && x.interruptBefore[name] {
		res, err := x.interruptAtNode()
		return true, res, err
	}

	x.ready = x.ready[1:]

	x.visits[name]++
	if x.visits[name] > x.opts.MaxVisitsPerNode {
		err := fmt.Errorf("%w: node %q visited %d times (limit %d)", ErrVisitBudget, name, x.visits[name], x.opts.MaxVisitsPerNode)
		return true, x.result(StatusVisitBudget, err), err
	}

	outcome, res, err := x.runNode(name)
	if res != nil {
		return true, res, err
	}
	if res, err := x.applyWrites(name, outcome); res != nil {
		return true, res, err
	}
	if res, err := x.route(name, outcome); res != nil {
		return true, res, err
	}
	return x.checkpointAfter(name)
}

func (x *execution) checkBudgets() (*Result, error) {
	select {
	case <-x.runCtx.Done():
		err := fmt.Errorf("%w: %v", ErrDeadline, x.runCtx.Err())
		return x.result(StatusDeadlineExceeded, err), err
	default:
	}
	if x.totalSteps >= x.opts.MaxSteps {
		err := fmt.Errorf("%w: limit %d", ErrStepBudget, x.opts.MaxSteps)
		return x.result(StatusStepBudget, err), err
	}
	return nil, nil
}

func (x *execution) interruptAtNode() (*Result, error) {
	cp := x.g.snapshotCheckpoint(x.opts.RunID, x.st, x.ready, x.remaining, x.visits, x.steps, x.totalSteps, StatusInterrupted)
	if err := x.g.saveCheckpoint(x.ctx, x.opts, cp); err != nil {
		return x.result(StatusCheckpointError, err), err
	}
	return x.result(StatusInterrupted, nil), nil
}

func (x *execution) runNode(name string) (Outcome, *Result, error) {
	node := x.g.nodes[name]
	start := time.Now()
	outcome, runErr := node.Run(x.runCtx, x.st)
	dur := time.Since(start)
	x.totalSteps++

	x.steps = append(x.steps, StepRecord{Node: name, Visit: x.visits[name], Outcome: outcome, Err: runErr, Duration: dur})
	if runErr != nil {
		err := fmt.Errorf("flow: node %q: %w", name, runErr)
		return outcome, x.result(StatusNodeError, err), err
	}
	return outcome, nil, nil
}

func (x *execution) applyWrites(name string, outcome Outcome) (*Result, error) {
	for ch, v := range outcome.Writes {
		if err := x.st.Write(ch, v); err != nil {
			wrapped := fmt.Errorf("flow: node %q write: %w", name, err)
			return x.result(StatusNodeError, wrapped), wrapped
		}
	}
	return nil, nil
}

func (x *execution) route(name string, outcome Outcome) (*Result, error) {
	router, hasRoute := x.g.dispatch[name]
	if !hasRoute {
		return nil, nil
	}
	targets, routeErr := router(name, outcome, x.st)
	if routeErr != nil {
		wrapped := fmt.Errorf("flow: router for %q: %w", name, routeErr)
		return x.result(StatusNodeError, wrapped), wrapped
	}

	isConditional := x.g.conditional[name]
	for _, to := range targets {
		if res, err := x.enqueue(name, to, isConditional); res != nil {
			return res, err
		}
	}
	return nil, nil
}

func (x *execution) enqueue(name, to string, isConditional bool) (*Result, error) {
	if to == End {
		return nil, nil
	}
	if _, ok := x.g.nodes[to]; !ok {
		err := fmt.Errorf("%w: %q named by node %q", ErrUnknownTarget, to, name)
		return x.result(StatusNodeError, err), err
	}
	if x.indeg[to] > 0 && x.visits[to] > 0 {
		return nil, nil
	}
	if isConditional {
		x.ready = insertSorted(x.ready, to)
		return nil, nil
	}
	x.remaining[to]--
	if x.remaining[to] <= 0 {
		x.ready = insertSorted(x.ready, to)
	}
	return nil, nil
}

func (x *execution) checkpointAfter(name string) (done bool, res *Result, err error) {
	if x.opts.Checkpointer == nil {
		return false, nil, nil
	}
	status := StatusRunning
	switch {
	case x.interruptAfter[name]:
		status = StatusInterrupted
	case len(x.ready) == 0:
		status = StatusCompleted
	}
	cp := x.g.snapshotCheckpoint(x.opts.RunID, x.st, x.ready, x.remaining, x.visits, x.steps, x.totalSteps, status)
	if err := x.g.saveCheckpoint(x.ctx, x.opts, cp); err != nil {
		return true, x.result(StatusCheckpointError, err), err
	}
	if status != StatusRunning {
		return true, x.result(status, nil), nil
	}
	return false, nil, nil
}
