package web3

import (
	"testing"

	"github.com/ethereum/go-ethereum/common/hexutil"
	"github.com/ethereum/go-ethereum/crypto"
	"github.com/ethereum/go-ethereum/rpc"
	"github.com/stretchr/testify/require"
)

// TestSha3 sends the JSON-RPC string "0x1234" through the server argument
// decoder, the same path a web3_sha3 request takes, and expects the Keccak-256
// of the two decoded bytes.
func TestSha3(t *testing.T) {
	srv := rpc.NewServer()
	t.Cleanup(srv.Stop)
	require.NoError(t, srv.RegisterName("web3", NewPublicAPI()))

	client := rpc.DialInProc(srv)
	t.Cleanup(client.Close)

	var got hexutil.Bytes
	require.NoError(t, client.Call(&got, "web3_sha3", "0x1234"))
	require.Equal(t, crypto.Keccak256([]byte{0x12, 0x34}), []byte(got))
}
