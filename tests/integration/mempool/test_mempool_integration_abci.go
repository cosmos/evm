package mempool

import (
	"context"
	"encoding/hex"
	"errors"
	"math/big"
	"time"

	abci "github.com/cometbft/cometbft/abci/types"
	"github.com/cometbft/cometbft/crypto/tmhash"

	evmmempool "github.com/cosmos/evm/mempool"
	"github.com/cosmos/evm/mempool/reserver"
	"github.com/cosmos/evm/mempool/txpool/legacypool"
	"github.com/cosmos/evm/testutil/integration/evm/network"
	"github.com/cosmos/evm/testutil/keyring"

	sdkmath "cosmossdk.io/math"

	"github.com/cosmos/cosmos-sdk/baseapp"
	"github.com/cosmos/cosmos-sdk/client"
	cryptotypes "github.com/cosmos/cosmos-sdk/crypto/types"
	sdk "github.com/cosmos/cosmos-sdk/types"
	sdkerrors "github.com/cosmos/cosmos-sdk/types/errors"
	"github.com/cosmos/cosmos-sdk/types/mempool"
	banktypes "github.com/cosmos/cosmos-sdk/x/bank/types"
)

// TestTransactionOrderingWithABCIMethodCalls tests transaction ordering based on fees
func (s *IntegrationTestSuite) TestTransactionOrderingWithABCIMethodCalls() {
	testCases := []struct {
		name     string
		setupTxs func() ([]sdk.Tx, []string)
	}{
		{
			name: "mixed EVM and cosmos transaction ordering",
			setupTxs: func() ([]sdk.Tx, []string) {
				// Create EVM transaction with high gas price
				highGasPriceEVMTx := s.createEVMValueTransferTx(s.keyring.GetKey(0), 0, big.NewInt(5000000000))

				// Create Cosmos transactions with different fee amounts
				highFeeCosmosTx := s.createCosmosSendTx(s.keyring.GetKey(6), big.NewInt(5000000000))
				mediumFeeCosmosTx := s.createCosmosSendTx(s.keyring.GetKey(7), big.NewInt(3000000000))
				lowFeeCosmosTx := s.createCosmosSendTx(s.keyring.GetKey(8), big.NewInt(2000000000))

				// Input txs in order
				inputTxs := []sdk.Tx{lowFeeCosmosTx, highGasPriceEVMTx, mediumFeeCosmosTx, highFeeCosmosTx}

				// Expected txs in order
				expectedTxs := []sdk.Tx{highGasPriceEVMTx, highFeeCosmosTx, mediumFeeCosmosTx, lowFeeCosmosTx}
				expTxHashes := s.getTxHashes(expectedTxs)

				return inputTxs, expTxHashes
			},
		},
		{
			name: "EVM-only transaction replacement",
			setupTxs: func() ([]sdk.Tx, []string) {
				// Create first EVM transaction with low fee
				lowFeeEVMTx := s.createEVMValueTransferTx(s.keyring.GetKey(0), 0, big.NewInt(2000000000)) // 2 gaatom

				// Create second EVM transaction with high fee
				highFeeEVMTx := s.createEVMValueTransferDynamicFeeTx(s.keyring.GetKey(0), 0, big.NewInt(5000000000), big.NewInt(5000000000)) // 5 gaatom

				// Input txs in order
				inputTxs := []sdk.Tx{lowFeeEVMTx, highFeeEVMTx}

				// Expected Txs in order
				expectedTxs := []sdk.Tx{highFeeEVMTx}
				expTxHashes := s.getTxHashes(expectedTxs)

				return inputTxs, expTxHashes
			},
		},
		{
			name: "EVM-only transaction ordering",
			setupTxs: func() ([]sdk.Tx, []string) {
				key := s.keyring.GetKey(0)
				// Create first EVM transaction with low fee
				lowFeeEVMTx := s.createEVMValueTransferTx(key, 1, big.NewInt(2000000000)) // 2 gaatom

				// Create second EVM transaction with high fee
				highFeeEVMTx := s.createEVMValueTransferTx(key, 0, big.NewInt(5000000000)) // 5 gaatom

				// Input txs in order
				inputTxs := []sdk.Tx{lowFeeEVMTx, highFeeEVMTx}

				// Expected txs in order
				expectedTxs := []sdk.Tx{highFeeEVMTx, lowFeeEVMTx}
				expTxHashes := s.getTxHashes(expectedTxs)

				return inputTxs, expTxHashes
			},
		},
		{
			name: "mixed EVM and Cosmos transactions with equal effective tips",
			setupTxs: func() ([]sdk.Tx, []string) {
				// Cosmos with same effective tip (use different key to avoid address reservation conflict)
				cosmosTx := s.createCosmosSendTx(s.keyring.GetKey(9), big.NewInt(1000000000)) // 1 gaatom/gas effective tip

				// Create transactions with equal effective tips (assuming base fee = 0)
				// EVM: 1000 aatom/gas effective tip
				evmTx := s.createEVMValueTransferDynamicFeeTx(s.keyring.GetKey(0), 0, big.NewInt(1000000000), big.NewInt(1000000000)) // 1 gaatom/gas

				// Input txs in order
				inputTxs := []sdk.Tx{cosmosTx, evmTx}

				// Expected txs in order
				expectedTxs := []sdk.Tx{evmTx, cosmosTx}
				expTxHashes := s.getTxHashes(expectedTxs)

				return inputTxs, expTxHashes
			},
		},
		{
			name: "mixed transactions with EVM having higher effective tip",
			setupTxs: func() ([]sdk.Tx, []string) {
				// Create Cosmos transaction with lower gas price (use different key to avoid address reservation conflict)
				cosmosTx := s.createCosmosSendTx(s.keyring.GetKey(9), big.NewInt(2000000000)) // 2 gaatom/gas

				// Create EVM transaction with higher gas price
				evmTx := s.createEVMValueTransferDynamicFeeTx(s.keyring.GetKey(0), 0, big.NewInt(5000000000), big.NewInt(5000000000)) // 5 gaatom/gas

				// Input txs in order
				inputTxs := []sdk.Tx{cosmosTx, evmTx}

				// Expected txs in order
				expectedTxs := []sdk.Tx{evmTx, cosmosTx}
				expTxHashes := s.getTxHashes(expectedTxs)

				return inputTxs, expTxHashes
			},
		},
		{
			name: "mixed transactions with Cosmos having higher effective tip",
			setupTxs: func() ([]sdk.Tx, []string) {
				// Create EVM transaction with lower gas price
				evmTx := s.createEVMValueTransferTx(s.keyring.GetKey(0), 0, big.NewInt(2000000000)) // 2000 aatom/gas

				// Create Cosmos transaction with higher gas price (use different key to avoid address reservation conflict)
				cosmosTx := s.createCosmosSendTx(s.keyring.GetKey(9), big.NewInt(5000000000)) // 5000 aatom/gas

				// Input txs in order
				inputTxs := []sdk.Tx{evmTx, cosmosTx}

				// Expected txs in order
				expectedTxs := []sdk.Tx{cosmosTx, evmTx}
				expTxHashes := s.getTxHashes(expectedTxs)

				return inputTxs, expTxHashes
			},
		},
		{
			name: "mixed transaction ordering with multiple effective tips",
			setupTxs: func() ([]sdk.Tx, []string) {
				// Create multiple transactions with different gas prices
				// EVM: 10000, 8000, 6000 aatom/gas
				// Cosmos: 9000, 7000, 5000 aatom/gas

				evmHigh := s.createEVMValueTransferTx(s.keyring.GetKey(0), 0, big.NewInt(10000000000))
				evmMedium := s.createEVMValueTransferTx(s.keyring.GetKey(1), 0, big.NewInt(8000000000))
				evmLow := s.createEVMValueTransferTx(s.keyring.GetKey(2), 0, big.NewInt(6000000000))

				cosmosHigh := s.createCosmosSendTx(s.keyring.GetKey(3), big.NewInt(9000000000))
				cosmosMedium := s.createCosmosSendTx(s.keyring.GetKey(4), big.NewInt(7000000000))
				cosmosLow := s.createCosmosSendTx(s.keyring.GetKey(5), big.NewInt(5000000000))

				// Input txs in order
				inputTxs := []sdk.Tx{cosmosHigh, cosmosMedium, cosmosLow, evmHigh, evmMedium, evmLow}

				// Expected txs in order
				expectedTxs := []sdk.Tx{evmHigh, cosmosHigh, evmMedium, cosmosMedium, evmLow, cosmosLow}
				expTxHashes := s.getTxHashes(expectedTxs)

				return inputTxs, expTxHashes
			},
		},
	}

	for _, tc := range testCases {
		s.Run(tc.name, func() {
			// Clean up previous test's resources before resetting
			s.TearDownTest()
			// Reset test setup to ensure clean state
			s.SetupTest()

			txs, expTxHashes := tc.setupTxs()

			// insert txs given by setup
			err := s.insertTxs(txs)
			s.Require().NoError(err)

			// Refresh the cached latestCtx and trigger cosmos recheck so
			// cosmos txs are available via Select/PrepareProposal.
			mpool := s.network.App.GetMempool()
			if kMp, ok := mpool.(*evmmempool.Mempool); ok {
				head := kMp.GetBlockchain().CurrentBlock()
				kMp.RecheckEVMTxs(head)
				kMp.RecheckCosmosTxs(head)
			}

			// Call FinalizeBlock to make finalizeState before calling PrepareProposal
			_, err = s.network.FinalizeBlock()
			s.Require().NoError(err)

			// Call PrepareProposal for the next block (H+1) after recheck at height H.
			// This mirrors production where PrepareProposal is for the next block.
			prepareProposalRes, err := s.network.App.PrepareProposal(&abci.RequestPrepareProposal{
				MaxTxBytes: 1_000_000,
				Height:     s.network.GetContext().BlockHeight() + 1,
			})
			s.Require().NoError(err)

			// Check whether expected transactions are included and returned as pending state in mempool
			ctx := s.network.GetContext()
			if kMp, ok := mpool.(*evmmempool.Mempool); ok {
				head := kMp.GetBlockchain().CurrentBlock()
				kMp.RecheckEVMTxs(head)
				kMp.RecheckCosmosTxs(head)
			}
			iterator := mpool.Select(ctx.WithBlockHeight(ctx.BlockHeight()+1), nil)
			for _, txHash := range expTxHashes {
				actualTxHash := s.getTxHash(iterator.Tx().Tx)
				s.Require().Equal(txHash, actualTxHash)

				iterator = iterator.Next()
			}

			// Check whether expected transactions are selected by PrepareProposal
			txHashes := make([]string, 0)
			for _, txBytes := range prepareProposalRes.Txs {
				txHash := hex.EncodeToString(tmhash.Sum(txBytes))
				txHashes = append(txHashes, txHash)
			}
			s.Require().Equal(expTxHashes, txHashes)
		})
	}
}

// cosmosSendGas is the gas limit of the bank send txs built by the timeout
// tests, enough for the send to execute when the tx is committed.
const cosmosSendGas = 200_000

// createCosmosSendTxWithTimeout creates a bank send transaction with the given
// timeout height and timeout timestamp, signed with the provided key at its
// current account sequence.
func (s *IntegrationTestSuite) createCosmosSendTxWithTimeout(key keyring.Key, gasPrice *big.Int, timeoutHeight uint64, timeoutTimestamp time.Time) sdk.Tx {
	fromAddr := key.AccAddr
	toAddr := s.keyring.GetKey(9).AccAddr
	amount := sdk.NewCoins(sdk.NewCoin(feeDenom, sdkmath.NewIntFromBigInt(big.NewInt(1000))))

	txBuilder := s.network.App.GetTxConfig().NewTxBuilder()
	txBuilder.SetGasLimit(cosmosSendGas)
	gasPriceConverted := sdkmath.NewIntFromBigInt(gasPrice)
	txBuilder.SetFeeAmount(sdk.NewCoins(sdk.NewCoin(feeDenom, gasPriceConverted.MulRaw(cosmosSendGas))))
	txBuilder.SetTimeoutHeight(timeoutHeight)
	txBuilder.SetTimeoutTimestamp(timeoutTimestamp)
	err := txBuilder.SetMsgs(banktypes.NewMsgSend(fromAddr, toAddr, amount))
	s.Require().NoError(err)

	signer, ok := s.factory.(interface {
		SignCosmosTx(cryptotypes.PrivKey, client.TxBuilder) error
	})
	s.Require().True(ok, "tx factory must support signing a custom tx builder")
	s.Require().NoError(signer.SignCosmosTx(key.Priv, txBuilder))

	return txBuilder.GetTx()
}

// proposeAndCommitNextBlock runs PrepareProposal and ProcessProposal for the
// next block, requires the proposal to be accepted, then finalizes and commits
// the proposed txs. Finalizing waits for the optimistic execution started by
// ProcessProposal. It returns the hashes of the proposed txs.
func (s *IntegrationTestSuite) proposeAndCommitNextBlock() map[string]bool {
	ctx := s.network.GetContext()
	height := ctx.BlockHeight() + 1
	blockTime := ctx.BlockTime().Add(time.Second)

	prepareProposalRes, err := s.network.App.PrepareProposal(&abci.RequestPrepareProposal{
		MaxTxBytes: 1_000_000,
		Height:     height,
		Time:       blockTime,
	})
	s.Require().NoError(err)

	processProposalRes, err := s.network.App.ProcessProposal(&abci.RequestProcessProposal{
		Txs:    prepareProposalRes.Txs,
		Height: height,
		Time:   blockTime,
	})
	s.Require().NoError(err)
	s.Require().Equal(abci.ResponseProcessProposal_ACCEPT, processProposalRes.Status)

	_, err = s.network.NextBlockWithTxs(prepareProposalRes.Txs...)
	s.Require().NoError(err)

	proposed := make(map[string]bool, len(prepareProposalRes.Txs))
	for _, txBytes := range prepareProposalRes.Txs {
		proposed[hex.EncodeToString(tmhash.Sum(txBytes))] = true
	}
	return proposed
}

// TestPrepareProposalExcludesExpiredTimeoutTx asserts that a tx whose timeout
// equals the committed height H or block time is left out of the proposal for
// H+1, together with any later tx from the same sender, so ProcessProposal
// accepts the proposal. Since Cosmos SDK v0.55.2 the timeout ante handler
// rejects such a tx at CheckTx, so it is rejected at insert.
func (s *IntegrationTestSuite) TestPrepareProposalExcludesExpiredTimeoutTx() {
	testCases := []struct {
		name      string
		createTxs func(height int64, blockTime time.Time) []sdk.Tx
	}{
		{
			name: "timeout_height equal to the committed height",
			createTxs: func(height int64, _ time.Time) []sdk.Tx {
				return []sdk.Tx{s.createCosmosSendTxWithTimeout(s.keyring.GetKey(0), big.NewInt(1000000000), uint64(height), time.Time{})} //#nosec G115 -- height is positive
			},
		},
		{
			name: "timeout_timestamp equal to the committed block time",
			createTxs: func(_ int64, blockTime time.Time) []sdk.Tx {
				return []sdk.Tx{s.createCosmosSendTxWithTimeout(s.keyring.GetKey(0), big.NewInt(1000000000), 0, blockTime)}
			},
		},
		{
			name: "expired tx followed by a valid tx from the same sender",
			createTxs: func(height int64, _ time.Time) []sdk.Tx {
				key := s.keyring.GetKey(0)
				sequence := s.network.App.GetAccountKeeper().GetAccount(s.network.GetContext(), key.AccAddr).GetSequence()
				return []sdk.Tx{
					s.createCosmosSendTxWithTimeout(key, big.NewInt(1000000000), uint64(height), time.Time{}), //#nosec G115 -- height is positive
					s.createCosmosSendTxWithNonceAndGas(key, sequence+1, big.NewInt(1000), cosmosSendGas, big.NewInt(1000000000)),
				}
			},
		},
	}
	for _, tc := range testCases {
		s.Run(tc.name, func() {
			s.TearDownTest()
			s.SetupTest()

			ctx := s.network.GetContext()
			excludedTxs := tc.createTxs(ctx.BlockHeight(), ctx.BlockTime())
			validTx := s.createCosmosSendTx(s.keyring.GetKey(1), big.NewInt(1000000000))
			err := s.insertTx(excludedTxs[0])
			s.Require().Error(err)
			s.Require().True(errors.Is(err, sdkerrors.ErrTxTimeoutHeight) || errors.Is(err, sdkerrors.ErrTxTimeout), err.Error())
			// With the expired tx rejected, a same-sender successor has a
			// sequence gap and is rejected too.
			for _, tx := range excludedTxs[1:] {
				err := s.insertTx(tx)
				s.Require().ErrorIs(err, sdkerrors.ErrWrongSequence)
			}
			s.Require().Equal(0, s.network.App.GetMempool().CountTx())
			s.Require().NoError(s.insertTx(validTx))

			proposed := s.proposeAndCommitNextBlock()
			s.Require().Equal(map[string]bool{s.getTxHash(validTx): true}, proposed)
		})
	}
}

// TestPrepareProposalExcludesTimeoutTxExpiredAfterInsert asserts that a
// timeout-bound tx admitted to the mempool before its timeout, together with a
// later tx from the same sender, is left out of the first proposal past that
// timeout, and that ProcessProposal accepts the proposal.
func (s *IntegrationTestSuite) TestPrepareProposalExcludesTimeoutTxExpiredAfterInsert() {
	testCases := []struct {
		name string
		// createTimeoutTx builds the timeout-bound tx from the committed
		// height and block time.
		createTimeoutTx func(key keyring.Key, height int64, blockTime time.Time) sdk.Tx
		// emptyBlocks is the number of empty blocks committed after insert.
		emptyBlocks int
		// pooledAtProposal is the number of the two same-sender txs still in
		// the mempool when PrepareProposal runs.
		pooledAtProposal int
	}{
		{
			// The proposal time passes the timeout with no commit in
			// between, so both txs reach PrepareProposal.
			name: "timeout_timestamp before the next block time",
			createTimeoutTx: func(key keyring.Key, _ int64, blockTime time.Time) sdk.Tx {
				return s.createCosmosSendTxWithTimeout(key, big.NewInt(1000000000), 0, blockTime.Add(500*time.Millisecond))
			},
			pooledAtProposal: 2,
		},
		{
			// An empty block committed at the timeout height moves the chain
			// past the timeout. The recheck after that commit evicts both txs
			// before PrepareProposal runs.
			name: "timeout_height reached by an empty block",
			createTimeoutTx: func(key keyring.Key, height int64, _ time.Time) sdk.Tx {
				return s.createCosmosSendTxWithTimeout(key, big.NewInt(1000000000), uint64(height+1), time.Time{}) //#nosec G115 -- height is positive
			},
			emptyBlocks:      1,
			pooledAtProposal: 0,
		},
	}
	for _, tc := range testCases {
		s.Run(tc.name, func() {
			s.TearDownTest()
			s.SetupTest()

			key := s.keyring.GetKey(0)
			ctx := s.network.GetContext()
			sequence := s.network.App.GetAccountKeeper().GetAccount(ctx, key.AccAddr).GetSequence()

			timeoutTx := tc.createTimeoutTx(key, ctx.BlockHeight(), ctx.BlockTime())
			successorTx := s.createCosmosSendTxWithNonceAndGas(key, sequence+1, big.NewInt(1000), cosmosSendGas, big.NewInt(1000000000))
			s.Require().NoError(s.insertTx(timeoutTx))
			s.Require().NoError(s.insertTx(successorTx))
			s.Require().Equal(2, s.network.App.GetMempool().CountTx())

			for range tc.emptyBlocks {
				s.Require().NoError(s.network.NextBlock())
			}
			// A commit only schedules the recheck, so after any empty blocks
			// wait for it to settle the pool before adding the valid tx.
			s.Require().Eventually(func() bool {
				return s.network.App.GetMempool().CountTx() == tc.pooledAtProposal
			}, 5*time.Second, 10*time.Millisecond, "pool did not settle to %d txs", tc.pooledAtProposal)

			validTx := s.createCosmosSendTx(s.keyring.GetKey(1), big.NewInt(1000000000))
			s.Require().NoError(s.insertTx(validTx))
			s.Require().Equal(tc.pooledAtProposal+1, s.network.App.GetMempool().CountTx())

			proposed := s.proposeAndCommitNextBlock()
			s.Require().Equal(map[string]bool{s.getTxHash(validTx): true}, proposed)
		})
	}
}

// TestCommittedTimeoutTxKeepsSuccessorProposable asserts that once a
// timeout-bound tx at sequence n is committed at its last valid height, its
// successor at sequence n+1 stays in the mempool and is proposed next.
func (s *IntegrationTestSuite) TestCommittedTimeoutTxKeepsSuccessorProposable() {
	s.TearDownTest()
	s.SetupTest()

	key := s.keyring.GetKey(0)
	ctx := s.network.GetContext()
	sequence := s.network.App.GetAccountKeeper().GetAccount(ctx, key.AccAddr).GetSequence()

	timeoutTx := s.createCosmosSendTxWithTimeout(key, big.NewInt(1000000000), uint64(ctx.BlockHeight()+1), time.Time{}) //#nosec G115 -- height is positive
	successorTx := s.createCosmosSendTxWithNonceAndGas(key, sequence+1, big.NewInt(1000), cosmosSendGas, big.NewInt(1000000000))
	s.Require().NoError(s.insertTxs([]sdk.Tx{timeoutTx, successorTx}))

	timeoutTxBytes, err := s.factory.EncodeTx(timeoutTx)
	s.Require().NoError(err)
	res, err := s.network.NextBlockWithTxs(timeoutTxBytes)
	s.Require().NoError(err)
	s.Require().Len(res.GetTxResults(), 1)
	s.Require().Equal(uint32(0), res.GetTxResults()[0].GetCode())

	proposed := s.proposeAndCommitNextBlock()
	s.Require().Equal(map[string]bool{s.getTxHash(successorTx): true}, proposed)
}

// TestPrepareProposalIncludesLowGasCosmosTxs asserts that the mempool charges
// a cosmos tx the tx size gas the proposer charges: every tx it accepts while
// probing for its lowest gas limit is proposed.
func (s *IntegrationTestSuite) TestPrepareProposalIncludesLowGasCosmosTxs() {
	s.TearDownTest()
	s.SetupTest()

	// the mempool refuses lo and accepts hi; an accepted tx uses up its key
	lo, hi, key := uint64(0), uint64(cosmosSendGas), 0
	for hi-lo > 1 {
		gas := (lo + hi) / 2
		tx := s.createCosmosSendTxWithNonceAndGas(s.keyring.GetKey(key), 0, big.NewInt(1000), gas, big.NewInt(1000000000))
		if err := s.insertTx(tx); err != nil {
			lo = gas
			continue
		}
		hi = gas
		key++
		// one tx per block: cosmos txs executed in parallel race on the SDK
		// global ante.FeeRecipientModule, which NewDeductFeeDecorator sets
		s.Require().Equal(map[string]bool{s.getTxHash(tx): true}, s.proposeAndCommitNextBlock())
	}
}

// zeroMsgTxPool serves a zero-message tx ahead of the app mempool's txs and
// records the txs PrepareProposal removes before forwarding the removal to
// the app mempool.
type zeroMsgTxPool struct {
	mempool.ExtMempool
	zeroMsgTx sdk.Tx
	removed   []sdk.Tx
}

func (p *zeroMsgTxPool) SelectBy(ctx context.Context, txs [][]byte, callback func(mempool.PooledTx) bool) {
	if !callback(mempool.NewPooledTx(p.zeroMsgTx, 0)) {
		return
	}
	p.ExtMempool.SelectBy(ctx, txs, callback)
}

func (p *zeroMsgTxPool) RemoveWithReason(ctx context.Context, tx sdk.Tx, reason mempool.RemoveReason) error {
	p.removed = append(p.removed, tx)
	return p.ExtMempool.RemoveWithReason(ctx, tx, reason)
}

// TestPrepareProposalDropsZeroMessageTx asserts that the default
// PrepareProposal handler with the BaseApp verifier drops a zero-message tx
// served by the mempool and removes it without error, instead of failing and
// letting BaseApp fall back to the unfiltered request txs.
func (s *IntegrationTestSuite) TestPrepareProposalDropsZeroMessageTx() {
	s.TearDownTest()
	s.SetupTest()

	ctx := s.network.GetContext()
	req := &abci.RequestPrepareProposal{
		MaxTxBytes: 1_000_000,
		Height:     ctx.BlockHeight() + 1,
		Time:       ctx.BlockTime().Add(time.Second),
	}
	// run the app's PrepareProposal on the empty mempool first so BaseApp
	// sets up the PrepareProposal state the verifier executes txs against
	_, err := s.network.App.PrepareProposal(req)
	s.Require().NoError(err)

	validTx := s.createCosmosSendTx(s.keyring.GetKey(0), big.NewInt(1000000000))
	s.Require().NoError(s.insertTx(validTx))

	zeroMsgTx := s.network.App.GetTxConfig().NewTxBuilder().GetTx()
	pool := &zeroMsgTxPool{ExtMempool: s.network.App.GetMempool(), zeroMsgTx: zeroMsgTx}
	handler := baseapp.NewDefaultProposalHandler(pool, s.network.App.GetBaseApp()).PrepareProposalHandler()

	res, err := handler(ctx.WithBlockHeight(req.Height).WithBlockTime(req.Time), req)
	s.Require().NoError(err)
	s.Require().Len(res.Txs, 1)
	s.Require().Equal(s.getTxHash(validTx), hex.EncodeToString(tmhash.Sum(res.Txs[0])))
	s.Require().Equal([]sdk.Tx{zeroMsgTx}, pool.removed)
}

// TestNonceGappedEVMTransactionsWithABCIMethodCalls tests the behavior of nonce-gapped EVM transactions
// and the transition from queued to pending when gaps are filled
func (s *IntegrationTestSuite) TestNonceGappedEVMTransactionsWithABCIMethodCalls() {
	testCases := []struct {
		name       string
		setupTxs   func() ([]sdk.Tx, []string) // Returns transactions and their expected nonces
		verifyFunc func(mpool mempool.Mempool)
	}{
		{
			name: "insert transactions with nonce gaps",
			setupTxs: func() ([]sdk.Tx, []string) {
				key := s.keyring.GetKey(0)
				var txs []sdk.Tx

				// Insert transactions with gaps: nonces 0, 2, 4, 6 (missing 1, 3, 5)
				for i := 0; i <= 6; i += 2 {
					tx := s.createEVMValueTransferTx(key, i, big.NewInt(2000000000))
					txs = append(txs, tx)
				}

				// Expected txs in order
				expectedTxs := txs[:1]
				expTxHashes := s.getTxHashes(expectedTxs)

				return txs, expTxHashes
			},
			verifyFunc: func(mpool mempool.Mempool) {
				// Only nonce 0 should be pending (the first consecutive transaction)
				// nonces 2, 4, 6 should be queued
				count := mpool.CountTx()
				s.Require().Equal(1, count, "Only nonce 0 should be pending, others should be queued")
			},
		},
		{
			name: "fill nonce gap and verify pending count increases",
			setupTxs: func() ([]sdk.Tx, []string) {
				key := s.keyring.GetKey(0)
				var txs []sdk.Tx

				// First, insert transactions with gaps: nonces 0, 2, 4
				for i := 0; i <= 4; i += 2 {
					tx := s.createEVMValueTransferTx(key, i, big.NewInt(1000000000))
					txs = append(txs, tx)
				}

				// Then fill the gap by inserting nonce 1
				tx := s.createEVMValueTransferTx(key, 1, big.NewInt(1000000000))
				txs = append(txs, tx)

				// Expected txs in order
				expectedTxs := []sdk.Tx{txs[0], txs[3], txs[1]}
				expTxHashes := s.getTxHashes(expectedTxs)

				return txs, expTxHashes
			},
			verifyFunc: func(mpool mempool.Mempool) {
				// After filling nonce 1, transactions 0, 1, 2 should be pending
				// nonce 4 should still be queued
				count := mpool.CountTx()
				s.Require().Equal(3, count, "After filling gap, nonces 0, 1, 2 should be pending")
			},
		},
		{
			name: "fill multiple nonce gaps",
			setupTxs: func() ([]sdk.Tx, []string) {
				key := s.keyring.GetKey(0)
				var txs []sdk.Tx

				// Insert transactions with multiple gaps: nonces 0, 3, 6, 9
				for i := 0; i <= 9; i += 3 {
					tx := s.createEVMValueTransferTx(key, i, big.NewInt(1000000000))
					txs = append(txs, tx)

				}

				// Fill gaps by inserting nonces 1, 2, 4, 5, 7, 8
				for i := 1; i <= 8; i++ {
					if i%3 != 0 { // Skip nonces that are already inserted
						tx := s.createEVMValueTransferTx(key, i, big.NewInt(1000000000))
						txs = append(txs, tx)

					}
				}

				// Expected txs in order
				expectedTxs := []sdk.Tx{txs[0], txs[4], txs[5], txs[1], txs[6], txs[7], txs[2], txs[8], txs[9], txs[3]}
				expTxHashes := s.getTxHashes(expectedTxs)

				return txs, expTxHashes
			},
			verifyFunc: func(mpool mempool.Mempool) {
				// After filling all gaps, all transactions should be pending
				count := mpool.CountTx()
				s.Require().Equal(10, count, "After filling all gaps, all 10 transactions should be pending")
			},
		},
		{
			name: "test different accounts with nonce gaps",
			setupTxs: func() ([]sdk.Tx, []string) {
				var txs []sdk.Tx

				// Use different keys for different accounts
				key1 := s.keyring.GetKey(0)
				key2 := s.keyring.GetKey(1)

				// Account 1: nonces 0, 2 (gap at 1)
				for i := 0; i <= 2; i += 2 {
					tx := s.createEVMValueTransferTx(key1, i, big.NewInt(1000000000))
					txs = append(txs, tx)
				}

				// Account 2: nonces 0, 3 (gaps at 1, 2)
				for i := 0; i <= 3; i += 3 {
					tx := s.createEVMValueTransferTx(key2, i, big.NewInt(1000000000))
					txs = append(txs, tx)
				}

				// Expected txs in order
				expectedTxs := []sdk.Tx{txs[0], txs[2]}
				expTxHashes := s.getTxHashes(expectedTxs)

				return txs, expTxHashes
			},
			verifyFunc: func(mpool mempool.Mempool) {
				// Account 1: nonce 0 pending, nonce 2 queued
				// Account 2: nonce 0 pending, nonce 3 queued
				// Total: 2 pending transactions
				count := mpool.CountTx()
				s.Require().Equal(2, count, "Only nonce 0 from each account should be pending")
			},
		},
		{
			name: "test replacement transactions with higher gas price",
			setupTxs: func() ([]sdk.Tx, []string) {
				key := s.keyring.GetKey(0)
				var txs []sdk.Tx

				// Insert transaction with nonce 0 and low gas price
				tx1 := s.createEVMValueTransferTx(key, 0, big.NewInt(1000000000))
				txs = append(txs, tx1)

				// Insert transaction with nonce 1
				tx2 := s.createEVMValueTransferTx(key, 1, big.NewInt(1000000000))
				txs = append(txs, tx2)

				// Replace nonce 0 transaction with higher gas price
				tx3 := s.createEVMValueTransferTx(key, 0, big.NewInt(2000000000))
				txs = append(txs, tx3)

				// Expected txs in order
				expectedTxs := []sdk.Tx{txs[2], txs[1]}
				expTxHashes := s.getTxHashes(expectedTxs)

				return txs, expTxHashes
			},
			verifyFunc: func(mpool mempool.Mempool) {
				// After replacement, both nonces 0 and 1 should be pending
				count := mpool.CountTx()
				s.Require().Equal(2, count, "After replacement, both transactions should be pending")
			},
		},
		{
			// NOTE: this test is implicitly relying on the fact that ante
			// handlers will ensure balances before they check and increment
			// nonces, if this ordering changes, this will need to be modified
			name: "test queue txs do not propagate state changes after failed recheck",
			setupTxs: func() ([]sdk.Tx, []string) {
				key := s.keyring.GetKey(0)
				var txs []sdk.Tx

				balance := network.PrefundedAccountInitialBalance.BigInt()
				gasPrice := new(big.Int).Quo(balance, new(big.Int).SetUint64(2*TxGas))

				// nonce gapped tx that will spend over half of the sender
				// balance
				txs = append(txs, s.createEVMValueTransferTx(key, 1, gasPrice))

				// nonce gapped tx that will spend over half of the sender
				// balance
				txs = append(txs, s.createEVMValueTransferTx(key, 2, gasPrice))

				return txs, s.getTxHashes(nil)
			},
			verifyFunc: func(mpool mempool.Mempool) {
				evmMp := mpool.(*evmmempool.Mempool)
				legacyPool := evmMp.GetTxPool().Subpools[0].(*legacypool.LegacyPool)
				pending, queued := legacyPool.Stats()
				s.Require().Equal(0, pending, "expected no txs to be pending")

				// ensure that we do evict either of the txs, they are both
				// nonce gapped which means that they should simply sit in
				// queued until the nonce gap is filled and they are ready to
				// be validated. if we incorrectly propagate the ante writes from
				// rechecking tx1 to tx2, then tx2 will fail recheck with a non
				// tolerated error (using > signers balance) and it will be
				// improperly evicted.
				s.Require().Equal(2, queued, "expected both txs to be queued")
			},
		},
		{
			// NOTE: this test is implicitly relying on the fact that ante
			// handlers will ensure balances before they check and increment
			// nonces, if this ordering changes, this will need to be modified
			name: "test queued rechecks happen on pending state",
			setupTxs: func() ([]sdk.Tx, []string) {
				key := s.keyring.GetKey(0)
				balance := network.PrefundedAccountInitialBalance.BigInt()

				var txs []sdk.Tx

				// these txs will go to queued
				txs = append(txs, s.createEVMValueTransferTx(key, 10, big.NewInt(1000000000)))
				txs = append(txs, s.createEVMValueTransferTx(key, 11, big.NewInt(1000000000)))
				txs = append(txs, s.createEVMValueTransferTx(key, 12, big.NewInt(1000000000)))

				// this tx will use the senders entire balance
				gasPrice := new(big.Int).Quo(balance, new(big.Int).SetUint64(TxGas))
				txs = append(txs, s.createEVMValueTransferTxWithValue(key, 0, big.NewInt(0), gasPrice))

				return txs, s.getTxHashes(txs[len(txs)-1:])
			},
			verifyFunc: func(mpool mempool.Mempool) {
				evmMp := mpool.(*evmmempool.Mempool)
				legacyPool := evmMp.GetTxPool().Subpools[0].(*legacypool.LegacyPool)
				pending, queued := legacyPool.Stats()
				s.Require().Equal(1, pending, "expected 1 pending tx")

				// not expecting any txs to be in queued since the queued txs
				// are validated on top of pending state. if we take pending
				// state into account, the sender should have no balance when
				// it tries to validate the queued tx, thus it is evicted.
				s.Require().Equal(0, queued, "expected no queued txs")
			},
		},
	}

	for _, tc := range testCases {
		s.Run(tc.name, func() {
			// Clean up previous test's resources before resetting
			s.TearDownTest()
			s.SetupTest()

			txs, expTxHashes := tc.setupTxs()

			// insert txs given by setup
			err := s.insertTxs(txs)
			s.Require().NoError(err)

			// Refresh the cached latestCtx and trigger cosmos recheck so
			// HeightSync is at the correct height for Select/PrepareProposal.
			mpool := s.network.App.GetMempool()
			if kMp, ok := mpool.(*evmmempool.Mempool); ok {
				head := kMp.GetBlockchain().CurrentBlock()
				kMp.RecheckEVMTxs(head)
				kMp.RecheckCosmosTxs(head)
			}

			// Call FinalizeBlock to make finalizeState before calling PrepareProposal
			_, err = s.network.FinalizeBlock()
			s.Require().NoError(err)

			// Call PrepareProposal for the next block (H+1) after recheck at height H.
			prepareProposalRes, err := s.network.App.PrepareProposal(&abci.RequestPrepareProposal{
				MaxTxBytes: 1_000_000,
				Height:     s.network.GetContext().BlockHeight() + 1,
			})
			s.Require().NoError(err)

			ctx := s.network.GetContext()
			if kMp, ok := mpool.(*evmmempool.Mempool); ok {
				head := kMp.GetBlockchain().CurrentBlock()
				kMp.RecheckEVMTxs(head)
				kMp.RecheckCosmosTxs(head)
			}
			iterator := mpool.Select(ctx.WithBlockHeight(ctx.BlockHeight()+1), nil)

			// Check whether expected transactions are included and returned as pending state in mempool
			for _, txHash := range expTxHashes {
				actualTxHash := s.getTxHash(iterator.Tx().Tx)
				s.Require().Equal(txHash, actualTxHash)

				iterator = iterator.Next()
			}
			tc.verifyFunc(mpool)

			// Check whether expected transactions are selected by PrepareProposal
			txHashes := make([]string, 0)
			for _, txBytes := range prepareProposalRes.Txs {
				txHash := hex.EncodeToString(tmhash.Sum(txBytes))
				txHashes = append(txHashes, txHash)
			}
			s.Require().Equal(expTxHashes, txHashes)
		})
	}
}

func (s *IntegrationTestSuite) TestRechecking() {
	testCases := []struct {
		name       string
		setupTxs   func() ([]sdk.Tx, []string)
		networkTxs func() []sdk.Tx
		verifyFunc func(mpool mempool.Mempool)
	}{
		{
			name: "recheck drops evm tx after attempted spend is no longer valid",
			setupTxs: func() ([]sdk.Tx, []string) {
				key := s.keyring.GetKey(0)
				var txs []sdk.Tx

				// create two txs that will each spend half our balance
				balance := network.PrefundedAccountInitialBalance.BigInt()
				gasPrice := big.NewInt(1000000000)
				gasCost := new(big.Int).Mul(big.NewInt(TxGas), gasPrice)
				value := new(big.Int).Sub(new(big.Int).Quo(balance, big.NewInt(2)), gasCost)
				txs = append(txs, s.createEVMValueTransferTxWithValue(key, 0, value, gasPrice))
				txs = append(txs, s.createEVMValueTransferTxWithValue(key, 1, value, gasPrice))

				return txs, s.getTxHashes(nil)
			},
			networkTxs: func() []sdk.Tx {
				// create a new network tx spending just over half balance
				balance := network.PrefundedAccountInitialBalance.BigInt()
				value := new(big.Int).Quo(balance, big.NewInt(2))
				return []sdk.Tx{
					s.createEVMValueTransferTxWithValue(s.keyring.GetKey(0), 0, value, big.NewInt(1000000000)),
				}
			},
			verifyFunc: func(mpool mempool.Mempool) {
				mp := mpool.(*evmmempool.Mempool)
				legacyPool := mp.GetTxPool().Subpools[0].(*legacypool.LegacyPool)
				pending, queued := legacyPool.Stats()

				// expecting our tx to have been dropped
				s.Require().Equal(0, pending, "expected no pending txs")
				s.Require().Equal(0, queued, "expected no queued txs")
			},
		},
		{
			name: "recheck drops cosmos tx after attempted spend is no longer valid",
			setupTxs: func() ([]sdk.Tx, []string) {
				key := s.keyring.GetKey(0)

				// cosmos tx that spends ~half the balance; becomes invalid
				// once the network tx below also spends half the balance.
				balance := network.PrefundedAccountInitialBalance.BigInt()
				gasPrice := big.NewInt(1000000000)
				gasCost := new(big.Int).Mul(big.NewInt(TxGas), gasPrice)
				value := new(big.Int).Sub(new(big.Int).Quo(balance, big.NewInt(2)), gasCost)

				return []sdk.Tx{s.createCosmosSendTxWithAmount(key, value, gasPrice)}, s.getTxHashes(nil)
			},
			networkTxs: func() []sdk.Tx {
				// create a new network tx spending just over half balance
				balance := network.PrefundedAccountInitialBalance.BigInt()
				value := new(big.Int).Quo(balance, big.NewInt(2))
				return []sdk.Tx{
					s.createEVMValueTransferTxWithValue(s.keyring.GetKey(0), 0, value, big.NewInt(1000000000)),
				}
			},
			verifyFunc: func(mpool mempool.Mempool) {
				mp := mpool.(*evmmempool.Mempool)

				s.Require().Equal(0, mp.CountTx(), "expected no txs in any pool")

				legacyPool := mp.GetTxPool().Subpools[0].(*legacypool.LegacyPool)
				_, queued := legacyPool.Stats()

				// mp.CountTx does not include queued txs, so we explicitly
				// ensure that no queued txs are present either
				s.Require().Equal(0, queued, "expected no queued txs")
			},
		},
		{
			name: "recheck demotes future evm txs to queued after predecessor failure",
			setupTxs: func() ([]sdk.Tx, []string) {
				key := s.keyring.GetKey(0)
				var txs []sdk.Tx

				gasPrice := big.NewInt(1000000000)
				// this is a placeholder tx that will be removed and its
				// changes not included in state since another tx0 will be
				// included in state
				txs = append(txs, s.createEVMValueTransferTx(key, 0, gasPrice))

				// create a tx that will fail recheck due to balance spend when
				// the network tx is included
				balance := network.PrefundedAccountInitialBalance.BigInt()
				gasCost := new(big.Int).Mul(big.NewInt(TxGas), gasPrice)
				value := new(big.Int).Sub(new(big.Int).Quo(balance, big.NewInt(2)), gasCost)
				txs = append(txs, s.createEVMValueTransferTxWithValue(key, 1, value, gasPrice))

				// create a final tx that will spend a minimal amount. this is
				// a valid tx even after the inclusion of the network tx.
				txs = append(txs, s.createEVMValueTransferTx(key, 2, gasPrice))

				return txs, s.getTxHashes(nil)
			},
			networkTxs: func() []sdk.Tx {
				// create a new network tx spending just over half balance
				balance := network.PrefundedAccountInitialBalance.BigInt()
				value := new(big.Int).Quo(balance, big.NewInt(2))
				return []sdk.Tx{
					s.createEVMValueTransferTxWithValue(s.keyring.GetKey(0), 0, value, big.NewInt(1000000000)),
				}
			},
			verifyFunc: func(mpool mempool.Mempool) {
				mp := mpool.(*evmmempool.Mempool)
				legacyPool := mp.GetTxPool().Subpools[0].(*legacypool.LegacyPool)
				pending, queued := legacyPool.Stats()

				// expecting txs 0 and 1 to have been dropped (tx0 is too old,
				// tx1 spends too much). However tx2 should be demoted to
				// queued, since its parent tx was dropped from pending and its
				// now nonce gapped.
				s.Require().Equal(0, pending, "expected no pending txs")
				s.Require().Equal(1, queued, "expected pending tx to be demoted to queued")
			},
		},
		{
			name: "invalid queue tx stays queue while gapped and dropped once filled",
			setupTxs: func() ([]sdk.Tx, []string) {
				key := s.keyring.GetKey(0)
				var txs []sdk.Tx

				gasPrice := big.NewInt(1000000000)

				// queued tx that will be promoted once the nonce gap is filled
				txs = append(txs, s.createEVMValueTransferTx(key, 1, gasPrice))

				// queued tx that is invalid when taking into account the above
				// tx, and will be dropped only once the above tx is promoted
				balance := network.PrefundedAccountInitialBalance.BigInt()
				gasCost := new(big.Int).Mul(big.NewInt(TxGas), gasPrice)
				value := new(big.Int).Sub(new(big.Int).Quo(balance, big.NewInt(2)), gasCost)
				txs = append(txs, s.createEVMValueTransferTxWithValue(key, 2, value, gasPrice))

				// this tx is valid if we have removed the above tx, this
				// should not be promoted (it will be gapped again once its
				// parent is dropped), but it should stay in queued
				txs = append(txs, s.createEVMValueTransferTx(key, 3, gasPrice))

				return txs, s.getTxHashes([]sdk.Tx{txs[0]})
			},
			networkTxs: func() []sdk.Tx {
				// create a new network tx spending just over half balance
				balance := network.PrefundedAccountInitialBalance.BigInt()
				value := new(big.Int).Quo(balance, big.NewInt(2))
				return []sdk.Tx{
					s.createEVMValueTransferTxWithValue(s.keyring.GetKey(0), 0, value, big.NewInt(1000000000)),
				}
			},
			verifyFunc: func(mpool mempool.Mempool) {
				mp := mpool.(*evmmempool.Mempool)
				legacyPool := mp.GetTxPool().Subpools[0].(*legacypool.LegacyPool)

				pending, queued := legacyPool.ContentFrom(s.keyring.GetKey(0).Addr)
				s.Require().Len(pending, 1, "expected only 1 tx to have been promoted to pending")
				s.Require().Len(queued, 1, "expected only 1 tx to have stayed in queued")

				s.Require().Equal(uint64(0x1), pending[0].Nonce(), "expected nonce 1 tx to be in pending")
				s.Require().Equal(uint64(0x3), queued[0].Nonce(), "expected nonce 3 tx to be in queued")
			},
		},
		{
			name: "cosmos recheck does not leak failed txs partial writes",
			setupTxs: func() ([]sdk.Tx, []string) {
				keyA := s.keyring.GetKey(2)
				keyB := s.keyring.GetKey(3)

				// create a tx for keyA nonce0. we will include a tx from the
				// network that will also arrive with this nonce, causing this
				// tx to fail recheck.
				failingTxA := s.createCosmosSendTx(keyA, big.NewInt(2_000_000_000))

				// create a tx from a new sender keyB nonce0. this will
				// successfully pass recheck AFTER keyA since the gas price is
				// less. this test is ensuring that having a successful recheck
				// write state after a previous failure does not incorrectly
				// persist the failure txs writes.
				flushingTxB := s.createCosmosSendTx(keyB, big.NewInt(1_000_000_000))

				return []sdk.Tx{failingTxA, flushingTxB}, s.getTxHashes([]sdk.Tx{flushingTxB})
			},
			networkTxs: func() []sdk.Tx {
				keyA := s.keyring.GetKey(2)
				balance := network.PrefundedAccountInitialBalance.BigInt()
				// drain keyA's balance with a tx not in our mempool (but not
				// enough to make failingTxA fail due to out of balance, it
				// must write its balance change into its context to exercise
				// this). NOTE: we are relying on the fact that nonce checks
				// happen after balance checks in the ante handler sequence.
				drainValue := new(big.Int).Sub(balance, big.NewInt(400_000_000_000_000))
				return []sdk.Tx{
					s.createEVMValueTransferTxWithValue(keyA, 0, drainValue, big.NewInt(1_000_000_000)),
				}
			},
			verifyFunc: func(mpool mempool.Mempool) {
				keyA := s.keyring.GetKey(2)

				// try and insert a new tx. if failingTxA's balance writes were
				// improperly persisted to the rechecker's context, then
				// inserting this will fail with out of balance. if we have
				// correctly discarded its writes, the insert will succeed.
				tx := s.createCosmosSendTx(keyA, big.NewInt(1_000_000_000))
				err := mpool.Insert(s.network.GetContext(), tx, mempool.InsertOption{})
				s.Require().NoError(err, "tx should have been successfully inserted after recheck")
			},
		},
	}
	for _, tc := range testCases {
		s.Run(tc.name, func() {
			// clean up previous test's resources before resetting
			s.TearDownTest()
			s.SetupTest()

			txs, expTxHashes := tc.setupTxs()
			s.T().Logf("inserting %d txs into local mempool", len(txs))

			// insert txs given by setup
			err := s.insertTxs(txs)
			s.Require().NoError(err)

			// commit a block with network txs
			networkTxs := tc.networkTxs()
			s.T().Logf("including %d txs from the network", len(networkTxs))

			var toFinalize [][]byte
			for _, tx := range networkTxs {
				encoded, err := s.factory.EncodeTx(tx)
				s.Require().NoError(err)
				toFinalize = append(toFinalize, encoded)
			}
			res, err := s.network.NextBlockWithTxs(toFinalize...)
			s.Require().NoError(err)
			for _, result := range res.GetTxResults() {
				s.Require().Equal(uint32(0x0), result.GetCode())
			}

			// call PrepareProposal for the next block (H+1) after recheck at height H.
			prepareProposalRes, err := s.network.App.PrepareProposal(&abci.RequestPrepareProposal{
				MaxTxBytes: 1_000_000,
				Height:     s.network.GetContext().BlockHeight() + 1,
			})
			s.Require().NoError(err)

			// run custom verify func
			tc.verifyFunc(s.network.App.GetMempool())

			// check whether expected transactions are selected by PrepareProposal
			txHashes := make([]string, 0)
			for _, txBytes := range prepareProposalRes.Txs {
				txHash := hex.EncodeToString(tmhash.Sum(txBytes))
				txHashes = append(txHashes, txHash)
			}
			s.Require().Equal(expTxHashes, txHashes)
		})
	}
}

func (s *IntegrationTestSuite) TestMultiPoolInteractions() {
	type insertWithResults struct {
		tx  sdk.Tx
		err error
	}
	testCases := []struct {
		name       string
		setupTxs   func() ([]insertWithResults, []string)
		networkTxs func() []sdk.Tx
		verifyFunc func(mpool mempool.Mempool)
	}{
		{
			name: "same signer rejected from multi pool insert",
			setupTxs: func() ([]insertWithResults, []string) {
				key := s.keyring.GetKey(0)
				var results []insertWithResults

				// cosmos tx automatically created with nonce 0
				results = append(results, insertWithResults{s.createCosmosSendTx(key, big.NewInt(5000000000)), nil})

				// create two evm txs from the same key, both not allowed to be
				// inserted according to reserver rules

				// evm tx from same key at nonce 0, this is invalid if we take
				// into account cosmos pending state, but valid if not
				results = append(results, insertWithResults{s.createEVMValueTransferTx(key, 0, big.NewInt(1000000000)), reserver.ErrAlreadyReserved})

				// evm tx from same key at nonce 1, this is valid if we take
				// into account cosmos pending state, but invalid if not
				results = append(results, insertWithResults{s.createEVMValueTransferTx(key, 1, big.NewInt(1000000000)), reserver.ErrAlreadyReserved})

				return results, s.getTxHashes([]sdk.Tx{results[0].tx})
			},
			networkTxs: func() []sdk.Tx { return nil },
			verifyFunc: func(mpool mempool.Mempool) {
				mp := mpool.(*evmmempool.Mempool)
				s.Require().Equal(1, mp.CountTx(), "expected only a single tx in the mempool")

				legacyPool := mp.GetTxPool().Subpools[0].(*legacypool.LegacyPool)
				pending, queued := legacyPool.Stats()

				// no evm txs should be allowed since they were all from the
				// same sender that has a cosmos tx in the pool already
				s.Require().Equal(0, pending, "expected no pending txs")
				s.Require().Equal(0, queued, "expected no queued txs")
			},
		},
		{
			name: "multi signer cosmos tx reserves all signers",
			setupTxs: func() ([]insertWithResults, []string) {
				var results []insertWithResults

				// create multi signer cosmos tx to reserve keys 0,1,2 for the
				// cosmos pool
				signers := []keyring.Key{s.keyring.GetKey(0), s.keyring.GetKey(1), s.keyring.GetKey(2)}
				results = append(results, insertWithResults{s.createMultiSignerCosmosSendTx(big.NewInt(5000000000), signers...), nil})

				// all should fail since each signer is being held by the
				// cosmos pool
				results = append(results, insertWithResults{s.createEVMValueTransferTx(s.keyring.GetKey(0), 0, big.NewInt(1000000000)), reserver.ErrAlreadyReserved})
				results = append(results, insertWithResults{s.createEVMValueTransferTx(s.keyring.GetKey(1), 0, big.NewInt(1000000000)), reserver.ErrAlreadyReserved})
				results = append(results, insertWithResults{s.createEVMValueTransferTx(s.keyring.GetKey(2), 0, big.NewInt(1000000000)), reserver.ErrAlreadyReserved})

				return results, s.getTxHashes([]sdk.Tx{results[0].tx})
			},
			networkTxs: func() []sdk.Tx { return nil },
			verifyFunc: func(mpool mempool.Mempool) {
				mp := mpool.(*evmmempool.Mempool)
				s.Require().Equal(1, mp.CountTx(), "expected only a single tx in the mempool")

				legacyPool := mp.GetTxPool().Subpools[0].(*legacypool.LegacyPool)
				pending, queued := legacyPool.Stats()

				// no evm txs should be allowed since they were all from a
				// sender that already a cosmos tx in the pool already
				s.Require().Equal(0, pending, "expected no pending txs")
				s.Require().Equal(0, queued, "expected no queued txs")
			},
		},
		{
			name: "multi signer cosmos tx atomically fails reservations",
			setupTxs: func() ([]insertWithResults, []string) {
				var results []insertWithResults

				// insert evm tx with key 0
				results = append(results, insertWithResults{s.createEVMValueTransferTx(s.keyring.GetKey(0), 0, big.NewInt(1000000000)), nil})

				// create multi signer cosmos tx to reserve keys 0,1,2 for the
				// cosmos pool
				signers := []keyring.Key{s.keyring.GetKey(0), s.keyring.GetKey(1), s.keyring.GetKey(2)}
				results = append(results, insertWithResults{s.createMultiSignerCosmosSendTx(big.NewInt(5000000000), signers...), reserver.ErrAlreadyReserved})

				// expecting the above tx to fail insert, make sure that after
				// the failure it does not create any new reservations
				results = append(results, insertWithResults{s.createEVMValueTransferTx(s.keyring.GetKey(0), 1, big.NewInt(1000000000)), nil})
				results = append(results, insertWithResults{s.createEVMValueTransferTx(s.keyring.GetKey(1), 0, big.NewInt(1000000000)), nil})
				results = append(results, insertWithResults{s.createEVMValueTransferTx(s.keyring.GetKey(2), 0, big.NewInt(1000000000)), nil})

				return results, s.getTxHashes([]sdk.Tx{results[0].tx, results[2].tx, results[3].tx, results[4].tx})
			},
			networkTxs: func() []sdk.Tx { return nil },
			verifyFunc: func(mpool mempool.Mempool) {
				mp := mpool.(*evmmempool.Mempool)
				s.Require().Equal(4, mp.CountTx(), "expected 4 txs in the mempool")

				legacyPool := mp.GetTxPool().Subpools[0].(*legacypool.LegacyPool)
				pending, queued := legacyPool.Stats()

				// all txs should be in the evm tx pending pool
				s.Require().Equal(4, pending, "expected 4 pending txs")
				s.Require().Equal(0, queued, "expected no queued txs")
			},
		},
		{
			name: "same network tx properly releases reservations",
			setupTxs: func() ([]insertWithResults, []string) {
				var results []insertWithResults

				signers := []keyring.Key{s.keyring.GetKey(0), s.keyring.GetKey(1), s.keyring.GetKey(2)}
				results = append(results, insertWithResults{s.createMultiSignerCosmosSendTx(big.NewInt(5000000000), signers...), nil})

				return results, s.getTxHashes(nil)
			},
			networkTxs: func() []sdk.Tx {
				// same tx that is in our cosmos pool is included in a block
				signers := []keyring.Key{s.keyring.GetKey(0), s.keyring.GetKey(1), s.keyring.GetKey(2)}
				tx := s.createMultiSignerCosmosSendTx(big.NewInt(5000000000), signers...)
				return []sdk.Tx{tx}
			},
			verifyFunc: func(mpool mempool.Mempool) {
				mp := mpool.(*evmmempool.Mempool)

				// expect a completely empty mempool
				s.Require().Equal(0, mp.CountTx(), "expected no txs in the mempool")
				legacyPool := mp.GetTxPool().Subpools[0].(*legacypool.LegacyPool)
				pending, queued := legacyPool.Stats()
				s.Require().Equal(0, pending, "expected no pending txs")
				s.Require().Equal(0, queued, "expected no queued txs")

				// ensure that we can insert txs for the signers that were
				// evicted from the cosmos pool into the evm pool
				var txs []sdk.Tx
				txs = append(txs, s.createEVMValueTransferTx(s.keyring.GetKey(0), 0, big.NewInt(1000000000)))
				txs = append(txs, s.createEVMValueTransferTx(s.keyring.GetKey(1), 0, big.NewInt(1000000000)))
				txs = append(txs, s.createEVMValueTransferTx(s.keyring.GetKey(2), 0, big.NewInt(1000000000)))
				s.Require().NoError(s.insertTxs(txs))

				s.Require().Equal(3, mp.CountTx(), "expected 3 txs in the mempool")
				pending, queued = legacyPool.Stats()
				s.Require().Equal(3, pending, "expected 3 pending txs")
				s.Require().Equal(0, queued, "expected no queued txs")
			},
		},
		{
			name: "cosmos multi signer recheck failure properly releases all reservations",
			setupTxs: func() ([]insertWithResults, []string) {
				var results []insertWithResults

				signers := []keyring.Key{s.keyring.GetKey(0), s.keyring.GetKey(1), s.keyring.GetKey(2)}
				results = append(results, insertWithResults{s.createMultiSignerCosmosSendTx(big.NewInt(5000000000), signers...), nil})

				return results, s.getTxHashes(nil)
			},
			networkTxs: func() []sdk.Tx {
				// include a tx from the network that will cause the tx in our
				// cosmos pool to fail recheck (bumping key 0's nonce)

				// NOTE: we are also testing an interesting property of how
				// removals work for cosmos txs. the cosmos pool is built on
				// top of the priority nonce mempool and that only looks at the
				// first signer of mutli signer txs. so the tx below and the
				// one already in the mempool look identical to it. so when
				// including this tx from the network, it will remove the one
				// in the mempool if we process the removal during finalize
				// block. however, this gives us no way to determine that our
				// original tx had multiple signers and we need to release all
				// of those address reservations. so, we must not remove during
				// finalize block, and process the removal during recheck where
				// the tx will be dropped due to a nonce too low error on
				// signer 0. during recheck we know exactly which tx we are
				// removing and why, and can properly unreserve the signers
				// reservations.
				tx := s.createCosmosSendTx(s.keyring.GetKey(0), big.NewInt(5000000000))
				return []sdk.Tx{tx}
			},
			verifyFunc: func(mpool mempool.Mempool) {
				mp := mpool.(*evmmempool.Mempool)

				// expect a completely empty mempool
				s.Require().Equal(0, mp.CountTx(), "expected no txs in the mempool")
				legacyPool := mp.GetTxPool().Subpools[0].(*legacypool.LegacyPool)
				pending, queued := legacyPool.Stats()
				s.Require().Equal(0, pending, "expected no pending txs")
				s.Require().Equal(0, queued, "expected no queued txs")

				// ensure that we can insert txs for the signers that were
				// evicted from the cosmos pool into the evm pool
				var txs []sdk.Tx
				txs = append(txs, s.createEVMValueTransferTx(s.keyring.GetKey(0), 0, big.NewInt(1000000000)))
				txs = append(txs, s.createEVMValueTransferTx(s.keyring.GetKey(1), 0, big.NewInt(1000000000)))
				txs = append(txs, s.createEVMValueTransferTx(s.keyring.GetKey(2), 0, big.NewInt(1000000000)))
				s.Require().NoError(s.insertTxs(txs))

				s.Require().Equal(3, mp.CountTx(), "expected 3 txs in the mempool")
				pending, queued = legacyPool.Stats()
				s.Require().Equal(3, pending, "expected 3 pending txs")
				s.Require().Equal(0, queued, "expected no queued txs")
			},
		},
		{
			name: "cosmos signer reserved twice is not unreserved on first removal",
			setupTxs: func() ([]insertWithResults, []string) {
				var results []insertWithResults

				// create a multi signer tx that will be dropped
				signers := []keyring.Key{s.keyring.GetKey(0), s.keyring.GetKey(1), s.keyring.GetKey(2)}
				results = append(results, insertWithResults{s.createMultiSignerCosmosSendTx(big.NewInt(5000000000), signers...), nil})

				// reserve signer 0 a second time with a new tx at its next
				// nonce (given the above tx)
				var nextNonce uint64 = 1
				var gasLimit uint64 = 100000000
				results = append(results, insertWithResults{
					s.createCosmosSendTxWithNonceAndGas(s.keyring.GetKey(0), nextNonce, big.NewInt(1000), gasLimit, big.NewInt(5000000000)),
					nil,
				})

				return results, s.getTxHashes([]sdk.Tx{results[1].tx})
			},
			networkTxs: func() []sdk.Tx {
				// bump signer 0's nonce on chain so that the multi signer tx
				// will be dropped, the single signer tx at nonce 1 will remain
				tx := s.createCosmosSendTx(s.keyring.GetKey(0), big.NewInt(5000000000))
				return []sdk.Tx{tx}
			},
			verifyFunc: func(mpool mempool.Mempool) {
				mp := mpool.(*evmmempool.Mempool)

				// expect a single tx in the mempool
				s.Require().Equal(1, mp.CountTx(), "expected a single tx in the mempool")
				legacyPool := mp.GetTxPool().Subpools[0].(*legacypool.LegacyPool)
				pending, queued := legacyPool.Stats()
				s.Require().Equal(0, pending, "expected no pending txs")
				s.Require().Equal(0, queued, "expected no queued txs")

				// ensure signers 1 and 2 were unreserved
				var txs []sdk.Tx
				txs = append(txs, s.createEVMValueTransferTx(s.keyring.GetKey(1), 0, big.NewInt(1000000000)))
				txs = append(txs, s.createEVMValueTransferTx(s.keyring.GetKey(2), 0, big.NewInt(1000000000)))
				s.Require().NoError(s.insertTxs(txs))

				// ensure signer 0 remains reserved since it has another cosmos
				// tx still in the pool
				err := s.insertTx(s.createEVMValueTransferTx(s.keyring.GetKey(0), 0, big.NewInt(1000000000)))
				s.Require().ErrorIs(err, reserver.ErrAlreadyReserved)
			},
		},
	}
	for _, tc := range testCases {
		s.Run(tc.name, func() {
			// clean up previous test's resources before resetting
			s.TearDownTest()
			s.SetupTest()

			insertResults, expTxHashes := tc.setupTxs()
			s.T().Logf("inserting %d txs into local mempool", len(insertResults))

			// insert txs given by setup
			for _, result := range insertResults {
				err := s.insertTx(result.tx)
				s.Require().ErrorIs(err, result.err)
			}

			// commit a block with network txs
			networkTxs := tc.networkTxs()
			s.T().Logf("including %d txs from the network", len(networkTxs))

			var toFinalize [][]byte
			for _, tx := range networkTxs {
				encoded, err := s.factory.EncodeTx(tx)
				s.Require().NoError(err)
				toFinalize = append(toFinalize, encoded)
			}
			res, err := s.network.NextBlockWithTxs(toFinalize...)
			s.Require().NoError(err)
			for _, result := range res.GetTxResults() {
				s.Require().Equal(uint32(0x0), result.GetCode())
			}

			// call PrepareProposal for the next block (H+1) after recheck at height H.
			prepareProposalRes, err := s.network.App.PrepareProposal(&abci.RequestPrepareProposal{
				MaxTxBytes: 1_000_000,
				Height:     s.network.GetContext().BlockHeight() + 1,
			})
			s.Require().NoError(err)

			// run custom verify func
			tc.verifyFunc(s.network.App.GetMempool())

			// check whether expected transactions are selected by PrepareProposal
			txHashes := make([]string, 0)
			for _, txBytes := range prepareProposalRes.Txs {
				txHash := hex.EncodeToString(tmhash.Sum(txBytes))
				txHashes = append(txHashes, txHash)
			}
			s.Require().Equal(expTxHashes, txHashes)
		})
	}
}
