package backend

import (
	"context"
	"fmt"
	"math/big"

	"github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/common/hexutil"
	"github.com/stretchr/testify/mock"
	"google.golang.org/grpc/metadata"

	abci "github.com/cometbft/cometbft/abci/types"
	"github.com/cometbft/cometbft/libs/bytes"
	cmtrpcclient "github.com/cometbft/cometbft/rpc/client"
	cmtrpctypes "github.com/cometbft/cometbft/rpc/core/types"
	cmttypes "github.com/cometbft/cometbft/types"

	"github.com/cosmos/evm/rpc/backend/mocks"
	ethns "github.com/cosmos/evm/rpc/namespaces/ethereum/eth"
	rpctypes "github.com/cosmos/evm/rpc/types"
	utiltx "github.com/cosmos/evm/testutil/tx"
	evmtypes "github.com/cosmos/evm/x/vm/types"

	"cosmossdk.io/log/v2"

	authtypes "github.com/cosmos/cosmos-sdk/x/auth/types"
)

func (s *TestSuite) TestGetCode() {
	blockNr := rpctypes.NewBlockNumber(big.NewInt(1))
	contractCode := []byte("0xef616c92f3cfc9e92dc270d6acff9cea213cecc7020a76ee4395af09bdceb4837a1ebdb5735e11e7d3adb6104e0c3ac55180b4ddf5e54d022cc5e8837f6a4f971b")

	testCases := []struct {
		name          string
		addr          common.Address
		blockNrOrHash rpctypes.BlockNumberOrHash
		registerMock  func(common.Address)
		expPass       bool
		expCode       hexutil.Bytes
	}{
		{
			"fail - BlockHash and BlockNumber are both nil ",
			utiltx.GenerateAddress(),
			rpctypes.BlockNumberOrHash{},
			func(_ common.Address) {},
			false,
			nil,
		},
		{
			"fail - query client errors on getting Code",
			utiltx.GenerateAddress(),
			rpctypes.BlockNumberOrHash{BlockNumber: &blockNr},
			func(addr common.Address) {
				QueryClient := s.backend.QueryClient.QueryClient.(*mocks.EVMQueryClient)
				RegisterCodeError(QueryClient, addr)
			},
			false,
			nil,
		},
		{
			"pass",
			utiltx.GenerateAddress(),
			rpctypes.BlockNumberOrHash{BlockNumber: &blockNr},
			func(addr common.Address) {
				QueryClient := s.backend.QueryClient.QueryClient.(*mocks.EVMQueryClient)
				RegisterCode(QueryClient, addr, contractCode)
			},
			true,
			contractCode,
		},
	}
	for _, tc := range testCases {
		s.Run(fmt.Sprintf("Case %s", tc.name), func() {
			s.SetupTest() // reset
			tc.registerMock(tc.addr)

			code, err := s.backend.GetCode(s.Ctx(), tc.addr, tc.blockNrOrHash)
			if tc.expPass {
				s.Require().NoError(err)
				s.Require().Equal(tc.expCode, code)
			} else {
				s.Require().Error(err)
			}
		})
	}
}

func (s *TestSuite) TestGetProof() {
	blockNrInvalid := rpctypes.NewBlockNumber(big.NewInt(1))
	blockNr := rpctypes.NewBlockNumber(big.NewInt(4))
	blockNrZero := rpctypes.NewBlockNumber(big.NewInt(0))
	blockNrLatest := rpctypes.EthLatestBlockNumber
	blockNrPending := rpctypes.EthPendingBlockNumber
	blockNrEarliest := rpctypes.EthEarliestBlockNumber
	address1 := utiltx.GenerateAddress()

	// registerProofQueries registers the ABCI proof queries GetProof makes for
	// the given address and storage key 0x0 at the resolved height.
	registerProofQueries := func(client *mocks.Client, addr common.Address, height int64) {
		RegisterABCIQueryWithOptions(
			client,
			height,
			"store/evm/key",
			evmtypes.StateKey(addr, common.HexToHash("0x0").Bytes()),
			cmtrpcclient.ABCIQueryOptions{Height: height, Prove: true},
		)
		RegisterABCIQueryWithOptions(
			client,
			height,
			"store/acc/key",
			bytes.HexBytes(append(authtypes.AddressStoreKeyPrefix, addr.Bytes()...)),
			cmtrpcclient.ABCIQueryOptions{Height: height, Prove: true},
		)
	}
	expProofRes := func(addr common.Address) *rpctypes.AccountResult {
		return &rpctypes.AccountResult{
			Address:      addr,
			AccountProof: []string{""},
			Balance:      (*hexutil.Big)(big.NewInt(0)),
			CodeHash:     common.HexToHash(""),
			Nonce:        0x0,
			StorageHash:  common.Hash{},
			StorageProof: []rpctypes.StorageResult{
				{
					Key:   "0x0",
					Value: (*hexutil.Big)(big.NewInt(2)),
					Proof: []string{""},
				},
			},
		}
	}

	testCases := []struct {
		name          string
		addr          common.Address
		storageKeys   []string
		blockNrOrHash rpctypes.BlockNumberOrHash
		registerMock  func(rpctypes.BlockNumber, common.Address)
		expPass       bool
		expAccRes     *rpctypes.AccountResult
	}{
		{
			"fail - BlockNumeber = 1 (invalidBlockNumber)",
			address1,
			[]string{},
			rpctypes.BlockNumberOrHash{BlockNumber: &blockNrInvalid},
			func(bn rpctypes.BlockNumber, addr common.Address) {
				client := s.backend.ClientCtx.Client.(*mocks.Client)
				height := bn.Int64()
				RegisterHeader(client, &height, nil)
				QueryClient := s.backend.QueryClient.QueryClient.(*mocks.EVMQueryClient)
				RegisterAccount(QueryClient, addr, blockNrInvalid.Int64())
			},
			false,
			&rpctypes.AccountResult{},
		},
		{
			"fail - Block doesn't exist",
			address1,
			[]string{},
			rpctypes.BlockNumberOrHash{BlockNumber: &blockNrInvalid},
			func(bn rpctypes.BlockNumber, _ common.Address) {
				client := s.backend.ClientCtx.Client.(*mocks.Client)
				height := bn.Int64()
				RegisterHeaderError(client, &height)
			},
			false,
			&rpctypes.AccountResult{},
		},
		{
			"pass",
			address1,
			[]string{"0x0"},
			rpctypes.BlockNumberOrHash{BlockNumber: &blockNr},
			func(bn rpctypes.BlockNumber, addr common.Address) {
				height := bn.Int64()
				// Context is now passed to methods directly, not stored in backend
				client := s.backend.ClientCtx.Client.(*mocks.Client)
				RegisterHeader(client, &height, nil)
				QueryClient := s.backend.QueryClient.QueryClient.(*mocks.EVMQueryClient)
				RegisterAccount(QueryClient, addr, height)

				// Use the IAVL height if a valid CometBFT height is passed in.
				iavlHeight := bn.Int64()
				RegisterABCIQueryWithOptions(
					client,
					bn.Int64(),
					"store/evm/key",
					evmtypes.StateKey(address1, common.HexToHash("0x0").Bytes()),
					cmtrpcclient.ABCIQueryOptions{Height: iavlHeight, Prove: true},
				)
				RegisterABCIQueryWithOptions(
					client,
					bn.Int64(),
					"store/acc/key",
					bytes.HexBytes(append(authtypes.AddressStoreKeyPrefix, address1.Bytes()...)),
					cmtrpcclient.ABCIQueryOptions{Height: iavlHeight, Prove: true},
				)
			},
			true,
			&rpctypes.AccountResult{
				Address:      address1,
				AccountProof: []string{""},
				Balance:      (*hexutil.Big)(big.NewInt(0)),
				CodeHash:     common.HexToHash(""),
				Nonce:        0x0,
				StorageHash:  common.Hash{},
				StorageProof: []rpctypes.StorageResult{
					{
						Key:   "0x0",
						Value: (*hexutil.Big)(big.NewInt(2)),
						Proof: []string{""},
					},
				},
			},
		},
		{
			"pass, latest tag resolves to the head height",
			address1,
			[]string{"0x0"},
			rpctypes.BlockNumberOrHash{BlockNumber: &blockNrLatest},
			func(_ rpctypes.BlockNumber, addr common.Address) {
				height := int64(4)
				client := s.backend.ClientCtx.Client.(*mocks.Client)
				queryClient := s.backend.QueryClient.QueryClient.(*mocks.EVMQueryClient)
				var header metadata.MD
				RegisterParams(queryClient, &header, height)
				RegisterHeader(client, &height, nil)
				RegisterAccount(queryClient, addr, height)
				registerProofQueries(client, addr, height)
			},
			true,
			expProofRes(address1),
		},
		{
			"pass, pending tag resolves to the head height",
			address1,
			[]string{"0x0"},
			rpctypes.BlockNumberOrHash{BlockNumber: &blockNrPending},
			func(_ rpctypes.BlockNumber, addr common.Address) {
				height := int64(4)
				client := s.backend.ClientCtx.Client.(*mocks.Client)
				queryClient := s.backend.QueryClient.QueryClient.(*mocks.EVMQueryClient)
				var header metadata.MD
				RegisterParams(queryClient, &header, height)
				RegisterHeader(client, &height, nil)
				RegisterAccount(queryClient, addr, height)
				registerProofQueries(client, addr, height)
			},
			true,
			expProofRes(address1),
		},
		{
			"pass, earliest tag resolves to the earliest available height",
			address1,
			[]string{"0x0"},
			rpctypes.BlockNumberOrHash{BlockNumber: &blockNrEarliest},
			func(_ rpctypes.BlockNumber, addr common.Address) {
				height := int64(4)
				client := s.backend.ClientCtx.Client.(*mocks.Client)
				queryClient := s.backend.QueryClient.QueryClient.(*mocks.EVMQueryClient)
				client.EXPECT().Status(mock.Anything).
					Return(&cmtrpctypes.ResultStatus{SyncInfo: cmtrpctypes.SyncInfo{EarliestBlockHeight: height}}, nil)
				RegisterHeader(client, &height, nil)
				RegisterAccount(queryClient, addr, height)
				registerProofQueries(client, addr, height)
			},
			true,
			expProofRes(address1),
		},
		{
			"pass, 0 height",
			address1,
			[]string{"0x0"},
			rpctypes.BlockNumberOrHash{BlockNumber: &blockNrZero},
			func(bn rpctypes.BlockNumber, addr common.Address) {
				height := int64(4)
				// Context is now passed to methods directly, not stored in backend
				client := s.backend.ClientCtx.Client.(*mocks.Client)
				queryClient := s.backend.QueryClient.QueryClient.(*mocks.EVMQueryClient)
				var header metadata.MD
				RegisterParams(queryClient, &header, height)
				// Block 0 is resolved to the latest height; only that header is available.
				block := cmttypes.MakeBlock(height, []cmttypes.Tx{nil}, nil, nil)
				client.EXPECT().Header(mock.Anything, mock.MatchedBy(func(h *int64) bool {
					return h != nil && *h == height
				})).Return(&cmtrpctypes.ResultHeader{Header: &block.Header}, nil)
				RegisterAccount(queryClient, addr, height)

				// Use the IAVL height if a valid CometBFT height is passed in.
				iavlHeight := height
				RegisterABCIQueryWithOptions(
					client,
					iavlHeight,
					"store/evm/key",
					evmtypes.StateKey(address1, common.HexToHash("0x0").Bytes()),
					cmtrpcclient.ABCIQueryOptions{Height: iavlHeight, Prove: true},
				)
				RegisterABCIQueryWithOptions(
					client,
					iavlHeight,
					"store/acc/key",
					bytes.HexBytes(append(authtypes.AddressStoreKeyPrefix, address1.Bytes()...)),
					cmtrpcclient.ABCIQueryOptions{Height: iavlHeight, Prove: true},
				)
			},
			true,
			&rpctypes.AccountResult{
				Address:      address1,
				AccountProof: []string{""},
				Balance:      (*hexutil.Big)(big.NewInt(0)),
				CodeHash:     common.HexToHash(""),
				Nonce:        0x0,
				StorageHash:  common.Hash{},
				StorageProof: []rpctypes.StorageResult{
					{
						Key:   "0x0",
						Value: (*hexutil.Big)(big.NewInt(2)),
						Proof: []string{""},
					},
				},
			},
		},
	}
	for _, tc := range testCases {
		s.Run(fmt.Sprintf("Case %s", tc.name), func() {
			s.SetupTest()
			tc.registerMock(*tc.blockNrOrHash.BlockNumber, tc.addr)

			accRes, err := s.backend.GetProof(s.Ctx(), tc.addr, tc.storageKeys, tc.blockNrOrHash)

			if tc.expPass {
				s.Require().NoError(err)
				s.Require().Equal(tc.expAccRes, accRes)
			} else {
				s.Require().Error(err)
			}
		})
	}
}

// TestGetProofCancellation verifies that cancelling an eth_getProof request
// after its first storage proof prevents any further storage-proof queries.
func (s *TestSuite) TestGetProofCancellation() {
	blockNr := rpctypes.NewBlockNumber(big.NewInt(4))
	height := blockNr.Int64()
	address1 := utiltx.GenerateAddress()

	client := s.backend.ClientCtx.Client.(*mocks.Client)
	RegisterHeader(client, &height, nil)

	ctx, cancel := context.WithCancel(s.Ctx())
	defer cancel()

	// Only the first storage key is expected to be queried; the request is
	// cancelled while it is being served. Any further ABCI query fails the mock.
	client.EXPECT().ABCIQueryWithOptions(
		mock.Anything,
		"store/evm/key",
		bytes.HexBytes(evmtypes.StateKey(address1, common.HexToHash("0x0").Bytes())),
		cmtrpcclient.ABCIQueryOptions{Height: height, Prove: true},
	).RunAndReturn(func(context.Context, string, bytes.HexBytes, cmtrpcclient.ABCIQueryOptions) (*cmtrpctypes.ResultABCIQuery, error) {
		cancel()
		return &cmtrpctypes.ResultABCIQuery{Response: abci.ResponseQuery{Value: []byte{2}, Height: height}}, nil
	}).Once()

	api := ethns.NewPublicAPI(log.NewNopLogger(), s.backend)
	_, err := api.GetProof(ctx, address1, []string{"0x0", "0x1"}, rpctypes.BlockNumberOrHash{BlockNumber: &blockNr})
	s.Require().ErrorIs(err, context.Canceled)
	client.AssertNumberOfCalls(s.T(), "ABCIQueryWithOptions", 1)
}

func (s *TestSuite) TestGetStorageAt() {
	blockNr := rpctypes.NewBlockNumber(big.NewInt(1))

	testCases := []struct {
		name          string
		addr          common.Address
		key           string
		blockNrOrHash rpctypes.BlockNumberOrHash
		registerMock  func(common.Address, string, string)
		expPass       bool
		expStorage    hexutil.Bytes
	}{
		{
			"fail - BlockHash and BlockNumber are both nil",
			utiltx.GenerateAddress(),
			"0x0",
			rpctypes.BlockNumberOrHash{},
			func(common.Address, string, string) {},
			false,
			nil,
		},
		{
			"fail - query client errors on getting Storage",
			utiltx.GenerateAddress(),
			"0x0",
			rpctypes.BlockNumberOrHash{BlockNumber: &blockNr},
			func(addr common.Address, key string, _ string) {
				QueryClient := s.backend.QueryClient.QueryClient.(*mocks.EVMQueryClient)
				RegisterStorageAtError(QueryClient, addr, key)
			},
			false,
			nil,
		},
		{
			"pass",
			utiltx.GenerateAddress(),
			"0x0",
			rpctypes.BlockNumberOrHash{BlockNumber: &blockNr},
			func(addr common.Address, key string, storage string) {
				QueryClient := s.backend.QueryClient.QueryClient.(*mocks.EVMQueryClient)
				RegisterStorageAt(QueryClient, addr, key, storage)
			},
			true,
			hexutil.Bytes{0x0, 0x0, 0x0, 0x0, 0x0, 0x0, 0x0, 0x0, 0x0, 0x0, 0x0, 0x0, 0x0, 0x0, 0x0, 0x0, 0x0, 0x0, 0x0, 0x0, 0x0, 0x0, 0x0, 0x0, 0x0, 0x0, 0x0, 0x0, 0x0, 0x0, 0x0, 0x0},
		},
	}
	for _, tc := range testCases {
		s.Run(fmt.Sprintf("Case %s", tc.name), func() {
			s.SetupTest()
			tc.registerMock(tc.addr, tc.key, tc.expStorage.String())

			storage, err := s.backend.GetStorageAt(s.Ctx(), tc.addr, tc.key, tc.blockNrOrHash)
			if tc.expPass {
				s.Require().NoError(err)
				s.Require().Equal(tc.expStorage, storage)
			} else {
				s.Require().Error(err)
			}
		})
	}
}

func (s *TestSuite) TestGetBalance() {
	blockNr := rpctypes.NewBlockNumber(big.NewInt(1))

	testCases := []struct {
		name          string
		addr          common.Address
		blockNrOrHash rpctypes.BlockNumberOrHash
		registerMock  func(rpctypes.BlockNumber, common.Address)
		expPass       bool
		expBalance    *hexutil.Big
	}{
		{
			"fail - BlockHash and BlockNumber are both nil",
			utiltx.GenerateAddress(),
			rpctypes.BlockNumberOrHash{},
			func(rpctypes.BlockNumber, common.Address) {
			},
			false,
			nil,
		},
		{
			"fail - CometBFT client failed to get block",
			utiltx.GenerateAddress(),
			rpctypes.BlockNumberOrHash{BlockNumber: &blockNr},
			func(bn rpctypes.BlockNumber, _ common.Address) {
				client := s.backend.ClientCtx.Client.(*mocks.Client)
				height := bn.Int64()
				RegisterHeaderError(client, &height)
			},
			false,
			nil,
		},
		{
			"fail - query client failed to get balance",
			utiltx.GenerateAddress(),
			rpctypes.BlockNumberOrHash{BlockNumber: &blockNr},
			func(bn rpctypes.BlockNumber, addr common.Address) {
				client := s.backend.ClientCtx.Client.(*mocks.Client)
				height := bn.Int64()
				RegisterHeader(client, &height, nil)
				QueryClient := s.backend.QueryClient.QueryClient.(*mocks.EVMQueryClient)
				RegisterBalanceError(QueryClient, addr, height)
			},
			false,
			nil,
		},
		{
			"fail - invalid balance",
			utiltx.GenerateAddress(),
			rpctypes.BlockNumberOrHash{BlockNumber: &blockNr},
			func(bn rpctypes.BlockNumber, addr common.Address) {
				client := s.backend.ClientCtx.Client.(*mocks.Client)
				height := bn.Int64()
				RegisterHeader(client, &height, nil)
				QueryClient := s.backend.QueryClient.QueryClient.(*mocks.EVMQueryClient)
				RegisterBalanceInvalid(QueryClient, addr, height)
			},
			false,
			nil,
		},
		{
			"fail - pruned node state",
			utiltx.GenerateAddress(),
			rpctypes.BlockNumberOrHash{BlockNumber: &blockNr},
			func(bn rpctypes.BlockNumber, addr common.Address) {
				client := s.backend.ClientCtx.Client.(*mocks.Client)
				height := bn.Int64()
				RegisterHeader(client, &height, nil)
				QueryClient := s.backend.QueryClient.QueryClient.(*mocks.EVMQueryClient)
				RegisterBalanceNegative(QueryClient, addr, height)
			},
			false,
			nil,
		},
		{
			"pass",
			utiltx.GenerateAddress(),
			rpctypes.BlockNumberOrHash{BlockNumber: &blockNr},
			func(bn rpctypes.BlockNumber, addr common.Address) {
				client := s.backend.ClientCtx.Client.(*mocks.Client)
				height := bn.Int64()
				RegisterHeader(client, &height, nil)
				QueryClient := s.backend.QueryClient.QueryClient.(*mocks.EVMQueryClient)
				RegisterBalance(QueryClient, addr, height)
			},
			true,
			(*hexutil.Big)(big.NewInt(1)),
		},
	}
	for _, tc := range testCases {
		s.Run(fmt.Sprintf("Case %s", tc.name), func() {
			s.SetupTest()

			// avoid nil pointer reference
			if tc.blockNrOrHash.BlockNumber != nil {
				tc.registerMock(*tc.blockNrOrHash.BlockNumber, tc.addr)
			}

			balance, err := s.backend.GetBalance(s.Ctx(), tc.addr, tc.blockNrOrHash)
			if tc.expPass {
				s.Require().NoError(err)
				s.Require().Equal(tc.expBalance, balance)
			} else {
				s.Require().Error(err)
			}
		})
	}
}

func (s *TestSuite) TestGetTransactionCount() {
	testCases := []struct {
		name         string
		accExists    bool
		blockNum     rpctypes.BlockNumber
		registerMock func(common.Address, rpctypes.BlockNumber)
		expPass      bool
		expTxCount   hexutil.Uint64
	}{
		{
			"pass - account doesn't exist",
			false,
			rpctypes.NewBlockNumber(big.NewInt(1)),
			func(common.Address, rpctypes.BlockNumber) {
				var header metadata.MD
				QueryClient := s.backend.QueryClient.QueryClient.(*mocks.EVMQueryClient)
				RegisterParams(QueryClient, &header, 1)
			},
			true,
			hexutil.Uint64(0),
		},
		{
			"fail - block height is in the future",
			false,
			rpctypes.NewBlockNumber(big.NewInt(10000)),
			func(common.Address, rpctypes.BlockNumber) {
				var header metadata.MD
				QueryClient := s.backend.QueryClient.QueryClient.(*mocks.EVMQueryClient)
				RegisterParams(QueryClient, &header, 1)
			},
			false,
			hexutil.Uint64(0),
		},
		// TODO: Error mocking the GetAccount call - problem with Any type
		// {
		//	"pass - returns the number of transactions at the given address up to the given block number",
		//	true,
		//	rpctypes.NewBlockNumber(big.NewInt(1)),
		//	func(addr common.Address, bn rpctypes.BlockNumber) {
		//		client := s.backend.ClientCtx.Client.(*mocks.Client)
		//		account, err := s.backend.ClientCtx.AccountRetriever.GetAccount(s.backend.ClientCtx, s.acc)
		//		s.Require().NoError(err)
		//		request := &authtypes.QueryAccountRequest{Address: sdk.AccAddress(s.acc.Bytes()).String()}
		//		requestMarshal, _ := request.Marshal()
		//		RegisterABCIQueryAccount(
		//			client,
		//			requestMarshal,
		//			cmtrpcclient.ABCIQueryOptions{Height: int64(1), Prove: false},
		//			account,
		//		)
		//	},
		//	true,
		//	hexutil.Uint64(0),
		// },
	}
	for _, tc := range testCases {
		s.Run(fmt.Sprintf("Case %s", tc.name), func() {
			s.SetupTest()

			addr := utiltx.GenerateAddress()
			if tc.accExists {
				addr = common.BytesToAddress(s.acc.Bytes())
			}

			tc.registerMock(addr, tc.blockNum)

			txCount, err := s.backend.GetTransactionCount(s.Ctx(), addr, tc.blockNum)
			if tc.expPass {
				s.Require().NoError(err)
				s.Require().Equal(tc.expTxCount, *txCount)
			} else {
				s.Require().Error(err)
			}
		})
	}
}
