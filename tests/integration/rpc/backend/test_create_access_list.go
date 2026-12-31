package backend

import (
	"context"
	"encoding/json"
	"errors"
	"math/big"

	"github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/common/hexutil"
	"github.com/ethereum/go-ethereum/core/types"
	"github.com/ethereum/go-ethereum/crypto"
	"github.com/stretchr/testify/mock"
	"google.golang.org/grpc"
	"google.golang.org/grpc/metadata"

	cmtrpctypes "github.com/cometbft/cometbft/rpc/core/types"
	tmtypes "github.com/cometbft/cometbft/types"

	"github.com/cosmos/evm/rpc/backend/mocks"
	rpctypes "github.com/cosmos/evm/rpc/types"
	evmtypes "github.com/cosmos/evm/x/vm/types"

	grpctypes "github.com/cosmos/cosmos-sdk/types/grpc"
)

// accessListQueryClient sets the block height gRPC header on Params queries,
// which the backend uses to resolve the latest block number.
type accessListQueryClient struct {
	evmtypes.QueryClient
}

func (c accessListQueryClient) Params(ctx context.Context, in *evmtypes.QueryParamsRequest, opts ...grpc.CallOption) (*evmtypes.QueryParamsResponse, error) {
	for _, opt := range opts {
		if h, ok := opt.(grpc.HeaderCallOption); ok {
			*h.HeaderAddr = metadata.Pairs(grpctypes.GRPCBlockHeightHeader, "1")
		}
	}
	return c.QueryClient.Params(ctx, in, opts...)
}

// TestCreateAccessList exercises eth_createAccessList end to end: backend,
// real gRPC query client and EVM keeper. It reproduces the scenario from issue
// #1282 where a BALANCE opcode must add the touched address to the list.
func (s *TestSuite) TestCreateAccessList() {
	queryClient := accessListQueryClient{QueryClient: s.network.GetEvmClient()}
	s.backend.QueryClient.QueryClient = queryClient
	s.backend.QueryClient.FeeMarket = s.network.GetFeeMarketClient()

	client := s.backend.ClientCtx.Client.(*mocks.Client)
	mockHeader := &tmtypes.Header{
		Height:  1,
		Time:    s.network.GetContext().BlockTime(),
		ChainID: ChainID.ChainID,
	}
	client.On("Header", mock.Anything, mock.Anything).Return(&cmtrpctypes.ResultHeader{
		Header: mockHeader,
	}, nil)
	client.On("Block", mock.Anything, mock.Anything).Return(&cmtrpctypes.ResultBlock{
		Block: &tmtypes.Block{Header: *mockHeader},
	}, nil)
	client.On("BlockResults", mock.Anything, mock.Anything).Return(&cmtrpctypes.ResultBlockResults{
		Height: 1,
	}, nil)
	client.On("ConsensusParams", mock.Anything, mock.Anything).Return((*cmtrpctypes.ResultConsensusParams)(nil), errors.New("consensus params not found")).Maybe()

	from := s.from
	to := common.HexToAddress("0x000000000000000000000000000000000000c0de")
	touched := common.HexToAddress("0x1111111111111111111111111111111111111111")
	gas := hexutil.Uint64(100_000)
	maxFeePerGas := (*hexutil.Big)(big.NewInt(20_000_000_000))
	maxPriorityFeePerGas := (*hexutil.Big)(big.NewInt(1_000_000_000))
	nonce := hexutil.Uint64(0)

	// PUSH20 touched; BALANCE; STOP
	code := "0x73" + common.Bytes2Hex(touched.Bytes()) + "3100"
	overrides, err := json.Marshal(map[string]map[string]string{
		to.Hex(): {"code": code},
	})
	s.Require().NoError(err)

	args := evmtypes.TransactionArgs{
		From:                 &from,
		To:                   &to,
		Gas:                  &gas,
		MaxFeePerGas:         maxFeePerGas,
		MaxPriorityFeePerGas: maxPriorityFeePerGas,
		Nonce:                &nonce,
	}

	blockNum := rpctypes.BlockNumber(1)
	result, err := s.backend.CreateAccessList(s.Ctx(), args, rpctypes.BlockNumberOrHash{BlockNumber: &blockNum}, (*json.RawMessage)(&overrides))
	s.Require().NoError(err)
	s.Require().NotNil(result)
	s.Require().NotNil(result.AccessList)
	s.Require().Equal(types.AccessList{{Address: touched, StorageKeys: []common.Hash{}}}, *result.AccessList)
	s.Require().NotNil(result.GasUsed)
	s.Require().Greater(uint64(*result.GasUsed), uint64(0))
	s.Require().Empty(result.Error)

	// Contract creation with a nonce from state overrides: the created address
	// must be excluded even though SetTxDefaults would fill the pending nonce.
	created := crypto.CreateAddress(from, 7)
	createdCode := "0x73" + common.Bytes2Hex(created.Bytes()) + "3100"
	data := hexutil.Bytes(common.FromHex(createdCode))
	createOverrides, err := json.Marshal(map[string]map[string]string{
		from.Hex(): {"nonce": "0x7"},
	})
	s.Require().NoError(err)

	createResult, err := s.backend.CreateAccessList(s.Ctx(), evmtypes.TransactionArgs{
		From:                 &from,
		Data:                 &data,
		Gas:                  &gas,
		MaxFeePerGas:         maxFeePerGas,
		MaxPriorityFeePerGas: maxPriorityFeePerGas,
	}, rpctypes.BlockNumberOrHash{BlockNumber: &blockNum}, (*json.RawMessage)(&createOverrides))
	s.Require().NoError(err)
	s.Require().NotNil(createResult)
	s.Require().NotNil(createResult.AccessList)
	s.Require().Empty(*createResult.AccessList)
	s.Require().Empty(createResult.Error)
}
