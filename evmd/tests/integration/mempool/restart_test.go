package mempool

import (
	"fmt"
	"math/big"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	abci "github.com/cometbft/cometbft/abci/types"

	dbm "github.com/cosmos/cosmos-db"
	evm "github.com/cosmos/evm"
	"github.com/cosmos/evm/evmd"
	"github.com/cosmos/evm/evmd/tests/integration"
	testapp "github.com/cosmos/evm/testutil/app"
	testconstants "github.com/cosmos/evm/testutil/constants"
	basefactory "github.com/cosmos/evm/testutil/integration/base/factory"
	"github.com/cosmos/evm/testutil/integration/evm/factory"
	"github.com/cosmos/evm/testutil/integration/evm/grpc"
	"github.com/cosmos/evm/testutil/integration/evm/network"
	"github.com/cosmos/evm/testutil/keyring"
	evmtypes "github.com/cosmos/evm/x/vm/types"

	"cosmossdk.io/log/v2"
	sdkmath "cosmossdk.io/math"

	"github.com/cosmos/cosmos-sdk/baseapp"
	sdk "github.com/cosmos/cosmos-sdk/types"
	banktypes "github.com/cosmos/cosmos-sdk/x/bank/types"
)

// TestRestartedNodeAcceptsTxs checks that a node accepts txs after a restart
// before it has seen a new block, and proposes them in that block.
func TestRestartedNodeAcceptsTxs(t *testing.T) {
	for _, height := range []int64{2, 5} {
		t.Run(fmt.Sprintf("restart at height %d", height), func(t *testing.T) {
			db, home := dbm.NewMemDB(), t.TempDir()
			startApp := func(chainID string, evmChainID uint64, opts ...func(*baseapp.BaseApp)) *evmd.EVMD {
				appOpts := integration.NewAppOptionsWithFlagHomeAndChainID(home, evmChainID)
				return evmd.NewExampleApp(log.NewNopLogger(), db, true, appOpts, append(opts, baseapp.SetChainID(chainID))...)
			}
			create := func(chainID string, evmChainID uint64, opts ...func(*baseapp.BaseApp)) evm.EvmApp {
				return startApp(chainID, evmChainID, opts...)
			}

			keys := keyring.New(3)
			nw := network.NewUnitTestNetwork(
				testapp.ToEvmAppCreator[evm.IntegrationNetworkApp](create, "evm.IntegrationNetworkApp"),
				network.WithPreFundedAccounts(keys.GetAllAccAddrs()...),
			)
			for nw.App.LastBlockHeight() < height {
				require.NoError(t, nw.NextBlock())
			}

			txFactory := factory.New(nw, grpc.NewIntegrationHandler(nw))
			gasPrice, gas := sdkmath.NewInt(5_000_000_000), uint64(200_000)
			amount := sdk.NewCoins(sdk.NewInt64Coin(testconstants.ExampleAttoDenom, 1000))
			cosmosTx, err := txFactory.BuildCosmosTx(keys.GetPrivKey(0), basefactory.CosmosTxArgs{
				Msgs:     []sdk.Msg{banktypes.NewMsgSend(keys.GetAccAddr(0), keys.GetAccAddr(2), amount)},
				GasPrice: &gasPrice,
				Gas:      &gas,
			})
			require.NoError(t, err)
			to := keys.GetAddr(2)
			evmTx, err := txFactory.GenerateSignedEthTx(keys.GetPrivKey(1), evmtypes.EvmTxArgs{
				To:       &to,
				Amount:   big.NewInt(1000),
				GasLimit: gas,
				GasPrice: gasPrice.BigInt(),
			})
			require.NoError(t, err)

			// restart with the same db, a new process starts without EVM globals
			require.NoError(t, nw.App.Close())
			evmtypes.NewEVMConfigurator().ResetTestConfig()
			app := startApp(nw.GetChainID(), nw.GetEIP155ChainID().Uint64())
			defer func() { require.NoError(t, app.Close()) }()
			require.Equal(t, height, app.LastBlockHeight())

			var txs [][]byte
			for _, tx := range []sdk.Tx{cosmosTx, evmTx} {
				txBytes, err := app.GetTxConfig().TxEncoder()(tx)
				require.NoError(t, err)
				txs = append(txs, txBytes)

				// the txpool processes the loaded commit in the background
				require.EventuallyWithT(t, func(c *assert.CollectT) {
					res, err := app.CheckTx(&abci.RequestCheckTx{Tx: txBytes, Type: abci.CheckTxType_New})
					require.NoError(c, err)
					require.True(c, res.IsOK(), res.Log)
				}, 5*time.Second, 10*time.Millisecond)
			}
			require.Eventually(t, func() bool { return app.GetMempool().CountTx() == len(txs) }, 5*time.Second, 10*time.Millisecond)

			header := nw.GetContext().BlockHeader()
			proposal, err := app.PrepareProposal(&abci.RequestPrepareProposal{
				Height:          height + 1,
				Time:            header.Time.Add(time.Second),
				ProposerAddress: header.ProposerAddress,
				MaxTxBytes:      1_000_000,
			})
			require.NoError(t, err)
			require.ElementsMatch(t, txs, proposal.Txs)
		})
	}
}
