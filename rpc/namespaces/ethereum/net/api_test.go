package net

import (
	"encoding/json"
	"net/http/httptest"
	"testing"

	"github.com/ethereum/go-ethereum/rpc"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"

	tmrpctypes "github.com/cometbft/cometbft/rpc/core/types"

	"github.com/cosmos/evm/rpc/backend/mocks"
)

func newHTTPRPCClientForNetAPI(t *testing.T, api *PublicAPI) *rpc.Client {
	t.Helper()

	rpcSrv := rpc.NewServer()
	err := rpcSrv.RegisterName("net", api)
	require.NoError(t, err)
	t.Cleanup(rpcSrv.Stop)

	ts := httptest.NewServer(rpcSrv)
	t.Cleanup(ts.Close)

	rpcClient, err := rpc.Dial(ts.URL)
	require.NoError(t, err)
	t.Cleanup(rpcClient.Close)

	return rpcClient
}

func TestPeerCountEncodesQuantity(t *testing.T) {
	testCases := []struct {
		name  string
		peers int
		want  string
	}{
		{
			name:  "no peers",
			peers: 0,
			want:  `"0x0"`,
		},
		{
			name:  "three peers",
			peers: 3,
			want:  `"0x3"`,
		},
		{
			name:  "shortest hex representation, no leading zeroes",
			peers: 16,
			want:  `"0x10"`,
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			mockClient := mocks.NewClient(t)
			mockClient.On("NetInfo", mock.Anything).
				Return(&tmrpctypes.ResultNetInfo{Peers: make([]tmrpctypes.Peer, tc.peers)}, nil)

			rpcClient := newHTTPRPCClientForNetAPI(t, &PublicAPI{tmClient: mockClient})

			var result json.RawMessage
			require.NoError(t, rpcClient.Call(&result, "net_peerCount"))
			require.JSONEq(t, tc.want, string(result))
		})
	}
}
