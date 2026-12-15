package keeper

import (
	"context"
	"errors"
	"testing"

	"github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/core"
	"github.com/stretchr/testify/require"

	"github.com/cosmos/evm/x/vm/statedb"
	vmtracer "github.com/cosmos/evm/x/vm/tracer"
	"github.com/cosmos/evm/x/vm/tracer/application"

	sdk "github.com/cosmos/cosmos-sdk/types"
)

func TestPrepareCallEVMTracingDoesNotAttachFailedManager(t *testing.T) {
	k := Keeper{}
	ctx := sdk.Context{}.WithContext(context.Background()).WithEventManager(sdk.NewEventManager())
	stateDB := statedb.New(ctx, nil, statedb.NewEmptyTxConfig())
	factoryErr := errors.New("tracer initialization failed")
	k.SetApplicationTracerFactories(func(ctx sdk.Context, _ vmtracer.ExecutionInfo) (sdk.Context, vmtracer.Tracer, error) {
		return ctx, nil, factoryErr
	})

	_, hooks, err := k.prepareCallEVMTracing(ctx, stateDB, core.Message{}, statedb.NewEmptyTxConfig(), true)
	require.ErrorIs(t, err, factoryErr)
	require.Nil(t, hooks)
	_, ok := vmtracer.FromContext(stateDB.GetContext())
	require.False(t, ok)
}

func TestPrepareCallEVMTracingReusesContextManager(t *testing.T) {
	k := Keeper{}
	ctx := sdk.Context{}.WithContext(context.Background()).WithEventManager(sdk.NewEventManager())
	stateDB := statedb.New(ctx, nil, statedb.NewEmptyTxConfig())
	manager := vmtracer.New(nil)
	ctx = vmtracer.WithManager(ctx, manager)
	manager.Hooks().OnEnter(0, 0, common.Address{}, common.Address{}, nil, 0, nil)
	defer manager.Hooks().OnExit(0, nil, 0, nil, false)
	factoryCalls := 0
	k.SetApplicationTracerFactories(func(factoryCtx sdk.Context, _ vmtracer.ExecutionInfo) (sdk.Context, vmtracer.Tracer, error) {
		factoryCalls++
		return factoryCtx, nil, nil
	})

	actualCtx, hooks, err := k.prepareCallEVMTracing(ctx, stateDB, core.Message{}, statedb.NewEmptyTxConfig(), true)
	require.NoError(t, err)

	actualManager, ok := vmtracer.FromContext(actualCtx)
	require.True(t, ok)
	require.Same(t, manager, actualManager)
	require.Same(t, manager.NestedHooks(), hooks)
	stateDBManager, ok := vmtracer.FromContext(stateDB.GetContext())
	require.True(t, ok)
	require.Same(t, manager, stateDBManager)
	require.Zero(t, factoryCalls)
}

func TestPrepareCallEVMTracingPrefersStateDBManager(t *testing.T) {
	type contextKey string
	const callValueKey contextKey = "call-value"
	callValue := &struct{}{}

	k := Keeper{}
	stateDBManager := vmtracer.New(nil)
	stateDBManager.Hooks().OnEnter(0, 0, common.Address{}, common.Address{}, nil, 0, nil)
	defer stateDBManager.Hooks().OnExit(0, nil, 0, nil, false)
	stateDBCtx := vmtracer.WithManager(
		sdk.Context{}.WithContext(context.Background()).WithEventManager(sdk.NewEventManager()),
		stateDBManager,
	)
	stateDB := statedb.New(stateDBCtx, nil, statedb.NewEmptyTxConfig())

	callManager := vmtracer.New(nil)
	callManager.Hooks().OnEnter(0, 0, common.Address{}, common.Address{}, nil, 0, nil)
	defer callManager.Hooks().OnExit(0, nil, 0, nil, false)
	callCtx := vmtracer.WithManager(
		sdk.Context{}.WithContext(context.Background()).WithValue(callValueKey, callValue),
		callManager,
	)
	factoryCalls := 0
	k.SetApplicationTracerFactories(func(factoryCtx sdk.Context, _ vmtracer.ExecutionInfo) (sdk.Context, vmtracer.Tracer, error) {
		factoryCalls++
		return factoryCtx, nil, nil
	})

	actualCtx, hooks, err := k.prepareCallEVMTracing(callCtx, stateDB, core.Message{}, statedb.NewEmptyTxConfig(), true)
	require.NoError(t, err)

	actualManager, ok := vmtracer.FromContext(actualCtx)
	require.True(t, ok)
	require.Same(t, stateDBManager, actualManager)
	require.NotSame(t, callManager, actualManager)
	require.Same(t, stateDBManager.NestedHooks(), hooks)
	require.Same(t, callValue, actualCtx.Value(callValueKey))
	require.Zero(t, factoryCalls)
}

func TestPrepareCallEVMTracingReplacesInactiveManagers(t *testing.T) {
	k := Keeper{}
	ctx := sdk.Context{}.WithContext(context.Background()).WithEventManager(sdk.NewEventManager())
	staleManager := vmtracer.New(nil)
	ctx = vmtracer.WithManager(ctx, staleManager)
	stateDB := statedb.New(ctx, nil, statedb.NewEmptyTxConfig())

	var factoryManager *vmtracer.Manager
	factoryCalls := 0
	k.SetApplicationTracerFactories(func(factoryCtx sdk.Context, _ vmtracer.ExecutionInfo) (sdk.Context, vmtracer.Tracer, error) {
		factoryCalls++
		factoryManager, _ = vmtracer.FromContext(factoryCtx)
		return factoryCtx, nil, nil
	})

	actualCtx, hooks, err := k.prepareCallEVMTracing(ctx, stateDB, core.Message{}, statedb.NewEmptyTxConfig(), true)
	require.NoError(t, err)

	actualManager, ok := vmtracer.FromContext(actualCtx)
	require.True(t, ok)
	require.NotSame(t, staleManager, actualManager)
	require.Same(t, factoryManager, actualManager)
	require.Same(t, actualManager.Hooks(), hooks)
	stateDBManager, ok := vmtracer.FromContext(stateDB.GetContext())
	require.True(t, ok)
	require.Same(t, actualManager, stateDBManager)
	require.Equal(t, 1, factoryCalls)
}

func TestPrepareCallEVMTracingUsesActiveContextManagerOverInactiveStateDBManager(t *testing.T) {
	k := Keeper{}
	ctx := sdk.Context{}.WithContext(context.Background()).WithEventManager(sdk.NewEventManager())
	stateDB := statedb.New(vmtracer.WithManager(ctx, vmtracer.New(nil)), nil, statedb.NewEmptyTxConfig())
	activeManager := vmtracer.New(nil)
	activeManager.Hooks().OnEnter(0, 0, common.Address{}, common.Address{}, nil, 0, nil)
	defer activeManager.Hooks().OnExit(0, nil, 0, nil, false)
	ctx = vmtracer.WithManager(ctx, activeManager)

	actualCtx, hooks, err := k.prepareCallEVMTracing(ctx, stateDB, core.Message{}, statedb.NewEmptyTxConfig(), true)
	require.NoError(t, err)

	actualManager, ok := vmtracer.FromContext(actualCtx)
	require.True(t, ok)
	require.Same(t, activeManager, actualManager)
	require.Same(t, activeManager.NestedHooks(), hooks)
	stateDBManager, ok := vmtracer.FromContext(stateDB.GetContext())
	require.True(t, ok)
	require.Same(t, activeManager, stateDBManager)
}

func TestPrepareCallEVMTracingPropagatesFactoryContextToStateDB(t *testing.T) {
	k := Keeper{}
	k.SetApplicationTracerFactories(application.TxTraceFactory)

	noCode := func(common.Address) []byte { return nil }
	parentCollector := application.NewCollector()
	parentCollector.SetCodeReader(noCode)
	parentCollector.Hooks().OnEnter(0, 0, common.Address{1}, common.Address{2}, nil, 0, nil)
	ctx := application.WithCollector(
		sdk.Context{}.WithContext(context.Background()).WithEventManager(sdk.NewEventManager()),
		0,
		parentCollector,
	)
	stateDB := statedb.New(ctx, nil, statedb.NewEmptyTxConfig())

	actualCtx, hooks, err := k.prepareCallEVMTracing(ctx, stateDB, core.Message{}, statedb.NewEmptyTxConfig(), false)
	require.NoError(t, err)
	require.NotNil(t, hooks)

	manager, ok := vmtracer.FromContext(actualCtx)
	require.True(t, ok)
	manager.SetCodeReader(noCode)

	target := common.Address{3}
	hooks.OnEnter(0, 0, common.Address{4}, target, nil, 0, nil)

	observations, err := application.GetTxTrace(stateDB.GetContext(), 0)
	require.NoError(t, err)
	require.Len(t, observations, 1)
	require.Equal(t, target, observations[0].Target)
}
