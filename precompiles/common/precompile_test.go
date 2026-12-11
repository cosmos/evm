package common

import (
	"errors"
	"math/big"
	"testing"

	"github.com/ethereum/go-ethereum/accounts/abi"
	"github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/core/vm"
	"github.com/ethereum/go-ethereum/params"
	"github.com/holiman/uint256"
	"github.com/stretchr/testify/require"

	"github.com/cosmos/evm/x/vm/statedb"
	vmtypes "github.com/cosmos/evm/x/vm/types"
	"github.com/cosmos/evm/x/vm/types/mocks"

	storev2types "github.com/cosmos/cosmos-sdk/store/v2/types"
	"github.com/cosmos/cosmos-sdk/testutil"
	sdk "github.com/cosmos/cosmos-sdk/types"
)

type testKeeper struct {
	statedb.Keeper
	keys map[string]storev2types.StoreKey
}

func (k testKeeper) KVStoreKeys() map[string]storev2types.StoreKey {
	return k.keys
}

func TestRunNativeAction(t *testing.T) {
	t.Run("rejected call does not leak snapshot", func(t *testing.T) {
		keys := storev2types.NewKVStoreKeys("evm")
		tkeys := storev2types.NewTransientStoreKeys("evm_transient")
		ctx := testutil.DefaultContext(keys["evm"], tkeys["evm_transient"])

		keeper := testKeeper{keys: map[string]storev2types.StoreKey{"evm": keys["evm"]}}
		stateDB := statedb.New(ctx, keeper, statedb.NewEmptyTxConfig())
		evm := vm.NewEVM(vm.BlockContext{}, stateDB, &params.ChainConfig{}, vm.Config{})
		evm.StateDB = stateDB

		contract := &vm.Contract{Gas: 10_000_000}
		p := Precompile{}
		action := func(_ sdk.Context) ([]byte, error) { return nil, nil }

		// exhaust the precompile call limit
		for i := uint64(0); i < vmtypes.MaxPrecompileCalls; i++ {
			_, err := p.RunNativeAction(evm, contract, action)
			require.NoError(t, err)
		}

		// baseline snapshot indices; consecutive snapshots differ by exactly one
		s0 := stateDB.MultiStoreSnapshot()
		s1 := stateDB.MultiStoreSnapshot()
		require.Equal(t, s0+1, s1)

		for i := 0; i < 5; i++ {
			_, err := p.RunNativeAction(evm, contract, action)
			require.Error(t, err)
		}

		s2 := stateDB.MultiStoreSnapshot()
		require.Equal(t, s1+1, s2)
	})

	t.Run("failing action is charged for the gas it consumed", func(t *testing.T) {
		storeKey := storev2types.NewKVStoreKey("test")
		tKey := storev2types.NewTransientStoreKey("test_t")
		ctx := testutil.DefaultContext(storeKey, tKey)

		stateDB := statedb.New(ctx, mocks.NewEVMKeeper(), statedb.NewEmptyTxConfig())
		evm := vm.NewEVM(vm.BlockContext{BlockNumber: big.NewInt(1), Time: 1}, stateDB, params.TestChainConfig, vm.Config{})

		precompileAddr := common.HexToAddress("0x0000000000000000000000000000000000000900")
		p := Precompile{
			KvGasConfig:          storev2types.KVGasConfig(),
			TransientKVGasConfig: storev2types.TransientGasConfig(),
			ContractAddress:      precompileAddr,
		}

		const (
			gasLimit    = uint64(1_000_000)
			actionGas   = uint64(400_000)
			expGasAfter = gasLimit - actionGas
		)
		contract := vm.NewContract(common.HexToAddress("0x1"), precompileAddr, uint256.NewInt(0), gasLimit, nil)

		_, err := p.RunNativeAction(evm, contract, func(ctx sdk.Context) ([]byte, error) {
			ctx.GasMeter().ConsumeGas(actionGas, "native work")
			return nil, errors.New("action failed")
		})
		require.ErrorIs(t, err, vm.ErrExecutionReverted)
		require.Equal(t, expGasAfter, contract.Gas, "gas consumed by a failing action must be charged")
	})

	newGasTestSetup := func(t *testing.T, gasLimit uint64) (Precompile, *vm.EVM, *vm.Contract) {
		t.Helper()
		storeKey := storev2types.NewKVStoreKey("test")
		tKey := storev2types.NewTransientStoreKey("test_t")
		ctx := testutil.DefaultContext(storeKey, tKey)

		stateDB := statedb.New(ctx, mocks.NewEVMKeeper(), statedb.NewEmptyTxConfig())
		evm := vm.NewEVM(vm.BlockContext{BlockNumber: big.NewInt(1), Time: 1}, stateDB, params.TestChainConfig, vm.Config{})

		precompileAddr := common.HexToAddress("0x0000000000000000000000000000000000000900")
		p := Precompile{
			KvGasConfig:          storev2types.KVGasConfig(),
			TransientKVGasConfig: storev2types.TransientGasConfig(),
			ContractAddress:      precompileAddr,
		}
		contract := vm.NewContract(common.HexToAddress("0x1"), precompileAddr, uint256.NewInt(0), gasLimit, nil)
		return p, evm, contract
	}

	t.Run("failing action keeps its revert reason", func(t *testing.T) {
		const errMsg = "invalid input"
		p, evm, contract := newGasTestSetup(t, 100_000)

		bz, err := p.RunNativeAction(evm, contract, func(ctx sdk.Context) ([]byte, error) {
			ctx.GasMeter().ConsumeGas(5_000, "work before failing")
			return nil, errors.New(errMsg)
		})
		require.ErrorIs(t, err, vm.ErrExecutionReverted)
		reason, unpackErr := abi.UnpackRevert(bz)
		require.NoError(t, unpackErr, "revert data should be an ABI-encoded Error(string)")
		require.Equal(t, errMsg, reason, "revert reason should be the action's error")
	})

	t.Run("out of gas inside the action charges the remaining gas", func(t *testing.T) {
		const gasLimit = uint64(100_000)
		p, evm, contract := newGasTestSetup(t, gasLimit)

		_, err := p.RunNativeAction(evm, contract, func(ctx sdk.Context) ([]byte, error) {
			// overshoot the meter so the consumed amount exceeds the contract's gas
			ctx.GasMeter().ConsumeGas(gasLimit+1, "work past the limit")
			return nil, nil
		})
		require.ErrorIs(t, err, vm.ErrOutOfGas)
		require.Zero(t, contract.Gas, "an out-of-gas action must use up the contract's remaining gas")
	})
}
