package server

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/ethereum/go-ethereum/common"
	"github.com/stretchr/testify/require"

	abci "github.com/cometbft/cometbft/abci/types"
	coretypes "github.com/cometbft/cometbft/rpc/core/types"
	cmttypes "github.com/cometbft/cometbft/types"

	servertypes "github.com/cosmos/evm/server/types"
)

// fakeBlockSource serves every height; fetching the block fails for heights in
// failFetch and fetching its results fails for heights in failResults. Heights
// below earliest are pruned.
type fakeBlockSource struct {
	earliest    int64
	failFetch   map[int64]bool
	failResults map[int64]bool
}

func (f *fakeBlockSource) Status(context.Context) (*coretypes.ResultStatus, error) {
	return &coretypes.ResultStatus{SyncInfo: coretypes.SyncInfo{EarliestBlockHeight: f.earliest}}, nil
}

func (f *fakeBlockSource) Block(_ context.Context, h *int64) (*coretypes.ResultBlock, error) {
	if *h < f.earliest || f.failFetch[*h] {
		return nil, errors.New("block not found")
	}
	return &coretypes.ResultBlock{Block: &cmttypes.Block{Header: cmttypes.Header{Height: *h}}}, nil
}

func (f *fakeBlockSource) BlockResults(_ context.Context, h *int64) (*coretypes.ResultBlockResults, error) {
	if f.failResults[*h] {
		return nil, errors.New("block results not found")
	}
	return &coretypes.ResultBlockResults{Height: *h}, nil
}

// fakeIndexer records indexed heights; IndexBlock fails once for each height in failOnce.
type fakeIndexer struct {
	indexed  []int64
	failOnce map[int64]bool
}

func (f *fakeIndexer) LastIndexedBlock() (int64, error) { return -1, nil }

func (f *fakeIndexer) IndexBlock(b *cmttypes.Block, _ []*abci.ExecTxResult) error {
	if f.failOnce[b.Height] {
		delete(f.failOnce, b.Height)
		return errors.New("write batch: no space left on device")
	}
	f.indexed = append(f.indexed, b.Height)
	return nil
}

func (f *fakeIndexer) GetByTxHash(common.Hash) (*servertypes.TxResult, error) { return nil, nil }
func (f *fakeIndexer) GetByBlockAndIndex(int64, int32) (*servertypes.TxResult, error) {
	return nil, nil
}

// A height whose IndexBlock fails must be retried, not skipped: before the
// fix the failed height was passed over and its transactions never indexed.
func TestIndexBlocksRetriesFailedIndex(t *testing.T) {
	idx := &fakeIndexer{failOnce: map[int64]bool{3: true}}
	eis := NewEVMIndexerService(idx, nil)
	src := &fakeBlockSource{}

	last, err := eis.indexBlocks(context.Background(), src, 0, 5)
	require.Error(t, err)
	require.Equal(t, int64(2), last, "stops before the height that failed to index")
	require.Equal(t, []int64{1, 2}, idx.indexed)

	last, err = eis.indexBlocks(context.Background(), src, last, 5)
	require.NoError(t, err)
	require.Equal(t, int64(5), last)
	require.Equal(t, []int64{1, 2, 3, 4, 5}, idx.indexed, "the failed height is indexed on retry, none skipped")
}

// A height that cannot be fetched stops the pass at the previous height.
func TestIndexBlocksStopsAtFetchError(t *testing.T) {
	idx := &fakeIndexer{}
	eis := NewEVMIndexerService(idx, nil)
	src := &fakeBlockSource{failFetch: map[int64]bool{4: true}}

	last, err := eis.indexBlocks(context.Background(), src, 0, 6)
	require.Error(t, err)
	require.Equal(t, int64(3), last)

	delete(src.failFetch, 4)
	last, err = eis.indexBlocks(context.Background(), src, last, 6)
	require.NoError(t, err)
	require.Equal(t, int64(6), last)
	require.Equal(t, []int64{1, 2, 3, 4, 5, 6}, idx.indexed)
}

// A height whose results cannot be fetched (block saved before its results)
// stops the pass at the previous height and is indexed on retry.
func TestIndexBlocksStopsAtResultsFetchError(t *testing.T) {
	idx := &fakeIndexer{}
	eis := NewEVMIndexerService(idx, nil)
	src := &fakeBlockSource{failResults: map[int64]bool{3: true}}

	last, err := eis.indexBlocks(context.Background(), src, 0, 4)
	require.Error(t, err)
	require.Equal(t, int64(2), last)
	require.Equal(t, []int64{1, 2}, idx.indexed)

	delete(src.failResults, 3)
	last, err = eis.indexBlocks(context.Background(), src, last, 4)
	require.NoError(t, err)
	require.Equal(t, int64(4), last)
	require.Equal(t, []int64{1, 2, 3, 4}, idx.indexed)
}

// Pruned heights are skipped: before the fix the first pruned height was
// retried forever and no later block was indexed.
func TestIndexBlocksSkipsPrunedBlocks(t *testing.T) {
	idx := &fakeIndexer{}
	eis := NewEVMIndexerService(idx, nil)
	src := &fakeBlockSource{earliest: 4}

	last, err := eis.indexBlocks(context.Background(), src, 1, 6)
	require.NoError(t, err)
	require.Equal(t, int64(6), last)
	require.Equal(t, []int64{4, 5, 6}, idx.indexed, "resumes at the earliest block the node has")

	// every height of the pass is pruned: the next pass starts at the earliest
	src.earliest = 10
	last, err = eis.indexBlocks(context.Background(), src, last, 8)
	require.NoError(t, err)
	require.Equal(t, int64(9), last)

	// a height the node should have is still retried, not skipped
	src.failFetch = map[int64]bool{11: true}
	last, err = eis.indexBlocks(context.Background(), src, last, 12)
	require.Error(t, err)
	require.Equal(t, int64(10), last)
	require.Equal(t, []int64{4, 5, 6, 10}, idx.indexed)
}

// waitForBlock returns on a new block signal, on timeout, or when ctx is done.
func TestWaitForBlock(t *testing.T) {
	const never = time.Hour
	returns := func(wait func(context.Context), ctx context.Context) bool {
		done := make(chan struct{})
		go func() { wait(ctx); close(done) }()
		select {
		case <-done:
			return true
		case <-time.After(5 * time.Second):
			return false
		}
	}

	signal := make(chan struct{}, 1)
	signal <- struct{}{}
	require.True(t, returns(waitForBlock(signal, never), context.Background()), "new block signal")

	require.True(t, returns(waitForBlock(make(chan struct{}), time.Millisecond), context.Background()), "timeout")

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	require.True(t, returns(waitForBlock(make(chan struct{}), never), ctx), "context done")
}

// The service loop must resume after a failed pass: before the fix a fetch
// error was never cleared, so indexing stopped until the node restarted.
func TestIndexLoopResumesAfterError(t *testing.T) {
	idx := &fakeIndexer{failOnce: map[int64]bool{2: true}}
	eis := NewEVMIndexerService(idx, nil)
	src := &fakeBlockSource{failFetch: map[int64]bool{4: true}}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	waits := 0
	wait := func(context.Context) {
		waits++
		if waits == 2 {
			delete(src.failFetch, 4) // the fetch error is transient
		}
		if len(idx.indexed) == 6 || waits > 10 {
			cancel()
		}
	}

	eis.indexLoop(ctx, src, 0, func() int64 { return 6 }, wait)
	require.Equal(t, []int64{1, 2, 3, 4, 5, 6}, idx.indexed, "indexing resumes after each failed pass")
	// one wait after the index error, one after the fetch error, one once caught up
	require.Equal(t, 3, waits)
}
