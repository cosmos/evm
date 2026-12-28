package backend

import (
	"context"
	"fmt"
	gomath "math"
	"math/big"
	"sync"

	"github.com/ethereum/go-ethereum/common/hexutil"
	"github.com/ethereum/go-ethereum/common/math"
	ethtypes "github.com/ethereum/go-ethereum/core/types"
	"github.com/ethereum/go-ethereum/params"
	"github.com/ethereum/go-ethereum/rpc"
	"github.com/pkg/errors"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/trace"

	cmtrpcclient "github.com/cometbft/cometbft/rpc/client"
	cmtrpctypes "github.com/cometbft/cometbft/rpc/core/types"

	rpctypes "github.com/cosmos/evm/rpc/types"
	evmtrace "github.com/cosmos/evm/trace"
	feemarkettypes "github.com/cosmos/evm/x/feemarket/types"
	evmtypes "github.com/cosmos/evm/x/vm/types"

	errorsmod "cosmossdk.io/errors"
	sdkmath "cosmossdk.io/math"

	sdk "github.com/cosmos/cosmos-sdk/types"
)

// ChainID is the EIP-155 replay-protection chain id for the current ethereum chain config.
func (b *Backend) ChainID(ctx context.Context) (result *hexutil.Big, err error) {
	ctx, span := tracer.Start(ctx, "ChainID")
	defer func() { evmtrace.EndSpanErr(span, err) }()

	// if current block is at or past the EIP-155 replay-protection fork block, return EvmChainID from config
	bn, err := b.BlockNumber(ctx)
	if err != nil {
		b.Logger.Debug("failed to fetch latest block number", "error", err.Error())
		return (*hexutil.Big)(b.EvmChainID), nil
	}

	if config := b.ChainConfig(); config.IsEIP155(new(big.Int).SetUint64(uint64(bn))) {
		return (*hexutil.Big)(config.ChainID), nil
	}

	return nil, fmt.Errorf("chain not synced beyond EIP-155 replay-protection fork block")
}

// ChainConfig returns the latest ethereum chain configuration
func (b *Backend) ChainConfig() *params.ChainConfig {
	return evmtypes.GetEthChainConfig()
}

// GlobalMinGasPrice returns MinGasPrice param from FeeMarket
func (b *Backend) GlobalMinGasPrice(ctx context.Context) (result *big.Int, err error) {
	ctx, span := tracer.Start(ctx, "GlobalMinGasPrice")
	defer func() { evmtrace.EndSpanErr(span, err) }()

	res, err := b.QueryClient.GlobalMinGasPrice(ctx, &evmtypes.QueryGlobalMinGasPriceRequest{})
	if err != nil {
		return nil, err
	}
	if res == nil {
		return nil, fmt.Errorf("GlobalMinGasPrice query returned a nil response")
	}
	return res.MinGasPrice.BigInt(), nil
}

// BaseFee returns the base fee tracked by the Fee Market module.
// If the base fee is not enabled globally, the query returns nil.
// If the London hard fork is not activated at the current height, the query will
// return nil.
func (b *Backend) BaseFee(ctx context.Context, blockRes *cmtrpctypes.ResultBlockResults) (result *big.Int, err error) {
	ctx, span := tracer.Start(ctx, "BaseFee", trace.WithAttributes(attribute.Int64("height", blockRes.Height)))
	defer func() { evmtrace.EndSpanErr(span, err) }()

	// return BaseFee if London hard fork is activated and feemarket is enabled
	ctx = rpctypes.ContextWithHeight(ctx, blockRes.Height)
	res, err := b.QueryClient.BaseFee(ctx, &evmtypes.QueryBaseFeeRequest{})
	if err != nil || res.BaseFee == nil {
		// we can't tell if it's london HF not enabled or the state is pruned,
		// in either case, we'll fallback to parsing from begin blocker event,
		// faster to iterate reversely
		for i := len(blockRes.FinalizeBlockEvents) - 1; i >= 0; i-- {
			evt := blockRes.FinalizeBlockEvents[i]
			if evt.Type == evmtypes.EventTypeFeeMarket && len(evt.Attributes) > 0 {
				baseFee, ok := sdkmath.NewIntFromString(evt.Attributes[0].Value)
				if ok {
					return baseFee.BigInt(), nil
				}
				break
			}
		}
		return nil, err
	}

	if res.BaseFee == nil {
		return nil, nil
	}

	return res.BaseFee.BigInt(), nil
}

// CurrentHeader returns the latest block header
// This will return error as per node configuration
// if the ABCI responses are discarded ('discard_abci_responses' config param)
func (b *Backend) CurrentHeader(ctx context.Context) (result *ethtypes.Header, err error) {
	ctx, span := tracer.Start(ctx, "CurrentHeader")
	defer func() { evmtrace.EndSpanErr(span, err) }()

	return b.HeaderByNumber(ctx, rpctypes.EthLatestBlockNumber)
}

// PendingTransactions returns the transactions that are in the transaction pool
// and have a from address that is one of the accounts this node manages.
func (b *Backend) PendingTransactions(ctx context.Context) (result []*sdk.Tx, err error) {
	ctx, span := tracer.Start(ctx, "PendingTransactions")
	defer func() { evmtrace.EndSpanErr(span, err) }()

	mc, ok := b.ClientCtx.Client.(cmtrpcclient.MempoolClient)
	if !ok {
		return nil, errors.New("invalid rpc client")
	}

	res, err := mc.UnconfirmedTxs(ctx, nil)
	if err != nil {
		return nil, err
	}

	result = make([]*sdk.Tx, 0, len(res.Txs))
	for _, txBz := range res.Txs {
		tx, decodeErr := b.ClientCtx.TxConfig.TxDecoder()(txBz)
		if decodeErr != nil {
			return nil, decodeErr
		}
		result = append(result, &tx)
	}

	return result, nil
}

// GetCoinbase is the address that staking rewards will be send to (alias for Etherbase).
func (b *Backend) GetCoinbase(ctx context.Context) (result sdk.AccAddress, err error) {
	ctx, span := tracer.Start(ctx, "GetCoinbase")
	defer func() { evmtrace.EndSpanErr(span, err) }()

	node, err := b.ClientCtx.GetNode()
	if err != nil {
		return nil, err
	}

	status, err := node.Status(ctx)
	if err != nil {
		return nil, err
	}

	req := &evmtypes.QueryValidatorAccountRequest{
		ConsAddress: sdk.ConsAddress(status.ValidatorInfo.Address).String(),
	}

	res, err := b.QueryClient.ValidatorAccount(ctx, req)
	if err != nil {
		return nil, err
	}

	address, _ := sdk.AccAddressFromBech32(res.AccountAddress) // #nosec G703
	return address, nil
}

var (
	errInvalidPercentile = fmt.Errorf("invalid reward percentile")
	errRequestBeyondHead = fmt.Errorf("request beyond head block")
)

// validateFeeHistoryBlockCount validates the user-supplied block count and
// converts it to int64. The comparison must happen before the conversion:
// a uint64 value above math.MaxInt64 becomes negative when converted to int64
// and would otherwise bypass the cap check.
func validateFeeHistoryBlockCount(userBlockCount math.HexOrDecimal64, maxBlockCount int32) (int64, error) {
	if maxBlockCount < 0 || uint64(userBlockCount) > uint64(maxBlockCount) {
		return 0, fmt.Errorf("FeeHistory user block count %d higher than %d", userBlockCount, maxBlockCount)
	}
	return int64(userBlockCount), nil // #nosec G115 -- bounded by maxBlockCount (non-negative int32)
}

// FeeHistory returns data relevant for fee estimation based on the specified range of blocks.
func (b *Backend) FeeHistory(
	ctx context.Context,
	userBlockCount math.HexOrDecimal64, // number blocks to fetch, maximum is 100
	lastBlock rpc.BlockNumber, // the block to start search , to oldest
	rewardPercentiles []float64, // percentiles to fetch reward
) (_ *rpctypes.FeeHistoryResult, err error) {
	//nolint:gosec // unlikely
	ctx, span := tracer.Start(ctx, "FeeHistory", trace.WithAttributes(attribute.Int64("blockCount", int64(userBlockCount)), attribute.Int64("lastBlock", int64(lastBlock))))
	defer func() { evmtrace.EndSpanErr(span, err) }()
	// Matches the upstream gasprice oracle query limit.
	const maxQueryLimit = 100

	if len(rewardPercentiles) > maxQueryLimit {
		return nil, fmt.Errorf("%w: over the query limit %d", errInvalidPercentile, maxQueryLimit)
	}
	for i, p := range rewardPercentiles {
		if p < 0 || p > 100 {
			return nil, fmt.Errorf("%w: %f", errInvalidPercentile, p)
		}
		if i > 0 && p <= rewardPercentiles[i-1] {
			return nil, fmt.Errorf("%w: #%d:%f >= #%d:%f", errInvalidPercentile, i-1, rewardPercentiles[i-1], i, p)
		}
	}
	blkNumber, err := b.BlockNumber(ctx)
	if err != nil {
		return nil, err
	}
	blockNumber := int64(blkNumber) //#nosec G115
	blockEnd := int64(lastBlock)    //#nosec G115

	switch lastBlock {
	case rpc.EarliestBlockNumber:
		blockEnd = 0
	case rpc.SafeBlockNumber, rpc.FinalizedBlockNumber, rpc.LatestBlockNumber, rpc.PendingBlockNumber:
		blockEnd = blockNumber
	default:
		if blockEnd < 0 {
			blockEnd = blockNumber
		}
	}

	if blockNumber < blockEnd {
		return nil, fmt.Errorf("%w: requested %d, head %d", errRequestBeyondHead, blockEnd, blockNumber)
	}

	blocks, err := validateFeeHistoryBlockCount(userBlockCount, b.Cfg.JSONRPC.FeeHistoryCap)
	if err != nil {
		return nil, err
	}

	if blockEnd < gomath.MaxInt64 && blockEnd+1 < blocks {
		blocks = blockEnd + 1
	}
	// Ensure not trying to retrieve before genesis.
	blockStart := blockEnd + 1 - blocks
	oldestBlock := (*hexutil.Big)(big.NewInt(blockStart))

	// prepare space
	reward := make([][]*hexutil.Big, blocks)
	rewardCount := len(rewardPercentiles)
	for i := 0; i < int(blocks); i++ {
		reward[i] = make([]*hexutil.Big, rewardCount)
	}

	thisBaseFee := make([]*hexutil.Big, blocks+1)
	thisGasUsedRatio := make([]float64, blocks)
	thisBlobBaseFee := make([]*hexutil.Big, blocks+1)
	thisBlobGasUsedRatio := make([]float64, blocks)

	// rewards should only be calculated if reward percentiles were included
	calculateRewards := rewardCount != 0
	const maxBlockFetchers = 4
	for blockID := blockStart; blockID <= blockEnd; blockID += maxBlockFetchers {
		wg := sync.WaitGroup{}
		// buffered so that fetchers failing after the first error don't block forever;
		// closed once every fetcher has returned
		chanErr := make(chan error, maxBlockFetchers)
		for i := 0; i < maxBlockFetchers; i++ {
			if blockID+int64(i) >= blockEnd+1 {
				break
			}
			value := blockID - blockStart + int64(i)
			if value > gomath.MaxInt32 || value < gomath.MinInt32 {
				return nil, fmt.Errorf("integer overflow: calculated value %d exceeds int32 limits", value)
			}
			wg.Add(1)
			go func(index int32) {
				defer func() {
					if r := recover(); r != nil {
						panicErr := errorsmod.Wrapf(errorsmod.ErrPanic, "%v", r)
						b.Logger.Error("FeeHistory panicked", "error", panicErr)
						chanErr <- panicErr
					}
					wg.Done()
				}()
				// fetch block
				// CometBFT block
				blockNum := rpctypes.BlockNumber(blockStart + int64(index))
				cometBlock, err := b.CometBlockByNumber(ctx, blockNum)
				if cometBlock == nil {
					chanErr <- err
					return
				}

				// eth block
				ethBlock, err := b.GetBlockByNumber(ctx, blockNum, true)
				if ethBlock == nil {
					chanErr <- err
					return
				}

				// CometBFT block result
				cometBlockResult, err := b.CometBlockResultByNumber(ctx, &cometBlock.Block.Height)
				if cometBlockResult == nil {
					b.Logger.Debug("block result not found", "height", cometBlock.Block.Height, "error", err.Error())
					chanErr <- err
					return
				}

				oneFeeHistory := rpctypes.OneFeeHistory{}
				err = b.ProcessBlocker(ctx, cometBlock, &ethBlock, rewardPercentiles, cometBlockResult, &oneFeeHistory)
				if err != nil {
					chanErr <- err
					return
				}

				// copy
				thisBaseFee[index] = (*hexutil.Big)(oneFeeHistory.BaseFee)
				// only use NextBaseFee as last item to avoid concurrent write
				if int(index) == len(thisBaseFee)-2 {
					thisBaseFee[index+1] = (*hexutil.Big)(oneFeeHistory.NextBaseFee)
				}
				thisGasUsedRatio[index] = oneFeeHistory.GasUsedRatio
				thisBlobBaseFee[index] = (*hexutil.Big)(oneFeeHistory.BlobBaseFee)
				if int(index) == len(thisBlobBaseFee)-2 {
					thisBlobBaseFee[index+1] = (*hexutil.Big)(oneFeeHistory.NextBlobBaseFee)
				}
				thisBlobGasUsedRatio[index] = oneFeeHistory.BlobGasUsedRatio
				if calculateRewards {
					for j := 0; j < rewardCount; j++ {
						reward[index][j] = (*hexutil.Big)(oneFeeHistory.Reward[j])
						if reward[index][j] == nil {
							reward[index][j] = (*hexutil.Big)(big.NewInt(0))
						}
					}
				}
			}(int32(value))
		}
		go func() {
			wg.Wait()
			close(chanErr)
		}()
		if err, ok := <-chanErr; ok {
			return nil, err
		}
	}

	feeHistory := rpctypes.FeeHistoryResult{
		OldestBlock:      oldestBlock,
		BaseFee:          thisBaseFee,
		GasUsedRatio:     thisGasUsedRatio,
		BlobBaseFee:      thisBlobBaseFee,
		BlobGasUsedRatio: thisBlobGasUsedRatio,
	}

	if calculateRewards {
		feeHistory.Reward = reward
	}

	return &feeHistory, nil
}

// SuggestGasTipCap returns the suggested tip cap
// Although we don't support tx prioritization yet, but we return a positive value to help client to
// mitigate the base fee changes.
func (b *Backend) SuggestGasTipCap(ctx context.Context, baseFee *big.Int) (_ *big.Int, err error) {
	ctx, span := tracer.Start(ctx, "SuggestGasTipCap")
	defer func() { evmtrace.EndSpanErr(span, err) }()
	if baseFee == nil {
		// london hardfork not enabled or feemarket not enabled
		return big.NewInt(0), nil
	}

	params, err := b.QueryClient.FeeMarket.Params(ctx, &feemarkettypes.QueryParamsRequest{})
	if err != nil {
		return nil, err
	}
	// calculate the maximum base fee delta in current block, assuming all block gas limit is consumed
	// ```
	// GasTarget = GasLimit / ElasticityMultiplier
	// Delta = BaseFee * (GasUsed - GasTarget) / GasTarget / Denominator
	// ```
	// The delta is at maximum when `GasUsed` is equal to `GasLimit`, which is:
	// ```
	// MaxDelta = BaseFee * (GasLimit - GasLimit / ElasticityMultiplier) / (GasLimit / ElasticityMultiplier) / Denominator
	//          = BaseFee * (ElasticityMultiplier - 1) / Denominator
	// ```t
	maxDelta := baseFee.Int64() * (int64(params.Params.ElasticityMultiplier) - 1) / int64(params.Params.BaseFeeChangeDenominator) // #nosec G115
	if maxDelta < 0 {
		// impossible if the parameter validation passed.
		maxDelta = 0
	}
	return big.NewInt(maxDelta), nil
}
