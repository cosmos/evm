package vm

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"errors"
	"fmt"
	"math"
	"math/big"
	"slices"

	"github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/common/hexutil"
	"github.com/ethereum/go-ethereum/core"
	"github.com/ethereum/go-ethereum/core/tracing"
	gethtypes "github.com/ethereum/go-ethereum/core/types"
	"github.com/ethereum/go-ethereum/crypto"
	"github.com/ethereum/go-ethereum/params"
	"github.com/holiman/uint256"

	"github.com/cometbft/cometbft/crypto/tmhash"
	tmproto "github.com/cometbft/cometbft/proto/tendermint/types"

	rpctypes "github.com/cosmos/evm/rpc/types"
	"github.com/cosmos/evm/testutil/config"
	"github.com/cosmos/evm/testutil/integration/evm/factory"
	"github.com/cosmos/evm/testutil/integration/evm/grpc"
	"github.com/cosmos/evm/testutil/integration/evm/network"
	"github.com/cosmos/evm/testutil/integration/evm/utils"
	testKeyring "github.com/cosmos/evm/testutil/keyring"
	utiltx "github.com/cosmos/evm/testutil/tx"
	erc20types "github.com/cosmos/evm/x/erc20/types"
	feemarkettypes "github.com/cosmos/evm/x/feemarket/types"
	"github.com/cosmos/evm/x/vm/keeper"
	"github.com/cosmos/evm/x/vm/statedb"
	vmtracer "github.com/cosmos/evm/x/vm/tracer"
	applicationtracer "github.com/cosmos/evm/x/vm/tracer/application"
	"github.com/cosmos/evm/x/vm/types"

	sdkmath "cosmossdk.io/math"

	storetypes "github.com/cosmos/cosmos-sdk/store/v2/types"
	sdk "github.com/cosmos/cosmos-sdk/types"
	authtypes "github.com/cosmos/cosmos-sdk/x/auth/types"
	banktypes "github.com/cosmos/cosmos-sdk/x/bank/types"
	consensustypes "github.com/cosmos/cosmos-sdk/x/consensus/types"
	govtypes "github.com/cosmos/cosmos-sdk/x/gov/types"
)

const TestPostProcessingEventType = "test_post_processing_event"

func (s *KeeperTestSuite) TestContextSetConsensusParams() {
	// set new value of max gas in consensus params
	maxGas := int64(123456789)
	res, err := s.Network.App.GetConsensusParamsKeeper().Params(s.Network.GetContext(), &consensustypes.QueryParamsRequest{})
	s.Require().NoError(err)
	consParams := res.Params
	consParams.Block.MaxGas = maxGas
	_, err = s.Network.App.GetConsensusParamsKeeper().UpdateParams(s.Network.GetContext(), &consensustypes.MsgUpdateParams{
		Authority: authtypes.NewModuleAddress(govtypes.ModuleName).String(),
		Block:     consParams.Block,
		Evidence:  consParams.Evidence,
		Validator: consParams.Validator,
		Abci:      consParams.Abci,
	})
	s.Require().NoError(err)

	queryContext := s.Network.GetQueryContext()
	proposerAddress := queryContext.BlockHeader().ProposerAddress
	cfg, err := s.Network.App.GetEVMKeeper().EVMConfig(queryContext, proposerAddress)
	s.Require().NoError(err)

	sender := s.Keyring.GetKey(0)
	recipient := s.Keyring.GetAddr(1)
	msg, err := s.Factory.GenerateGethCoreMsg(sender.Priv, types.EvmTxArgs{
		To:     &recipient,
		Amount: big.NewInt(100),
	})
	s.Require().NoError(err)

	// evm should query the max gas from consensus keeper, yielding the number set above.
	vm := s.Network.App.GetEVMKeeper().NewEVM(queryContext, *msg, cfg, nil, s.Network.GetStateDB())

	s.Require().Equal(vm.Context.GasLimit, uint64(maxGas))

	// if we explicitly set the consensus params in context, like when Cosmos builds a transaction context,
	// we should use that value, and not query the consensus params from the keeper.
	consParams.Block.MaxGas = 54321
	queryContext = queryContext.WithConsensusParams(*consParams)
	vm = s.Network.App.GetEVMKeeper().NewEVM(queryContext, *msg, cfg, nil, s.Network.GetStateDB())
	//nolint:gosec
	s.Require().Equal(vm.Context.GasLimit, uint64(consParams.Block.MaxGas))
}

func (s *KeeperTestSuite) TestGetHashFn() {
	s.SetupTest()
	s.Require().NoError(s.Network.NextBlock())
	ctx := s.Network.GetContext()
	height := uint64(ctx.BlockHeight()) //nolint:gosec // G115
	headerHash := common.BytesToHash(ctx.HeaderHash())
	fmt.Println("get headerHash", height, headerHash)

	testCases := []struct {
		msg      string
		height   uint64
		malleate func() sdk.Context
		expHash  common.Hash
	}{
		{
			"case 1.1: context hash cached",
			height,
			func() sdk.Context {
				return s.Network.GetContext().WithHeaderHash(
					tmhash.Sum([]byte("header")),
				)
			},
			common.BytesToHash(tmhash.Sum([]byte("header"))),
		},
		{
			"case 1.2: works for invalid CometBFT header",
			height,
			func() sdk.Context {
				header := tmproto.Header{}
				header.Height = s.Network.GetContext().BlockHeight()
				return s.Network.GetContext().WithBlockHeader(header)
			},
			headerHash,
		},
		{
			"case 2.1: height lower than current one works",
			height,
			func() sdk.Context {
				return s.Network.GetContext().WithBlockHeight(10)
			},
			headerHash,
		},
		{
			"case 3: height greater than current one",
			200,
			func() sdk.Context { return s.Network.GetContext() },
			common.Hash{},
		},
	}

	for _, tc := range testCases {
		s.Run(fmt.Sprintf("Case %s", tc.msg), func() {
			ctx := tc.malleate()

			// Function being tested
			hash := s.Network.App.GetEVMKeeper().GetHashFn(ctx)(tc.height)
			s.Require().Equal(tc.expHash, hash)

			err := s.Network.NextBlock()
			s.Require().NoError(err)
		})
	}
}

func (s *KeeperTestSuite) TestGetCoinbaseAddress() {
	s.SetupTest()
	validators := s.Network.GetValidators()
	proposerAddressHex := utils.ValidatorConsAddressToHex(
		validators[0].OperatorAddress,
	)

	testCases := []struct {
		msg      string
		malleate func() sdk.Context
		expPass  bool
		expEmpty bool
	}{
		{
			"empty proposer address - should return empty address without error",
			func() sdk.Context {
				header := s.Network.GetContext().BlockHeader()
				header.ProposerAddress = sdk.ConsAddress{}
				return s.Network.GetContext().WithBlockHeader(header)
			},
			true,
			true,
		},
		{
			"validator not found",
			func() sdk.Context {
				header := s.Network.GetContext().BlockHeader()
				header.ProposerAddress = []byte{1, 2, 3}
				return s.Network.GetContext().WithBlockHeader(header)
			},
			false,
			false,
		},
		{
			"success",
			func() sdk.Context {
				return s.Network.GetContext()
			},
			true,
			false,
		},
	}

	for _, tc := range testCases {
		s.Run(fmt.Sprintf("Case %s", tc.msg), func() {
			ctx := tc.malleate()
			var proposerAddress sdk.ConsAddress
			if tc.expEmpty {
				proposerAddress = sdk.ConsAddress{}
			} else {
				proposerAddress = ctx.BlockHeader().ProposerAddress
			}

			// Function being tested
			coinbase, err := s.Network.App.GetEVMKeeper().GetCoinbaseAddress(
				ctx,
				proposerAddress,
			)

			if tc.expPass {
				s.Require().NoError(err)
				if tc.expEmpty {
					s.Require().Equal(common.Address{}, coinbase)
				} else {
					s.Require().Equal(proposerAddressHex, coinbase)
				}
			} else {
				s.Require().Error(err)
			}
		})
	}
}

func (s *KeeperTestSuite) TestGetEthIntrinsicGas() {
	s.SetupTest()
	testCases := []struct {
		name               string
		data               []byte
		accessList         gethtypes.AccessList
		height             int64
		isContractCreation bool
		noError            bool
		expGas             uint64
	}{
		{
			"no data, no accesslist, not contract creation, not homestead, not istanbul, not shanghai",
			nil,
			nil,
			1,
			false,
			true,
			params.TxGas,
		},
		{
			"with one zero data, no accesslist, not contract creation, not homestead, not istanbul, not shanghai",
			[]byte{0},
			nil,
			1,
			false,
			true,
			params.TxGas + params.TxDataZeroGas*1,
		},
		{
			"with one non zero data, no accesslist, not contract creation, not homestead, not istanbul, not shanghai",
			[]byte{1},
			nil,
			1,
			true,
			true,
			params.TxGas + params.TxDataNonZeroGasFrontier*1,
		},
		{
			"no data, one accesslist, not contract creation, not homestead, not istanbul, not shanghai",
			nil,
			[]gethtypes.AccessTuple{
				{},
			},
			1,
			false,
			true,
			params.TxGas + params.TxAccessListAddressGas,
		},
		{
			"no data, one accesslist with one storageKey, not contract creation, not homestead, not istanbul, not shanghai",
			nil,
			[]gethtypes.AccessTuple{
				{StorageKeys: make([]common.Hash, 1)},
			},
			1,
			false,
			true,
			params.TxGas + params.TxAccessListAddressGas + params.TxAccessListStorageKeyGas*1,
		},
		{
			"no data, no accesslist, is contract creation, is homestead, not istanbul, not shanghai",
			nil,
			nil,
			2,
			true,
			true,
			params.TxGasContractCreation,
		},
		{
			"with one zero data, no accesslist, not contract creation, is homestead, is istanbul, not shanghai",
			[]byte{1},
			nil,
			3,
			false,
			true,
			params.TxGas + params.TxDataNonZeroGasEIP2028*1,
		},
	}

	for _, tc := range testCases {
		s.Run(fmt.Sprintf("Case %s", tc.name), func() {
			ethCfg := types.GetEthChainConfig()
			ethCfg.HomesteadBlock = big.NewInt(2)
			ethCfg.IstanbulBlock = big.NewInt(3)
			signer := gethtypes.LatestSignerForChainID(ethCfg.ChainID)

			// in the future, fork not enabled
			shanghaiTime := uint64(s.Network.GetContext().BlockTime().Unix()) + 10000 //#nosec G115 -- int overflow is not a concern here
			ethCfg.ShanghaiTime = &shanghaiTime

			ctx := s.Network.GetContext().WithBlockHeight(tc.height)

			addr := s.Keyring.GetAddr(0)
			krSigner := utiltx.NewSigner(s.Keyring.GetPrivKey(0))
			nonce := s.Network.App.GetEVMKeeper().GetNonce(ctx, addr)
			m, err := newNativeMessage(
				nonce,
				addr,
				krSigner,
				signer,
				gethtypes.AccessListTxType,
				tc.data,
				tc.accessList,
				nil,
			)
			s.Require().NoError(err)

			// Function being tested
			gas, err := s.Network.App.GetEVMKeeper().GetEthIntrinsicGas(
				ctx,
				*m,
				ethCfg,
				tc.isContractCreation,
			)

			if tc.noError {
				s.Require().NoError(err)
			} else {
				s.Require().Error(err)
			}

			s.Require().Equal(tc.expGas, gas)
		})
	}
}

func (s *KeeperTestSuite) TestGasToRefund() {
	s.SetupTest()
	testCases := []struct {
		name           string
		gasconsumed    uint64
		refundQuotient uint64
		expGasRefund   uint64
		expPanic       bool
	}{
		{
			"gas refund 5",
			5,
			1,
			5,
			false,
		},
		{
			"gas refund 10",
			10,
			1,
			10,
			false,
		},
		{
			"gas refund availableRefund",
			11,
			1,
			10,
			false,
		},
		{
			"gas refund quotient 0",
			11,
			0,
			0,
			true,
		},
	}

	for _, tc := range testCases {
		s.Run(fmt.Sprintf("Case %s", tc.name), func() {
			vmdb := s.Network.GetStateDB()
			vmdb.AddRefund(10)

			if tc.expPanic {
				panicF := func() {
					keeper.GasToRefund(vmdb.GetRefund(), tc.gasconsumed, tc.refundQuotient)
				}
				s.Require().Panics(panicF)
			} else {
				gr := keeper.GasToRefund(vmdb.GetRefund(), tc.gasconsumed, tc.refundQuotient)
				s.Require().Equal(tc.expGasRefund, gr)
			}
		})
	}
}

func (s *KeeperTestSuite) TestRefundGas() {
	// FeeCollector account is pre-funded with enough tokens
	// for refund to work
	// NOTE: everything should happen within the same block for
	// feecollector account to remain funded
	baseDenom := types.GetEVMCoinDenom()

	coins := sdk.NewCoins(sdk.NewCoin(
		baseDenom,
		sdkmath.NewInt(6e18),
	))
	balances := []banktypes.Balance{
		{
			Address: authtypes.NewModuleAddress(authtypes.FeeCollectorName).String(),
			Coins:   coins,
		},
	}
	bankGenesis := banktypes.DefaultGenesisState()
	bankGenesis.Balances = balances
	customGenesis := network.CustomGenesisState{}
	customGenesis[banktypes.ModuleName] = bankGenesis

	Keyring := testKeyring.New(2)
	unitNetwork := network.NewUnitTestNetwork(
		s.Create,
		network.WithPreFundedAccounts(Keyring.GetAllAccAddrs()...),
		network.WithCustomGenesis(customGenesis),
	)
	grpcHandler := grpc.NewIntegrationHandler(unitNetwork)
	txFactory := factory.New(unitNetwork, grpcHandler)

	// With virtual fee collection enabled, RefundGas uses virtual balance.
	// Move the fee collector's real coins into its virtual balance.
	feeCollectorAddr := authtypes.NewModuleAddress(authtypes.FeeCollectorName)
	err := unitNetwork.App.GetBankKeeper().SendCoinsFromAccountToModuleVirtual(
		unitNetwork.GetContext(), feeCollectorAddr, authtypes.FeeCollectorName, coins,
	)
	s.Require().NoError(err)

	sender := Keyring.GetKey(0)
	recipient := Keyring.GetAddr(1)

	testCases := []struct {
		name           string
		leftoverGas    uint64
		refundQuotient uint64
		noError        bool
		expGasRefund   uint64
		gasPrice       *big.Int
	}{
		{
			name:           "leftoverGas more than tx gas limit",
			leftoverGas:    params.TxGas + 1,
			refundQuotient: params.RefundQuotient,
			noError:        false,
			expGasRefund:   params.TxGas + 1,
		},
		{
			name:           "leftoverGas equal to tx gas limit, insufficient fee collector account",
			leftoverGas:    params.TxGas,
			refundQuotient: params.RefundQuotient,
			noError:        true,
			expGasRefund:   0,
		},
		{
			name:           "leftoverGas less than to tx gas limit",
			leftoverGas:    params.TxGas - 1,
			refundQuotient: params.RefundQuotient,
			noError:        true,
			expGasRefund:   0,
		},
		{
			name:           "no leftoverGas, refund half used gas ",
			leftoverGas:    0,
			refundQuotient: params.RefundQuotient,
			noError:        true,
			expGasRefund:   params.TxGas / params.RefundQuotient,
		},
		{
			name:           "invalid GasPrice in message",
			leftoverGas:    0,
			refundQuotient: params.RefundQuotient,
			noError:        false,
			expGasRefund:   params.TxGas / params.RefundQuotient,
			gasPrice:       big.NewInt(-100),
		},
	}

	for _, tc := range testCases {
		s.Run(fmt.Sprintf("Case %s", tc.name), func() {
			coreMsg, err := txFactory.GenerateGethCoreMsg(
				sender.Priv,
				types.EvmTxArgs{
					To:       &recipient,
					Amount:   big.NewInt(100),
					GasPrice: tc.gasPrice,
				},
			)
			s.Require().NoError(err)
			transactionGas := coreMsg.GasLimit

			vmdb := unitNetwork.GetStateDB()
			vmdb.AddRefund(params.TxGas)

			if tc.leftoverGas > transactionGas {
				return
			}

			gasUsed := transactionGas - tc.leftoverGas
			refund := keeper.GasToRefund(vmdb.GetRefund(), gasUsed, tc.refundQuotient)
			s.Require().Equal(tc.expGasRefund, refund)

			err = unitNetwork.App.GetEVMKeeper().RefundGas(
				unitNetwork.GetContext(),
				*coreMsg,
				refund,
				unitNetwork.GetBaseDenom(),
			)

			if tc.noError {
				s.Require().NoError(err)
			} else {
				s.Require().Error(err)
			}
		})
	}
}

func (s *KeeperTestSuite) TestResetGasMeterAndConsumeGas() {
	s.SetupTest()
	testCases := []struct {
		name        string
		gasConsumed uint64
		gasUsed     uint64
		expPanic    bool
	}{
		{
			"gas consumed 5, used 5",
			5,
			5,
			false,
		},
		{
			"gas consumed 5, used 10",
			5,
			10,
			false,
		},
		{
			"gas consumed 10, used 10",
			10,
			10,
			false,
		},
		{
			"gas consumed 11, used 10, NegativeGasConsumed panic",
			11,
			10,
			true,
		},
		{
			"gas consumed 1, used 10, overflow panic",
			1,
			math.MaxUint64,
			true,
		},
	}

	for _, tc := range testCases {
		s.Run(fmt.Sprintf("Case %s", tc.name), func() {
			panicF := func() {
				gm := storetypes.NewGasMeter(10)
				gm.ConsumeGas(tc.gasConsumed, "")
				ctx := s.Network.GetContext().WithGasMeter(gm)
				s.Network.App.GetEVMKeeper().ResetGasMeterAndConsumeGas(ctx, tc.gasUsed)
			}

			if tc.expPanic {
				s.Require().Panics(panicF)
			} else {
				s.Require().NotPanics(panicF)
			}
		})
	}
}

func (s *KeeperTestSuite) TestEVMConfig() {
	s.SetupTest()

	defaultChainEVMParams := config.NewEVMGenesisState().Params

	proposerAddress := s.Network.GetContext().BlockHeader().ProposerAddress
	cfg, err := s.Network.App.GetEVMKeeper().EVMConfig(
		s.Network.GetContext(),
		proposerAddress,
	)
	s.Require().NoError(err)
	s.Require().Equal(defaultChainEVMParams, cfg.Params)
	// london hardfork is enabled by default
	s.Require().Equal(big.NewInt(0), cfg.BaseFee)

	validators := s.Network.GetValidators()
	proposerHextAddress := utils.ValidatorConsAddressToHex(validators[0].OperatorAddress)
	s.Require().Equal(proposerHextAddress, cfg.CoinBase)
}

func (s *KeeperTestSuite) TestApplyTransaction() {
	s.EnableFeemarket = true
	defer func() { s.EnableFeemarket = false }()
	// FeeCollector account is pre-funded with enough tokens
	// for refund to work
	// NOTE: everything should happen within the same block for
	// feecollector account to remain funded
	s.SetupTest()
	// set bounded cosmos block gas limit
	ctx := s.Network.GetContext().WithBlockGasMeter(storetypes.NewGasMeter(1e6))
	err := s.Network.App.GetBankKeeper().MintCoins(ctx, "mint", sdk.NewCoins(sdk.NewCoin("aatom", sdkmath.NewInt(3e18))))
	s.Require().NoError(err)
	err = s.Network.App.GetBankKeeper().SendCoinsFromModuleToModule(ctx, "mint", "fee_collector", sdk.NewCoins(sdk.NewCoin("aatom", sdkmath.NewInt(3e18))))
	s.Require().NoError(err)
	// With virtual fee collection enabled, RefundGas uses virtual balance.
	// Move the fee collector's real coins into its virtual balance.
	feeCollectorAddr := authtypes.NewModuleAddress(authtypes.FeeCollectorName)
	err = s.Network.App.GetBankKeeper().SendCoinsFromAccountToModuleVirtual(
		ctx, feeCollectorAddr, authtypes.FeeCollectorName, sdk.NewCoins(sdk.NewCoin("aatom", sdkmath.NewInt(3e18))),
	)
	s.Require().NoError(err)
	testCases := []struct {
		name       string
		gasLimit   uint64
		requireErr bool
		errorMsg   string
	}{
		{
			"pass - set evm limit above cosmos block gas limit and refund",
			6e6,
			false,
			"",
		},
	}

	for _, tc := range testCases {
		s.Run(fmt.Sprintf("Case %s", tc.name), func() {
			tx, err := s.Factory.GenerateSignedEthTx(s.Keyring.GetPrivKey(0), types.EvmTxArgs{
				GasLimit: tc.gasLimit,
			})
			s.Require().NoError(err)
			initialBalance := s.Network.App.GetBankKeeper().GetBalance(ctx, s.Keyring.GetAccAddr(0), "aatom")

			ethMsg := tx.GetMsgs()[0].(*types.MsgEthereumTx)
			res, err := s.Network.App.GetEVMKeeper().ApplyTransaction(ctx, ethMsg.AsTransaction())
			s.Require().NoError(err)
			s.Require().Equal(res.GasUsed, uint64(3e6))
			// Half of the gas should be refunded based on the protocol refund cap.
			// Note that the balance should only increment by the refunded amount
			// because ApplyTransaction does not consume and take the gas from the user.
			balanceAfterRefund := s.Network.App.GetBankKeeper().GetBalance(ctx, s.Keyring.GetAccAddr(0), "aatom")
			expectedRefund := new(big.Int).Mul(new(big.Int).SetUint64(6e6/2), s.Network.App.GetEVMKeeper().GetBaseFee(ctx))
			s.Require().Equal(balanceAfterRefund.Sub(initialBalance).Amount, sdkmath.NewIntFromBigInt(expectedRefund))
		})
	}
}

type testHooks struct {
	postProcessing func(ctx sdk.Context, sender common.Address, msg core.Message, receipt *gethtypes.Receipt) error
}

func (h *testHooks) PostTxProcessing(ctx sdk.Context, sender common.Address, msg core.Message, receipt *gethtypes.Receipt) error {
	return h.postProcessing(ctx, sender, msg, receipt)
}

func (s *KeeperTestSuite) TestApplicationTracerAvailableToPostTxHook() {
	s.SetupTest()

	var sawTrace bool
	evmKeeper := s.Network.App.GetEVMKeeper()
	evmKeeper.SetApplicationTracerFactories(applicationtracer.TxTraceFactory)
	evmKeeper.SetHooks(keeper.NewMultiEvmHooks(&testHooks{
		postProcessing: func(ctx sdk.Context, _ common.Address, _ core.Message, receipt *gethtypes.Receipt) error {
			observations, err := applicationtracer.GetTxTrace(ctx, uint64(receipt.TransactionIndex))
			s.Require().NoError(err)
			s.Require().NotEmpty(observations)
			transfers := nativeObservations(observations)
			s.Require().Len(transfers, 1)
			s.Require().Equal(big.NewInt(100), transfers[0].Amount)
			sawTrace = true
			return ctx.Context().Err()
		},
	}))

	ctx := s.Network.GetContext().WithBlockGasMeter(storetypes.NewGasMeter(1e6))
	err := s.Network.App.GetBankKeeper().MintCoins(ctx, "mint", sdk.NewCoins(sdk.NewCoin("aatom", sdkmath.NewInt(3e18))))
	s.Require().NoError(err)
	err = s.Network.App.GetBankKeeper().SendCoinsFromModuleToModule(ctx, "mint", "fee_collector", sdk.NewCoins(sdk.NewCoin("aatom", sdkmath.NewInt(3e18))))
	s.Require().NoError(err)

	recipient := s.Keyring.GetAddr(1)
	tx, err := s.Factory.GenerateSignedEthTx(s.Keyring.GetPrivKey(0), types.EvmTxArgs{
		To:     &recipient,
		Amount: big.NewInt(100),
	})
	s.Require().NoError(err)

	ethMsg := tx.GetMsgs()[0].(*types.MsgEthereumTx)
	res, err := evmKeeper.ApplyTransaction(ctx, ethMsg.AsTransaction())
	s.Require().NoError(err)
	s.Require().False(res.Failed())
	s.Require().True(sawTrace)
}

func (s *KeeperTestSuite) TestFailedTransactionRetainsApplicationTracingContext() {
	s.SetupTest()

	type factoryContextKey struct{}
	marker := &struct{}{}
	var sawManager, sawFactoryValue bool

	evmKeeper := s.Network.App.GetEVMKeeper()
	evmKeeper.SetApplicationTracerFactories(
		func(ctx sdk.Context, _ vmtracer.ExecutionInfo) (sdk.Context, vmtracer.Tracer, error) {
			return ctx.WithValue(factoryContextKey{}, marker), &applicationHooksTracer{hooks: &tracing.Hooks{}}, nil
		},
	)
	evmKeeper.SetHooks(keeper.NewMultiEvmHooks(&testHooks{
		postProcessing: func(ctx sdk.Context, _ common.Address, _ core.Message, receipt *gethtypes.Receipt) error {
			if receipt.Status == gethtypes.ReceiptStatusFailed {
				_, sawManager = vmtracer.FromContext(ctx)
				sawFactoryValue = ctx.Value(factoryContextKey{}) == marker
			}
			return ctx.Context().Err()
		},
	}))

	ctx := s.Network.GetContext().WithBlockGasMeter(storetypes.NewGasMeter(1e6))
	err := s.Network.App.GetBankKeeper().MintCoins(ctx, "mint", sdk.NewCoins(sdk.NewCoin("aatom", sdkmath.NewInt(3e18))))
	s.Require().NoError(err)
	err = s.Network.App.GetBankKeeper().SendCoinsFromModuleToModule(ctx, "mint", "fee_collector", sdk.NewCoins(sdk.NewCoin("aatom", sdkmath.NewInt(3e18))))
	s.Require().NoError(err)

	senderBalance := s.Network.App.GetBankKeeper().GetBalance(ctx, s.Keyring.GetAccAddr(0), types.GetEVMCoinDenom()).Amount
	recipient := s.Keyring.GetAddr(1)
	tx, err := s.Factory.GenerateSignedEthTx(s.Keyring.GetPrivKey(0), types.EvmTxArgs{
		To:     &recipient,
		Amount: senderBalance.AddRaw(100).BigInt(),
	})
	s.Require().NoError(err)

	ethMsg := tx.GetMsgs()[0].(*types.MsgEthereumTx)
	res, err := evmKeeper.ApplyTransaction(ctx, ethMsg.AsTransaction())
	s.Require().NoError(err)
	s.Require().True(res.Failed())
	s.Require().True(sawManager)
	s.Require().True(sawFactoryValue)
}

func (s *KeeperTestSuite) TestApplyTransactionWithTxPostProcessing() {
	s.EnableFeemarket = true
	defer func() { s.EnableFeemarket = false }()

	testCases := []struct {
		name  string
		setup func(s *KeeperTestSuite)
		do    func(s *KeeperTestSuite)
		after func(s *KeeperTestSuite)
	}{
		{
			"pass - evm tx succeeds, post processing is called, the balance is changed",
			func(s *KeeperTestSuite) {
				s.Network.App.GetEVMKeeper().SetHooks(
					keeper.NewMultiEvmHooks(
						&testHooks{
							postProcessing: func(ctx sdk.Context, sender common.Address, msg core.Message, receipt *gethtypes.Receipt) error {
								ctx.EventManager().EmitEvent(sdk.NewEvent(TestPostProcessingEventType))
								return nil
							},
						},
					),
				)
			},
			func(s *KeeperTestSuite) {
				senderBefore := s.Network.App.GetBankKeeper().GetBalance(s.Network.GetContext(), s.Keyring.GetAccAddr(0), "aatom").Amount
				recipientBefore := s.Network.App.GetBankKeeper().GetBalance(s.Network.GetContext(), s.Keyring.GetAccAddr(1), "aatom").Amount

				// Generate a transfer tx message
				sender := s.Keyring.GetKey(0)
				recipient := s.Keyring.GetAddr(1)
				transferAmt := big.NewInt(100)

				tx, err := s.Factory.GenerateSignedEthTx(sender.Priv, types.EvmTxArgs{
					To:     &recipient,
					Amount: transferAmt,
				})
				s.Require().NoError(err)

				ethMsg := tx.GetMsgs()[0].(*types.MsgEthereumTx)
				res, err := s.Network.App.GetEVMKeeper().ApplyTransaction(s.Network.GetContext(), ethMsg.AsTransaction())
				s.Require().NoError(err)
				s.Require().False(res.Failed())

				senderAfter := s.Network.App.GetBankKeeper().GetBalance(s.Network.GetContext(), s.Keyring.GetAccAddr(0), "aatom").Amount
				recipientAfter := s.Network.App.GetBankKeeper().GetBalance(s.Network.GetContext(), s.Keyring.GetAccAddr(1), "aatom").Amount
				s.Require().Equal(senderBefore.Sub(sdkmath.NewIntFromBigInt(transferAmt)), senderAfter)
				s.Require().Equal(recipientBefore.Add(sdkmath.NewIntFromBigInt(transferAmt)), recipientAfter)
			},
			func(s *KeeperTestSuite) {
				// check if the event emitted exactly once
				events := s.Network.GetContext().EventManager().Events()
				var postProcessingEvents []sdk.Event
				for _, event := range events {
					if event.Type == TestPostProcessingEventType {
						postProcessingEvents = append(postProcessingEvents, event)
					}
				}
				s.Require().Len(postProcessingEvents, 1)
			},
		},
		{
			"pass - evm tx succeeds, post processing is called but fails, the balance is unchanged",
			func(s *KeeperTestSuite) {
				s.Network.App.GetEVMKeeper().SetHooks(
					keeper.NewMultiEvmHooks(
						&testHooks{
							postProcessing: func(ctx sdk.Context, sender common.Address, msg core.Message, receipt *gethtypes.Receipt) error {
								return errors.New("post processing failed :(")
							},
						},
					),
				)
			},
			func(s *KeeperTestSuite) {
				senderBefore := s.Network.App.GetBankKeeper().GetBalance(s.Network.GetContext(), s.Keyring.GetAccAddr(0), "aatom").Amount
				recipientBefore := s.Network.App.GetBankKeeper().GetBalance(s.Network.GetContext(), s.Keyring.GetAccAddr(1), "aatom").Amount

				// Generate a transfer tx message
				sender := s.Keyring.GetKey(0)
				recipient := s.Keyring.GetAddr(1)
				transferAmt := big.NewInt(100)

				tx, err := s.Factory.GenerateSignedEthTx(sender.Priv, types.EvmTxArgs{
					To:     &recipient,
					Amount: transferAmt,
				})
				s.Require().NoError(err)

				ethMsg := tx.GetMsgs()[0].(*types.MsgEthereumTx)
				res, err := s.Network.App.GetEVMKeeper().ApplyTransaction(s.Network.GetContext(), ethMsg.AsTransaction())
				s.Require().NoError(err)
				s.Require().True(res.Failed())

				senderAfter := s.Network.App.GetBankKeeper().GetBalance(s.Network.GetContext(), s.Keyring.GetAccAddr(0), "aatom").Amount
				recipientAfter := s.Network.App.GetBankKeeper().GetBalance(s.Network.GetContext(), s.Keyring.GetAccAddr(1), "aatom").Amount
				s.Require().Equal(senderBefore, senderAfter)
				s.Require().Equal(recipientBefore, recipientAfter)
			},
			func(s *KeeperTestSuite) {},
		},
		{
			"evm tx fails, post processing is called and persisted, the balance is not changed",
			func(s *KeeperTestSuite) {
				s.Network.App.GetEVMKeeper().SetHooks(
					keeper.NewMultiEvmHooks(
						&testHooks{
							postProcessing: func(ctx sdk.Context, sender common.Address, msg core.Message, receipt *gethtypes.Receipt) error {
								return s.Network.App.GetMintKeeper().MintCoins(
									ctx, sdk.NewCoins(sdk.NewCoin("arandomcoin", sdkmath.NewInt(100))),
								)
							},
						},
					),
				)
			},
			func(s *KeeperTestSuite) {
				senderBefore := s.Network.App.GetBankKeeper().GetBalance(s.Network.GetContext(), s.Keyring.GetAccAddr(0), "aatom").Amount
				recipientBefore := s.Network.App.GetBankKeeper().GetBalance(s.Network.GetContext(), s.Keyring.GetAccAddr(1), "aatom").Amount

				// Generate a transfer tx message
				sender := s.Keyring.GetKey(0)
				recipient := s.Keyring.GetAddr(1)
				transferAmt := senderBefore.Add(sdkmath.NewInt(100)) // transfer more than the balance

				tx, err := s.Factory.GenerateSignedEthTx(sender.Priv, types.EvmTxArgs{
					To:     &recipient,
					Amount: transferAmt.BigInt(),
				})
				s.Require().NoError(err)

				ethMsg := tx.GetMsgs()[0].(*types.MsgEthereumTx)
				res, err := s.Network.App.GetEVMKeeper().ApplyTransaction(s.Network.GetContext(), ethMsg.AsTransaction())
				s.Require().NoError(err)
				s.Require().True(res.Failed())

				senderAfter := s.Network.App.GetBankKeeper().GetBalance(s.Network.GetContext(), s.Keyring.GetAccAddr(0), "aatom").Amount
				recipientAfter := s.Network.App.GetBankKeeper().GetBalance(s.Network.GetContext(), s.Keyring.GetAccAddr(1), "aatom").Amount
				s.Require().Equal(senderBefore, senderAfter)
				s.Require().Equal(recipientBefore, recipientAfter)
			},
			func(s *KeeperTestSuite) {
				// check if the mint module has "arandomcoin" in its balance, it was minted in the post processing, proving that the post processing was called
				// and that it can persist state even when the tx fails
				balance := s.Network.App.GetBankKeeper().GetBalance(s.Network.GetContext(), s.Network.App.GetAccountKeeper().GetModuleAddress("mint"), "arandomcoin")
				s.Require().Equal(sdkmath.NewInt(100), balance.Amount)
			},
		},
	}

	for _, tc := range testCases {
		s.Run(fmt.Sprintf("Case %s", tc.name), func() {
			s.SetupTest()

			tc.setup(s)

			// set bounded cosmos block gas limit
			ctx := s.Network.GetContext().WithBlockGasMeter(storetypes.NewGasMeter(1e6))
			err := s.Network.App.GetBankKeeper().MintCoins(ctx, "mint", sdk.NewCoins(sdk.NewCoin("aatom", sdkmath.NewInt(3e18))))
			s.Require().NoError(err)
			err = s.Network.App.GetBankKeeper().SendCoinsFromModuleToModule(ctx, "mint", "fee_collector", sdk.NewCoins(sdk.NewCoin("aatom", sdkmath.NewInt(3e18))))
			s.Require().NoError(err)

			tc.do(s)

			tc.after(s)
		})
	}
}

func (s *KeeperTestSuite) TestApplyMessage() {
	s.EnableFeemarket = true
	defer func() { s.EnableFeemarket = false }()
	s.SetupTest()

	testCases := []struct {
		name     string
		useNilDB bool
		expPass  bool
		expError string
	}{
		{
			name:     "success",
			useNilDB: false,
			expPass:  true,
			expError: "",
		},
		{
			name:     "fail with nil statedb",
			useNilDB: true,
			expPass:  false,
			expError: "stateDB cannot be nil",
		},
	}

	for _, tc := range testCases {
		s.Run(fmt.Sprintf("Case %s", tc.name), func() {
			// Generate a transfer tx message
			sender := s.Keyring.GetKey(0)
			recipient := s.Keyring.GetAddr(1)
			transferArgs := types.EvmTxArgs{
				To:     &recipient,
				Amount: big.NewInt(100),
			}
			coreMsg, err := s.Factory.GenerateGethCoreMsg(
				sender.Priv,
				transferArgs,
			)
			s.Require().NoError(err)

			tracer := s.Network.App.GetEVMKeeper().Tracer(
				s.Network.GetContext(),
				*coreMsg,
				types.GetEthChainConfig(),
			)

			var stateDB *statedb.StateDB
			if !tc.useNilDB {
				stateDB = statedb.New(s.Network.GetContext(), s.Network.App.GetEVMKeeper(), statedb.NewEmptyTxConfig())
			}

			res, err := s.Network.App.GetEVMKeeper().ApplyMessage(s.Network.GetContext(), stateDB, *coreMsg, tracer, true, false, false)

			if tc.expPass {
				s.Require().NoError(err)
				s.Require().False(res.Failed())
				// Compare gas to a transfer tx gas
				expectedGasUsed := params.TxGas
				s.Require().Equal(expectedGasUsed, res.GasUsed)
			} else {
				s.Require().Error(err)
				if tc.expError != "" {
					s.Require().Contains(err.Error(), tc.expError)
				}
			}
		})
	}
}

func (s *KeeperTestSuite) TestApplyMessageChargesGasOnCommitError() {
	s.EnableFeemarket = true
	defer func() { s.EnableFeemarket = false }()
	s.SetupTest()

	sender := s.Keyring.GetKey(0)
	// A transfer to a blocked module account succeeds at the EVM level but
	// fails during StateDB.Commit with "is not allowed to receive funds".
	recipient := common.BytesToAddress(authtypes.NewModuleAddress(erc20types.ModuleName).Bytes())
	transferArgs := types.EvmTxArgs{
		To:     &recipient,
		Amount: big.NewInt(100),
	}
	coreMsg, err := s.Factory.GenerateGethCoreMsg(sender.Priv, transferArgs)
	s.Require().NoError(err)

	// Baseline: run the same message with commit=false to measure how much
	// gas the surrounding SDK work consumes, and how much EVM gas the call
	// used, without charging or committing anything.
	baselineMeter := storetypes.NewGasMeter(100_000_000)
	baselineCtx := s.Network.GetContext().WithGasMeter(baselineMeter)
	baselineDB := statedb.New(baselineCtx, s.Network.App.GetEVMKeeper(), statedb.NewEmptyTxConfig())
	baselineGasBefore := baselineMeter.GasConsumed()
	res, err := s.Network.App.GetEVMKeeper().ApplyMessage(baselineCtx, baselineDB, *coreMsg, nil, false, false, true)
	s.Require().NoError(err)
	sdkGasConsumed := baselineMeter.GasConsumed() - baselineGasBefore
	s.Require().Equal(params.TxGas, res.GasUsed)

	// Now run the same message with commit=true so that StateDB.Commit
	// fails on the blocked module account balance change.
	gasMeter := storetypes.NewGasMeter(100_000_000)
	ctx := s.Network.GetContext().WithGasMeter(gasMeter)
	stateDB := statedb.New(ctx, s.Network.App.GetEVMKeeper(), statedb.NewEmptyTxConfig())

	gasBefore := gasMeter.GasConsumed()
	_, err = s.Network.App.GetEVMKeeper().ApplyMessage(ctx, stateDB, *coreMsg, nil, true, false, true)
	s.Require().Error(err)
	s.Require().Contains(err.Error(), "failed to commit stateDB")
	s.Require().Contains(err.Error(), "is not allowed to receive funds")

	// The EVM work was performed; its gas must not be dropped on the error
	// path, even though the commit failed after execution.
	s.Require().GreaterOrEqual(gasMeter.GasConsumed()-gasBefore, sdkGasConsumed+res.GasUsed)
}

func (s *KeeperTestSuite) TestApplyMessageInternalCallIgnoresRefundCounter() {
	s.SetupTest()

	sender := s.Keyring.GetKey(0)
	recipient := s.Keyring.GetAddr(1)
	transferArgs := types.EvmTxArgs{
		To:     &recipient,
		Amount: big.NewInt(100),
	}
	coreMsg, err := s.Factory.GenerateGethCoreMsg(sender.Priv, transferArgs)
	s.Require().NoError(err)

	stateDB := statedb.New(s.Network.GetContext(), s.Network.App.GetEVMKeeper(), statedb.NewEmptyTxConfig())
	// Simulate a stale refund left in the shared StateDB by a previous
	// internal EVM call (e.g. a contract that cleared preinitialized storage).
	stateDB.AddRefund(4800)

	res, err := s.Network.App.GetEVMKeeper().ApplyMessage(s.Network.GetContext(), stateDB, *coreMsg, nil, true, false, true)
	s.Require().NoError(err)
	s.Require().False(res.Failed())
	// The internal call performs a plain transfer, which earns no refund, so it
	// must be charged the full transfer gas without any discount from the
	// stale refund counter. The refund stays in the StateDB for the outer
	// transaction's final accounting.
	s.Require().Equal(params.TxGas, res.GasUsed)
	s.Require().Equal(uint64(4800), stateDB.GetRefund())
}

func (s *KeeperTestSuite) TestApplyMessageWithConfig() {
	s.EnableFeemarket = true
	defer func() { s.EnableFeemarket = false }()
	s.SetupTest()

	testAddr := utiltx.GenerateAddress()
	balance := (*hexutil.Big)(big.NewInt(1000000000000000000))
	nonce := hexutil.Uint64(0)
	movedStaticPrecompileAddr := utiltx.GenerateAddress()

	overrides := rpctypes.StateOverride{
		testAddr: rpctypes.OverrideAccount{
			Balance: &balance,
			Nonce:   &nonce,
		},
	}

	staticPrecompileMoveOverrides := rpctypes.StateOverride{
		common.HexToAddress(types.DistributionPrecompileAddress): rpctypes.OverrideAccount{
			MovePrecompileTo: &movedStaticPrecompileAddr,
		},
	}

	word := func(n int64) []byte { return common.LeftPadBytes(big.NewInt(n).Bytes(), 32) }
	intrinsicGas := func(input []byte) uint64 {
		gas, err := core.IntrinsicGas(input, nil, nil, false, true, true, true)
		s.Require().NoError(err)
		return gas
	}
	callMsg := func(to common.Address, input []byte, gas uint64) core.Message {
		msg, err := s.Factory.GenerateGethCoreMsg(s.Keyring.GetPrivKey(0), types.EvmTxArgs{To: &to, Input: input, GasLimit: gas})
		s.Require().NoError(err)
		return *msg
	}

	modexpAddr := common.BytesToAddress([]byte{0x05})
	// 3^(2^256-1) mod 7 with 32 byte operands.
	modexpInput := slices.Concat(word(32), word(32), word(32), word(3), common.MaxHash.Bytes(), word(7))
	// EIP-7883: 16 (multiplication complexity) * 255 (iterations), without the EIP-2565 division by 3.
	modexpGas := intrinsicGas(modexpInput) + 4080

	p256Addr := common.BytesToAddress([]byte{0x01, 0x00})
	p256Key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	s.Require().NoError(err)
	p256Hash := sha256.Sum256([]byte("hello world"))
	sigR, sigS, err := ecdsa.Sign(rand.Reader, p256Key, p256Hash[:])
	s.Require().NoError(err)
	p256Pub, err := p256Key.PublicKey.Bytes() // 0x04 || X || Y
	s.Require().NoError(err)
	p256Input := make([]byte, 160)
	copy(p256Input, p256Hash[:])
	sigR.FillBytes(p256Input[32:64])
	sigS.FillBytes(p256Input[64:96])
	copy(p256Input[96:], p256Pub[1:])
	p256Valid := word(1)
	p256Gas := intrinsicGas(p256Input) + params.P256VerifyGas

	// Execution gas of the forwarder contract, excluding the P256VERIFY cost.
	const p256ForwarderGas = 357
	// p256ForwarderMsg deploys a contract that calls SHA256 and then forwards its calldata to
	// P256VERIFY, and returns a message calling it.
	p256ForwarderMsg := func() core.Message {
		sender := s.Keyring.GetKey(0)
		acc, err := s.Handler.GetEvmAccount(sender.Addr)
		s.Require().NoError(err)
		_, err = s.Factory.ExecuteEthTx(sender.Priv, types.EvmTxArgs{
			Input: common.FromHex("602a80600b6000396000f3" + // deploy the 42 byte runtime below
				"600060006000600060025afa50" + // staticcall(gas, 0x02, 0, 0, 0, 0)
				"366000600037" + // calldatacopy(0, 0, calldatasize)
				"600060003660006101005afa50" + // staticcall(gas, 0x100, 0, calldatasize, 0, 0)
				"3d600060003e3d6000f3"), // return returndata
			GasLimit: 200_000,
		})
		s.Require().NoError(err)
		s.Require().NoError(s.Network.NextBlock())
		// The extra gas covers the 1/64th withheld from the P256VERIFY call.
		return callMsg(crypto.CreateAddress(sender.Addr, acc.Nonce), p256Input, p256Gas+p256ForwarderGas+1000)
	}

	testCases := []struct {
		name               string
		getMessage         func() core.Message
		getEVMParams       func() types.Params
		getFeeMarketParams func() feemarkettypes.Params
		overrides          *rpctypes.StateOverride
		useNilDB           bool
		expErr             bool
		expVMErr           bool
		expectedGasUsed    uint64
		expRet             []byte
		postCheck          func()
	}{
		{
			name: "success - messsage applied ok with default params",
			getMessage: func() core.Message {
				sender := s.Keyring.GetKey(0)
				recipient := s.Keyring.GetAddr(1)
				msg, err := s.Factory.GenerateGethCoreMsg(sender.Priv, types.EvmTxArgs{
					To:     &recipient,
					Amount: big.NewInt(100),
				})
				s.Require().NoError(err)
				return *msg
			},
			getEVMParams:       types.DefaultParams,
			getFeeMarketParams: feemarkettypes.DefaultParams,
			overrides:          nil,
			useNilDB:           false,
			expErr:             false,
			expVMErr:           false,
			expectedGasUsed:    params.TxGas,
			postCheck:          nil,
		},
		{
			name: "success - applies set code authorization (EIP-7702)",
			getMessage: func() core.Message {
				authority := s.Keyring.GetKey(0)
				target := s.Keyring.GetAddr(1)

				accResp, err := s.Handler.GetEvmAccount(authority.Addr)
				s.Require().NoError(err)

				auth := gethtypes.SetCodeAuthorization{
					ChainID: *uint256.NewInt(types.GetChainConfig().GetChainId()),
					Address: target,
					Nonce:   accResp.GetNonce(),
				}

				signedAuth := s.SignSetCodeAuthorization(authority, auth)

				msg, err := s.Factory.GenerateGethCoreMsg(authority.Priv, types.EvmTxArgs{
					To:                &common.Address{},
					AuthorizationList: []gethtypes.SetCodeAuthorization{signedAuth},
				})
				s.Require().NoError(err)
				return *msg
			},
			getEVMParams:       types.DefaultParams,
			getFeeMarketParams: feemarkettypes.DefaultParams,
			overrides:          nil,
			expErr:             false,
			expVMErr:           false,
			expectedGasUsed: params.TxGas + params.CallNewAccountGas -
				keeper.GasToRefund(
					params.CallNewAccountGas-params.TxAuthTupleGas,
					params.TxGas+params.CallNewAccountGas,
					params.RefundQuotientEIP3529,
				),
			postCheck: func() {
				authorityAddr := s.Keyring.GetAddr(0)
				targetAddr := s.Keyring.GetAddr(1)
				codeHash := s.Network.App.GetEVMKeeper().GetCodeHash(s.Network.GetContext(), authorityAddr)
				code := s.Network.App.GetEVMKeeper().GetCode(s.Network.GetContext(), codeHash)
				delegationAddr, ok := gethtypes.ParseDelegation(code)
				s.Require().True(ok)
				s.Require().Equal(targetAddr, delegationAddr)
			},
		},
		{
			name: "fail - unsigned set code authorization is ignored (EIP-7702)",
			getMessage: func() core.Message {
				authority := s.Keyring.GetKey(0)
				target := s.Keyring.GetAddr(1)

				accResp, err := s.Handler.GetEvmAccount(authority.Addr)
				s.Require().NoError(err)

				auth := gethtypes.SetCodeAuthorization{
					ChainID: *uint256.NewInt(types.GetChainConfig().GetChainId()),
					Address: target,
					Nonce:   accResp.GetNonce(),
				}

				msg, err := s.Factory.GenerateGethCoreMsg(authority.Priv, types.EvmTxArgs{
					To:                &common.Address{},
					AuthorizationList: []gethtypes.SetCodeAuthorization{auth},
				})
				s.Require().NoError(err)
				return *msg
			},
			getEVMParams:       types.DefaultParams,
			getFeeMarketParams: feemarkettypes.DefaultParams,
			overrides:          nil,
			expErr:             false,
			expVMErr:           false,
			expectedGasUsed:    params.TxGas + params.CallNewAccountGas,
			postCheck: func() {
				authorityAddr := s.Keyring.GetAddr(0)
				codeHash := s.Network.App.GetEVMKeeper().GetCodeHash(s.Network.GetContext(), authorityAddr)
				code := s.Network.App.GetEVMKeeper().GetCode(s.Network.GetContext(), codeHash)
				_, ok := gethtypes.ParseDelegation(code)
				s.Require().False(ok)
				s.Require().Len(code, 0)
			},
		},
		{
			name: "success - message applied with balance override",
			getMessage: func() core.Message {
				sender := s.Keyring.GetKey(0)
				recipient := s.Keyring.GetAddr(1)
				msg, err := s.Factory.GenerateGethCoreMsg(sender.Priv, types.EvmTxArgs{
					To:       &recipient,
					Amount:   big.NewInt(100),
					GasLimit: params.TxGas,
				})
				s.Require().NoError(err)
				return *msg
			},
			getEVMParams:       types.DefaultParams,
			getFeeMarketParams: feemarkettypes.DefaultParams,
			overrides:          &overrides,
			expErr:             false,
			expVMErr:           false,
			expectedGasUsed:    params.TxGas,
		},
		{
			name: "success - simple transfer from overridden address",
			getMessage: func() core.Message {
				sender := s.Keyring.GetKey(0)
				recipient := s.Keyring.GetAddr(1)
				msg, err := s.Factory.GenerateGethCoreMsg(sender.Priv, types.EvmTxArgs{
					To:     &recipient,
					Amount: big.NewInt(50),
				})
				s.Require().NoError(err)
				return *msg
			},
			getEVMParams:       types.DefaultParams,
			getFeeMarketParams: feemarkettypes.DefaultParams,
			overrides:          &overrides,
			expErr:             false,
			expVMErr:           false,
			expectedGasUsed:    params.TxGas,
		},
		{
			name: "success - empty state overrides",
			getMessage: func() core.Message {
				sender := s.Keyring.GetKey(0)
				recipient := s.Keyring.GetAddr(1)
				msg, err := s.Factory.GenerateGethCoreMsg(sender.Priv, types.EvmTxArgs{
					To:     &recipient,
					Amount: big.NewInt(100),
				})
				s.Require().NoError(err)
				return *msg
			},
			getEVMParams:       types.DefaultParams,
			getFeeMarketParams: feemarkettypes.DefaultParams,
			overrides:          &rpctypes.StateOverride{},
			expErr:             false,
			expVMErr:           false,
			expectedGasUsed:    params.TxGas,
		},
		{
			name: "success - move cosmos static precompile with state overrides",
			getMessage: func() core.Message {
				sender := s.Keyring.GetKey(0)
				recipient := s.Keyring.GetAddr(1)
				msg, err := s.Factory.GenerateGethCoreMsg(sender.Priv, types.EvmTxArgs{
					To:     &recipient,
					Amount: big.NewInt(100),
				})
				s.Require().NoError(err)
				return *msg
			},
			getEVMParams: func() types.Params {
				params := types.DefaultParams()
				params.ActiveStaticPrecompiles = append([]string(nil), types.AvailableStaticPrecompiles...)
				return params
			},
			getFeeMarketParams: feemarkettypes.DefaultParams,
			overrides:          &staticPrecompileMoveOverrides,
			expErr:             false,
			expVMErr:           false,
			expectedGasUsed:    params.TxGas,
		},
		{
			name:               "success - MODEXP charges EIP-7883 gas",
			getMessage:         func() core.Message { return callMsg(modexpAddr, modexpInput, modexpGas) },
			getEVMParams:       types.DefaultParams,
			getFeeMarketParams: feemarkettypes.DefaultParams,
			expectedGasUsed:    modexpGas,
			expRet:             word(6),
		},
		{
			name: "fail - MODEXP operand exceeds the EIP-7823 bound of 1024 bytes",
			getMessage: func() core.Message {
				return callMsg(modexpAddr, slices.Concat(word(1025), word(1), word(1), make([]byte, 1027)), 200_000)
			},
			getEVMParams:       types.DefaultParams,
			getFeeMarketParams: feemarkettypes.DefaultParams,
			expVMErr:           true,
		},
		{
			name:               "success - P256VERIFY charges EIP-7951 gas",
			getMessage:         func() core.Message { return callMsg(p256Addr, p256Input, p256Gas) },
			getEVMParams:       types.DefaultParams,
			getFeeMarketParams: feemarkettypes.DefaultParams,
			expectedGasUsed:    p256Gas,
			expRet:             p256Valid,
		},
		{
			name:               "success - P256VERIFY after a call to another precompile",
			getMessage:         p256ForwarderMsg,
			getEVMParams:       types.DefaultParams,
			getFeeMarketParams: feemarkettypes.DefaultParams,
			expectedGasUsed:    p256Gas + p256ForwarderGas,
			expRet:             p256Valid,
		},
		{
			// Chains that activated the removed RIP-7212 precompile still list its address in their params.
			name:       "success - P256VERIFY listed in the active static precompiles",
			getMessage: p256ForwarderMsg,
			getEVMParams: func() types.Params {
				params := types.DefaultParams()
				params.ActiveStaticPrecompiles = []string{p256Addr.Hex()}
				return params
			},
			getFeeMarketParams: feemarkettypes.DefaultParams,
			expectedGasUsed:    p256Gas + p256ForwarderGas,
			expRet:             p256Valid,
		},
		{
			name: "call contract tx with config param EnableCall = false",
			getMessage: func() core.Message {
				sender := s.Keyring.GetKey(0)
				recipient := s.Keyring.GetAddr(1)
				msg, err := s.Factory.GenerateGethCoreMsg(sender.Priv, types.EvmTxArgs{
					To:     &recipient,
					Amount: big.NewInt(100),
					Input:  []byte("contract_data"),
				})
				s.Require().NoError(err)
				return *msg
			},
			getEVMParams: func() types.Params {
				defaultParams := types.DefaultParams()
				defaultParams.AccessControl = types.AccessControl{
					Call: types.AccessControlType{
						AccessType: types.AccessTypeRestricted,
					},
				}
				return defaultParams
			},
			getFeeMarketParams: feemarkettypes.DefaultParams,
			overrides:          nil,
			expErr:             false,
			expVMErr:           true,
			expectedGasUsed:    0,
			postCheck:          nil,
		},
		{
			name: "create contract tx with config param EnableCreate = false",
			getMessage: func() core.Message {
				sender := s.Keyring.GetKey(0)
				msg, err := s.Factory.GenerateGethCoreMsg(sender.Priv, types.EvmTxArgs{
					Amount: big.NewInt(100),
					Input:  []byte("contract_data"),
				})
				s.Require().NoError(err)
				return *msg
			},
			getEVMParams: func() types.Params {
				defaultParams := types.DefaultParams()
				defaultParams.AccessControl = types.AccessControl{
					Create: types.AccessControlType{
						AccessType: types.AccessTypeRestricted,
					},
				}
				return defaultParams
			},
			getFeeMarketParams: feemarkettypes.DefaultParams,
			overrides:          nil,
			expErr:             false,
			expVMErr:           true,
			expectedGasUsed:    0,
			postCheck:          nil,
		},
		{
			name: "fail - fix panic when minimumGasUsed is not uint64",
			getMessage: func() core.Message {
				sender := s.Keyring.GetKey(0)
				recipient := s.Keyring.GetAddr(1)
				msg, err := s.Factory.GenerateGethCoreMsg(sender.Priv, types.EvmTxArgs{
					To:     &recipient,
					Amount: big.NewInt(100),
				})
				s.Require().NoError(err)
				return *msg
			},
			getEVMParams: types.DefaultParams,
			getFeeMarketParams: func() feemarkettypes.Params {
				paramsRes, err := s.Handler.GetFeeMarketParams()
				s.Require().NoError(err)
				params := paramsRes.GetParams()
				params.MinGasMultiplier = sdkmath.LegacyNewDec(math.MaxInt64).MulInt64(100)
				return params
			},
			overrides:       nil,
			useNilDB:        false,
			expErr:          true,
			expVMErr:        false,
			expectedGasUsed: 0,
			postCheck:       nil,
		},
		{
			name: "fail with nil statedb",
			getMessage: func() core.Message {
				sender := s.Keyring.GetKey(0)
				recipient := s.Keyring.GetAddr(1)
				msg, err := s.Factory.GenerateGethCoreMsg(sender.Priv, types.EvmTxArgs{
					To:     &recipient,
					Amount: big.NewInt(100),
				})
				s.Require().NoError(err)
				return *msg
			},
			getEVMParams:       types.DefaultParams,
			getFeeMarketParams: feemarkettypes.DefaultParams,
			overrides:          nil,
			useNilDB:           true,
			expErr:             true,
			expVMErr:           false,
			expectedGasUsed:    0,
			postCheck:          nil,
		},
	}

	for _, tc := range testCases {
		s.Run(fmt.Sprintf("Case %s", tc.name), func() {
			msg := tc.getMessage()
			evmParams := tc.getEVMParams()
			err := s.Network.App.GetEVMKeeper().SetParams(
				s.Network.GetContext(),
				evmParams,
			)
			s.Require().NoError(err)
			feeMarketparams := tc.getFeeMarketParams()
			err = s.Network.App.GetFeeMarketKeeper().SetParams(
				s.Network.GetContext(),
				feeMarketparams,
			)
			s.Require().NoError(err)

			txConfig := s.Network.App.GetEVMKeeper().TxConfig(
				s.Network.GetContext(),
				common.Hash{},
			)
			proposerAddress := s.Network.GetContext().BlockHeader().ProposerAddress
			config, err := s.Network.App.GetEVMKeeper().EVMConfig(
				s.Network.GetContext(),
				proposerAddress,
			)
			s.Require().NoError(err)

			var stateDB *statedb.StateDB
			if !tc.useNilDB {
				stateDB = statedb.New(s.Network.GetContext(), s.Network.App.GetEVMKeeper(), statedb.NewEmptyTxConfig())
			}

			res, err := s.Network.App.GetEVMKeeper().ApplyMessageWithConfig(s.Network.GetContext(), stateDB, msg, nil, true, false, config, txConfig, false, tc.overrides)

			if tc.expErr {
				s.Require().Error(err)
			} else if !tc.expVMErr {
				s.Require().NoError(err)
				s.Require().False(res.Failed())
				s.Require().Equal(tc.expectedGasUsed, res.GasUsed)
				if tc.expRet != nil {
					s.Require().Equal(tc.expRet, res.Ret)
				}

				if tc.postCheck != nil {
					tc.postCheck()
				}
			}

			err = s.Network.NextBlock()
			if tc.expVMErr {
				s.Require().NoError(err)
				s.Require().NotEmpty(res.VmError)
				return
			}

			s.Require().NoError(err)
		})
	}
}

func (s *KeeperTestSuite) TestGetProposerAddress() {
	s.SetupTest()
	address := sdk.ConsAddress(s.Keyring.GetAddr(0).Bytes())
	proposerAddress := sdk.ConsAddress(s.Network.GetContext().BlockHeader().ProposerAddress)
	testCases := []struct {
		msg    string
		addr   sdk.ConsAddress
		expAdr sdk.ConsAddress
	}{
		{
			"proposer address provided",
			address,
			address,
		},
		{
			"nil proposer address provided",
			nil,
			proposerAddress,
		},
		{
			"typed nil proposer address provided",
			sdk.ConsAddress{},
			proposerAddress,
		},
	}
	for _, tc := range testCases {
		s.Run(fmt.Sprintf("Case %s", tc.msg), func() {
			s.Require().Equal(
				tc.expAdr,
				keeper.GetProposerAddress(s.Network.GetContext(), tc.addr),
			)
		})
	}
}

func (s *KeeperTestSuite) TestApplyMessageWithNegativeAmount() {
	s.EnableFeemarket = true
	defer func() { s.EnableFeemarket = false }()
	s.SetupTest()

	// Generate a transfer tx message
	sender := s.Keyring.GetKey(0)
	recipient := s.Keyring.GetAddr(1)
	amt, _ := big.NewInt(0).SetString("-115792089237316195423570985008687907853269984665640564039457584007913129639935", 10)
	transferArgs := types.EvmTxArgs{
		To:     &recipient,
		Amount: amt,
	}
	coreMsg, err := s.Factory.GenerateGethCoreMsg(
		sender.Priv,
		transferArgs,
	)
	s.Require().NoError(err)

	tracer := s.Network.App.GetEVMKeeper().Tracer(
		s.Network.GetContext(),
		*coreMsg,
		types.GetEthChainConfig(),
	)

	ctx := s.Network.GetContext()
	balance0Before := s.Network.App.GetBankKeeper().GetBalance(ctx, s.Keyring.GetAccAddr(0), "aatom")
	balance1Before := s.Network.App.GetBankKeeper().GetBalance(ctx, s.Keyring.GetAccAddr(1), "aatom")
	stateDB := statedb.New(s.Network.GetContext(), s.Network.App.GetEVMKeeper(), statedb.NewEmptyTxConfig())

	res, err := s.Network.App.GetEVMKeeper().ApplyMessage(s.Network.GetContext(), stateDB, *coreMsg, tracer, true, false, false)
	s.Require().Nil(res)
	s.Require().Error(err)

	balance0After := s.Network.App.GetBankKeeper().GetBalance(ctx, s.Keyring.GetAccAddr(0), "aatom")
	balance1After := s.Network.App.GetBankKeeper().GetBalance(ctx, s.Keyring.GetAccAddr(1), "aatom")

	s.Require().Equal(balance0Before, balance0After)
	s.Require().Equal(balance1Before, balance1After)
}
