package engine

import (
	"sort"

	"github.com/pblumer/atlas/compiler"
	"github.com/pblumer/atlas/expr"
	"github.com/pblumer/atlas/model"
	"github.com/pblumer/atlas/state"
)

// Environment values and conditional start events
// (ADR-draft-environment-values-conditional-start).
//
// The installation holds named values that external systems report: a stock level, a
// temperature. A conditional start event at the root of a process reads them as
// environment.NAME. A change of a value evaluates every conditional start of the newest
// version of every process, in the batch of the change, and one whose condition has
// become true starts an instance in that same batch. A latch per process and start
// event remembers that the condition is met, so it starts again only after it was
// false in between (BPMN 2.0.2 Table 10.84).
//
// Nothing here runs on replay: the value, the latch and the created instance are
// events, and applyToState folds them (I4, I6).

// EnvironmentResult is written through Command.Environment once the command ran.
type EnvironmentResult struct {
	// Changed is false when the value set is the one held, or a removed value was not
	// held: nothing was written and nothing evaluated.
	Changed bool
	// Started lists the instances conditional starts created, in process-id order.
	Started []ConditionalStartResult
}

// ConditionalStartResult names one instance a conditional start created.
type ConditionalStartResult struct {
	ProcessId   string
	ElementId   string
	DefKey      uint64
	InstanceKey uint64
}

// SetEnvironmentValue enqueues setting an environment value. kind, b and text are the
// value in the form a variable is stored in; actor is the principal reference of whoever
// set it. The answer is written to *result once RunUntilIdle returned without error.
func (p *Processor) SetEnvironmentValue(name string, kind model.VarKind, b bool, text, actor string, result *EnvironmentResult) {
	p.queue = append(p.queue, Command{
		ValueType:   model.VTEnvironmentValue,
		Intent:      model.IntentEnvironmentValueSetting,
		Value:       inflightValue{env: &model.EnvironmentValue{Name: name, Kind: kind, Bool: b, Text: text, Actor: actor}},
		Environment: result,
	})
}

// RemoveEnvironmentValue enqueues removing an environment value.
func (p *Processor) RemoveEnvironmentValue(name, actor string, result *EnvironmentResult) {
	p.queue = append(p.queue, Command{
		ValueType:   model.VTEnvironmentValue,
		Intent:      model.IntentEnvironmentValueRemoving,
		Value:       inflightValue{env: &model.EnvironmentValue{Name: name, Actor: actor}},
		Environment: result,
	})
}

// ArmConditionalStarts enqueues bringing the latches of a freshly deployed definition's
// conditional starts in line with the environment as it is, without starting anything,
// and clearing the latches of start events the new version no longer has. Call it once
// per fresh deploy, not on recovery: the log already holds what it decided.
func (p *Processor) ArmConditionalStarts(defKey uint64) {
	p.queue = append(p.queue, Command{
		Key:       defKey,
		ValueType: model.VTConditionalStart,
		Intent:    model.IntentConditionalStartArming,
	})
}

func handleEnvironmentValueSetting(c *ProcessingContext) {
	v := c.cmd.Value.env
	if v == nil {
		return
	}
	held, ok, err := c.tx.EnvironmentValue(v.Name)
	if err != nil {
		c.p.fail(err)
		return
	}
	// A report of the value already held writes nothing: no condition can change its
	// answer on an unchanged value, and the log would grow by a record per report.
	if ok && held.Kind == v.Kind && held.Bool == v.Bool && held.Text == v.Text {
		return
	}
	ev := *v
	ev.At = c.Now()
	c.AppendEnvironmentValueEvent(model.IntentEnvironmentValueSet, &ev)
	if res := c.cmd.Environment; res != nil {
		res.Changed = true
	}
	evaluateConditionalStarts(c)
}

func handleEnvironmentValueRemoving(c *ProcessingContext) {
	v := c.cmd.Value.env
	if v == nil {
		return
	}
	_, ok, err := c.tx.EnvironmentValue(v.Name)
	if err != nil || !ok {
		c.p.fail(err)
		return
	}
	ev := model.EnvironmentValue{Name: v.Name, Actor: v.Actor, At: c.Now()}
	c.AppendEnvironmentValueEvent(model.IntentEnvironmentValueRemoved, &ev)
	if res := c.cmd.Environment; res != nil {
		res.Changed = true
	}
	evaluateConditionalStarts(c)
}

// handleConditionalStartArming brings a fresh deploy's latches in line. A definition
// that is no longer the newest of its process by the time this runs has nothing to do:
// the deploy after it arms its own.
func handleConditionalStartArming(c *ProcessingContext) {
	defKey := c.cmd.Key
	cp := c.process(defKey)
	if cp == nil || c.p.latestProcess[cp.ProcessId()] != defKey {
		return
	}
	pid := cp.ProcessId()
	current := map[string]bool{}
	for _, id := range cp.ConditionalStartEvents() {
		current[cp.ElementBpmnId(id)] = true
	}
	var gone []string
	c.p.fail(c.tx.ConditionalStartsOf(pid, func(l *state.ConditionalStartLatch) error {
		if !current[l.ElementId] {
			gone = append(gone, l.ElementId)
		}
		return nil
	}))
	for _, el := range gone {
		c.AppendConditionalStartEvent(model.IntentConditionalStartCleared,
			&model.ConditionalStartValue{ProcessId: pid, ElementId: el, ProcessDefKey: defKey})
	}
	if len(current) == 0 {
		return
	}
	env, err := environmentNamespace(c)
	if err != nil {
		c.p.fail(err)
		return
	}
	evaluateProcess(c, defKey, cp, env, false)
}

// evaluateConditionalStarts evaluates every conditional start of the newest version of
// every deployed process, in process-id order so the keys a batch hands out do not
// depend on map order.
func evaluateConditionalStarts(c *ProcessingContext) {
	var pids []string
	for pid, defKey := range c.p.latestProcess {
		if cp := c.process(defKey); cp != nil && cp.HasConditionalStarts() {
			pids = append(pids, pid)
		}
	}
	if len(pids) == 0 {
		return
	}
	sort.Strings(pids)
	env, err := environmentNamespace(c)
	if err != nil {
		c.p.fail(err)
		return
	}
	for _, pid := range pids {
		defKey := c.p.latestProcess[pid]
		evaluateProcess(c, defKey, c.process(defKey), env, true)
	}
}

// evaluateProcess evaluates one definition's conditional starts against env and moves
// their latches. start is false when the latch is only brought in line (after a deploy):
// then nothing is started.
func evaluateProcess(c *ProcessingContext, defKey uint64, cp *compiler.CompiledProcess, env map[string]any, start bool) {
	pid := cp.ProcessId()
	for _, id := range cp.ConditionalStartEvents() {
		d := cp.ConditionalStart(cp.Node(id).Detail)
		el := cp.ElementBpmnId(id)
		met, failure := conditionMet(d, env)
		latch, held, err := c.tx.ConditionalStart(pid, el)
		if err != nil {
			c.p.fail(err)
			return
		}
		switch {
		case met && !(held && latch.Met):
			v := &model.ConditionalStartValue{ProcessId: pid, ElementId: el, ProcessDefKey: defKey}
			// A deactivated definition does not start (ADR-0119); its latch is set all
			// the same, so reactivating it while the condition holds does not start the
			// episode it slept through.
			if start && c.p.ProcessActive(defKey) {
				v.Started, v.InstanceKey = true, c.NewKey()
			}
			c.AppendConditionalStartEvent(model.IntentConditionalStartMet, v)
			if v.Started {
				activateInstance(c, v.InstanceKey, instanceSeed{
					Instance:      model.ProcessInstanceValue{ProcessDefKey: defKey},
					Vars:          seedEnvironment(d, env),
					StartElements: []int32{id},
				})
				if res := c.cmd.Environment; res != nil {
					res.Started = append(res.Started, ConditionalStartResult{
						ProcessId: pid, ElementId: el, DefKey: defKey, InstanceKey: v.InstanceKey,
					})
				}
			}
		case !met && ((held && (latch.Met || latch.Error != failure)) || (!held && failure != "")):
			c.AppendConditionalStartEvent(model.IntentConditionalStartUnmet,
				&model.ConditionalStartValue{ProcessId: pid, ElementId: el, ProcessDefKey: defKey, Error: failure})
		}
	}
}

// conditionMet evaluates a conditional start's condition. A condition that fails is not
// met, and the failure is what the latch records; there is no instance to put an
// incident on.
func conditionMet(d *compiler.ConditionalStartDetail, env map[string]any) (bool, string) {
	if d.Condition == nil {
		return false, "the start event has no condition"
	}
	v, err := d.Condition.Eval(map[string]expr.Value{compiler.EnvironmentNamespace: expr.FromJSON(env)})
	if err != nil {
		return false, err.Error()
	}
	return expr.IsTrue(v), ""
}

// environmentNamespace is every environment value held, as the JSON object a condition
// reads under environment. Read through the transaction, so the value this batch set
// counts.
func environmentNamespace(c *ProcessingContext) (map[string]any, error) {
	env := map[string]any{}
	err := c.tx.EnvironmentValues(func(v *model.EnvironmentValue) error {
		env[v.Name] = namespaceMember(v.Kind, v.Bool, v.Text)
		return nil
	})
	return env, err
}

// seedEnvironment is the one variable an instance a conditional start creates is seeded
// with: environment, holding the members its condition names, as they were; or every
// value, when the condition reads environment as a whole.
func seedEnvironment(d *compiler.ConditionalStartDetail, env map[string]any) []model.VariableValue {
	members := env
	if !d.ReadsAll {
		members = make(map[string]any, len(d.Members))
		for _, m := range d.Members {
			if v, ok := env[m]; ok {
				members[m] = v
			}
		}
	}
	kind, b, text := expr.Classify(expr.FromJSON(members))
	return []model.VariableValue{{Name: compiler.EnvironmentNamespace, Kind: toVarKind(kind), Bool: b, Text: text, Index: -1}}
}

// AppendEnvironmentValueEvent records an environment value set or removed.
func (c *ProcessingContext) AppendEnvironmentValueEvent(intent model.Intent, v *model.EnvironmentValue) {
	c.appendEvent(0, model.VTEnvironmentValue, intent, inflightValue{env: v})
}

// AppendConditionalStartEvent records a latch moved or cleared.
func (c *ProcessingContext) AppendConditionalStartEvent(intent model.Intent, v *model.ConditionalStartValue) {
	c.appendEvent(0, model.VTConditionalStart, intent, inflightValue{condStart: v})
}
