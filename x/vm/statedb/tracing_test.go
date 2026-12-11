package statedb_test

import (
	"testing"

	"github.com/ethereum/go-ethereum/core/tracing"
	ethtypes "github.com/ethereum/go-ethereum/core/types"
	"github.com/ethereum/go-ethereum/core/vm"
	"github.com/holiman/uint256"
	"github.com/stretchr/testify/require"

	"github.com/cosmos/evm/x/vm/statedb"
	vmtracer "github.com/cosmos/evm/x/vm/tracer"
	vmglobal "github.com/cosmos/evm/x/vm/tracer/application"
	evmtypes "github.com/cosmos/evm/x/vm/types"

	storetypes "github.com/cosmos/cosmos-sdk/store/v2/types"
	sdktestutil "github.com/cosmos/cosmos-sdk/testutil"
)

func TestAttachTracerContext(t *testing.T) {
	type contextKey string
	const (
		baseValueKey    contextKey = "base-value"
		factoryValueKey contextKey = "factory-value"
	)
	baseValue := &struct{}{}
	factoryValue := &struct{}{}

	key := storetypes.NewKVStoreKey("execution-context")
	tkey := storetypes.NewTransientStoreKey("execution-context-transient")
	ctx := sdktestutil.DefaultContext(key, tkey).WithValue(baseValueKey, baseValue)
	manager := vmtracer.New(nil)
	collector := vmglobal.NewCollector()

	db := statedb.New(ctx, NewMockKeeper(), emptyTxConfig)
	manager.InstallApplication(collector)
	manager.SetCodeReader(db.GetCode)
	manager.Hooks().OnEnter(0, byte(vm.CALL), address, address2, nil, 100, nil)
	baseStore := db.GetContext().MultiStore()
	baseEvents := db.GetContext().EventManager()
	baseGasMeter := db.GetContext().GasMeter()

	cacheCtx, err := db.GetCacheContext()
	require.NoError(t, err)
	cacheStore := cacheCtx.MultiStore()
	cacheEvents := cacheCtx.EventManager()
	cacheGasMeter := cacheCtx.GasMeter()

	tracedCtx := vmglobal.WithCollector(vmtracer.WithManager(ctx, manager), 7, collector).
		WithValue(factoryValueKey, factoryValue)
	db.AttachTracerContext(tracedCtx)

	actualManager, ok := vmtracer.FromContext(db.GetContext())
	require.True(t, ok)
	require.Same(t, manager, actualManager)
	require.Same(t, baseValue, db.GetContext().Value(baseValueKey))
	require.Same(t, factoryValue, db.GetContext().Value(factoryValueKey))
	require.Same(t, baseStore, db.GetContext().MultiStore())
	require.Same(t, baseEvents, db.GetContext().EventManager())
	require.Same(t, baseGasMeter, db.GetContext().GasMeter())
	observations, err := vmglobal.GetTxTrace(db.GetContext(), 7)
	require.NoError(t, err)
	require.Len(t, observations, 1)

	cacheCtx, err = db.GetCacheContext()
	require.NoError(t, err)
	actualManager, ok = vmtracer.FromContext(cacheCtx)
	require.True(t, ok)
	require.Same(t, manager, actualManager)
	require.Same(t, baseValue, cacheCtx.Value(baseValueKey))
	require.Same(t, factoryValue, cacheCtx.Value(factoryValueKey))
	require.Same(t, cacheStore, cacheCtx.MultiStore())
	require.Same(t, cacheEvents, cacheCtx.EventManager())
	require.Same(t, cacheGasMeter, cacheCtx.GasMeter())
	observations, err = vmglobal.GetTxTrace(cacheCtx, 7)
	require.NoError(t, err)
	require.Len(t, observations, 1)

	// Nested StateDBs constructed from db's contexts must still share db's
	// precompile call scope after AttachTracerContext replaces the Go context.
	nestedFromBase := statedb.New(db.GetContext(), NewMockKeeper(), emptyTxConfig)
	_, err = nestedFromBase.GetCacheContext()
	require.NoError(t, err)
	nestedFromCache := statedb.New(cacheCtx, NewMockKeeper(), emptyTxConfig)
	_, err = nestedFromCache.GetCacheContext()
	require.NoError(t, err)
	for range evmtypes.MaxPrecompileCalls {
		require.NoError(t, nestedFromBase.AddPrecompileFn(0))
	}
	require.ErrorContains(t, db.AddPrecompileFn(0), "max calls to precompiles")
	require.ErrorContains(t, nestedFromCache.AddPrecompileFn(0), "max calls to precompiles")

	db.AttachTracerContext(vmtracer.WithoutManager(ctx))
	_, ok = vmtracer.FromContext(db.GetContext())
	require.False(t, ok)
	require.Same(t, baseValue, db.GetContext().Value(baseValueKey))
	require.Nil(t, db.GetContext().Value(factoryValueKey))
	cacheCtx, err = db.GetCacheContext()
	require.NoError(t, err)
	_, ok = vmtracer.FromContext(cacheCtx)
	require.False(t, ok)
	require.Nil(t, cacheCtx.Value(factoryValueKey))
	require.Same(t, cacheStore, cacheCtx.MultiStore())
}

func TestStateDBObservationsPreserveRevertedFacts(t *testing.T) {
	ctx := newTestCtx()
	db := statedb.New(ctx, NewMockKeeper(), emptyTxConfig)
	manager := vmtracer.New(nil)
	collector := vmglobal.NewCollector()
	manager.InstallApplication(collector)
	manager.SetCodeReader(db.GetCode)
	db.AttachTracerContext(vmtracer.WithManager(ctx, manager))
	manager.Hooks().OnEnter(0, byte(vm.CALL), address, address2, nil, 100, nil)
	snapshot := db.Snapshot()
	db.AddBalance(address, uint256.NewInt(10), tracing.BalanceChangeTransfer)
	db.SubBalance(address, uint256.NewInt(3), tracing.BalanceChangeTransfer)
	db.SetBalance(address, uint256.NewInt(2), tracing.BalanceChangeUnspecified)
	log := &ethtypes.Log{
		Address: address,
		Data:    []byte{7},
	}
	db.AddLog(log)
	db.RevertToSnapshot(snapshot)
	manager.Hooks().OnExit(0, nil, 0, vm.ErrExecutionReverted, true)
	require.True(t, db.GetBalance(address).IsZero())
	require.Empty(t, db.Logs())
	facts := collector.Observations()
	require.Len(t, facts, 6)
	require.Equal(t, vmtracer.BalanceChange, facts[1].Kind)
	require.Equal(t, int64(0), facts[1].PreviousBalance.Int64())
	require.Equal(t, int64(10), facts[1].CurrentBalance.Int64())
	require.Equal(t, int64(7), facts[2].CurrentBalance.Int64())
	require.Equal(t, int64(2), facts[3].CurrentBalance.Int64())
	require.Equal(t, vmtracer.Log, facts[4].Kind)
	require.Equal(t, uint64(1), facts[4].CallID)
	require.True(t, facts[4].Status.Reverted)
	log.Data[0] = 99
	require.Equal(t, byte(7), facts[4].Log.Data[0])
	require.NoError(t, manager.ExecutionError())
}
