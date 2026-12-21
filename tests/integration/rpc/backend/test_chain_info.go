package backend

import (
	"context"
	"fmt"
	"math/big"
	"runtime"
	"strings"
	"time"

	"github.com/ethereum/go-ethereum/common/hexutil"
	"github.com/ethereum/go-ethereum/common/math"
	ethrpc "github.com/ethereum/go-ethereum/rpc"
	"google.golang.org/grpc/metadata"

	"github.com/cometbft/cometbft/abci/types"
	cmtrpctypes "github.com/cometbft/cometbft/rpc/core/types"

	"github.com/cosmos/evm/rpc/backend/mocks"
	rpc "github.com/cosmos/evm/rpc/types"
	"github.com/cosmos/evm/testutil/constants"
	utiltx "github.com/cosmos/evm/testutil/tx"
	evmtypes "github.com/cosmos/evm/x/vm/types"

	sdkmath "cosmossdk.io/math"

	sdk "github.com/cosmos/cosmos-sdk/types"
)

func (s *TestSuite) TestBaseFee() {
	baseFee := sdkmath.NewInt(100_000_000_000)

	testCases := []struct {
		name         string
		blockRes     *cmtrpctypes.ResultBlockResults
		registerMock func()
		expBaseFee   *big.Int
		expPass      bool
	}{
		{
			"fail - grpc BaseFee error",
			&cmtrpctypes.ResultBlockResults{Height: 1},
			func() {
				QueryClient := s.backend.QueryClient.QueryClient.(*mocks.EVMQueryClient)
				RegisterBaseFeeError(QueryClient)
			},
			nil,
			false,
		},
		{
			"fail - grpc BaseFee error - with non feemarket block event",
			&cmtrpctypes.ResultBlockResults{
				Height: 1,
				FinalizeBlockEvents: []types.Event{
					{
						Type: evmtypes.EventTypeBlockBloom,
					},
				},
			},
			func() {
				QueryClient := s.backend.QueryClient.QueryClient.(*mocks.EVMQueryClient)
				RegisterBaseFeeError(QueryClient)
			},
			nil,
			false,
		},
		{
			"fail - grpc BaseFee error - with feemarket block event",
			&cmtrpctypes.ResultBlockResults{
				Height: 1,
				FinalizeBlockEvents: []types.Event{
					{
						Type: evmtypes.EventTypeFeeMarket,
					},
				},
			},
			func() {
				QueryClient := s.backend.QueryClient.QueryClient.(*mocks.EVMQueryClient)
				RegisterBaseFeeError(QueryClient)
			},
			nil,
			false,
		},
		{
			"fail - grpc BaseFee error - with feemarket block event with wrong attribute value",
			&cmtrpctypes.ResultBlockResults{
				Height: 1,
				FinalizeBlockEvents: []types.Event{
					{
						Type: evmtypes.EventTypeFeeMarket,
						Attributes: []types.EventAttribute{
							{Value: "/1"},
						},
					},
				},
			},
			func() {
				QueryClient := s.backend.QueryClient.QueryClient.(*mocks.EVMQueryClient)
				RegisterBaseFeeError(QueryClient)
			},
			nil,
			false,
		},
		{
			"fail - grpc baseFee error - with feemarket block event with baseFee attribute value",
			&cmtrpctypes.ResultBlockResults{
				Height: 1,
				FinalizeBlockEvents: []types.Event{
					{
						Type: evmtypes.EventTypeFeeMarket,
						Attributes: []types.EventAttribute{
							{Value: baseFee.String()},
						},
					},
				},
			},
			func() {
				QueryClient := s.backend.QueryClient.QueryClient.(*mocks.EVMQueryClient)
				RegisterBaseFeeError(QueryClient)
			},
			baseFee.BigInt(),
			true,
		},
		{
			"fail - base fee or london fork not enabled",
			&cmtrpctypes.ResultBlockResults{Height: 1},
			func() {
				QueryClient := s.backend.QueryClient.QueryClient.(*mocks.EVMQueryClient)
				RegisterBaseFeeDisabled(QueryClient)
			},
			nil,
			true,
		},
		{
			"pass",
			&cmtrpctypes.ResultBlockResults{Height: 1},
			func() {
				QueryClient := s.backend.QueryClient.QueryClient.(*mocks.EVMQueryClient)
				RegisterBaseFee(QueryClient, baseFee)
			},
			baseFee.BigInt(),
			true,
		},
	}
	for _, tc := range testCases {
		s.Run(fmt.Sprintf("Case %s", tc.name), func() {
			s.SetupTest() // reset test and queries
			tc.registerMock()

			baseFee, err := s.backend.BaseFee(s.Ctx(), tc.blockRes)

			if tc.expPass {
				s.Require().NoError(err)
				s.Require().Equal(tc.expBaseFee, baseFee)
			} else {
				s.Require().Error(err)
			}
		})
	}
}

func (s *TestSuite) TestChainID() {
	expChainID := (*hexutil.Big)(big.NewInt(int64(constants.ExampleChainID.EVMChainID))) //nolint:gosec // G115
	testCases := []struct {
		name         string
		registerMock func()
		expChainID   *hexutil.Big
		expPass      bool
	}{
		{
			"pass - block is at or past the EIP-155 replay-protection fork block, return chainID from config ",
			func() {
				var header metadata.MD
				QueryClient := s.backend.QueryClient.QueryClient.(*mocks.EVMQueryClient)
				RegisterParamsInvalidHeight(QueryClient, &header, int64(1))
			},
			expChainID,
			true,
		},
	}

	for _, tc := range testCases {
		s.Run(fmt.Sprintf("case %s", tc.name), func() {
			s.SetupTest() // reset test and queries
			tc.registerMock()

			chainID, err := s.backend.ChainID(s.Ctx())
			if tc.expPass {
				s.Require().NoError(err)
				s.Require().Equal(tc.expChainID, chainID)
			} else {
				s.Require().Error(err)
			}
		})
	}
}

func (s *TestSuite) TestGetCoinbase() {
	validatorAcc := sdk.AccAddress(utiltx.GenerateAddress().Bytes())
	testCases := []struct {
		name         string
		registerMock func()
		accAddr      sdk.AccAddress
		expPass      bool
	}{
		{
			"fail - Can't retrieve status from node",
			func() {
				client := s.backend.ClientCtx.Client.(*mocks.Client)
				RegisterStatusError(client)
			},
			validatorAcc,
			false,
		},
		{
			"fail - Can't query validator account",
			func() {
				client := s.backend.ClientCtx.Client.(*mocks.Client)
				QueryClient := s.backend.QueryClient.QueryClient.(*mocks.EVMQueryClient)
				RegisterStatus(client)
				RegisterValidatorAccountError(QueryClient)
			},
			validatorAcc,
			false,
		},
		{
			"pass - Gets coinbase account",
			func() {
				client := s.backend.ClientCtx.Client.(*mocks.Client)
				QueryClient := s.backend.QueryClient.QueryClient.(*mocks.EVMQueryClient)
				RegisterStatus(client)
				RegisterValidatorAccount(QueryClient, validatorAcc)
			},
			validatorAcc,
			true,
		},
	}

	for _, tc := range testCases {
		s.Run(fmt.Sprintf("case %s", tc.name), func() {
			s.SetupTest() // reset test and queries
			tc.registerMock()

			accAddr, err := s.backend.GetCoinbase(s.Ctx())

			if tc.expPass {
				s.Require().Equal(tc.accAddr, accAddr)
			} else {
				s.Require().Error(err)
			}
		})
	}
}

func (s *TestSuite) TestSuggestGasTipCap() {
	testCases := []struct {
		name         string
		registerMock func()
		baseFee      *big.Int
		expGasTipCap *big.Int
		expPass      bool
	}{
		{
			"pass - London hardfork not enabled or feemarket not enabled ",
			func() {},
			nil,
			big.NewInt(0),
			true,
		},
		{
			"pass - Gets the suggest gas tip cap ",
			func() {},
			nil,
			big.NewInt(0),
			true,
		},
	}

	for _, tc := range testCases {
		s.Run(fmt.Sprintf("case %s", tc.name), func() {
			s.SetupTest() // reset test and queries
			tc.registerMock()

			maxDelta, err := s.backend.SuggestGasTipCap(s.Ctx(), tc.baseFee)

			if tc.expPass {
				s.Require().Equal(tc.expGasTipCap, maxDelta)
			} else {
				s.Require().Error(err)
			}
		})
	}
}

func (s *TestSuite) TestGlobalMinGasPrice() {
	testCases := []struct {
		name           string
		registerMock   func()
		expMinGasPrice *big.Int
		expPass        bool
	}{
		{
			"pass - get GlobalMinGasPrice",
			func() {
				qc := s.backend.QueryClient.QueryClient.(*mocks.EVMQueryClient)
				RegisterGlobalMinGasPrice(qc, 1)
			},
			big.NewInt(1),
			true,
		},
	}

	for _, tc := range testCases {
		s.Run(fmt.Sprintf("case %s", tc.name), func() {
			s.SetupTest() // reset test and queries
			tc.registerMock()

			globalMinGasPrice, err := s.backend.GlobalMinGasPrice(s.Ctx())

			if tc.expPass {
				s.Require().Equal(tc.expMinGasPrice, globalMinGasPrice)
			} else {
				s.Require().Error(err)
			}
		})
	}
}

func (s *TestSuite) TestFeeHistory() {
	baseFee := sdkmath.NewInt(100_000_000_000)
	testCases := []struct {
		name              string
		registerMock      func(validator sdk.AccAddress)
		userBlockCount    math.HexOrDecimal64
		latestBlock       ethrpc.BlockNumber
		expFeeHistory     *rpc.FeeHistoryResult
		validator         sdk.AccAddress
		expPass           bool
		targetNewBaseFees []*big.Int
	}{
		{
			"fail - can't get params ",
			func(_ sdk.AccAddress) {
				var header metadata.MD
				QueryClient := s.backend.QueryClient.QueryClient.(*mocks.EVMQueryClient)
				s.backend.Cfg.JSONRPC.FeeHistoryCap = 0
				RegisterParamsError(QueryClient, &header, ethrpc.BlockNumber(1).Int64())
			},
			1,
			-1,
			nil,
			nil,
			false,
			nil,
		},
		{
			"fail - user block count higher than max block count ",
			func(_ sdk.AccAddress) {
				var header metadata.MD
				QueryClient := s.backend.QueryClient.QueryClient.(*mocks.EVMQueryClient)
				s.backend.Cfg.JSONRPC.FeeHistoryCap = 0
				RegisterParams(QueryClient, &header, ethrpc.BlockNumber(1).Int64())
			},
			1,
			-1,
			nil,
			nil,
			false,
			nil,
		},
		{
			"fail - CometBFT block fetching error ",
			func(_ sdk.AccAddress) {
				client := s.backend.ClientCtx.Client.(*mocks.Client)
				s.backend.Cfg.JSONRPC.FeeHistoryCap = 2
				var header metadata.MD
				queryClient := s.backend.QueryClient.QueryClient.(*mocks.EVMQueryClient)
				RegisterParams(queryClient, &header, 1)
				RegisterBlockError(client, ethrpc.BlockNumber(1).Int64())
			},
			1,
			1,
			nil,
			nil,
			false,
			nil,
		},
		{
			"fail - CometBFT block fetching panic",
			func(_ sdk.AccAddress) {
				client := s.backend.ClientCtx.Client.(*mocks.Client)
				s.backend.Cfg.JSONRPC.FeeHistoryCap = 2
				var header metadata.MD
				queryClient := s.backend.QueryClient.QueryClient.(*mocks.EVMQueryClient)
				RegisterParams(queryClient, &header, 1)
				RegisterBlockPanic(client, ethrpc.BlockNumber(1).Int64())
			},
			1,
			1,
			nil,
			nil,
			false,
			nil,
		},
		{
			"fail - Eth block fetching error",
			func(_ sdk.AccAddress) {
				client := s.backend.ClientCtx.Client.(*mocks.Client)
				s.backend.Cfg.JSONRPC.FeeHistoryCap = 2
				var header metadata.MD
				queryClient := s.backend.QueryClient.QueryClient.(*mocks.EVMQueryClient)
				RegisterParams(queryClient, &header, 1)
				RegisterBlock(client, ethrpc.BlockNumber(1).Int64(), nil)
				RegisterBlockResultsError(client, 1)
			},
			1,
			1,
			nil,
			nil,
			true,
			nil,
		},
		{
			"pass - skip invalid base fee",
			func(validator sdk.AccAddress) {
				queryClient := s.backend.QueryClient.QueryClient.(*mocks.EVMQueryClient)
				client := s.backend.ClientCtx.Client.(*mocks.Client)
				s.backend.Cfg.JSONRPC.FeeHistoryCap = 2
				var header metadata.MD
				RegisterParams(queryClient, &header, 1)
				RegisterBlock(client, ethrpc.BlockNumber(1).Int64(), nil)
				RegisterBlockResults(client, 1)
				RegisterBaseFeeError(queryClient)
				RegisterValidatorAccount(queryClient, validator)
				RegisterConsensusParams(client, 1)
				fQueryClient := s.backend.QueryClient.FeeMarket.(*mocks.FeeMarketQueryClient)
				RegisterFeeMarketParams(fQueryClient, 1)
			},
			1,
			1,
			&rpc.FeeHistoryResult{
				OldestBlock:      (*hexutil.Big)(big.NewInt(1)),
				BaseFee:          []*hexutil.Big{(*hexutil.Big)(big.NewInt(0)), (*hexutil.Big)(big.NewInt(0))},
				GasUsedRatio:     []float64{0},
				Reward:           [][]*hexutil.Big{{(*hexutil.Big)(big.NewInt(0)), (*hexutil.Big)(big.NewInt(0)), (*hexutil.Big)(big.NewInt(0)), (*hexutil.Big)(big.NewInt(0))}},
				BlobBaseFee:      []*hexutil.Big{(*hexutil.Big)(big.NewInt(1)), (*hexutil.Big)(big.NewInt(1))},
				BlobGasUsedRatio: []float64{0},
			},
			sdk.AccAddress(utiltx.GenerateAddress().Bytes()),
			true,
			nil,
		},
		{
			"pass - Valid FeeHistoryResults object",
			func(validator sdk.AccAddress) {
				var header metadata.MD
				queryClient := s.backend.QueryClient.QueryClient.(*mocks.EVMQueryClient)
				fQueryClient := s.backend.QueryClient.FeeMarket.(*mocks.FeeMarketQueryClient)
				client := s.backend.ClientCtx.Client.(*mocks.Client)
				s.backend.Cfg.JSONRPC.FeeHistoryCap = 2
				RegisterBlock(client, ethrpc.BlockNumber(1).Int64(), nil)
				RegisterBlockResults(client, 1)
				RegisterBaseFee(queryClient, baseFee)
				RegisterValidatorAccount(queryClient, validator)
				RegisterConsensusParams(client, 1)
				RegisterParams(queryClient, &header, 1)
				RegisterFeeMarketParams(fQueryClient, 1)
			},
			1,
			1,
			&rpc.FeeHistoryResult{
				OldestBlock:      (*hexutil.Big)(big.NewInt(1)),
				BaseFee:          []*hexutil.Big{(*hexutil.Big)(baseFee.BigInt()), (*hexutil.Big)(big.NewInt(87_500_000_000))},
				GasUsedRatio:     []float64{0},
				Reward:           [][]*hexutil.Big{{(*hexutil.Big)(big.NewInt(0)), (*hexutil.Big)(big.NewInt(0)), (*hexutil.Big)(big.NewInt(0)), (*hexutil.Big)(big.NewInt(0))}},
				BlobBaseFee:      []*hexutil.Big{(*hexutil.Big)(big.NewInt(1)), (*hexutil.Big)(big.NewInt(1))},
				BlobGasUsedRatio: []float64{0},
			},
			sdk.AccAddress(utiltx.GenerateAddress().Bytes()),
			true,
			nil,
		},
		{
			"pass - Concurrent FeeHistoryResults object",
			func(validator sdk.AccAddress) {
				var header metadata.MD
				queryClient := s.backend.QueryClient.QueryClient.(*mocks.EVMQueryClient)
				fQueryClient := s.backend.QueryClient.FeeMarket.(*mocks.FeeMarketQueryClient)
				client := s.backend.ClientCtx.Client.(*mocks.Client)
				s.backend.Cfg.JSONRPC.FeeHistoryCap = 2
				RegisterBlock(client, ethrpc.BlockNumber(1).Int64(), nil)
				RegisterBlockResults(client, 1)
				RegisterBaseFee(queryClient, baseFee)
				RegisterValidatorAccount(queryClient, validator)
				RegisterConsensusParams(client, 1)
				RegisterParams(queryClient, &header, 1)
				RegisterFeeMarketParams(fQueryClient, 1)
			},
			1,
			1,
			&rpc.FeeHistoryResult{
				OldestBlock:      (*hexutil.Big)(big.NewInt(1)),
				BaseFee:          []*hexutil.Big{(*hexutil.Big)(baseFee.BigInt()), (*hexutil.Big)(big.NewInt(87_500_000_000))},
				GasUsedRatio:     []float64{0},
				Reward:           [][]*hexutil.Big{{(*hexutil.Big)(big.NewInt(0)), (*hexutil.Big)(big.NewInt(0)), (*hexutil.Big)(big.NewInt(0)), (*hexutil.Big)(big.NewInt(0))}},
				BlobBaseFee:      []*hexutil.Big{(*hexutil.Big)(big.NewInt(1)), (*hexutil.Big)(big.NewInt(1))},
				BlobGasUsedRatio: []float64{0},
			},
			sdk.AccAddress(utiltx.GenerateAddress().Bytes()),
			true,
			[]*big.Int{
				big.NewInt(87_500_000_000), // for overwrite overlap
			},
		},
		{
			"pass - EarliestBlockNumber(0x0)",
			func(validator sdk.AccAddress) {
				var header metadata.MD
				queryClient := s.backend.QueryClient.QueryClient.(*mocks.EVMQueryClient)
				fQueryClient := s.backend.QueryClient.FeeMarket.(*mocks.FeeMarketQueryClient)
				client := s.backend.ClientCtx.Client.(*mocks.Client)
				s.backend.Cfg.JSONRPC.FeeHistoryCap = 2
				RegisterBlock(client, ethrpc.BlockNumber(1).Int64(), nil)
				RegisterBlockResults(client, 1)
				RegisterBaseFee(queryClient, baseFee)
				RegisterValidatorAccount(queryClient, validator)
				RegisterConsensusParams(client, 1)
				RegisterParams(queryClient, &header, 1)
				RegisterFeeMarketParams(fQueryClient, 1)
			},
			1,
			0,
			&rpc.FeeHistoryResult{
				OldestBlock:      (*hexutil.Big)(big.NewInt(0)),
				BaseFee:          []*hexutil.Big{(*hexutil.Big)(baseFee.BigInt()), (*hexutil.Big)(big.NewInt(87_500_000_000))},
				GasUsedRatio:     []float64{0},
				Reward:           [][]*hexutil.Big{{(*hexutil.Big)(big.NewInt(0)), (*hexutil.Big)(big.NewInt(0)), (*hexutil.Big)(big.NewInt(0)), (*hexutil.Big)(big.NewInt(0))}},
				BlobBaseFee:      []*hexutil.Big{(*hexutil.Big)(big.NewInt(1)), (*hexutil.Big)(big.NewInt(1))},
				BlobGasUsedRatio: []float64{0},
			},
			sdk.AccAddress(utiltx.GenerateAddress().Bytes()),
			true,
			nil,
		},
		{
			"pass - EarliestBlockNumber(tag)",
			func(validator sdk.AccAddress) {
				var header metadata.MD
				queryClient := s.backend.QueryClient.QueryClient.(*mocks.EVMQueryClient)
				fQueryClient := s.backend.QueryClient.FeeMarket.(*mocks.FeeMarketQueryClient)
				client := s.backend.ClientCtx.Client.(*mocks.Client)
				s.backend.Cfg.JSONRPC.FeeHistoryCap = 2
				RegisterBlock(client, ethrpc.BlockNumber(1).Int64(), nil)
				RegisterBlockResults(client, 1)
				RegisterBaseFee(queryClient, baseFee)
				RegisterValidatorAccount(queryClient, validator)
				RegisterConsensusParams(client, 1)
				RegisterParams(queryClient, &header, 1)
				RegisterFeeMarketParams(fQueryClient, 1)
			},
			1,
			ethrpc.EarliestBlockNumber,
			&rpc.FeeHistoryResult{
				OldestBlock:      (*hexutil.Big)(big.NewInt(0)),
				BaseFee:          []*hexutil.Big{(*hexutil.Big)(baseFee.BigInt()), (*hexutil.Big)(big.NewInt(87_500_000_000))},
				GasUsedRatio:     []float64{0},
				Reward:           [][]*hexutil.Big{{(*hexutil.Big)(big.NewInt(0)), (*hexutil.Big)(big.NewInt(0)), (*hexutil.Big)(big.NewInt(0)), (*hexutil.Big)(big.NewInt(0))}},
				BlobBaseFee:      []*hexutil.Big{(*hexutil.Big)(big.NewInt(1)), (*hexutil.Big)(big.NewInt(1))},
				BlobGasUsedRatio: []float64{0},
			},
			sdk.AccAddress(utiltx.GenerateAddress().Bytes()),
			true,
			nil,
		},
	}
	for _, tc := range testCases {
		s.Run(fmt.Sprintf("case %s", tc.name), func() {
			s.SetupTest() // reset test and queries
			tc.registerMock(tc.validator)

			called := 0
			if len(tc.targetNewBaseFees) > 0 {
				s.backend.ProcessBlocker = func(
					ctx context.Context,
					cometBlock *cmtrpctypes.ResultBlock,
					ethBlock *map[string]interface{},
					rewardPercentiles []float64,
					cometBlockResult *cmtrpctypes.ResultBlockResults,
					targetOneFeeHistory *rpc.OneFeeHistory,
				) error {
					err := s.backend.ProcessBlock(ctx, cometBlock, ethBlock, rewardPercentiles, cometBlockResult, targetOneFeeHistory)
					s.Require().NoError(err)
					targetOneFeeHistory.NextBaseFee = tc.targetNewBaseFees[called]
					called++
					return nil
				}
			}

			feeHistory, err := s.backend.FeeHistory(s.Ctx(), tc.userBlockCount, tc.latestBlock, []float64{25, 50, 75, 100})
			if tc.expPass {
				s.Require().NoError(err)
				s.Require().Equal(feeHistory, tc.expFeeHistory)
			} else {
				s.Require().Error(err)
			}
		})
	}
}

func (s *TestSuite) TestFeeHistoryRewardPercentiles() {
	overLimit := make([]float64, 101)
	for i := range overLimit {
		overLimit[i] = float64(i)
	}
	testCases := []struct {
		name              string
		rewardPercentiles []float64
	}{
		{"fail - duplicate percentiles", []float64{25, 50, 50}},
		{"fail - decreasing percentiles", []float64{75, 25}},
		{"fail - percentile out of range", []float64{101}},
		{"fail - over the query limit", overLimit},
	}
	for _, tc := range testCases {
		s.Run(fmt.Sprintf("case %s", tc.name), func() {
			s.SetupTest()
			_, err := s.backend.FeeHistory(s.Ctx(), 1, 1, tc.rewardPercentiles)
			s.Require().ErrorContains(err, "invalid reward percentile")
		})
	}
}

func (s *TestSuite) TestFeeHistoryFetcherErrorsDoNotLeak() {
	s.SetupTest()
	client := s.backend.ClientCtx.Client.(*mocks.Client)
	queryClient := s.backend.QueryClient.QueryClient.(*mocks.EVMQueryClient)
	s.backend.Cfg.JSONRPC.FeeHistoryCap = 4
	var header metadata.MD
	RegisterParams(queryClient, &header, 4)
	// every fetcher of the batch fails
	RegisterBlockError(client, 1)

	_, err := s.backend.FeeHistory(s.Ctx(), 4, 4, nil)
	s.Require().Error(err)

	// the fetchers that fail after the first error must still be able to exit
	s.Require().Eventually(func() bool {
		return feeHistoryGoroutines() == 0
	}, 2*time.Second, 10*time.Millisecond, "fee history fetcher goroutines leaked")
}

// feeHistoryGoroutines counts the goroutines started by Backend.FeeHistory
// that are still running.
func feeHistoryGoroutines() int {
	buf := make([]byte, 1<<22)
	buf = buf[:runtime.Stack(buf, true)]
	return strings.Count(string(buf), "(*Backend).FeeHistory.func")
}
