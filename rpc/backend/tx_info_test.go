package backend

import (
	"context"
	"encoding/json"
	"errors"
	"math/big"
	"path/filepath"
	"testing"
	"time"

	"github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/common/hexutil"
	ethtypes "github.com/ethereum/go-ethereum/core/types"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"google.golang.org/grpc"
	"google.golang.org/grpc/metadata"
	protov2 "google.golang.org/protobuf/proto"

	abcitypes "github.com/cometbft/cometbft/abci/types"
	tmrpctypes "github.com/cometbft/cometbft/rpc/core/types"
	tmtypes "github.com/cometbft/cometbft/types"

	dbm "github.com/cosmos/cosmos-db"
	"github.com/cosmos/evm/encoding"
	"github.com/cosmos/evm/indexer"
	"github.com/cosmos/evm/rpc/backend/mocks"
	rpctypes "github.com/cosmos/evm/rpc/types"
	servertypes "github.com/cosmos/evm/server/types"
	"github.com/cosmos/evm/testutil/constants"
	utiltx "github.com/cosmos/evm/testutil/tx"
	evmtypes "github.com/cosmos/evm/x/vm/types"

	"github.com/cosmos/cosmos-sdk/client"
	codectypes "github.com/cosmos/cosmos-sdk/codec/types"
	"github.com/cosmos/cosmos-sdk/crypto/keyring"
	"github.com/cosmos/cosmos-sdk/server"
	sdk "github.com/cosmos/cosmos-sdk/types"
	grpctypes "github.com/cosmos/cosmos-sdk/types/grpc"
)

func setupMockBackend(t *testing.T) *Backend {
	t.Helper()
	ctx := server.NewDefaultContext()
	ctx.Viper.Set("telemetry.global-labels", []interface{}{})
	ctx.Viper.Set("evm.evm-chain-id", constants.ExampleChainID.EVMChainID)

	baseDir := t.TempDir()
	nodeDirName := "node"
	clientDir := filepath.Join(baseDir, nodeDirName, "evmoscli")

	keyRing := keyring.NewInMemory(client.Context{}.Codec)

	acc := sdk.AccAddress(utiltx.GenerateAddress().Bytes())
	accounts := map[string]client.TestAccount{}
	accounts[acc.String()] = client.TestAccount{
		Address: acc,
		Num:     uint64(1),
		Seq:     uint64(1),
	}

	encodingConfig := encoding.MakeConfig(constants.ExampleChainID.EVMChainID)
	clientCtx := client.Context{}.WithChainID(constants.ExampleChainID.ChainID).
		WithHeight(1).
		WithTxConfig(encodingConfig.TxConfig).
		WithKeyringDir(clientDir).
		WithKeyring(keyRing).
		WithAccountRetriever(client.TestAccountRetriever{Accounts: accounts}).
		WithClient(mocks.NewClient(t)).
		WithCodec(encodingConfig.Codec)

	idxer := indexer.NewKVIndexer(dbm.NewMemDB(), ctx.Logger, clientCtx)

	backend := NewBackend(ctx, clientCtx, idxer, nil, WithLogger(ctx.Logger))
	backend.Cfg.JSONRPC.GasCap = 25000000
	backend.Cfg.JSONRPC.EVMTimeout = 0
	backend.Cfg.JSONRPC.AllowInsecureUnlock = true
	backend.Cfg.EVM.EVMChainID = constants.ExampleChainID.EVMChainID
	mockEVMQueryClient := mocks.NewEVMQueryClient(t)
	mockFeeMarketQueryClient := mocks.NewFeeMarketQueryClient(t)
	backend.QueryClient.QueryClient = mockEVMQueryClient
	backend.QueryClient.FeeMarket = mockFeeMarketQueryClient

	mockClient := backend.ClientCtx.Client.(*mocks.Client)
	mockClient.On("Status", context.Background()).Return(&tmrpctypes.ResultStatus{
		SyncInfo: tmrpctypes.SyncInfo{
			LatestBlockHeight: 1,
		},
	}, nil).Maybe()

	mockHeader := &tmtypes.Header{
		Height:  1,
		Time:    time.Now(),
		ChainID: constants.ExampleChainID.ChainID,
	}
	mockBlock := &tmtypes.Block{
		Header: *mockHeader,
	}
	mockClient.On("Block", context.Background(), (*int64)(nil)).Return(&tmrpctypes.ResultBlock{
		Block: mockBlock,
	}, nil).Maybe()

	mockClient.On("BlockResults", context.Background(), (*int64)(nil)).Return(&tmrpctypes.ResultBlockResults{
		Height:     1,
		TxsResults: []*abcitypes.ExecTxResult{},
	}, nil).Maybe()

	mockEVMQueryClient.On("Params",
		mock.Anything,
		mock.Anything,
		mock.Anything,
	).Return(&evmtypes.QueryParamsResponse{
		Params: evmtypes.DefaultParams(),
	}, nil).Maybe()

	return backend
}

func TestCreateAccessList(t *testing.T) {
	from := common.HexToAddress("0x1234567890abcdef1234567890abcdef12345678")
	to := common.HexToAddress("0xabcdefabcdefabcdefabcdefabcdefabcdefabcdef")
	touched := common.HexToAddress("0x1111111111111111111111111111111111111111")
	slot := common.HexToHash("0x01")
	gas := hexutil.Uint64(100_000)
	gasPrice := (*hexutil.Big)(big.NewInt(20_000_000_000))
	nonce := hexutil.Uint64(1)
	overrides := json.RawMessage(`{"` + to.Hex() + `": {"balance": "0x1"}}`)
	inputList := ethtypes.AccessList{{Address: touched, StorageKeys: []common.Hash{slot}}}

	testCases := []struct {
		name        string
		args        evmtypes.TransactionArgs
		overrides   *json.RawMessage
		wantList    ethtypes.AccessList
		queryCalls  int
		wantOverrid []byte
	}{
		{
			name: "success - basic transaction",
			args: evmtypes.TransactionArgs{
				From:     &from,
				To:       &to,
				Gas:      &gas,
				GasPrice: gasPrice,
				Nonce:    &nonce,
			},
			wantList:   ethtypes.AccessList{{Address: touched, StorageKeys: []common.Hash{}}},
			queryCalls: 2,
		},
		{
			name: "success - existing access list converges immediately",
			args: evmtypes.TransactionArgs{
				From:       &from,
				To:         &to,
				Gas:        &gas,
				GasPrice:   gasPrice,
				Nonce:      &nonce,
				AccessList: &inputList,
			},
			wantList:   inputList,
			queryCalls: 1,
		},
		{
			name: "success - state overrides are forwarded",
			args: evmtypes.TransactionArgs{
				From:     &from,
				To:       &to,
				Gas:      &gas,
				GasPrice: gasPrice,
				Nonce:    &nonce,
			},
			overrides:   &overrides,
			wantList:    ethtypes.AccessList{},
			queryCalls:  1,
			wantOverrid: overrides,
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			backend, queryClient := newAccessListBackend(t)
			queryClient.On("CreateAccessList", mock.Anything, mock.Anything, mock.Anything).Return(&evmtypes.CreateAccessListResponse{
				AccessList: toProtoAccessList(tc.wantList),
				GasUsed:    21000,
			}, nil).Times(tc.queryCalls)

			blockNum := rpctypes.BlockNumber(1)
			result, err := backend.CreateAccessList(context.Background(), tc.args, rpctypes.BlockNumberOrHash{BlockNumber: &blockNum}, tc.overrides)
			require.NoError(t, err)
			require.NotNil(t, result)
			require.Equal(t, tc.wantList, *result.AccessList)
			require.Equal(t, hexutil.Uint64(21000), *result.GasUsed)
			require.Empty(t, result.Error)

			var requests []*evmtypes.EthCallRequest
			for _, call := range queryClient.Calls {
				if call.Method == "CreateAccessList" {
					requests = append(requests, call.Arguments.Get(1).(*evmtypes.EthCallRequest))
				}
			}
			require.Len(t, requests, tc.queryCalls)
			for _, req := range requests {
				require.Equal(t, tc.wantOverrid, req.Overrides)
			}
		})
	}
}

func buildMsgEthereumTx(t *testing.T) *evmtypes.MsgEthereumTx {
	t.Helper()
	return buildMsgEthereumTxWithNonce(t, 0)
}

func buildMsgEthereumTxWithNonce(t *testing.T, nonce uint64) *evmtypes.MsgEthereumTx {
	t.Helper()
	from, _ := utiltx.NewAddrKey()
	ethTxParams := evmtypes.EvmTxArgs{
		ChainID:  new(big.Int).SetUint64(constants.ExampleChainID.EVMChainID),
		Nonce:    nonce,
		To:       &common.Address{},
		Amount:   big.NewInt(0),
		GasLimit: 100000,
		GasPrice: big.NewInt(1),
	}
	msgEthereumTx := evmtypes.NewTx(&ethTxParams)
	msgEthereumTx.From = from.Bytes()
	return msgEthereumTx
}

type mockDecodedTx struct {
	msgs []sdk.Msg
}

func (m mockDecodedTx) GetMsgs() []sdk.Msg { return m.msgs }

func (m mockDecodedTx) GetMsgsV2() ([]protov2.Message, error) { return nil, nil }

func (m mockDecodedTx) ValidateBasic() error { return nil }

type txConfigWithDecoder struct {
	client.TxConfig
	decoder sdk.TxDecoder
}

func (t txConfigWithDecoder) TxDecoder() sdk.TxDecoder {
	return t.decoder
}

type MockIndexer struct {
	txResults map[common.Hash]*servertypes.TxResult
}

func (m *MockIndexer) LastIndexedBlock() (int64, error) {
	return 0, nil
}

func (m *MockIndexer) IndexBlock(block *tmtypes.Block, txResults []*abcitypes.ExecTxResult) error {
	return nil
}

func (m *MockIndexer) GetByTxHash(hash common.Hash) (*servertypes.TxResult, error) {
	if result, exists := m.txResults[hash]; exists {
		return result, nil
	}
	return nil, nil
}

func (m *MockIndexer) GetByBlockAndIndex(blockNumber int64, txIndex int32) (*servertypes.TxResult, error) {
	return nil, nil
}

func mockBackendHeaderAndBlock(t *testing.T, backend *Backend) {
	t.Helper()
	client := backend.ClientCtx.Client.(*mocks.Client)
	mockHeader := &tmtypes.Header{
		Height:  1,
		Time:    time.Now(),
		ChainID: constants.ExampleChainID.ChainID,
	}
	mockBlock := &tmtypes.Block{Header: *mockHeader}
	client.On("Header", mock.Anything, mock.Anything).Return(&tmrpctypes.ResultHeader{
		Header: mockHeader,
	}, nil).Maybe()
	client.On("Block", mock.Anything, mock.Anything).Return(&tmrpctypes.ResultBlock{
		Block: mockBlock,
	}, nil).Maybe()
	client.On("BlockResults", mock.Anything, mock.Anything).Return(&tmrpctypes.ResultBlockResults{
		Height:     1,
		TxsResults: []*abcitypes.ExecTxResult{},
	}, nil).Maybe()
	client.On("ConsensusParams", mock.Anything, mock.Anything).Return((*tmrpctypes.ResultConsensusParams)(nil), errors.New("consensus params not found")).Maybe()
}

func newAccessListBackend(t *testing.T) (*Backend, *mocks.EVMQueryClient) {
	t.Helper()
	backend := setupMockBackend(t)
	mockBackendHeaderAndBlock(t, backend)
	if evmtypes.GetChainConfig() == nil {
		require.NoError(t, evmtypes.SetChainConfig(evmtypes.DefaultChainConfig(constants.ExampleChainID.EVMChainID)))
	}

	queryClient := mocks.NewEVMQueryClient(t)
	backend.QueryClient.QueryClient = queryClient
	// BlockNumber resolves the latest height from the gRPC block height
	// header returned by any query, so the Params mock must set it.
	queryClient.On("Params", mock.Anything, mock.Anything, mock.Anything).Return(
		func(_ context.Context, _ *evmtypes.QueryParamsRequest, opts ...grpc.CallOption) (*evmtypes.QueryParamsResponse, error) {
			for _, opt := range opts {
				if h, ok := opt.(grpc.HeaderCallOption); ok {
					*h.HeaderAddr = metadata.Pairs(grpctypes.GRPCBlockHeightHeader, "1")
				}
			}
			return &evmtypes.QueryParamsResponse{Params: evmtypes.DefaultParams()}, nil
		},
		nil,
	).Maybe()
	queryClient.On("BaseFee", mock.Anything, mock.Anything).Return(&evmtypes.QueryBaseFeeResponse{}, nil).Maybe()
	queryClient.On("ValidatorAccount", mock.Anything, mock.Anything).Return((*evmtypes.QueryValidatorAccountResponse)(nil), errors.New("validator not found")).Maybe()

	return backend, queryClient
}

func toProtoAccessList(accessList ethtypes.AccessList) []evmtypes.AccessTuple {
	entries := make([]evmtypes.AccessTuple, 0, len(accessList))
	for _, entry := range accessList {
		storageKeys := make([]string, 0, len(entry.StorageKeys))
		for _, key := range entry.StorageKeys {
			storageKeys = append(storageKeys, key.Hex())
		}
		entries = append(entries, evmtypes.AccessTuple{
			Address:     entry.Address.Hex(),
			StorageKeys: storageKeys,
		})
	}
	return entries
}

func TestCreateAccessListIteratesUntilConvergence(t *testing.T) {
	backend, queryClient := newAccessListBackend(t)

	from := common.HexToAddress("0x1234567890abcdef1234567890abcdef12345678")
	to := common.HexToAddress("0xabcdefabcdefabcdefabcdefabcdefabcdefabcdef")
	touched := common.HexToAddress("0x1111111111111111111111111111111111111111")
	slot := common.HexToHash("0x01")
	gas := hexutil.Uint64(100_000)
	gasPrice := (*hexutil.Big)(big.NewInt(20_000_000_000))
	nonce := hexutil.Uint64(1)

	args := evmtypes.TransactionArgs{
		From:     &from,
		To:       &to,
		Gas:      &gas,
		GasPrice: gasPrice,
		Nonce:    &nonce,
	}

	firstList := ethtypes.AccessList{{Address: touched, StorageKeys: []common.Hash{}}}
	secondList := ethtypes.AccessList{{Address: touched, StorageKeys: []common.Hash{slot}}}

	queryClient.On("CreateAccessList", mock.Anything, mock.Anything, mock.Anything).Return(&evmtypes.CreateAccessListResponse{
		AccessList: toProtoAccessList(firstList),
		GasUsed:    21000,
	}, nil).Once()
	queryClient.On("CreateAccessList", mock.Anything, mock.Anything, mock.Anything).Return(&evmtypes.CreateAccessListResponse{
		AccessList: toProtoAccessList(secondList),
		GasUsed:    42000,
	}, nil).Once()
	queryClient.On("CreateAccessList", mock.Anything, mock.Anything, mock.Anything).Return(&evmtypes.CreateAccessListResponse{
		AccessList: toProtoAccessList(secondList),
		GasUsed:    43000,
	}, nil).Once()

	blockNum := rpctypes.BlockNumber(1)
	result, err := backend.CreateAccessList(context.Background(), args, rpctypes.BlockNumberOrHash{BlockNumber: &blockNum}, nil)
	require.NoError(t, err)
	require.NotNil(t, result)
	require.Equal(t, secondList, *result.AccessList)
	require.Equal(t, hexutil.Uint64(43000), *result.GasUsed)
	require.Empty(t, result.Error)

	var requests []*evmtypes.EthCallRequest
	for _, call := range queryClient.Calls {
		if call.Method == "CreateAccessList" {
			requests = append(requests, call.Arguments.Get(1).(*evmtypes.EthCallRequest))
		}
	}
	require.Len(t, requests, 3)
	// The first request uses the caller's (empty) access list.
	var firstArgs evmtypes.TransactionArgs
	require.NoError(t, json.Unmarshal(requests[0].Args, &firstArgs))
	require.Empty(t, firstArgs.AccessList)
	// The following requests carry the list returned by the previous iteration.
	var secondArgs evmtypes.TransactionArgs
	require.NoError(t, json.Unmarshal(requests[1].Args, &secondArgs))
	require.Equal(t, firstList, *secondArgs.AccessList)
	var thirdArgs evmtypes.TransactionArgs
	require.NoError(t, json.Unmarshal(requests[2].Args, &thirdArgs))
	require.Equal(t, secondList, *thirdArgs.AccessList)
}

func TestCreateAccessListConvergedWithInputList(t *testing.T) {
	backend, queryClient := newAccessListBackend(t)

	from := common.HexToAddress("0x1234567890abcdef1234567890abcdef12345678")
	to := common.HexToAddress("0xabcdefabcdefabcdefabcdefabcdefabcdefabcdef")
	key1 := common.HexToHash("0x01")
	key2 := common.HexToHash("0x02")
	gas := hexutil.Uint64(100_000)
	gasPrice := (*hexutil.Big)(big.NewInt(20_000_000_000))
	nonce := hexutil.Uint64(1)
	// The input list has the storage keys in reverse order.
	inputList := ethtypes.AccessList{{Address: to, StorageKeys: []common.Hash{key2, key1}}}
	// The tracer returns the canonical list with sorted storage keys.
	canonicalList := ethtypes.AccessList{{Address: to, StorageKeys: []common.Hash{key1, key2}}}

	args := evmtypes.TransactionArgs{
		From:       &from,
		To:         &to,
		Gas:        &gas,
		GasPrice:   gasPrice,
		Nonce:      &nonce,
		AccessList: &inputList,
	}

	queryClient.On("CreateAccessList", mock.Anything, mock.Anything, mock.Anything).Return(&evmtypes.CreateAccessListResponse{
		AccessList: toProtoAccessList(canonicalList),
		GasUsed:    21000,
		VmError:    "execution reverted",
	}, nil).Once()

	blockNum := rpctypes.BlockNumber(1)
	result, err := backend.CreateAccessList(context.Background(), args, rpctypes.BlockNumberOrHash{BlockNumber: &blockNum}, nil)
	require.NoError(t, err)
	require.Equal(t, canonicalList, *result.AccessList)
	require.Equal(t, hexutil.Uint64(21000), *result.GasUsed)
	require.Equal(t, "execution reverted", result.Error)
	queryClient.AssertNumberOfCalls(t, "CreateAccessList", 1)
}

func TestCreateAccessListQueryError(t *testing.T) {
	backend, queryClient := newAccessListBackend(t)

	from := common.HexToAddress("0x1234567890abcdef1234567890abcdef12345678")
	to := common.HexToAddress("0xabcdefabcdefabcdefabcdefabcdefabcdefabcdef")
	gas := hexutil.Uint64(100_000)
	gasPrice := (*hexutil.Big)(big.NewInt(20_000_000_000))
	nonce := hexutil.Uint64(1)
	args := evmtypes.TransactionArgs{
		From:     &from,
		To:       &to,
		Gas:      &gas,
		GasPrice: gasPrice,
		Nonce:    &nonce,
	}

	queryClient.On("CreateAccessList", mock.Anything, mock.Anything, mock.Anything).Return(nil, errors.New("query failed")).Once()

	blockNum := rpctypes.BlockNumber(1)
	_, err := backend.CreateAccessList(context.Background(), args, rpctypes.BlockNumberOrHash{BlockNumber: &blockNum}, nil)
	require.Error(t, err)
	require.Contains(t, err.Error(), "failed to apply transaction")
}

func TestAccessListEqual(t *testing.T) {
	addrA := common.HexToAddress("0x1111111111111111111111111111111111111111")
	addrB := common.HexToAddress("0x2222222222222222222222222222222222222222")
	slot := common.HexToHash("0x01")

	listA := ethtypes.AccessList{
		{Address: addrA, StorageKeys: []common.Hash{slot}},
		{Address: addrB, StorageKeys: nil},
	}
	listB := ethtypes.AccessList{
		{Address: addrB, StorageKeys: []common.Hash{}},
		{Address: addrA, StorageKeys: []common.Hash{slot}},
	}
	require.True(t, accessListEqual(listA, listB))
	require.True(t, accessListEqual(listB, listA))

	require.False(t, accessListEqual(listA, listA[:1]))
	require.False(t, accessListEqual(listA, ethtypes.AccessList{
		{Address: addrA, StorageKeys: []common.Hash{}},
		{Address: addrB, StorageKeys: nil},
	}))
	require.False(t, accessListEqual(listA, ethtypes.AccessList{
		{Address: addrA, StorageKeys: []common.Hash{slot}},
		{Address: common.HexToAddress("0x3333333333333333333333333333333333333333"), StorageKeys: nil},
	}))
	require.False(t, accessListEqual(
		ethtypes.AccessList{
			{Address: addrA, StorageKeys: []common.Hash{slot}},
			{Address: addrB, StorageKeys: nil},
		},
		ethtypes.AccessList{
			{Address: addrA, StorageKeys: []common.Hash{slot}},
			{Address: addrA, StorageKeys: []common.Hash{slot}},
		},
	))
	require.False(t, accessListEqual(
		ethtypes.AccessList{{Address: addrA, StorageKeys: []common.Hash{slot}}},
		ethtypes.AccessList{{Address: addrA, StorageKeys: []common.Hash{slot, slot}}},
	))
	slot2 := common.HexToHash("0x02")
	require.False(t, accessListEqual(
		ethtypes.AccessList{{Address: addrA, StorageKeys: []common.Hash{slot, slot2}}},
		ethtypes.AccessList{{Address: addrA, StorageKeys: []common.Hash{slot, slot}}},
	))
}

func TestReceiptsFromCometBlock(t *testing.T) {
	backend := setupMockBackend(t)
	height := int64(100)
	resBlock := &tmrpctypes.ResultBlock{
		Block: &tmtypes.Block{
			Header: tmtypes.Header{
				Height: height,
			},
		},
	}
	anyData := codectypes.UnsafePackAny(&evmtypes.MsgEthereumTxResponse{Hash: "hash"})
	txMsgData := &sdk.TxMsgData{MsgResponses: []*codectypes.Any{anyData}}
	encodingConfig := encoding.MakeConfig(constants.ExampleChainID.EVMChainID)
	encodedData, err := encodingConfig.Codec.Marshal(txMsgData)
	require.NoError(t, err)
	blockRes := &tmrpctypes.ResultBlockResults{
		Height:     height,
		TxsResults: []*abcitypes.ExecTxResult{{Code: 0, Data: encodedData}},
	}
	tcs := []struct {
		name            string
		ethTxIndex      int32
		expectedTxIndex uint
	}{
		{"tx_with_valid_index", 5, 5},
		{"tx_with_sentinel_index", -1, 0}, // -1 sentinel resolved to loop index
	}
	for _, tc := range tcs {
		t.Run(tc.name, func(t *testing.T) {
			msgs := []*evmtypes.MsgEthereumTx{
				buildMsgEthereumTx(t),
			}
			expectedTxResult := &servertypes.TxResult{
				Height:     height,
				TxIndex:    0,
				EthTxIndex: tc.ethTxIndex,
				MsgIndex:   0,
			}
			mockIndexer := &MockIndexer{
				txResults: map[common.Hash]*servertypes.TxResult{
					msgs[0].Hash(): expectedTxResult,
				},
			}
			backend.Indexer = mockIndexer
			mockEVMQueryClient := backend.QueryClient.QueryClient.(*mocks.EVMQueryClient)
			mockEVMQueryClient.On("BaseFee", mock.Anything, mock.Anything).Return(&evmtypes.QueryBaseFeeResponse{}, nil)
			receipts, err := backend.ReceiptsFromCometBlock(rpctypes.NewContextWithHeight(1), resBlock, blockRes, msgs)
			require.NoError(t, err)
			require.Len(t, receipts, 1)
			require.Equal(t, tc.expectedTxIndex, receipts[0].TransactionIndex)
			require.Equal(t, msgs[0].Hash(), receipts[0].TxHash)
			require.Equal(t, big.NewInt(height), receipts[0].BlockNumber)
			require.Equal(t, ethtypes.ReceiptStatusSuccessful, receipts[0].Status)
		})
	}
}

// TestReceiptsLogIndexBlockGlobal asserts that after PatchTxResponses runs
// on a block's ExecTxResults, ReceiptsFromCometBlock surfaces block-global
// log.Index and eth-only log.TxIndex per the Ethereum JSON-RPC spec.
func TestReceiptsLogIndexBlockGlobal(t *testing.T) {
	backend := setupMockBackend(t)
	height := int64(200)
	encodingConfig := encoding.MakeConfig(constants.ExampleChainID.EVMChainID)

	addr := common.HexToAddress("0x1234567890abcdef1234567890abcdef12345678")
	topic := common.HexToHash("0xddf252ad1be2c89b69c2b068fc378daa952ba7f163c4a11628f55a4df523b3ef")

	// Pre-patch logs: log.TxIndex == cosmos tx index, log.Index per-tx local.
	makeTxResponse := func(hash string, cosmosTxIndex uint64) *evmtypes.MsgEthereumTxResponse {
		return &evmtypes.MsgEthereumTxResponse{
			Hash: hash,
			Logs: []*evmtypes.Log{
				{Address: addr.String(), Topics: []string{topic.String()}, TxIndex: cosmosTxIndex, Index: 0},
				{Address: addr.String(), Topics: []string{topic.String()}, TxIndex: cosmosTxIndex, Index: 1},
			},
		}
	}

	// Distinct nonces so the eth tx hashes differ.
	msg0 := buildMsgEthereumTxWithNonce(t, 0)
	msg1 := buildMsgEthereumTxWithNonce(t, 1)

	encodeTxResult := func(resp *evmtypes.MsgEthereumTxResponse) []byte {
		anyData := codectypes.UnsafePackAny(resp)
		txMsgData := &sdk.TxMsgData{MsgResponses: []*codectypes.Any{anyData}}
		data, err := encodingConfig.Codec.Marshal(txMsgData)
		require.NoError(t, err)
		return data
	}

	tx0Data := encodeTxResult(makeTxResponse(msg0.Hash().Hex(), 0))
	tx1Data := encodeTxResult(makeTxResponse(msg1.Hash().Hex(), 1))

	resBlock := &tmrpctypes.ResultBlock{
		Block: &tmtypes.Block{Header: tmtypes.Header{Height: height}},
	}
	blockRes := &tmrpctypes.ResultBlockResults{
		Height: height,
		TxsResults: []*abcitypes.ExecTxResult{
			{Code: 0, Data: tx0Data},
			{Code: 0, Data: tx1Data},
		},
	}

	patched, err := evmtypes.PatchTxResponses(blockRes.TxsResults)
	require.NoError(t, err)
	blockRes.TxsResults = patched

	mockIndexer := &MockIndexer{
		txResults: map[common.Hash]*servertypes.TxResult{
			msg0.Hash(): {Height: height, TxIndex: 0, EthTxIndex: 0, MsgIndex: 0},
			msg1.Hash(): {Height: height, TxIndex: 1, EthTxIndex: 1, MsgIndex: 0},
		},
	}
	backend.Indexer = mockIndexer

	mockEVMQueryClient := backend.QueryClient.QueryClient.(*mocks.EVMQueryClient)
	mockEVMQueryClient.On("BaseFee", mock.Anything, mock.Anything).Return(&evmtypes.QueryBaseFeeResponse{}, nil)

	msgs := []*evmtypes.MsgEthereumTx{msg0, msg1}
	receipts, err := backend.ReceiptsFromCometBlock(rpctypes.NewContextWithHeight(1), resBlock, blockRes, msgs)
	require.NoError(t, err)
	require.Len(t, receipts, 2)

	require.Len(t, receipts[0].Logs, 2)
	require.Equal(t, uint(0), receipts[0].Logs[0].Index)
	require.Equal(t, uint(1), receipts[0].Logs[1].Index)
	require.Equal(t, uint(0), receipts[0].Logs[0].TxIndex)
	require.Equal(t, uint(0), receipts[0].Logs[1].TxIndex)

	require.Len(t, receipts[1].Logs, 2)
	require.Equal(t, uint(2), receipts[1].Logs[0].Index)
	require.Equal(t, uint(3), receipts[1].Logs[1].Index)
	require.Equal(t, uint(1), receipts[1].Logs[0].TxIndex)
	require.Equal(t, uint(1), receipts[1].Logs[1].TxIndex)
}

func TestEthMsgsFromCometBlockSkipStateDBCommitFailure(t *testing.T) {
	backend := setupMockBackend(t)
	successMsg := buildMsgEthereumTx(t)
	decodeCalls := 0

	backend.ClientCtx = backend.ClientCtx.WithTxConfig(txConfigWithDecoder{
		TxConfig: backend.ClientCtx.TxConfig,
		decoder: func(_ []byte) (sdk.Tx, error) {
			decodeCalls++
			return mockDecodedTx{msgs: []sdk.Msg{successMsg}}, nil
		},
	})

	resBlock := &tmrpctypes.ResultBlock{
		Block: &tmtypes.Block{
			Header: tmtypes.Header{Height: 100},
			Data:   tmtypes.Data{Txs: []tmtypes.Tx{{0x01}, {0x02}}},
		},
	}

	blockRes := &tmrpctypes.ResultBlockResults{
		Height: 100,
		TxsResults: []*abcitypes.ExecTxResult{
			{Code: 4, Log: "failed to commit stateDB"},
			{Code: 0},
		},
	}

	msgs := backend.EthMsgsFromCometBlock(rpctypes.NewContextWithHeight(100), resBlock, blockRes)
	require.Equal(t, 1, decodeCalls)
	require.Len(t, msgs, 1)
	require.Same(t, successMsg, msgs[0])
}

// an unmined tx has no receipt: null right away, with or without an EVM mempool
func TestGetTransactionReceiptUnknownTx(t *testing.T) {
	backend := setupMockBackend(t)
	require.Nil(t, backend.Mempool)

	start := time.Now()
	receipt, err := backend.GetTransactionReceipt(context.Background(), common.HexToHash("0xdeadbeef"))
	require.NoError(t, err)
	require.Nil(t, receipt)
	require.Less(t, time.Since(start), time.Second)
}
