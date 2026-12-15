package tracer

import (
	"errors"
	"math/big"
	"reflect"

	"github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/core/tracing"
	ethtypes "github.com/ethereum/go-ethereum/core/types"

	sdk "github.com/cosmos/cosmos-sdk/types"
)

type managerContextKey struct{}

// WithManager stores manager in an SDK context so nested native EVM calls
// share the enclosing execution's tracing lifecycle.
func WithManager(ctx sdk.Context, manager *Manager) sdk.Context {
	return ctx.WithValue(managerContextKey{}, manager)
}

// WithoutManager returns a context that does not inherit the tracing manager
// associated with its parent execution.
func WithoutManager(ctx sdk.Context) sdk.Context {
	return ctx.WithValue(managerContextKey{}, (*Manager)(nil))
}

// FromContext returns the tracing manager associated with an EVM execution.
func FromContext(ctx sdk.Context) (*Manager, bool) {
	manager, ok := ctx.Value(managerContextKey{}).(*Manager)
	return manager, ok && manager != nil
}

// Manager dispatches EVM tracing events to a base tracer and application tracers.
// A Manager belongs to one execution and is not safe for concurrent use.
type Manager struct {
	hooks       *tracing.Hooks
	nestedHooks *tracing.Hooks
	base        *tracing.Hooks

	// Each OnEnter pushes its VM-reported depth. The stack length determines
	// the logical depth across both native reentry and nested VM instances.
	callDepths     []int
	journal        Journal
	observationErr error

	applications []tracing.Hooks
}

// New creates a tracing manager. base is invoked before application
// tracers and may be nil. The returned Hooks pointer remains stable for the
// lifetime of the manager.
func New(base *tracing.Hooks) *Manager {
	m := &Manager{
		hooks:       &tracing.Hooks{},
		nestedHooks: &tracing.Hooks{},
	}
	if base != nil {
		baseCopy := *base
		m.base = &baseCopy
	}
	m.rebuild()
	return m
}

// Hooks returns the stable dispatcher hooks to install in vm.Config.Tracer.
// Depth-bearing callbacks use the logical call tree, including native calls
// that reenter the same VM without incrementing its reported depth.
func (m *Manager) Hooks() *tracing.Hooks {
	if m == nil {
		return nil
	}
	return m.hooks
}

// NestedHooks returns a stable dispatcher for a nested EVM execution. It
// dispatches the same call, opcode, and state events as Hooks, but omits the
// transaction boundary owned by the enclosing execution.
func (m *Manager) NestedHooks() *tracing.Hooks {
	if m == nil {
		return nil
	}
	return m.nestedHooks
}

// HasActiveCall reports whether the manager is tracing an EVM call.
// A manager can remain in a StateDB context after its execution has ended.
func (m *Manager) HasActiveCall() bool {
	return m != nil && len(m.callDepths) > 0
}

// InstallApplication installs a tracer that observes the whole EVM execution.
func (m *Manager) InstallApplication(tracer Tracer) {
	if m == nil || tracer == nil {
		return
	}

	if journal, ok := tracer.(Journal); ok {
		if m.HasActiveCall() || m.journal != nil || journal.LastObservationID() != 0 {
			m.LatchError(errors.New("execution journal must be installed once before execution"))
			return
		}
		m.journal = journal
		journal.LatchError(m.observationErr)
		m.observationErr = nil
	}

	hooks := tracer.Hooks()
	if hooks == nil {
		return
	}

	m.applications = append(m.applications, *hooks)
	m.rebuild()
}

func (m *Manager) rebuild() {
	var base tracing.Hooks
	switch {
	case m.base == nil && len(m.applications) == 0:
	case m.base != nil && len(m.applications) == 0:
		base = *m.base
	case m.base == nil && len(m.applications) == 1:
		base = m.applications[0]
	default:
		ordered := make([]tracing.Hooks, 0, 1+len(m.applications))
		if m.base != nil {
			ordered = append(ordered, *m.base)
		}
		ordered = append(ordered, m.applications...)
		base = compose(ordered)
	}

	composed := m.withCallTracking(base)
	*m.hooks = composed
	composed.OnTxStart = nil
	composed.OnTxEnd = nil
	*m.nestedHooks = composed
}

func (m *Manager) withCallTracking(hooks tracing.Hooks) tracing.Hooks {
	out := hooks
	out.OnEnter = func(depth int, typ byte, from, to common.Address, input []byte, gas uint64, value *big.Int) {
		logicalDepth := len(m.callDepths)
		m.callDepths = append(m.callDepths, depth)
		if hooks.OnEnter != nil {
			hooks.OnEnter(logicalDepth, typ, from, to, input, gas, value)
		}
	}
	out.OnExit = func(depth int, output []byte, gasUsed uint64, err error, reverted bool) {
		if m.HasActiveCall() {
			call := len(m.callDepths) - 1
			depth = call
			defer func() { m.callDepths = m.callDepths[:call] }()
		}
		if hooks.OnExit != nil {
			hooks.OnExit(depth, output, gasUsed, err, reverted)
		}
	}
	if hooks.OnOpcode != nil {
		out.OnOpcode = func(pc uint64, op byte, gas, cost uint64, scope tracing.OpContext, returnData []byte, depth int, err error) {
			hooks.OnOpcode(pc, op, gas, cost, scope, returnData, depth+m.callDepthOffset(), err)
		}
	}
	if hooks.OnFault != nil {
		out.OnFault = func(pc uint64, op byte, gas, cost uint64, scope tracing.OpContext, depth int, err error) {
			hooks.OnFault(pc, op, gas, cost, scope, depth+m.callDepthOffset(), err)
		}
	}
	return out
}

// Opcode and fault depths are relative to the active VM call (normally one
// greater than OnEnter's depth). Preserve that relationship in the logical tree.
func (m *Manager) callDepthOffset() int {
	if !m.HasActiveCall() {
		return 0
	}
	call := len(m.callDepths) - 1
	return call - m.callDepths[call]
}

func compose(hooks []tracing.Hooks) tracing.Hooks {
	switch len(hooks) {
	case 0:
		return tracing.Hooks{}
	case 1:
		return hooks[0]
	}

	var out tracing.Hooks
	composeHotHooks(hooks, &out)

	outVal := reflect.ValueOf(&out).Elem()
	for field := range outVal.NumField() {
		if !outVal.Field(field).IsNil() {
			continue
		}
		var fns []reflect.Value
		for i := range hooks {
			if fn := reflect.ValueOf(hooks[i]).Field(field); !fn.IsNil() {
				fns = append(fns, fn)
			}
		}
		switch len(fns) {
		case 0:
		case 1:
			outVal.Field(field).Set(fns[0])
		default:
			outVal.Field(field).Set(reflect.MakeFunc(outVal.Field(field).Type(), func(args []reflect.Value) []reflect.Value {
				for _, fn := range fns {
					fn.Call(args)
				}
				return nil
			}))
		}
	}

	return out
}

// composeHotHooks uses typed fan-out closures for per-call/per-opcode/state hooks
// so multi-tracer execution avoids reflection on hot paths.
func composeHotHooks(hooks []tracing.Hooks, out *tracing.Hooks) {
	var (
		enters     []tracing.EnterHook
		exits      []tracing.ExitHook
		opcodes    []tracing.OpcodeHook
		faults     []tracing.FaultHook
		gasChanges []tracing.GasChangeHook
		balances   []tracing.BalanceChangeHook
		storages   []tracing.StorageChangeHook
		logs       []tracing.LogHook
	)
	for i := range hooks {
		if h := hooks[i].OnEnter; h != nil {
			enters = append(enters, h)
		}
		if h := hooks[i].OnExit; h != nil {
			exits = append(exits, h)
		}
		if h := hooks[i].OnOpcode; h != nil {
			opcodes = append(opcodes, h)
		}
		if h := hooks[i].OnFault; h != nil {
			faults = append(faults, h)
		}
		if h := hooks[i].OnGasChange; h != nil {
			gasChanges = append(gasChanges, h)
		}
		if h := hooks[i].OnBalanceChange; h != nil {
			balances = append(balances, h)
		}
		if h := hooks[i].OnStorageChange; h != nil {
			storages = append(storages, h)
		}
		if h := hooks[i].OnLog; h != nil {
			logs = append(logs, h)
		}
	}

	if len(enters) > 1 {
		out.OnEnter = func(depth int, typ byte, from, to common.Address, input []byte, gas uint64, value *big.Int) {
			for _, fn := range enters {
				fn(depth, typ, from, to, input, gas, value)
			}
		}
	}
	if len(exits) > 1 {
		out.OnExit = func(depth int, output []byte, gasUsed uint64, err error, reverted bool) {
			for _, fn := range exits {
				fn(depth, output, gasUsed, err, reverted)
			}
		}
	}
	if len(opcodes) > 1 {
		out.OnOpcode = func(pc uint64, op byte, gas, cost uint64, scope tracing.OpContext, returnData []byte, depth int, err error) {
			for _, fn := range opcodes {
				fn(pc, op, gas, cost, scope, returnData, depth, err)
			}
		}
	}
	if len(faults) > 1 {
		out.OnFault = func(pc uint64, op byte, gas, cost uint64, scope tracing.OpContext, depth int, err error) {
			for _, fn := range faults {
				fn(pc, op, gas, cost, scope, depth, err)
			}
		}
	}
	if len(gasChanges) > 1 {
		out.OnGasChange = func(oldGas, newGas uint64, reason tracing.GasChangeReason) {
			for _, fn := range gasChanges {
				fn(oldGas, newGas, reason)
			}
		}
	}
	if len(balances) > 1 {
		out.OnBalanceChange = func(address common.Address, previous, current *big.Int, reason tracing.BalanceChangeReason) {
			for _, fn := range balances {
				fn(address, previous, current, reason)
			}
		}
	}
	if len(storages) > 1 {
		out.OnStorageChange = func(address common.Address, slot, previous, current common.Hash) {
			for _, fn := range storages {
				fn(address, slot, previous, current)
			}
		}
	}
	if len(logs) > 1 {
		out.OnLog = func(log *ethtypes.Log) {
			for _, fn := range logs {
				fn(log)
			}
		}
	}
}

// Journal returns the application execution journal, or nil when none is installed.
func (m *Manager) Journal() Journal {
	if m == nil {
		return nil
	}
	return m.journal
}

func (m *Manager) LatchError(err error) {
	if m == nil {
		return
	}
	if m.journal != nil {
		m.journal.LatchError(err)
	} else if m.observationErr == nil {
		m.observationErr = err
	}
}

func (m *Manager) ExecutionError() error {
	if m == nil {
		return nil
	}
	if m.observationErr != nil {
		return m.observationErr
	}
	if m.journal != nil {
		return m.journal.ExecutionError()
	}
	return nil
}

func (m *Manager) SetCodeReader(reader func(common.Address) []byte) func() {
	if m.Journal() == nil {
		return func() {}
	}
	return m.journal.SetCodeReader(reader)
}

func (m *Manager) RecordNativeTransfer(from, to common.Address, value *big.Int) {
	if m.Journal() != nil {
		m.journal.RecordNativeTransfer(from, to, value)
	}
}
