package application

import (
	"bytes"
	"errors"
	"fmt"
	"math/big"
	"testing"

	"github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/core/tracing"
	ethtypes "github.com/ethereum/go-ethereum/core/types"
	"github.com/ethereum/go-ethereum/core/vm"
	"github.com/ethereum/go-ethereum/crypto"
	"github.com/holiman/uint256"
	"github.com/stretchr/testify/require"

	vmtracer "github.com/cosmos/evm/x/vm/tracer"
)

func rawManager(t *testing.T, budget uint64) (*vmtracer.Manager, *txTraceCollector) {
	t.Helper()
	collector, err := NewCollectorWithBudgets(budget, DefaultObservationByteBudget)
	require.NoError(t, err)
	c := collector.(*txTraceCollector)
	m := vmtracer.New(nil)
	m.InstallApplication(c)
	m.SetCodeReader(func(common.Address) []byte { return nil })
	return m, c
}

func transferLog(asset, from, to common.Address, amount int64) *ethtypes.Log {
	return &ethtypes.Log{
		Address: asset,
		Topics:  []common.Hash{crypto.Keccak256Hash([]byte("Transfer(address,address,uint256)")), common.BytesToHash(from.Bytes()), common.BytesToHash(to.Bytes())},
		Data:    common.LeftPadBytes(big.NewInt(amount).Bytes(), 32),
	}
}

func nativeRecords(events []vmtracer.Observation) []vmtracer.Observation {
	var out []vmtracer.Observation
	for _, e := range events {
		if e.Kind == vmtracer.NativeTransfer {
			out = append(out, e)
		}
	}
	return out
}

func assertTraceStructure(t *testing.T, events []vmtracer.Observation) {
	t.Helper()
	calls := map[uint64]vmtracer.Observation{}
	annotated := map[uint64]bool{}
	seen := map[uint64]bool{}
	var stack []uint64
	for _, e := range events {
		require.NotZero(t, e.ObservationID)
		require.False(t, seen[e.ObservationID])
		seen[e.ObservationID] = true
		if e.Kind == vmtracer.BalanceChange {
			continue
		}
		if e.Kind == vmtracer.CallEnter {
			var parent uint64
			if len(stack) > 0 {
				parent = stack[len(stack)-1]
			}
			require.Equal(t, parent, e.ParentCallID)
			require.Contains(t, []byte{byte(vm.CALL), byte(vm.DELEGATECALL), byte(vm.CALLCODE), byte(vm.STATICCALL), byte(vm.CREATE), byte(vm.CREATE2)}, e.Opcode)
			calls[e.CallID] = e
			stack = append(stack, e.CallID)
			continue
		}
		require.NotEmpty(t, stack)
		require.Equal(t, stack[len(stack)-1], e.CallID)
		switch e.Kind {
		case vmtracer.ERC20Call:
			enter := calls[e.CallID]
			require.Equal(t, byte(vm.CALL), enter.Opcode)
			require.False(t, annotated[e.CallID])
			annotated[e.CallID] = true
			require.Equal(t, enter.Caller, e.Caller)
			require.Equal(t, enter.Target, e.Target)
			require.True(t, bytes.Equal(enter.Input, e.Input))
		case vmtracer.NativeTransfer:
			require.NotNil(t, e.Amount)
		case vmtracer.Log:
			require.NotNil(t, e.Log)
		case vmtracer.CallExit:
			stack = stack[:len(stack)-1]
		default:
			t.Fatalf("unsupported observation kind %s", e.Kind)
		}
	}
	require.Empty(t, stack)
}

func TestRequestsNativeTransfersAndLogsStayDistinct(t *testing.T) {
	m, c := rawManager(t, 100)
	from, to, token := common.HexToAddress("0xaa"), common.HexToAddress("0xbb"), common.HexToAddress("0xcc")
	input := append([]byte{0xa9, 5, 0x9c, 0xbb}, common.LeftPadBytes(to.Bytes(), 32)...)
	input = append(input, common.LeftPadBytes(big.NewInt(7).Bytes(), 32)...)
	m.Hooks().OnEnter(0, byte(vm.CALL), from, token, input, 100, big.NewInt(7))
	m.RecordNativeTransfer(from, to, big.NewInt(7))
	log := transferLog(token, from, to, 7)
	m.Hooks().OnLog(log)
	m.Hooks().OnLog(log)
	m.Hooks().OnExit(0, nil, 0, vm.ErrExecutionReverted, true)

	facts := c.Observations()
	kinds := []vmtracer.ObservationKind{vmtracer.CallEnter, vmtracer.ERC20Call, vmtracer.NativeTransfer, vmtracer.Log, vmtracer.Log, vmtracer.CallExit}
	require.Len(t, facts, len(kinds))
	for i, e := range facts {
		require.Equal(t, kinds[i], e.Kind)
		require.Equal(t, uint64(i+1), e.ObservationID)
		require.Equal(t, uint64(1), e.CallID)
		require.True(t, e.Status.Reverted)
	}
	require.Equal(t, input, facts[1].Input)
	require.Equal(t, from, facts[2].From)
	require.Equal(t, to, facts[2].To)
	require.Equal(t, int64(7), facts[2].Amount.Int64())
	require.NotEqual(t, facts[3].ObservationID, facts[4].ObservationID)
	assertTraceStructure(t, facts)

	// Returned observations and inputs must be defensively cloned.
	facts[1].Input[0], input[0] = 0, 0
	facts[2].Amount.SetInt64(99)
	facts[3].Log.Data[0], log.Data[0] = 99, 99
	require.Equal(t, byte(0xa9), c.Observations()[1].Input[0])
	require.Equal(t, int64(7), c.Observations()[2].Amount.Int64())
	require.Equal(t, byte(0), c.Observations()[3].Log.Data[0])
	require.NoError(t, c.Error())
}

func TestTokenAnnotationsOnlyBelongToCalls(t *testing.T) {
	for _, op := range []vm.OpCode{vm.CALL, vm.DELEGATECALL, vm.CALLCODE, vm.STATICCALL, vm.CREATE, vm.CREATE2} {
		t.Run(op.String(), func(t *testing.T) {
			m, c := rawManager(t, 100)
			input := []byte{0xa9, 5, 0x9c, 0xbb}
			m.Hooks().OnEnter(0, byte(op), common.Address{}, common.Address{}, input, 100, big.NewInt(7))
			m.Hooks().OnExit(0, nil, 0, nil, false)
			facts := c.Observations()
			count := 2
			if op == vm.CALL {
				count = 3
				require.Equal(t, vmtracer.ERC20Call, facts[1].Kind)
				require.Equal(t, input, facts[1].Input)
			}
			require.Len(t, facts, count)
			require.Empty(t, nativeRecords(facts))
			require.NoError(t, c.Error())
			assertTraceStructure(t, facts)
		})
	}
}

func TestLogsRemainUninterpreted(t *testing.T) {
	m, c := rawManager(t, 100)
	from, to, token := common.HexToAddress("0xaa"), common.HexToAddress("0xbb"), common.HexToAddress("0xcc")
	m.Hooks().OnEnter(0, byte(vm.CALL), from, token, nil, 100, nil)
	malformed := transferLog(token, from, to, 7)
	malformed.Data = []byte{7}
	nonfungible := transferLog(token, from, to, 7)
	nonfungible.Topics = append(nonfungible.Topics, common.HexToHash("0x1"))
	nonfungible.Data = nil
	logs := []*ethtypes.Log{
		transferLog(token, from, to, 7),
		malformed,
		nonfungible,
		ethtypes.EthTransferLog(from, to, uint256.NewInt(7)),
		transferLog(token, common.Address{}, to, 5),
		transferLog(token, to, common.Address{}, 3),
	}
	for _, log := range logs {
		m.Hooks().OnLog(log)
	}
	m.Hooks().OnExit(0, nil, 0, nil, false)
	facts := c.Observations()
	require.Len(t, facts, len(logs)+2)
	require.Empty(t, nativeRecords(facts))
	for i, log := range logs {
		require.Equal(t, vmtracer.Log, facts[i+1].Kind)
		require.Equal(t, log, facts[i+1].Log)
	}
	require.NoError(t, c.Error())
	assertTraceStructure(t, facts)
}

func TestSelfDestructMovementUsesEnclosingCall(t *testing.T) {
	m, c := rawManager(t, 100)
	from, to := common.HexToAddress("0xaa"), common.HexToAddress("0xbb")
	m.Hooks().OnEnter(0, byte(vm.CALL), to, from, nil, 100, nil)
	m.Hooks().OnEnter(1, byte(vm.SELFDESTRUCT), from, to, nil, 0, big.NewInt(7))
	m.Hooks().OnExit(1, nil, 0, nil, false)
	call, ok := c.CurrentCall()
	require.True(t, ok)
	require.Equal(t, uint64(1), call.CallID)
	m.Hooks().OnExit(0, nil, 0, nil, false)
	facts := c.Observations()
	require.Len(t, facts, 3)
	require.Equal(t, vmtracer.NativeTransfer, facts[1].Kind)
	require.Equal(t, byte(vm.SELFDESTRUCT), facts[1].Opcode)
	require.Equal(t, uint64(1), facts[1].CallID)
	require.Equal(t, from, facts[1].From)
	require.Equal(t, to, facts[1].To)
	require.NoError(t, c.Error())
	assertTraceStructure(t, facts)
}

func TestObservationCodeAddressAndNestedRestore(t *testing.T) {
	m, c := rawManager(t, 100)
	sender, impl := common.HexToAddress("0xaa"), common.HexToAddress("0xbb")
	restore := m.SetCodeReader(func(addr common.Address) []byte {
		if addr == sender {
			return ethtypes.AddressToDelegation(impl)
		}
		return nil
	})
	m.Hooks().OnEnter(0, byte(vm.CALL), common.Address{}, sender, nil, 100, nil)
	m.Hooks().OnEnter(1, byte(vm.DELEGATECALL), sender, impl, nil, 100, nil)
	for _, e := range c.Observations() {
		require.Equal(t, sender, e.ExecutionAddress)
		require.Equal(t, impl, e.CodeAddress)
		require.True(t, e.CodeAddressKnown)
	}
	nestedRestore := m.SetCodeReader(func(common.Address) []byte { return nil })
	m.NestedHooks().OnEnter(0, byte(vm.CALL), sender, sender, nil, 100, nil)
	require.Equal(t, sender, c.Observations()[2].CodeAddress)
	m.NestedHooks().OnExit(0, nil, 0, nil, false)
	nestedRestore()

	m.Hooks().OnEnter(2, byte(vm.CALL), sender, sender, nil, 100, nil)
	require.Equal(t, impl, c.Observations()[4].CodeAddress)
	m.Hooks().OnExit(2, nil, 0, nil, false)
	m.Hooks().OnExit(1, nil, 0, nil, false)
	m.Hooks().OnExit(0, nil, 0, nil, false)
	restore()
	require.NoError(t, c.Error())
	require.NoError(t, m.ExecutionError())
}

func TestObservationIdentityObserversAndAncestorRollback(t *testing.T) {
	m, c := rawManager(t, 100)
	require.Same(t, c, m.Journal())
	a, b := common.HexToAddress("0xaa"), common.HexToAddress("0xbb")
	var global, local []vmtracer.Observation
	_, err := c.Observe(func(e vmtracer.Observation) error { global = append(global, e); return nil })
	require.NoError(t, err)

	m.Hooks().OnEnter(0, byte(vm.CALL), a, b, nil, 100, big.NewInt(1))
	stop, err := c.Observe(func(e vmtracer.Observation) error { local = append(local, e); return nil })
	require.NoError(t, err)
	m.NestedHooks().OnEnter(0, byte(vm.CALL), b, a, nil, 100, big.NewInt(3))
	m.RecordNativeTransfer(b, a, big.NewInt(3))
	m.RecordNativeTransfer(b, a, big.NewInt(3))
	m.Hooks().OnLog(&ethtypes.Log{Address: a, Data: []byte{1}})
	m.NestedHooks().OnExit(0, nil, 10, nil, false)
	stop()
	stop()

	beforeRevert := c.Observations()
	require.True(t, beforeRevert[1].Status.Success)
	require.False(t, c.status(2).Reverted)

	// Sibling call under root before root reverts.
	m.Hooks().OnEnter(1, byte(vm.CALL), b, a, nil, 100, nil)
	current, ok := c.CurrentCall()
	require.True(t, ok)
	require.Equal(t, uint64(3), current.CallID)
	require.False(t, current.Status.Reverted)
	m.Hooks().OnExit(1, nil, 1, nil, false)
	afterSibling := c.Observations()
	require.True(t, afterSibling[len(afterSibling)-1].Status.Success)

	// Parent revert retroactively marks all descendants reverted while keeping
	// earlier snapshots and local exit facts intact.
	m.Hooks().OnExit(0, nil, 10, errors.New("parent revert"), true)
	afterRevert := c.Observations()
	require.Len(t, afterRevert, 9)
	require.Equal(t, global[1:6], local)
	for _, fact := range afterRevert {
		require.True(t, fact.Status.Reverted)
		require.False(t, fact.Status.Success)
	}
	require.NoError(t, afterRevert[5].Err)
	require.False(t, afterRevert[5].Reverted)
	require.True(t, beforeRevert[1].Status.Success)
	require.True(t, afterSibling[len(afterSibling)-1].Status.Success)

	// Re-installing a journal after execution latches an error.
	m.InstallApplication(NewCollector())
	require.ErrorContains(t, m.ExecutionError(), "once before execution")
}

func TestCollectorErrorAndBudgetEnforcement(t *testing.T) {
	t.Run("collection errors stay separate from enforcement", func(t *testing.T) {
		c := NewCollector()
		c.Hooks().OnEnter(0, byte(vm.CALL), common.Address{}, common.Address{}, nil, 100, nil)
		require.ErrorContains(t, c.Error(), "code reader")
		require.NoError(t, c.ExecutionError())
		c.LatchError(vm.ErrExecutionReverted)
		require.ErrorIs(t, c.ExecutionError(), vm.ErrExecutionReverted)
		c.Hooks().OnBalanceChange(common.Address{}, big.NewInt(1), big.NewInt(2), tracing.BalanceChangeTransfer)
		c.Hooks().OnExit(0, nil, 0, nil, false)
		require.ErrorIs(t, c.Error(), vm.ErrExecutionReverted)
	})

	t.Run("observer error survives caught revert and passive budget does not reject", func(t *testing.T) {
		m, c := rawManager(t, 3)
		violation := errors.New("policy violation")
		_, err := c.Observe(func(e vmtracer.Observation) error {
			if e.CallID == 2 {
				return violation
			}
			return nil
		})
		require.NoError(t, err)
		for i := range 2 {
			m.Hooks().OnEnter(i, byte(vm.CALL), common.Address{}, common.Address{}, nil, 0, nil)
		}
		m.Hooks().OnExit(1, nil, 0, violation, true)
		m.Hooks().OnExit(0, nil, 0, nil, false)
		require.ErrorIs(t, m.ExecutionError(), violation)
		require.Len(t, c.Observations(), 3)

		n, limited := rawManager(t, 1)
		n.Hooks().OnEnter(0, byte(vm.CALL), common.Address{}, common.Address{}, nil, 0, nil)
		n.Hooks().OnExit(0, nil, 0, nil, false)
		require.ErrorContains(t, limited.Error(), "budget")
		require.NoError(t, n.ExecutionError())
	})

	t.Run("active observer rejects on budget overflow", func(t *testing.T) {
		m, c := rawManager(t, 1)
		stop, err := c.Observe(func(vmtracer.Observation) error { return nil })
		require.NoError(t, err)
		m.Hooks().OnEnter(0, byte(vm.CALL), common.Address{}, common.Address{}, nil, 100, nil)
		m.RecordNativeTransfer(common.Address{}, common.Address{}, big.NewInt(7))
		require.ErrorContains(t, m.ExecutionError(), "budget")
		stop()
		m.Hooks().OnExit(0, nil, 0, nil, false)
		require.ErrorContains(t, m.ExecutionError(), "budget")
		require.Len(t, c.Observations(), 1)
	})

	t.Run("Observe rejects incomplete journal", func(t *testing.T) {
		m, c := rawManager(t, 1)
		m.Hooks().OnEnter(0, byte(vm.CALL), common.Address{}, common.Address{}, nil, 100, nil)
		m.RecordNativeTransfer(common.Address{}, common.Address{}, big.NewInt(7))
		require.NoError(t, m.ExecutionError())
		called := false
		stop, err := c.Observe(func(vmtracer.Observation) error { called = true; return nil })
		require.Nil(t, stop)
		require.ErrorContains(t, err, "budget")
		require.ErrorContains(t, m.ExecutionError(), "budget")
		require.False(t, called)
	})
}

func TestObserverChangesPreserveInFlightDispatch(t *testing.T) {
	m, c := rawManager(t, 100)
	from, to := common.Address{1}, common.Address{2}
	m.Hooks().OnEnter(0, byte(vm.CALL), from, to, nil, 100, nil)
	var calls []string
	record := func(name string, e vmtracer.Observation) {
		calls = append(calls, fmt.Sprintf("%s:%d", name, e.ObservationID))
		require.Equal(t, int64(7), e.Amount.Int64())
	}
	var stopFirst, stopSecond func()
	var err error
	stopFirst, err = c.Observe(func(e vmtracer.Observation) error {
		record("first", e)
		stopFirst()
		stopFirst()
		stopSecond()
		_, err := c.Observe(func(e vmtracer.Observation) error {
			record("added", e)
			return nil
		})
		require.NoError(t, err)
		c.RecordNativeTransfer(from, to, big.NewInt(7))
		return nil
	})
	require.NoError(t, err)
	rejection := errors.New("removed observer rejected current event")
	stopSecond, err = c.Observe(func(e vmtracer.Observation) error {
		record("second", e)
		e.Amount.SetInt64(99)
		return rejection
	})
	require.NoError(t, err)
	_, err = c.Observe(func(e vmtracer.Observation) error {
		record("third", e)
		return nil
	})
	require.NoError(t, err)
	c.RecordNativeTransfer(from, to, big.NewInt(7))
	c.RecordNativeTransfer(from, to, big.NewInt(7))
	require.Equal(t, []string{
		"first:2", "third:3", "added:3", "second:2", "third:2",
		"third:4", "added:4",
	}, calls)
	require.ErrorIs(t, c.ExecutionError(), rejection)
	for _, e := range c.Observations()[1:] {
		require.Equal(t, int64(7), e.Amount.Int64())
	}
}
