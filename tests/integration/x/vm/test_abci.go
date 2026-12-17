package vm

import (
	"math/big"
	"time"

	ethparams "github.com/ethereum/go-ethereum/params"

	abcitypes "github.com/cometbft/cometbft/abci/types"

	basefactory "github.com/cosmos/evm/testutil/integration/base/factory"
	"github.com/cosmos/evm/testutil/integration/evm/factory"
	"github.com/cosmos/evm/testutil/integration/evm/grpc"
	"github.com/cosmos/evm/testutil/integration/evm/network"
	testkeyring "github.com/cosmos/evm/testutil/keyring"
	evmtypes "github.com/cosmos/evm/x/vm/types"

	"github.com/cosmos/cosmos-sdk/crypto/keys/ed25519"
	sdk "github.com/cosmos/cosmos-sdk/types"
	stakingtypes "github.com/cosmos/cosmos-sdk/x/staking/types"
)

func (s *KeeperTestSuite) TestEndBlock() {
	keyring := testkeyring.New(2)
	unitNetwork := network.NewUnitTestNetwork(
		s.Create,
		network.WithPreFundedAccounts(keyring.GetAllAccAddrs()...),
	)
	ctx := unitNetwork.GetContext()
	preEventManager := ctx.EventManager()
	s.Require().Equal(0, len(preEventManager.Events()))

	err := unitNetwork.App.GetEVMKeeper().EndBlock(ctx)
	s.Require().NoError(err)

	postEventManager := unitNetwork.GetContext().EventManager()
	// should emit 1 EventTypeBlockBloom event on EndBlock
	s.Require().Equal(1, len(postEventManager.Events()))
	s.Require().Equal(evmtypes.EventTypeBlockBloom, postEventManager.Events()[0].Type)
}

// TestEthereumTxWhileConsKeyRotates checks that Ethereum transactions succeed in the blocks around a
// consensus key rotation. CometBFT uses the new key from the block at whose end x/staking applies it.
func (s *KeeperTestSuite) TestEthereumTxWhileConsKeyRotates() {
	keyring := testkeyring.New(2)
	operator, sender := keyring.GetKey(0), keyring.GetKey(1)
	unitNetwork := network.NewUnitTestNetwork(
		s.Create,
		network.WithPreFundedAccounts(keyring.GetAllAccAddrs()...),
		network.WithAmountOfValidators(1),
		network.WithValidatorOperators([]sdk.AccAddress{operator.AccAddr}),
	)
	txFactory := factory.New(unitNetwork, grpc.NewIntegrationHandler(unitNetwork))
	app := unitNetwork.App

	validator := unitNetwork.GetValidators()[0]
	oldConsAddr, err := validator.GetConsAddr()
	s.Require().NoError(err)
	newPubKey := ed25519.GenPrivKey().PubKey()
	newConsAddr := sdk.ConsAddress(newPubKey.Address())

	// The rotation is included in block H. CometBFT uses the new key from block H+2.
	msg, err := stakingtypes.NewMsgRotateConsPubKey(validator.GetOperator(), newPubKey)
	s.Require().NoError(err)
	res, err := txFactory.CommitCosmosTx(operator.Priv, basefactory.CosmosTxArgs{Msgs: []sdk.Msg{msg}})
	s.Require().NoError(err)
	s.Require().True(res.IsOK(), res.Log)
	rotationHeight := unitNetwork.GetContext().BlockHeight()
	blockTime := unitNetwork.GetContext().BlockTime()

	for i, proposer := range []sdk.ConsAddress{oldConsAddr, newConsAddr, newConsAddr} {
		height := rotationHeight + 1 + int64(i)
		blockTime = blockTime.Add(time.Second)
		tx, err := txFactory.GenerateSignedEthTx(sender.Priv, evmtypes.EvmTxArgs{
			Nonce:    uint64(i), //#nosec G115 -- loop index
			To:       &operator.Addr,
			Amount:   big.NewInt(1),
			GasLimit: ethparams.TxGas,
			GasPrice: big.NewInt(2_000_000_000),
		})
		s.Require().NoError(err)
		txBytes, err := unitNetwork.GetEncodingConfig().TxConfig.TxEncoder()(tx)
		s.Require().NoError(err)

		block, err := app.FinalizeBlock(&abcitypes.RequestFinalizeBlock{
			Height:          height,
			Time:            blockTime,
			ProposerAddress: proposer,
			Txs:             [][]byte{txBytes},
		})
		s.Require().NoError(err)
		s.Require().Len(block.TxResults, 1)
		s.Require().True(block.TxResults[0].IsOK(), "block H+%d: %s", i+1, block.TxResults[0].Log)
		// the check state is still the state this block executed on
		coinbase, err := app.GetEVMKeeper().GetCoinbaseAddress(app.GetBaseApp().NewContext(true), proposer)
		s.Require().NoError(err)
		s.Require().Equal(operator.Addr, coinbase)

		_, err = app.Commit()
		s.Require().NoError(err)
	}

	rotated, err := app.GetStakingKeeper().GetValidatorByConsAddr(app.GetBaseApp().NewContext(true), newConsAddr)
	s.Require().NoError(err)
	s.Require().Equal(validator.GetOperator(), rotated.GetOperator())
}
