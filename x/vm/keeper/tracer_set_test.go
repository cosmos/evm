package keeper

import (
	"context"
	"errors"
	"math/big"
	"testing"
	"time"

	"github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/core"
	"github.com/ethereum/go-ethereum/core/tracing"
	ethtypes "github.com/ethereum/go-ethereum/core/types"
	"github.com/ethereum/go-ethereum/core/vm"
	"github.com/ethereum/go-ethereum/params"
	"github.com/holiman/uint256"
	"github.com/stretchr/testify/require"

	cmtproto "github.com/cometbft/cometbft/proto/tendermint/types"

	"github.com/cosmos/evm/x/vm/statedb"
	vmtracer "github.com/cosmos/evm/x/vm/tracer"
	"github.com/cosmos/evm/x/vm/tracer/application"
	"github.com/cosmos/evm/x/vm/types"

	sdk "github.com/cosmos/cosmos-sdk/types"
)

type testExecutionTracer struct {
	hooks *tracing.Hooks
}

func (t *testExecutionTracer) Hooks() *tracing.Hooks { return t.hooks }

func TestPrepareTracingSkipsManagerWithoutTracers(t *testing.T) {
	k := Keeper{}
	ctx := sdk.Context{}.WithContext(context.Background())

	actualCtx, hooks, err := k.prepareTracing(ctx, core.Message{}, statedb.NewEmptyTxConfig(), false)
	require.NoError(t, err)
	require.Nil(t, hooks)
	_, ok := vmtracer.FromContext(actualCtx)
	require.False(t, ok)
	require.Equal(t, ctx, actualCtx)
}

func TestPrepareTracingWithoutTracersDetachesInheritedManager(t *testing.T) {
	k := Keeper{}
	ctx := vmtracer.WithManager(sdk.Context{}.WithContext(context.Background()), vmtracer.New(nil))
	actualCtx, hooks, err := k.prepareTracing(ctx, core.Message{}, statedb.NewEmptyTxConfig(), false)
	require.NoError(t, err)
	require.Nil(t, hooks)
	_, ok := vmtracer.FromContext(actualCtx)
	require.False(t, ok)
}

func TestPrepareTracingWithBaseCreatesManagerWithoutFactories(t *testing.T) {
	k := Keeper{}
	ctx := sdk.Context{}.WithContext(context.Background())
	calls := 0
	base := &tracing.Hooks{OnEnter: func(int, byte, common.Address, common.Address, []byte, uint64, *big.Int) { calls++ }}
	actualCtx, hooks, err := k.prepareTracingWithBase(ctx, core.Message{}, statedb.NewEmptyTxConfig(), false, base)
	require.NoError(t, err)
	require.NotNil(t, hooks)
	_, ok := vmtracer.FromContext(actualCtx)
	require.True(t, ok)
	hooks.OnEnter(0, 0, common.Address{}, common.Address{}, nil, 0, nil)
	require.Equal(t, 1, calls)
}

func TestPrepareTracingInstallsApplicationFactories(t *testing.T) {
	k := Keeper{}
	ctx := sdk.Context{}.WithContext(context.Background())
	txConfig := statedb.NewTxConfig(common.HexToHash("0x1"), 7)
	calls := 0

	k.SetApplicationTracerFactories(func(factoryCtx sdk.Context, execution vmtracer.ExecutionInfo) (sdk.Context, vmtracer.Tracer, error) {
		manager, ok := vmtracer.FromContext(factoryCtx)
		require.True(t, ok)
		require.NotNil(t, manager)
		require.Equal(t, txConfig.TxHash, execution.TxHash)
		require.Equal(t, uint64(txConfig.TxIndex), execution.TxIndex)
		require.True(t, execution.Commit)
		return factoryCtx, &testExecutionTracer{hooks: &tracing.Hooks{OnEnter: func(_ int, _ byte, _, _ common.Address, _ []byte, _ uint64, _ *big.Int) {
			calls++
		}}}, nil
	})

	actualCtx, hooks, err := k.prepareTracing(ctx, core.Message{}, txConfig, true)
	require.NoError(t, err)
	require.NotNil(t, hooks)
	_, ok := vmtracer.FromContext(actualCtx)
	require.True(t, ok)

	hooks.OnEnter(0, 0, common.Address{}, common.Address{}, nil, 0, nil)
	require.Equal(t, 1, calls)
}

func TestPrepareTracingComposesMultipleApplicationTracers(t *testing.T) {
	k := Keeper{}
	ctx := sdk.Context{}.WithContext(context.Background())
	var factoryCalls, hookCalls []string
	k.SetApplicationTracerFactories(
		func(factoryCtx sdk.Context, _ vmtracer.ExecutionInfo) (sdk.Context, vmtracer.Tracer, error) {
			factoryCalls = append(factoryCalls, "application-1")
			return factoryCtx, &testExecutionTracer{hooks: &tracing.Hooks{OnEnter: func(_ int, _ byte, _, _ common.Address, _ []byte, _ uint64, _ *big.Int) {
				hookCalls = append(hookCalls, "application-1")
			}}}, nil
		},
		nil,
		func(factoryCtx sdk.Context, _ vmtracer.ExecutionInfo) (sdk.Context, vmtracer.Tracer, error) {
			factoryCalls = append(factoryCalls, "application-2")
			return factoryCtx, &testExecutionTracer{hooks: &tracing.Hooks{OnEnter: func(_ int, _ byte, _, _ common.Address, _ []byte, _ uint64, _ *big.Int) {
				hookCalls = append(hookCalls, "application-2")
			}}}, nil
		},
	)

	_, hooks, err := k.prepareTracing(ctx, core.Message{}, statedb.NewEmptyTxConfig(), false)
	require.NoError(t, err)
	require.Equal(t, []string{"application-1", "application-2"}, factoryCalls)
	hooks.OnEnter(0, 0, common.Address{}, common.Address{}, nil, 0, nil)
	require.Equal(t, []string{"application-1", "application-2"}, hookCalls)
}

func TestPrepareTracingWithBasePreservesDispatchOrder(t *testing.T) {
	k := Keeper{}
	ctx := sdk.Context{}.WithContext(context.Background())
	var calls []string
	newHooks := func(name string) *tracing.Hooks {
		return &tracing.Hooks{OnEnter: func(_ int, _ byte, _, _ common.Address, _ []byte, _ uint64, _ *big.Int) {
			calls = append(calls, name)
		}}
	}
	k.SetApplicationTracerFactories(
		func(ctx sdk.Context, _ vmtracer.ExecutionInfo) (sdk.Context, vmtracer.Tracer, error) {
			return ctx, &testExecutionTracer{hooks: newHooks("application-1")}, nil
		},
		func(ctx sdk.Context, _ vmtracer.ExecutionInfo) (sdk.Context, vmtracer.Tracer, error) {
			return ctx, &testExecutionTracer{hooks: newHooks("application-2")}, nil
		},
	)
	_, hooks, err := k.prepareTracingWithBase(ctx, core.Message{}, statedb.NewEmptyTxConfig(), false, newHooks("base"))
	require.NoError(t, err)
	hooks.OnEnter(0, 0, common.Address{}, common.Address{}, nil, 0, nil)
	hooks.OnExit(0, nil, 0, nil, false)
	require.Equal(t, []string{"base", "application-1", "application-2"}, calls)
}

func TestPrepareTracingStopsOnFactoryError(t *testing.T) {
	type contextKey struct{}
	k := Keeper{}
	ctx := sdk.Context{}.WithContext(context.Background())
	factoryErr := errors.New("tracer initialization failed")
	var factoryCalls []int
	k.SetApplicationTracerFactories(
		func(ctx sdk.Context, _ vmtracer.ExecutionInfo) (sdk.Context, vmtracer.Tracer, error) {
			factoryCalls = append(factoryCalls, 0)
			return ctx.WithValue(contextKey{}, "initialized"), nil, nil
		},
		func(ctx sdk.Context, _ vmtracer.ExecutionInfo) (sdk.Context, vmtracer.Tracer, error) {
			factoryCalls = append(factoryCalls, 1)
			return sdk.Context{}, nil, factoryErr
		},
		func(ctx sdk.Context, _ vmtracer.ExecutionInfo) (sdk.Context, vmtracer.Tracer, error) {
			factoryCalls = append(factoryCalls, 2)
			return ctx, nil, nil
		},
	)

	actualCtx, hooks, err := k.prepareTracing(ctx, core.Message{}, statedb.NewEmptyTxConfig(), true)
	require.ErrorIs(t, err, factoryErr)
	require.ErrorContains(t, err, "factory at index 1")
	require.Nil(t, hooks)
	require.Equal(t, []int{0, 1}, factoryCalls)
	require.Equal(t, "initialized", actualCtx.Value(contextKey{}))
}

type stubTransferState struct {
	vm.StateDB
	balance uint256.Int
}

func (s *stubTransferState) AddBalance(common.Address, *uint256.Int, tracing.BalanceChangeReason) uint256.Int {
	return s.balance
}

func (s *stubTransferState) SubBalance(common.Address, *uint256.Int, tracing.BalanceChangeReason) uint256.Int {
	return s.balance
}

func TestNativeTransferJournalInstalledAtTransactionStart(t *testing.T) {
	configurator := types.NewEVMConfigurator()
	configurator.ResetTestConfig()
	require.NoError(t, types.SetChainConfig(types.DefaultChainConfig(0)))
	t.Cleanup(configurator.ResetTestConfig)

	collector := application.NewCollector()
	var manager *vmtracer.Manager
	manager = vmtracer.New(&tracing.Hooks{OnTxStart: func(*tracing.VMContext, *ethtypes.Transaction, common.Address) {
		manager.InstallApplication(collector)
		manager.SetCodeReader(func(common.Address) []byte { return nil })
	}})
	ctx := vmtracer.WithManager(sdk.Context{}.WithContext(context.Background()).
		WithBlockHeader(cmtproto.Header{Height: 1, Time: time.Unix(1, 0)}).
		WithConsensusParams(cmtproto.ConsensusParams{Block: &cmtproto.BlockParams{MaxGas: 30_000_000}}), manager)
	k := Keeper{}
	state := &stubTransferState{}
	evm, restore := k.newEVMWithOverridePrecompiles(ctx, core.Message{}, &statedb.EVMConfig{Params: types.DefaultParams()}, manager.Hooks(), state, true)
	defer restore()
	from, to := common.Address{1}, common.Address{2}
	manager.Hooks().OnTxStart(nil, nil, from)
	manager.Hooks().OnEnter(0, byte(vm.CALL), from, to, nil, 100, big.NewInt(7))
	evm.Context.Transfer(state, from, to, uint256.NewInt(7), &params.Rules{})
	manager.Hooks().OnExit(0, nil, 0, nil, false)
	require.NoError(t, collector.Error())
	facts := collector.Observations()
	require.Len(t, facts, 3)
	require.Equal(t, vmtracer.NativeTransfer, facts[1].Kind)
	require.Equal(t, big.NewInt(7), facts[1].Amount)
}
