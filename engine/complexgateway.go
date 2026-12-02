package engine

import (
	"encoding/json"
	"sort"
	"strconv"

	"github.com/pblumer/atlas/compiler"
	"github.com/pblumer/atlas/expr"
	"github.com/pblumer/atlas/model"
)

// complexGatewayBehavior runs a complex gateway as OMG BPMN 2.0.2 Table 13.5 describes
// (ADR-0551 part 2). Every arrival parks on the gateway. While the gateway waits for
// start, its activation condition is evaluated over the parked tokens; when it holds,
// one token is consumed from each occupied incoming flow, the outgoing flows are routed
// with waitingForStart = true, and the gateway waits for reset. It remembers which flows
// it consumed from as reset markers: runtime-only element instances on its node, one per
// flow, which keep its scope open. It resets when no token can still reach an incoming
// flow it has not received a token on, by the inclusive-join rule over per-flow reach
// sets: it consumes one token from each such flow that has one, routes again with
// waitingForStart = false, completes its markers and waits for start again.
//
// Every decision is a persisted fact (Activated markers, Completed arrivals and markers,
// Activating successors), so replay re-applies it and never re-takes it (I4, I6).
type complexGatewayBehavior struct{}

func (complexGatewayBehavior) OnActivated(c *ProcessingContext, key uint64, ei *model.ElementInstanceValue) {
	advanceComplexGateway(c, ei)
}

// OnCompleting is never reached: the gateway completes its arrivals and markers with
// events of its own and never issues a Completing command for them.
func (complexGatewayBehavior) OnCompleting(*ProcessingContext, uint64, *model.ElementInstanceValue) {}

// complexResetBehavior is the reset marker's. A marker is activated directly as an event,
// never by a command, so its behaviour runs only when an incident raised on it at reset
// is resolved (resumeParkedElement); then it advances its gateway, which retries the
// reset.
type complexResetBehavior struct{}

func (complexResetBehavior) OnActivated(c *ProcessingContext, key uint64, ei *model.ElementInstanceValue) {
	advanceComplexGateway(c, ei)
}

// OnCompleting is never reached, for the same reason as the gateway's.
func (complexResetBehavior) OnCompleting(*ProcessingContext, uint64, *model.ElementInstanceValue) {}

// complexToken is a parked arrival or a reset marker on a complex gateway.
type complexToken struct {
	key uint64
	v   model.ElementInstanceValue
}

// complexState returns the arrivals parked on the gateway in one scope and its reset
// markers, each oldest first.
func complexState(c *ProcessingContext, procKey, scope uint64, node int32) (arrivals, markers []complexToken) {
	err := c.tx.ElementInstancesOfProcess(procKey, func(k uint64, v *model.ElementInstanceValue) error {
		if v.ElementId != node || v.FlowScopeKey != scope {
			return nil
		}
		if compiler.BpmnType(v.BpmnElementType) == compiler.TypeComplexGatewayReset {
			markers = append(markers, complexToken{key: k, v: *v})
		} else {
			arrivals = append(arrivals, complexToken{key: k, v: *v})
		}
		return nil
	})
	c.p.fail(err)
	return arrivals, markers
}

// advanceComplexGateway takes every step the gateway can take now: an activation, a
// reset, and after a reset another activation if tokens are already waiting. Each step
// consumes at least one parked arrival or marker, so the parked tokens at the start
// bound the loop.
func advanceComplexGateway(c *ProcessingContext, ei *model.ElementInstanceValue) {
	procKey, scope, node := ei.ProcessInstanceKey, ei.FlowScopeKey, ei.ElementId
	for {
		arrivals, markers := complexState(c, procKey, scope, node)
		// A gateway parked on an incident waits for an operator; resolving the incident
		// re-runs this, so nothing is retried, and nothing is raised again, before.
		for _, t := range append(arrivals, markers...) {
			if c.GetIncident(t.key) != nil {
				return
			}
		}
		var progressed bool
		if len(markers) > 0 {
			progressed = resetComplexGateway(c, arrivals, markers)
		} else {
			progressed = activateComplexGateway(c, arrivals)
		}
		if !progressed {
			return
		}
	}
}

// activateComplexGateway is the waiting-for-start phase. Table 13.5: the condition "is not
// evaluated before there is at least one token on some incoming Sequence Flow"; when it
// holds, a token is consumed from each incoming flow that has one.
func activateComplexGateway(c *ProcessingContext, arrivals []complexToken) bool {
	if len(arrivals) == 0 {
		return false
	}
	first := arrivals[0]
	cp := c.process(first.v.ProcessDefKey)
	node := cp.Node(first.v.ElementId)
	activation := cp.ComplexGateway(node.Detail).Activation
	if activation == nil {
		return false // refused at deploy; a stored definition cannot carry one (ADR-0551)
	}
	vars := bindInputsChain(c, activation.Inputs(), first.v.FlowScopeKey)
	if vars == nil {
		vars = map[string]expr.Value{}
	}
	counts := map[int32]int{}
	for _, a := range arrivals {
		counts[a.v.SourceFlowId]++
	}
	vars["activationCount"], vars["activatedFlows"] = activationBindings(cp, first.v.ElementId, counts)
	v, err := activation.Eval(vars)
	if err != nil {
		parkUnroutableGateway(c, first.key, &first.v,
			"the activation condition of "+cp.ElementBpmnId(first.v.ElementId)+" could not be evaluated: "+err.Error())
		return false
	}
	if !expr.IsTrue(v) {
		return false
	}
	// Route before consuming: a gateway that cannot route keeps every token where it is,
	// with an incident, as the other gateways do (ADR-0273).
	flows, fork, ok := complexRouteOrPark(c, first.key, &first.v, true)
	if !ok {
		return false
	}
	set := oldestPerFlow(arrivals)
	continuation := first.v
	continuation.ParentTokenID = consumeComplex(c, set, first.v.TokenID)
	continuation.TokenID = 0
	for _, a := range set {
		c.AppendElementEvent(c.NewKey(), model.IntentActivated, model.ElementInstanceValue{
			ProcessInstanceKey: first.v.ProcessInstanceKey,
			ProcessDefKey:      first.v.ProcessDefKey,
			ElementId:          first.v.ElementId,
			FlowScopeKey:       first.v.FlowScopeKey,
			BpmnElementType:    uint8(compiler.TypeComplexGatewayReset),
			SourceFlowId:       a.v.SourceFlowId,
		})
	}
	takeComplexFlows(c, &continuation, flows, fork)
	return true
}

// resetComplexGateway is the waiting-for-reset phase. The gateway resets when no token can
// still reach an incoming flow that has no token and gave none on activation, unless that
// token can also reach a flow that has one or gave one (Table 13.5, the inclusive-join
// rule). On reset it consumes a token from each flow that has one and gave none on
// activation, routes with waitingForStart = false, and completes its markers. A reset that
// produces no token is not an error.
func resetComplexGateway(c *ProcessingContext, arrivals, markers []complexToken) bool {
	m := markers[0]
	cp := c.process(m.v.ProcessDefKey)
	marked := map[int32]bool{}
	for _, k := range markers {
		marked[k.v.SourceFlowId] = true
	}
	occupied := map[int32]bool{}
	for _, a := range arrivals {
		occupied[a.v.SourceFlowId] = true
	}
	var missing, satisfied []compiler.NodeSet
	var missingFlows []int32
	for _, fr := range cp.ComplexIncomingReach(m.v.ElementId) {
		if marked[fr.Flow] || occupied[fr.Flow] {
			satisfied = append(satisfied, fr.Reach)
		} else {
			missing = append(missing, fr.Reach)
			missingFlows = append(missingFlows, fr.Flow)
		}
	}
	if len(missingFlows) > 0 && c.TokenBlocksComplexReset(m.v.ProcessInstanceKey, m.v.FlowScopeKey, m.v.ElementId, missingFlows, missing, satisfied) {
		return false
	}
	flows, fork, ok := complexRouteOrPark(c, m.key, &m.v, false)
	if !ok {
		return false
	}
	var unmarked []complexToken
	for _, a := range arrivals {
		if !marked[a.v.SourceFlowId] {
			unmarked = append(unmarked, a)
		}
	}
	set := oldestPerFlow(unmarked)
	continuation := m.v
	continuation.BpmnElementType = uint8(compiler.TypeComplexGateway)
	continuation.SourceFlowId = 0
	continuation.TokenID = 0
	continuation.ParentTokenID = consumeComplex(c, set, 0)
	for _, k := range markers {
		c.AppendElementEvent(k.key, model.IntentCompleted, k.v)
	}
	if len(flows) > 0 {
		takeComplexFlows(c, &continuation, flows, fork)
	} else {
		// The markers may have been all that kept the scope open.
		completeScope(c, m.v.FlowScopeKey)
	}
	return true
}

// activationBindings builds the activation condition's two bindings: activationCount, a
// context from each incoming flow's id to the tokens parked on it (0 for none), and
// activatedFlows, the number of incoming flows that have one.
func activationBindings(cp *compiler.CompiledProcess, node int32, counts map[int32]int) (expr.Value, expr.Value) {
	type entry struct {
		id string
		n  int
	}
	var entries []entry
	activated := 0
	for _, fr := range cp.ComplexIncomingReach(node) {
		n := counts[fr.Flow]
		if n > 0 {
			activated++
		}
		id := cp.FlowBpmnId(fr.Flow)
		if id == "" {
			id = "flow" + strconv.Itoa(int(fr.Flow))
		}
		entries = append(entries, entry{id: id, n: n})
	}
	sort.Slice(entries, func(i, j int) bool { return entries[i].id < entries[j].id })
	ctx := make(map[string]int, len(entries))
	for _, e := range entries {
		ctx[e.id] = e.n
	}
	raw, _ := json.Marshal(ctx) // a map of string to int always marshals
	return expr.FromStored(expr.KindJSON, false, string(raw)),
		expr.FromStored(expr.KindNumber, false, strconv.Itoa(activated))
}

// complexRouteOrPark evaluates the gateway's outgoing flows with waitingForStart bound:
// every flow whose condition holds, and every flow without one, receives a token; if none
// does, the default. On activation a gateway with nothing to take raises the routing
// incident (Table 13.5's exception, as ADR-0273 renders it); on reset it takes nothing and
// that is not an error. A condition that fails to evaluate raises an incident in either
// phase and takes nothing.
func complexRouteOrPark(c *ProcessingContext, key uint64, ei *model.ElementInstanceValue, waitingForStart bool) (flows []int32, fork, ok bool) {
	cp := c.process(ei.ProcessDefKey)
	taken := c.p.routeBuf[:0]
	defaultFlow := int32(-1)
	for _, flowID := range cp.Outgoing(ei.ElementId) {
		f := cp.Flow(flowID)
		if f.Default {
			defaultFlow = flowID
			continue
		}
		if f.Condition == nil {
			taken = append(taken, flowID)
			continue
		}
		vars := bindInputsChain(c, f.Condition.Inputs(), ei.FlowScopeKey)
		if vars == nil {
			vars = map[string]expr.Value{}
		}
		vars["waitingForStart"] = expr.FromStored(expr.KindBool, waitingForStart, "")
		v, err := f.Condition.Eval(vars)
		if err != nil {
			c.p.routeBuf = taken
			parkUnroutableGateway(c, key, ei, conditionFailure(cp, flowID, err))
			return nil, false, false
		}
		if expr.IsTrue(v) {
			taken = append(taken, flowID)
		}
	}
	c.p.routeBuf = taken
	if len(taken) > 0 {
		return taken, true, true
	}
	if defaultFlow >= 0 {
		taken = append(taken, defaultFlow)
		c.p.routeBuf = taken
		return taken, false, true
	}
	if waitingForStart {
		parkUnroutableGateway(c, key, ei, noRouteMessage)
		return nil, false, false
	}
	return nil, false, true
}

// takeComplexFlows activates the chosen flows' targets from the continuation.
func takeComplexFlows(c *ProcessingContext, continuation *model.ElementInstanceValue, flows []int32, fork bool) {
	for _, flowID := range flows {
		activateElement(c, continuation, flowID, fork)
	}
}

// oldestPerFlow keeps the oldest token on each incoming flow; the input is oldest first.
func oldestPerFlow(tokens []complexToken) []complexToken {
	var set []complexToken
	seen := map[int32]bool{}
	for _, t := range tokens {
		if !seen[t.v.SourceFlowId] {
			seen[t.v.SourceFlowId] = true
			set = append(set, t)
		}
	}
	return set
}

// consumeComplex completes the chosen arrivals and returns the token the continuation
// descends from: the first consumed, or fallback when none was.
func consumeComplex(c *ProcessingContext, set []complexToken, fallback uint64) uint64 {
	parent := fallback
	for i, t := range set {
		if i == 0 {
			parent = t.v.TokenID
		}
		c.AppendElementEvent(t.key, model.IntentCompleted, t.v)
	}
	return parent
}
