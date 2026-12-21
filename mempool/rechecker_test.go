package mempool_test

import (
	"testing"

	ethtypes "github.com/ethereum/go-ethereum/core/types"
	"github.com/stretchr/testify/require"

	"github.com/cosmos/evm/mempool"

	sdk "github.com/cosmos/cosmos-sdk/types"
)

func TestRecheckCosmosRecoversPanic(t *testing.T) {
	panickingAnte := func(ctx sdk.Context, tx sdk.Tx, simulate bool) (sdk.Context, error) {
		panic("Int overflow")
	}

	rechecker := mempool.NewTxRechecker(panickingAnte, encodedTxConverter{})

	ctx, err := rechecker.RecheckCosmos(sdk.Context{}, nil)
	require.Error(t, err)
	require.Contains(t, err.Error(), "Int overflow")
	require.Equal(t, sdk.Context{}, ctx)
}

// encodedTxConverter converts every Ethereum tx to a nil Cosmos tx and encodes any Cosmos tx as encodedTxBytes.
type encodedTxConverter struct {
	encodedTxBytes []byte
}

func (c encodedTxConverter) EVMTxToCosmosTx(_ *ethtypes.Transaction) (sdk.Tx, error) { return nil, nil }
func (c encodedTxConverter) CosmosTx(_ sdk.Tx) ([]byte, error)                       { return c.encodedTxBytes, nil }

func TestRecheckRunsAnteOnEncodedTx(t *testing.T) {
	encodedTxBytes := []byte("encoded cosmos tx")
	var anteTxBytes []byte
	capturingAnte := func(ctx sdk.Context, _ sdk.Tx, _ bool) (sdk.Context, error) {
		anteTxBytes = ctx.TxBytes()
		return ctx, nil
	}

	capturingRechecker := mempool.NewTxRechecker(capturingAnte, encodedTxConverter{encodedTxBytes: encodedTxBytes})
	_, err := capturingRechecker.RecheckEVM(sdk.Context{}, ethtypes.NewTx(&ethtypes.LegacyTx{}))

	require.NoError(t, err)
	require.Equal(t, encodedTxBytes, anteTxBytes)

	anteTxBytes = nil
	_, err = capturingRechecker.RecheckCosmos(sdk.Context{}, nil)

	require.NoError(t, err)
	require.Equal(t, encodedTxBytes, anteTxBytes)
}
