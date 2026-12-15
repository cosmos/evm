package mempool_test

import (
	"context"
	"crypto/ecdsa"
	"errors"
	"fmt"
	"math/big"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/ethereum/go-ethereum/common"
	ethtypes "github.com/ethereum/go-ethereum/core/types"
	"github.com/ethereum/go-ethereum/crypto"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"google.golang.org/protobuf/proto"

	"github.com/cosmos/evm/crypto/ethsecp256k1"
	"github.com/cosmos/evm/mempool"
	"github.com/cosmos/evm/mempool/internal/heightsync"
	"github.com/cosmos/evm/mempool/internal/reaplist"
	"github.com/cosmos/evm/mempool/mocks"
	"github.com/cosmos/evm/mempool/reserver"
	"github.com/cosmos/evm/testutil/constants"
	"github.com/cosmos/evm/x/vm/statedb"
	vmtypes "github.com/cosmos/evm/x/vm/types"

	"cosmossdk.io/log/v2"
	sdkmath "cosmossdk.io/math"

	cryptotypes "github.com/cosmos/cosmos-sdk/crypto/types"
	storetypes "github.com/cosmos/cosmos-sdk/store/v2/types"
	"github.com/cosmos/cosmos-sdk/testutil"
	sdk "github.com/cosmos/cosmos-sdk/types"
	sdkerrors "github.com/cosmos/cosmos-sdk/types/errors"
	sdkmempool "github.com/cosmos/cosmos-sdk/types/mempool"
	signingtypes "github.com/cosmos/cosmos-sdk/types/tx/signing"
	authsigning "github.com/cosmos/cosmos-sdk/x/auth/signing"
)

// ----------------------------------------------------------------------------
// Mock Rechecker
// ----------------------------------------------------------------------------

// mockRechecker wraps an sdk.AnteHandler to implement the Rechecker interface
// for unit tests.
type mockRechecker struct {
	ctx         sdk.Context
	anteHandler sdk.AnteHandler
}

func newMockRechecker(ctx sdk.Context, anteHandler sdk.AnteHandler) *mockRechecker {
	return &mockRechecker{
		ctx:         ctx,
		anteHandler: anteHandler,
	}
}

func (m *mockRechecker) GetContext() (sdk.Context, func()) {
	if m.ctx.MultiStore() == nil {
		return sdk.Context{}, func() {}
	}
	return m.ctx.CacheContext()
}

func (m *mockRechecker) RecheckCosmos(ctx sdk.Context, tx sdk.Tx) (sdk.Context, error) {
	return m.anteHandler(ctx, tx, false)
}

func (m *mockRechecker) Update(ctx sdk.Context, _ *ethtypes.Header) {
	m.ctx = ctx
}

// ----------------------------------------------------------------------------
// Test Blockchain
// ----------------------------------------------------------------------------

// newTestBlockchain creates a minimal *mempool.Blockchain for recheck-pool
// tests. GetLatestContext() returns the supplied ctx.
func newTestBlockchain(t *testing.T, ctx sdk.Context) *mempool.Blockchain {
	t.Helper()
	return newTestBlockchainWithGetter(t, func(_ int64, _ bool) (sdk.Context, error) {
		return ctx, nil
	})
}

// newTestBlockchainWithGetter lets a test control the behavior of the ctx
// callback (e.g., to simulate failures or return different contexts over
// time).
func newTestBlockchainWithGetter(t *testing.T, getCtx func(int64, bool) (sdk.Context, error)) *mempool.Blockchain {
	t.Helper()
	vmKeeper := mocks.NewVMKeeperI(t)
	feeMarketKeeper := mocks.NewFeeMarketKeeper(t)
	vmKeeper.On("GetBaseFee", mock.Anything).Return(big.NewInt(0)).Maybe()
	vmKeeper.On("GetAccount", mock.Anything, mock.Anything).Return((*statedb.Account)(nil)).Maybe()
	vmKeeper.On("GetEvmCoinInfo", mock.Anything).
		Return(vmtypes.EvmCoinInfo{Denom: recheckTestFeeDenom}).Maybe()
	feeMarketKeeper.On("GetBlockGasWanted", mock.Anything).Return(uint64(0)).Maybe()
	return mempool.NewBlockchain(getCtx, log.NewNopLogger(), vmKeeper, feeMarketKeeper, 30_000_000)
}

// ----------------------------------------------------------------------------
// Test ReapList + Encoder
// ----------------------------------------------------------------------------

type testTxEncoder struct{}

func (testTxEncoder) EVMTx(tx *ethtypes.Transaction) ([]byte, error) {
	return tx.Hash().Bytes(), nil
}

func (testTxEncoder) CosmosTx(tx sdk.Tx) ([]byte, error) {
	return []byte(fmt.Sprintf("%p", tx)), nil
}

func newTestReapList() *reaplist.ReapList {
	return reaplist.New(testTxEncoder{})
}

// testHeader creates a minimal header for testing with the given height.
func testHeader(height int64) *ethtypes.Header {
	return &ethtypes.Header{
		Number:   big.NewInt(height),
		GasLimit: 100_000_000,
	}
}

// ----------------------------------------------------------------------------
// Insert
// ----------------------------------------------------------------------------

func TestRecheckMempool_Insert(t *testing.T) {
	tests := []struct {
		name          string
		setupReserver func(*reserver.ReservationTracker, common.Address)
		anteErr       error
		expectErr     error
		expectCount   int
		expectHeld    bool
	}{
		{
			name:        "success",
			expectErr:   nil,
			expectCount: 1,
			expectHeld:  true,
		},
		{
			name: "address already reserved by another pool",
			setupReserver: func(tracker *reserver.ReservationTracker, addr common.Address) {
				otherHandle := tracker.NewHandle(999)
				require.NoError(t, otherHandle.Hold(addr))
			},
			expectErr:   reserver.ErrAlreadyReserved,
			expectCount: 0,
			expectHeld:  true, // still held by pool 999
		},
		{
			name:        "ante handler failure releases reservation",
			anteErr:     errors.New("insufficient funds"),
			expectErr:   errors.New("ante handler failed"),
			expectCount: 0,
			expectHeld:  false,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			acc := newRecheckTestAccount(t)
			tracker := reserver.NewReservationTracker()
			handle := tracker.NewHandle(1)

			if tc.setupReserver != nil {
				tc.setupReserver(tracker, acc.address)
			}

			anteHandler := func(ctx sdk.Context, tx sdk.Tx, _ bool) (sdk.Context, error) {
				if tc.anteErr != nil {
					return sdk.Context{}, tc.anteErr
				}
				return ctx, nil
			}

			ctx := newRecheckTestContext()
			bc := newTestBlockchain(t, ctx)
			rc := newMockRechecker(ctx, anteHandler)

			mp := mempool.NewRecheckMempool(
				nil, 0, handle, rc,
				newTestRecheckedTxs(), newTestReapList(), bc, log.NewNopLogger(),
			)

			tx := newRecheckTestTx(t, acc.key)
			err := mp.Insert(ctx, tx)

			if tc.expectErr != nil {
				require.Error(t, err)
				require.Contains(t, err.Error(), tc.expectErr.Error())
			} else {
				require.NoError(t, err)
			}

			require.Equal(t, tc.expectCount, mp.CountTx())

			// Verify reservation state using handle from a different pool
			otherHandle := tracker.NewHandle(2)
			if tc.expectHeld {
				require.True(t, otherHandle.Has(acc.address), "address should be reserved by some pool")
			} else {
				require.False(t, otherHandle.Has(acc.address), "address should not be reserved")
			}
		})
	}
}

func TestRecheckMempool_Insert_ReservesFeeGranter(t *testing.T) {
	tracker := reserver.NewReservationTracker()
	handle := tracker.NewHandle(1)

	ctx := newRecheckTestContext()
	bc := newTestBlockchain(t, ctx)
	rc := newMockRechecker(ctx, noopAnteHandler)

	mp := mempool.NewRecheckMempool(
		nil, 0, handle, rc,
		newTestRecheckedTxs(), newTestReapList(), bc, log.NewNopLogger(),
	)

	signer := newRecheckTestAccount(t)
	granter := newRecheckTestAccount(t)

	// A tx signed by one account but with its fee deducted from a different
	// fee granter must reserve the granter's address too, so that an EVM pool
	// tx from the granter cannot be admitted on the same balance.
	require.NoError(t, mp.Insert(ctx, newRecheckTestTxWithGranter(t, signer.key, granter.address)))

	otherHandle := tracker.NewHandle(2)
	require.True(t, otherHandle.Has(signer.address), "signer should be reserved")
	require.True(t, otherHandle.Has(granter.address), "fee granter should be reserved")

	// Once the granter backs a pending tx in this pool, another pool must
	// reject a tx from the same granter, so that the granter's balance cannot
	// be double-counted across pools.
	otherPool := mempool.NewRecheckMempool(
		nil, 0, tracker.NewHandle(3), newMockRechecker(ctx, noopAnteHandler),
		newTestRecheckedTxs(), newTestReapList(), bc, log.NewNopLogger(),
	)
	err := otherPool.Insert(ctx, newRecheckTestTx(t, granter.key))
	require.ErrorIs(t, err, reserver.ErrAlreadyReserved)
}

func TestRecheckMempool_Insert_PoolCapacity(t *testing.T) {
	tracker := reserver.NewReservationTracker()
	handle := tracker.NewHandle(1)

	ctx := newRecheckTestContext()
	bc := newTestBlockchain(t, ctx)
	rc := newMockRechecker(ctx, noopAnteHandler)

	maxTxs := 1
	mp := mempool.NewRecheckMempool(
		nil, maxTxs, handle, rc,
		newTestRecheckedTxs(), newTestReapList(), bc, log.NewNopLogger(),
	)

	firstAcc := newRecheckTestAccount(t)
	require.NoError(t, mp.Insert(ctx, newRecheckTestTx(t, firstAcc.key)))

	secondAcc := newRecheckTestAccount(t)
	err := mp.Insert(ctx, newRecheckTestTx(t, secondAcc.key))
	require.Error(t, err)

	// Second signer should not remain reserved after failed insert.
	otherHandle := tracker.NewHandle(2)
	require.False(t, otherHandle.Has(secondAcc.address))
	require.True(t, otherHandle.Has(firstAcc.address))
}

// ----------------------------------------------------------------------------
// Lifecycle
// ----------------------------------------------------------------------------

func TestRecheckMempool_StartClose(t *testing.T) {
	tracker := reserver.NewReservationTracker()
	handle := tracker.NewHandle(1)
	ctx := newRecheckTestContext()
	bc := newTestBlockchain(t, ctx)
	rc := newMockRechecker(ctx, noopAnteHandler)

	mp := mempool.NewRecheckMempool(
		nil, 0, handle, rc,
		newTestRecheckedTxs(), newTestReapList(), bc, log.NewNopLogger(),
	)

	mp.Start(testHeader(0))

	closeDone := make(chan error)
	go func() {
		closeDone <- mp.Close()
	}()

	select {
	case err := <-closeDone:
		require.NoError(t, err)
	case <-time.After(2 * time.Second):
		t.Fatal("Close() did not return in time")
	}
}

func TestRecheckMempool_CloseIdempotent(t *testing.T) {
	tracker := reserver.NewReservationTracker()
	handle := tracker.NewHandle(1)
	ctx := newRecheckTestContext()
	bc := newTestBlockchain(t, ctx)
	rc := newMockRechecker(ctx, noopAnteHandler)

	mp := mempool.NewRecheckMempool(
		nil, 0, handle, rc,
		newTestRecheckedTxs(), newTestReapList(), bc, log.NewNopLogger(),
	)
	mp.Start(testHeader(0))

	require.NoError(t, mp.Close())
	require.NoError(t, mp.Close())
}

func TestRecheckMempool_TriggerRecheckAfterShutdown(t *testing.T) {
	tracker := reserver.NewReservationTracker()
	handle := tracker.NewHandle(1)
	ctx := newRecheckTestContext()
	bc := newTestBlockchain(t, ctx)
	rc := newMockRechecker(ctx, noopAnteHandler)

	mp := mempool.NewRecheckMempool(
		nil, 0, handle, rc,
		newTestRecheckedTxs(), newTestReapList(), bc, log.NewNopLogger(),
	)
	mp.Start(testHeader(0))
	require.NoError(t, mp.Close())

	done := mp.TriggerRecheck(testHeader(1))
	select {
	case <-done:
		// Expected - returns immediately after shutdown
	case <-time.After(100 * time.Millisecond):
		t.Fatal("TriggerRecheck after shutdown should return immediately")
	}
}

// ----------------------------------------------------------------------------
// Cancellation Tests
// ----------------------------------------------------------------------------

func TestRecheckMempool_ShutdownDuringRecheck(t *testing.T) {
	tracker := reserver.NewReservationTracker()
	handle := tracker.NewHandle(1)
	ctx := newRecheckTestContext()
	bc := newTestBlockchain(t, ctx)

	gate := make(chan struct{})
	ready := make(chan struct{}) // signals when ante handler is waiting
	var insertCount, recheckCount atomic.Int32

	numTxsToInsert := int32(10)

	anteHandler := func(ctx sdk.Context, tx sdk.Tx, _ bool) (sdk.Context, error) {
		if insertCount.Add(1) <= numTxsToInsert {
			return ctx, nil
		}
		ready <- struct{}{} // signal we're waiting
		<-gate
		recheckCount.Add(1)
		return ctx, nil
	}

	rc := newMockRechecker(ctx, anteHandler)

	mp := mempool.NewRecheckMempool(
		nil, 0, handle, rc,
		newTestRecheckedTxs(), newTestReapList(), bc, log.NewNopLogger(),
	)
	mp.Start(testHeader(0))

	for range numTxsToInsert {
		key, _ := crypto.GenerateKey()
		tx := newRecheckTestTx(t, key)
		require.NoError(t, mp.Insert(ctx, tx))
	}

	recheckDone := mp.TriggerRecheck(testHeader(1))

	<-ready            // tx 1 is waiting
	gate <- struct{}{} // release tx 1
	<-ready            // tx 2 is waiting
	gate <- struct{}{} // release tx 2
	<-ready            // tx 3 is waiting - now call Close

	closeDone := make(chan error)
	go func() {
		closeDone <- mp.Close() // this will close cancelCh, then wait for recheck
	}()

	// Give Close() time to signal cancellation before unblocking
	time.Sleep(10 * time.Millisecond)

	close(gate) // unblock tx 3 and any others

	select {
	case err := <-closeDone:
		require.NoError(t, err)
	case <-time.After(2 * time.Second):
		t.Fatal("Close() blocked during active recheck")
	}

	<-recheckDone

	finalCount := recheckCount.Load()
	require.GreaterOrEqual(t, finalCount, int32(2), "at least 2 txs should have been checked")
	require.Less(t, finalCount, numTxsToInsert, "recheck should have been cancelled before all txs")
}

// ----------------------------------------------------------------------------
// Error Path Tests
// ----------------------------------------------------------------------------

func TestRecheckMempool_GetCtxError(t *testing.T) {
	tracker := reserver.NewReservationTracker()
	handle := tracker.NewHandle(1)
	ctx := newRecheckTestContext()

	// Blockchain with a switchable ctx getter — healthy during insert,
	// failing once we flip the flag before triggering recheck.
	var getCtxFail atomic.Bool
	bc := newTestBlockchainWithGetter(t, func(_ int64, _ bool) (sdk.Context, error) {
		if getCtxFail.Load() {
			return sdk.Context{}, errors.New("context unavailable")
		}
		return ctx, nil
	})
	rc := newMockRechecker(ctx, noopAnteHandler)

	mp := mempool.NewRecheckMempool(
		nil, 0, handle, rc,
		newTestRecheckedTxs(), newTestReapList(), bc, log.NewNopLogger(),
	)
	mp.Start(testHeader(0))
	defer mp.Close()

	acc := newRecheckTestAccount(t)
	tx := newRecheckTestTx(t, acc.key)
	require.NoError(t, mp.Insert(ctx, tx))
	require.Equal(t, 1, mp.CountTx())

	getCtxFail.Store(true)
	mp.TriggerRecheckSync(testHeader(1))

	require.Equal(t, 1, mp.CountTx(), "tx should remain when getCtx fails")
}

// ----------------------------------------------------------------------------
// Concurrency Tests
// ----------------------------------------------------------------------------

func TestRecheckMempool_ConcurrentTriggers(t *testing.T) {
	tracker := reserver.NewReservationTracker()
	handle := tracker.NewHandle(1)
	ctx := newRecheckTestContext()
	bc := newTestBlockchain(t, ctx)
	rc := newMockRechecker(ctx, noopAnteHandler)

	mp := mempool.NewRecheckMempool(
		nil, 0, handle, rc,
		newTestRecheckedTxs(), newTestReapList(), bc, log.NewNopLogger(),
	)
	mp.Start(testHeader(0))
	defer mp.Close()

	numTxs := 5
	for range numTxs {
		key, _ := crypto.GenerateKey()
		tx := newRecheckTestTx(t, key)
		require.NoError(t, mp.Insert(ctx, tx))
	}

	var wg sync.WaitGroup
	var timeouts atomic.Int32
	numTriggers := 10
	for range numTriggers {
		wg.Add(1)
		go func() {
			defer wg.Done()
			done := mp.TriggerRecheck(testHeader(1))
			select {
			case <-done:
				// Expected - recheck completed
			case <-time.After(5 * time.Second):
				timeouts.Add(1)
			}
		}()
	}

	wg.Wait()
	require.Zero(t, timeouts.Load(), "some rechecks did not complete in time")
}

// ----------------------------------------------------------------------------
// Integration
// ----------------------------------------------------------------------------

func TestMempool_Recheck(t *testing.T) {
	type accountTx struct {
		account int
		nonce   uint64
	}

	tests := []struct {
		name           string
		insertTxs      []accountTx
		failTxs        []accountTx
		failErrs       map[accountTx]error // error returned for a failing tx, default a generic ante error
		committed      []accountTx         // account sequences advanced past these nonces before the recheck
		panicAccounts  []int               // accounts whose account read panics during recheck
		expectedRemain []accountTx
	}{
		{
			name: "committed first nonce fails - keeps higher nonces",
			insertTxs: []accountTx{
				{account: 0, nonce: 0},
				{account: 0, nonce: 1},
				{account: 0, nonce: 2},
			},
			failTxs: []accountTx{
				{account: 0, nonce: 0},
			},
			committed: []accountTx{
				{account: 0, nonce: 0},
			},
			expectedRemain: []accountTx{
				{account: 0, nonce: 1},
				{account: 0, nonce: 2},
			},
		},
		{
			name: "uncommitted nonce fails after an earlier commit - removes it and higher nonces",
			insertTxs: []accountTx{
				{account: 0, nonce: 1},
				{account: 0, nonce: 2},
			},
			failTxs: []accountTx{
				{account: 0, nonce: 1},
			},
			committed: []accountTx{
				{account: 0, nonce: 0},
			},
			expectedRemain: []accountTx{},
		},
		{
			name: "account read panics - evicts higher nonces",
			insertTxs: []accountTx{
				{account: 0, nonce: 0},
				{account: 0, nonce: 1},
				{account: 0, nonce: 2},
			},
			failTxs: []accountTx{
				{account: 0, nonce: 0},
			},
			committed: []accountTx{
				{account: 0, nonce: 0},
			},
			panicAccounts:  []int{0},
			expectedRemain: []accountTx{},
		},
		{
			name: "single account middle nonce fails - removes it and higher nonces",
			insertTxs: []accountTx{
				{account: 0, nonce: 0},
				{account: 0, nonce: 1},
				{account: 0, nonce: 2},
			},
			failTxs: []accountTx{
				{account: 0, nonce: 1},
			},
			expectedRemain: []accountTx{
				{account: 0, nonce: 0},
			},
		},
		{
			name: "single account first nonce fails - removes all",
			insertTxs: []accountTx{
				{account: 0, nonce: 0},
				{account: 0, nonce: 1},
				{account: 0, nonce: 2},
			},
			failTxs: []accountTx{
				{account: 0, nonce: 0},
			},
			expectedRemain: []accountTx{},
		},
		{
			name: "single account last nonce fails - keeps earlier nonces",
			insertTxs: []accountTx{
				{account: 0, nonce: 0},
				{account: 0, nonce: 1},
				{account: 0, nonce: 2},
			},
			failTxs: []accountTx{
				{account: 0, nonce: 2},
			},
			expectedRemain: []accountTx{
				{account: 0, nonce: 0},
				{account: 0, nonce: 1},
			},
		},
		{
			name: "multiple accounts - failure in one does not affect others",
			insertTxs: []accountTx{
				{account: 0, nonce: 0},
				{account: 0, nonce: 1},
				{account: 0, nonce: 2},
				{account: 1, nonce: 0},
				{account: 1, nonce: 1},
				{account: 2, nonce: 0},
			},
			failTxs: []accountTx{
				{account: 0, nonce: 1},
			},
			expectedRemain: []accountTx{
				{account: 0, nonce: 0},
				{account: 1, nonce: 0},
				{account: 1, nonce: 1},
				{account: 2, nonce: 0},
			},
		},
		{
			name: "multiple accounts with multiple failures",
			insertTxs: []accountTx{
				{account: 0, nonce: 0},
				{account: 0, nonce: 1},
				{account: 1, nonce: 0},
				{account: 1, nonce: 1},
				{account: 2, nonce: 0},
			},
			failTxs: []accountTx{
				{account: 0, nonce: 0},
				{account: 1, nonce: 1},
			},
			expectedRemain: []accountTx{
				{account: 1, nonce: 0},
				{account: 2, nonce: 0},
			},
		},
		{
			name: "no failures - all txs remain",
			insertTxs: []accountTx{
				{account: 0, nonce: 0},
				{account: 0, nonce: 1},
				{account: 1, nonce: 0},
			},
			failTxs: []accountTx{},
			expectedRemain: []accountTx{
				{account: 0, nonce: 0},
				{account: 0, nonce: 1},
				{account: 1, nonce: 0},
			},
		},
		{
			name: "committed timeout tx - keeps the signer's later txs",
			insertTxs: []accountTx{
				{account: 0, nonce: 0},
				{account: 0, nonce: 1},
				{account: 0, nonce: 2},
			},
			failTxs: []accountTx{
				{account: 0, nonce: 0},
			},
			failErrs: map[accountTx]error{
				{account: 0, nonce: 0}: sdkerrors.ErrTxTimeoutHeight,
			},
			expectedRemain: []accountTx{
				{account: 0, nonce: 1},
				{account: 0, nonce: 2},
			},
		},
		{
			name: "committed timestamp timeout tx - keeps the signer's later txs",
			insertTxs: []accountTx{
				{account: 0, nonce: 0},
				{account: 0, nonce: 1},
			},
			failTxs: []accountTx{
				{account: 0, nonce: 0},
			},
			failErrs: map[accountTx]error{
				{account: 0, nonce: 0}: sdkerrors.ErrTxTimeout,
			},
			expectedRemain: []accountTx{
				{account: 0, nonce: 1},
			},
		},
		{
			name: "expired timeout tx never committed - later txs fail their own recheck",
			insertTxs: []accountTx{
				{account: 0, nonce: 0},
				{account: 0, nonce: 1},
				{account: 0, nonce: 2},
				{account: 1, nonce: 0},
			},
			failTxs: []accountTx{
				{account: 0, nonce: 0},
				{account: 0, nonce: 1},
				{account: 0, nonce: 2},
			},
			failErrs: map[accountTx]error{
				{account: 0, nonce: 0}: sdkerrors.ErrTxTimeoutHeight,
				{account: 0, nonce: 1}: sdkerrors.ErrWrongSequence,
				{account: 0, nonce: 2}: sdkerrors.ErrWrongSequence,
			},
			expectedRemain: []accountTx{
				{account: 1, nonce: 0},
			},
		},
		{
			name: "all txs fail",
			insertTxs: []accountTx{
				{account: 0, nonce: 0},
				{account: 1, nonce: 0},
			},
			failTxs: []accountTx{
				{account: 0, nonce: 0},
				{account: 1, nonce: 0},
			},
			expectedRemain: []accountTx{},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			mp, s := setupMempoolWithAccounts(t, 3)
			txConfig, cosmosRechecker, accounts := s.txConfig, s.cosmosRechecker, s.accounts

			getSignerAddr := func(accountIdx int) []byte {
				pubKeyBytes := crypto.CompressPubkey(&accounts[accountIdx].key.PublicKey)
				pubKey := &ethsecp256k1.PubKey{Key: pubKeyBytes}
				return pubKey.Address().Bytes()
			}

			for _, tx := range tc.insertTxs {
				cosmosTx := createTestCosmosTx(t, txConfig, accounts[tx.account].key, tx.nonce)
				require.NoError(t, mp.Insert(context.Background(), cosmosTx, sdkmempool.InsertOption{}))
			}

			require.Equal(t, len(tc.insertTxs), mp.CountTx(), "should have all txs inserted")

			failSet := make(map[string]error)
			for _, fail := range tc.failTxs {
				signerAddr := getSignerAddr(fail.account)
				failErr := tc.failErrs[fail]
				if failErr == nil {
					failErr = errors.New("ante check failed")
				}
				failSet[fmt.Sprintf("%x-%d", signerAddr, fail.nonce)] = failErr
			}

			cosmosRechecker.SetCosmosRecheck(func(ctx sdk.Context, tx sdk.Tx) (sdk.Context, error) {
				if sigTx, ok := tx.(authsigning.SigVerifiableTx); ok {
					signers, _ := sigTx.GetSigners()
					sigs, _ := sigTx.GetSignaturesV2()
					if len(signers) > 0 && len(sigs) > 0 {
						key := fmt.Sprintf("%x-%d", signers[0], sigs[0].Sequence)
						if failErr, ok := failSet[key]; ok {
							return sdk.Context{}, failErr
						}
					}
				}
				return ctx, nil
			})

			for _, c := range tc.committed {
				s.AdvanceNonce(t, accounts[c.account].address, c.nonce+1)
			}
			var panicReads []*atomic.Int32
			for _, a := range tc.panicAccounts {
				panicReads = append(panicReads, s.PanicOnAccountRead(t, accounts[a].address))
			}

			mp.RecheckCosmosTxs(testHeader(1))

			require.Equal(t, len(tc.expectedRemain), mp.CountTx(),
				"expected %d txs to remain, got %d", len(tc.expectedRemain), mp.CountTx())
			for _, reads := range panicReads {
				require.Positive(t, reads.Load(), "expected the panicking account read to run")
			}
		})
	}
}

// ----------------------------------------------------------------------------
// Height Sync'd Store Tests
// ----------------------------------------------------------------------------

func TestRecheckMempool_RecheckedTxs(t *testing.T) {
	tests := []struct {
		name          string
		numTxs        int
		failTxIndices []int // which tx indices fail the ante handler on recheck
	}{
		{
			name:          "all txs pass",
			numTxs:        3,
			failTxIndices: []int{},
		},
		{
			name:          "one tx fails on recheck",
			numTxs:        3,
			failTxIndices: []int{1},
		},
		{
			name:          "all txs fail on recheck",
			numTxs:        3,
			failTxIndices: []int{0, 1, 2},
		},
		{
			name:          "empty pool",
			numTxs:        0,
			failTxIndices: []int{},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			tracker := reserver.NewReservationTracker()
			handle := tracker.NewHandle(1)
			ctx := newRecheckTestContext()
			bc := newTestBlockchain(t, ctx)
			recheckedTxs := newTestRecheckedTxs()

			failSet := make(map[sdk.Tx]bool)
			failOnRecheck := false
			anteHandler := func(ctx sdk.Context, tx sdk.Tx, _ bool) (sdk.Context, error) {
				if failOnRecheck && failSet[tx] {
					return sdk.Context{}, errors.New("recheck failed")
				}
				return ctx, nil
			}

			rc := newMockRechecker(ctx, anteHandler)

			mp := mempool.NewRecheckMempool(
				nil, 0, handle, rc,
				recheckedTxs, newTestReapList(), bc, log.NewNopLogger(),
			)
			mp.Start(testHeader(0))
			defer mp.Close()

			txs := make([]sdk.Tx, tc.numTxs)
			for i := range tc.numTxs {
				key, _ := crypto.GenerateKey()
				txs[i] = newRecheckTestTx(t, key)
				require.NoError(t, mp.Insert(ctx, txs[i]))
			}

			for _, idx := range tc.failTxIndices {
				failSet[txs[idx]] = true
			}
			failOnRecheck = true

			header := testHeader(1)
			mp.TriggerRecheckSync(header)

			expectedCount := tc.numTxs - len(tc.failTxIndices)
			require.Equal(t, expectedCount, mp.CountTx())

			iter := mp.RecheckedTxs(context.Background(), header.Number)
			rechecked := collectIteratorTxs(iter)
			require.Len(t, rechecked, expectedCount)

			for i, tx := range txs {
				if failSet[tx] {
					require.NotContains(t, rechecked, tx, "failed tx %d should not be in rechecked store", i)
				} else {
					require.Contains(t, rechecked, tx, "passing tx %d should be in rechecked store", i)
				}
			}
		})
	}
}

func TestRecheckMempool_RecheckedTxsBlocksUntilComplete(t *testing.T) {
	acc := newRecheckTestAccount(t)
	tracker := reserver.NewReservationTracker()
	handle := tracker.NewHandle(1)
	ctx := newRecheckTestContext()
	bc := newTestBlockchain(t, ctx)
	recheckedTxs := newTestRecheckedTxs()

	var callCount atomic.Int32
	gate := make(chan struct{})
	anteHandler := func(ctx sdk.Context, tx sdk.Tx, _ bool) (sdk.Context, error) {
		if callCount.Add(1) > 1 {
			// Second call is from recheck - block until gate is released
			<-gate
		}
		return ctx, nil
	}

	rc := newMockRechecker(ctx, anteHandler)

	mp := mempool.NewRecheckMempool(
		nil, 0, handle, rc,
		recheckedTxs, newTestReapList(), bc, log.NewNopLogger(),
	)
	mp.Start(testHeader(0))
	defer mp.Close()

	tx := newRecheckTestTx(t, acc.key)
	require.NoError(t, mp.Insert(ctx, tx))

	header := testHeader(1)
	recheckDone := mp.TriggerRecheck(header)

	// RecheckedTxs should block because recheck is in progress
	result := make(chan sdkmempool.Iterator, 1)
	go func() {
		result <- mp.RecheckedTxs(context.Background(), header.Number)
	}()

	select {
	case <-result:
		t.Fatal("RecheckedTxs should block until recheck completes")
	case <-time.After(100 * time.Millisecond):
		// Expected - still blocking
	}

	// Release the gate to let recheck complete
	close(gate)

	select {
	case iter := <-result:
		rechecked := collectIteratorTxs(iter)
		require.Len(t, rechecked, 1, "should have 1 rechecked tx")
		require.Equal(t, tx, rechecked[0])
	case <-time.After(2 * time.Second):
		t.Fatal("RecheckedTxs did not return after recheck completed")
	}

	<-recheckDone
}

func TestRecheckMempool_RecheckerNoContextOnInsert(t *testing.T) {
	// setup mocks for blockchain fetching latest block
	vmtypes.NewEVMConfigurator().ResetTestConfig()
	require.NoError(t, vmtypes.SetChainConfig(vmtypes.DefaultChainConfig(constants.EighteenDecimalsChainID)))
	require.NoError(t, vmtypes.NewEVMConfigurator().
		WithEVMCoinInfo(constants.ChainsCoinInfo[constants.EighteenDecimalsChainID]).
		Configure())

	acc := newRecheckTestAccount(t)
	tracker := reserver.NewReservationTracker()
	handle := tracker.NewHandle(1)

	// blockchain has a valid context ready
	ctx := newRecheckTestContext()
	bc := newTestBlockchain(t, ctx)

	// rechecker does not have a valid context
	rc := newMockRechecker(sdk.Context{}, noopAnteHandler)

	recheckedTxs := newTestRecheckedTxs()
	mp := mempool.NewRecheckMempool(
		nil, 0, handle, rc,
		recheckedTxs, newTestReapList(), bc, log.NewNopLogger(),
	)

	tx := newRecheckTestTx(t, acc.key)
	require.NoError(t, mp.Insert(ctx, tx))
	require.Equal(t, 1, mp.CountTx())
}

// ----------------------------------------------------------------------------
// Shared Insert/Recheck State Tests
// ----------------------------------------------------------------------------

func newRecheckTestTxWithNonce(t *testing.T, key *ecdsa.PrivateKey, nonce uint64) sdk.Tx {
	t.Helper()
	return &recheckTestTx{key: key, sequence: nonce}
}

func newRecheckTestTxWithGasPrice(t *testing.T, key *ecdsa.PrivateKey, nonce uint64, gasPrice int64) sdk.Tx {
	t.Helper()
	return &recheckTestTx{
		key:      key,
		sequence: nonce,
		gas:      100_000,
		fee:      sdk.NewCoins(sdk.NewInt64Coin(recheckTestFeeDenom, gasPrice*100_000)),
	}
}

// newNonceTrackingAnteHandler returns an ante handler that enforces sequential
// nonce ordering per account. Nonces are tracked in a map keyed by signer
// address — each successful call increments the expected nonce.
func newNonceTrackingAnteHandler() sdk.AnteHandler {
	nonces := make(map[string]uint64)
	return func(ctx sdk.Context, tx sdk.Tx, _ bool) (sdk.Context, error) {
		sigTx, ok := tx.(authsigning.SigVerifiableTx)
		if !ok {
			return ctx, nil
		}
		sigs, err := sigTx.GetSignaturesV2()
		if err != nil || len(sigs) == 0 {
			return ctx, nil
		}
		for _, sig := range sigs {
			addr := sig.PubKey.Address().String()
			expected := nonces[addr]
			if sig.Sequence != expected {
				return sdk.Context{}, fmt.Errorf(
					"account %s: expected nonce %d, got %d",
					addr, expected, sig.Sequence,
				)
			}
			nonces[addr] = expected + 1
		}
		return ctx, nil
	}
}

// TestRecheckMempool_InsertSequentialNonces verifies that inserting txs with
// sequential nonces from the same account succeeds, because each Insert
// commits the nonce increment back to the Rechecker's context.
func TestRecheckMempool_InsertSequentialNonces(t *testing.T) {
	ctx := newRecheckTestContext()
	tracker := reserver.NewReservationTracker()
	handle := tracker.NewHandle(1)
	bc := newTestBlockchain(t, ctx)
	rc := newMockRechecker(ctx, newNonceTrackingAnteHandler())

	mp := mempool.NewRecheckMempool(
		nil, 0, handle, rc,
		newTestRecheckedTxs(), newTestReapList(), bc, log.NewNopLogger(),
	)

	key, err := crypto.GenerateKey()
	require.NoError(t, err)

	for nonce := uint64(0); nonce < 3; nonce++ {
		tx := newRecheckTestTxWithNonce(t, key, nonce)
		err := mp.Insert(ctx, tx)
		require.NoError(t, err, "insert nonce %d should succeed", nonce)
	}
	require.Equal(t, 3, mp.CountTx())
}

// TestRecheckMempool_InsertNonceGapFails verifies that skipping a nonce is
// rejected by the Rechecker's ante handler.
func TestRecheckMempool_InsertNonceGapFails(t *testing.T) {
	ctx := newRecheckTestContext()
	tracker := reserver.NewReservationTracker()
	handle := tracker.NewHandle(1)
	bc := newTestBlockchain(t, ctx)
	rc := newMockRechecker(ctx, newNonceTrackingAnteHandler())

	mp := mempool.NewRecheckMempool(
		nil, 0, handle, rc,
		newTestRecheckedTxs(), newTestReapList(), bc, log.NewNopLogger(),
	)

	key, err := crypto.GenerateKey()
	require.NoError(t, err)

	require.NoError(t, mp.Insert(ctx, newRecheckTestTxWithNonce(t, key, 0)))

	err = mp.Insert(ctx, newRecheckTestTxWithNonce(t, key, 2))
	require.Error(t, err)
	require.Contains(t, err.Error(), "expected nonce 1, got 2")
	require.Equal(t, 1, mp.CountTx())
}

// TestRecheckMempool_InsertAfterRecheck verifies that after a recheck commits
// surviving txs' state back to the Rechecker, a new insert at the next nonce
// succeeds.
func TestRecheckMempool_InsertAfterRecheck(t *testing.T) {
	ctx := newRecheckTestContext()
	tracker := reserver.NewReservationTracker()
	handle := tracker.NewHandle(1)
	bc := newTestBlockchain(t, ctx)

	// The nonce tracker is shared across insert and recheck calls.
	// After recheck re-validates nonces 0 and 1, the tracker expects 2 next.
	rc := newMockRechecker(ctx, newNonceTrackingAnteHandler())

	mp := mempool.NewRecheckMempool(
		nil, 0, handle, rc,
		newTestRecheckedTxs(), newTestReapList(), bc, log.NewNopLogger(),
	)
	mp.Start(testHeader(0))
	defer mp.Close()

	key, err := crypto.GenerateKey()
	require.NoError(t, err)

	require.NoError(t, mp.Insert(ctx, newRecheckTestTxWithNonce(t, key, 0)))
	require.NoError(t, mp.Insert(ctx, newRecheckTestTxWithNonce(t, key, 1)))
	require.Equal(t, 2, mp.CountTx())

	// Reset the ante handler — recheck must re-validate from nonce 0.
	rc.anteHandler = newNonceTrackingAnteHandler()

	mp.TriggerRecheckSync(testHeader(1))
	require.Equal(t, 2, mp.CountTx())

	// Insert nonce 2 — should succeed because the recheck re-established
	// nonces 0→1, so the tracker now expects 2.
	require.NoError(t, mp.Insert(ctx, newRecheckTestTxWithNonce(t, key, 2)))
	require.Equal(t, 3, mp.CountTx())
}

func TestRecheckMempool_InsertReplacementInvalidatesRechecked(t *testing.T) {
	ctx := newRecheckTestContext()
	tracker := reserver.NewReservationTracker()
	handle := tracker.NewHandle(1)
	bc := newTestBlockchain(t, ctx)
	rc := newMockRechecker(ctx, noopAnteHandler)
	recheckedTxs := newTestRecheckedTxs()

	mp := mempool.NewRecheckMempool(
		nil, 0, handle, rc,
		recheckedTxs, newTestReapList(), bc, log.NewNopLogger(),
	)
	mp.Start(testHeader(0))
	t.Cleanup(func() {
		require.NoError(t, mp.Close())
	})

	key, err := crypto.GenerateKey()
	require.NoError(t, err)

	tx4 := newRecheckTestTxWithNonce(t, key, 4)
	tx5 := newRecheckTestTxWithNonce(t, key, 5)
	tx6 := newRecheckTestTxWithNonce(t, key, 6)

	recheckedTxs.Do(func(store *mempool.CosmosTxStore) {
		store.AddTx(tx4)
		store.AddTx(tx5)
		store.AddTx(tx6)
	})

	replacement := newRecheckTestTxWithNonce(t, key, 4)
	require.NoError(t, mp.Insert(ctx, replacement))

	iter := mp.RecheckedTxs(context.Background(), big.NewInt(0))
	rechecked := collectIteratorTxs(iter)
	require.Empty(t, rechecked)
	require.Equal(t, 1, mp.CountTx())
}

// customReplacementConfig returns a PriorityNonceMempoolConfig whose
// TxReplacement allows replacement only when the new priority beats the old.
// Used by tests that exercise replacement behavior without relying on the
// default (reap-list-dropping) config.
func customReplacementConfig() *sdkmempool.PriorityNonceMempoolConfig[sdkmath.Int] {
	return &sdkmempool.PriorityNonceMempoolConfig[sdkmath.Int]{
		TxPriority: sdkmempool.TxPriority[sdkmath.Int]{
			GetTxPriority: func(_ context.Context, tx sdk.Tx) sdkmath.Int {
				cosmosTxFee, ok := tx.(sdk.FeeTx)
				if !ok {
					return sdkmath.ZeroInt()
				}
				found, coin := cosmosTxFee.GetFee().Find(recheckTestFeeDenom)
				if !found {
					return sdkmath.ZeroInt()
				}
				return coin.Amount.Quo(sdkmath.NewIntFromUint64(cosmosTxFee.GetGas()))
			},
			Compare: func(a, b sdkmath.Int) int {
				return a.BigInt().Cmp(b.BigInt())
			},
			MinValue: sdkmath.ZeroInt(),
		},
		TxReplacement: func(op, np sdkmath.Int, _ sdk.Tx, _ sdk.Tx) bool {
			return np.GT(op)
		},
	}
}

func TestRecheckMempool_RecheckRebuildsSnapshotAfterReplacement(t *testing.T) {
	ctx := newRecheckTestContext()
	tracker := reserver.NewReservationTracker()
	handle := tracker.NewHandle(1)
	bc := newTestBlockchain(t, ctx)
	rc := newMockRechecker(ctx, noopAnteHandler)
	recheckedTxs := newTestRecheckedTxs()

	mp := mempool.NewRecheckMempool(
		customReplacementConfig(), 0, handle, rc,
		recheckedTxs, newTestReapList(), bc, log.NewNopLogger(),
	)
	mp.Start(testHeader(0))
	t.Cleanup(func() {
		require.NoError(t, mp.Close())
	})

	key, err := crypto.GenerateKey()
	require.NoError(t, err)

	tx3 := newRecheckTestTxWithGasPrice(t, key, 3, 1)
	tx4 := newRecheckTestTxWithGasPrice(t, key, 4, 1)
	tx5 := newRecheckTestTxWithGasPrice(t, key, 5, 1)
	tx6 := newRecheckTestTxWithGasPrice(t, key, 6, 1)
	replacement := newRecheckTestTxWithGasPrice(t, key, 4, 2)

	for _, tx := range []sdk.Tx{tx3, tx4, tx5, tx6} {
		require.NoError(t, mp.Insert(ctx, tx))
	}

	// insert the replacement, which should invalidate the other txs in the pool with greater nonce.
	require.NoError(t, mp.Insert(ctx, replacement))

	iter := mp.RecheckedTxs(context.Background(), big.NewInt(0))
	rechecked := collectIteratorTxs(iter)
	require.Len(t, rechecked, 1)
	require.Equal(t, tx3, rechecked[0])

	mp.TriggerRecheckSync(testHeader(1))

	iter = mp.RecheckedTxs(context.Background(), big.NewInt(1))
	rechecked = collectIteratorTxs(iter)
	require.Equal(t, []sdk.Tx{tx3, replacement, tx5, tx6}, rechecked)
}

// TestRecheckMempool_RecheckDropsFromReapList verifies that when a tx fails
// recheck and gets removed from the pool, it is also dropped from the reap
// list. Txs that pass recheck must remain reapable.
func TestRecheckMempool_RecheckDropsFromReapList(t *testing.T) {
	ctx := newRecheckTestContext()
	tracker := reserver.NewReservationTracker()
	handle := tracker.NewHandle(1)
	bc := newTestBlockchain(t, ctx)
	reapList := newTestReapList()

	failSet := make(map[sdk.Tx]bool)
	anteHandler := func(ctx sdk.Context, tx sdk.Tx, _ bool) (sdk.Context, error) {
		if failSet[tx] {
			return sdk.Context{}, errors.New("recheck failed")
		}
		return ctx, nil
	}
	rc := newMockRechecker(ctx, anteHandler)

	mp := mempool.NewRecheckMempool(
		nil, 0, handle, rc,
		newTestRecheckedTxs(), reapList, bc, log.NewNopLogger(),
	)
	mp.Start(testHeader(0))
	t.Cleanup(func() { require.NoError(t, mp.Close()) })

	// Three txs from independent signers: keepA, doomed, keepB.
	keepA := newRecheckTestTx(t, mustGenKey(t))
	doomed := newRecheckTestTx(t, mustGenKey(t))
	keepB := newRecheckTestTx(t, mustGenKey(t))

	for _, tx := range []sdk.Tx{keepA, doomed, keepB} {
		require.NoError(t, mp.Insert(ctx, tx))
	}

	// Flip the doomed tx to fail on recheck.
	failSet[doomed] = true
	mp.TriggerRecheckSync(testHeader(1))

	require.Equal(t, 2, mp.CountTx(), "failed tx should be removed from pool")

	reaped := reapList.Reap(0, 0)
	require.Len(t, reaped, 2, "doomed tx's bytes should also be dropped from reap list")

	enc := testTxEncoder{}
	doomedBytes, _ := enc.CosmosTx(doomed)
	for _, b := range reaped {
		require.NotEqual(t, doomedBytes, b, "doomed tx bytes should not appear in reap list")
	}
}

func mustGenKey(t *testing.T) *ecdsa.PrivateKey {
	t.Helper()
	k, err := crypto.GenerateKey()
	require.NoError(t, err)
	return k
}

// A panic raised by the ante handler for a pooled tx (e.g. attacker-supplied
// EVM code reached through an IBC timeout callback) must drop the tx instead
// of crashing the recheck goroutine or the insert path, regardless of whether
// the Rechecker implementation recovers panics itself.
func TestRecheckMempool_RecheckRecoversAntePanic(t *testing.T) {
	ctx := newRecheckTestContext()
	tracker := reserver.NewReservationTracker()
	handle := tracker.NewHandle(1)
	bc := newTestBlockchain(t, ctx)
	reapList := newTestReapList()

	panicSet := make(map[sdk.Tx]bool)
	anteHandler := func(ctx sdk.Context, tx sdk.Tx, _ bool) (sdk.Context, error) {
		if panicSet[tx] {
			panic("Int overflow")
		}
		return ctx, nil
	}
	rc := newMockRechecker(ctx, anteHandler)

	mp := mempool.NewRecheckMempool(
		nil, 0, handle, rc,
		newTestRecheckedTxs(), reapList, bc, log.NewNopLogger(),
	)
	mp.Start(testHeader(0))
	t.Cleanup(func() { require.NoError(t, mp.Close()) })

	keep := newRecheckTestTx(t, mustGenKey(t))
	doomed := newRecheckTestTx(t, mustGenKey(t))
	require.NoError(t, mp.Insert(ctx, keep))
	require.NoError(t, mp.Insert(ctx, doomed))

	// a tx whose ante handler panics on insert is rejected without crashing
	third := newRecheckTestTx(t, mustGenKey(t))
	panicSet[third] = true
	require.NotPanics(t, func() {
		require.Error(t, mp.Insert(ctx, third))
	})

	// a pooled tx whose ante handler panics on recheck is dropped, and the
	// recheck goroutine survives
	panicSet[doomed] = true
	require.NotPanics(t, func() { mp.TriggerRecheckSync(testHeader(1)) })
	require.Equal(t, 1, mp.CountTx(), "panicking tx should be removed from pool")
}

func TestRecheckMempool_ReplacementDropsFromReapList(t *testing.T) {
	ctx := newRecheckTestContext()
	tracker := reserver.NewReservationTracker()
	handle := tracker.NewHandle(1)
	bc := newTestBlockchain(t, ctx)
	rc := newMockRechecker(ctx, noopAnteHandler)
	reapList := newTestReapList()

	mp := mempool.NewRecheckMempool(
		nil, 0, handle, rc,
		newTestRecheckedTxs(), reapList, bc, log.NewNopLogger(),
	)

	key, err := crypto.GenerateKey()
	require.NoError(t, err)

	original := newRecheckTestTxWithGasPrice(t, key, 5, 1)
	require.NoError(t, mp.Insert(ctx, original))

	// same sender + nonce, new gas price
	replacement := newRecheckTestTxWithGasPrice(t, key, 5, 2)
	require.NoError(t, mp.Insert(ctx, replacement))

	require.Equal(t, 1, mp.CountTx(), "pool should hold exactly one tx after replacement")

	reaped := reapList.Reap(0, 0)
	require.Len(t, reaped, 1, "reap list should only hold the replacement")
	expected, err := testTxEncoder{}.CosmosTx(replacement)
	require.NoError(t, err)
	require.Equal(t, expected, reaped[0])
}

// newRecheckTestTx creates a minimal sdk.Tx for unit testing RecheckMempool.
func newRecheckTestTx(t *testing.T, key *ecdsa.PrivateKey) sdk.Tx {
	t.Helper()
	return &recheckTestTx{key: key}
}

// newRecheckTestTxWithGranter creates a minimal sdk.Tx whose fee granter is
// granter.
func newRecheckTestTxWithGranter(t *testing.T, key *ecdsa.PrivateKey, granter common.Address) sdk.Tx {
	t.Helper()
	return &recheckTestTx{key: key, feeGranter: granter.Bytes()}
}

// recheckTestTx is a minimal sdk.Tx implementation for unit testing.
type recheckTestTx struct {
	key        *ecdsa.PrivateKey
	sequence   uint64
	gas        uint64
	fee        sdk.Coins
	feeGranter []byte
}

const recheckTestFeeDenom = "atest"

func (m *recheckTestTx) GetMsgs() []sdk.Msg { return nil }

func (m *recheckTestTx) GetMsgsV2() ([]proto.Message, error) {
	return nil, nil
}

func (m *recheckTestTx) GetGas() uint64 {
	if m.gas == 0 {
		return 100_000
	}
	return m.gas
}

func (m *recheckTestTx) GetFee() sdk.Coins {
	if len(m.fee) == 0 {
		return sdk.NewCoins(sdk.NewInt64Coin(recheckTestFeeDenom, 100_000))
	}
	return m.fee
}

func (m *recheckTestTx) FeePayer() []byte {
	signers, err := m.GetSigners()
	if err != nil || len(signers) == 0 {
		return nil
	}
	return signers[0]
}

func (m *recheckTestTx) FeeGranter() []byte {
	return m.feeGranter
}

func (m *recheckTestTx) GetSigners() ([][]byte, error) {
	pubKeyBytes := crypto.CompressPubkey(&m.key.PublicKey)
	pubKey := &ethsecp256k1.PubKey{Key: pubKeyBytes}
	return [][]byte{pubKey.Address().Bytes()}, nil
}

func (m *recheckTestTx) GetPubKeys() ([]cryptotypes.PubKey, error) {
	pubKeyBytes := crypto.CompressPubkey(&m.key.PublicKey)
	pubKey := &ethsecp256k1.PubKey{Key: pubKeyBytes}
	return []cryptotypes.PubKey{pubKey}, nil
}

func (m *recheckTestTx) GetSignaturesV2() ([]signingtypes.SignatureV2, error) {
	pubKeyBytes := crypto.CompressPubkey(&m.key.PublicKey)
	pubKey := &ethsecp256k1.PubKey{Key: pubKeyBytes}
	return []signingtypes.SignatureV2{
		{
			PubKey:   pubKey,
			Sequence: m.sequence,
		},
	}, nil
}

// recheckTestAccount holds test account data.
type recheckTestAccount struct {
	key     *ecdsa.PrivateKey
	address common.Address
}

func newRecheckTestAccount(t *testing.T) recheckTestAccount {
	t.Helper()
	key, err := crypto.GenerateKey()
	require.NoError(t, err)
	addr := crypto.PubkeyToAddress(key.PublicKey)
	return recheckTestAccount{key: key, address: addr}
}

func newRecheckTestContext() sdk.Context {
	storeKey := storetypes.NewKVStoreKey("test")
	transientKey := storetypes.NewTransientStoreKey("transient_test")
	return testutil.DefaultContext(storeKey, transientKey)
}

func noopAnteHandler(ctx sdk.Context, _ sdk.Tx, _ bool) (sdk.Context, error) {
	return ctx, nil
}

// newTestRecheckedTxs creates a HeightSync[CosmosTxStore] for testing, starting at height 0.
func newTestRecheckedTxs() *heightsync.HeightSync[mempool.CosmosTxStore] {
	return heightsync.New(big.NewInt(0), mempool.NewCosmosTxStore, log.NewNopLogger())
}

// collectIteratorTxs drains an sdkmempool.Iterator into a slice.
func collectIteratorTxs(iter sdkmempool.Iterator) []sdk.Tx {
	var txs []sdk.Tx
	for iter != nil {
		tx := iter.Tx().Tx
		if tx == nil {
			break
		}
		txs = append(txs, tx)
		iter = iter.Next()
	}
	return txs
}
