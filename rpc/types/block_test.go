package types

import (
	"fmt"
	"testing"

	"github.com/ethereum/go-ethereum/common"
	"github.com/stretchr/testify/require"
)

func TestUnmarshalBlockNumberOrHash(t *testing.T) {
	bnh := new(BlockNumberOrHash)

	testCases := []struct {
		msg      string
		input    []byte
		malleate func()
		expPass  bool
	}{
		{
			"JSON input with block hash",
			[]byte("{\"blockHash\": \"0x579917054e325746fda5c3ee431d73d26255bc4e10b51163862368629ae19739\"}"),
			func() {
				require.Equal(t, *bnh.BlockHash, common.HexToHash("0x579917054e325746fda5c3ee431d73d26255bc4e10b51163862368629ae19739"))
				require.Nil(t, bnh.BlockNumber)
			},
			true,
		},
		{
			"JSON input with block number",
			[]byte("{\"blockNumber\": \"0x35\"}"),
			func() {
				require.Equal(t, *bnh.BlockNumber, BlockNumber(0x35))
				require.Nil(t, bnh.BlockHash)
			},
			true,
		},
		{
			"JSON input with block number latest",
			[]byte("{\"blockNumber\": \"latest\"}"),
			func() {
				require.Equal(t, *bnh.BlockNumber, EthLatestBlockNumber)
				require.Nil(t, bnh.BlockHash)
			},
			true,
		},
		{
			"JSON input with both block hash and block number",
			[]byte("{\"blockHash\": \"0x579917054e325746fda5c3ee431d73d26255bc4e10b51163862368629ae19739\", \"blockNumber\": \"0x35\"}"),
			func() {
			},
			false,
		},
		{
			"String input with block hash",
			[]byte("\"0x579917054e325746fda5c3ee431d73d26255bc4e10b51163862368629ae19739\""),
			func() {
				require.Equal(t, *bnh.BlockHash, common.HexToHash("0x579917054e325746fda5c3ee431d73d26255bc4e10b51163862368629ae19739"))
				require.Nil(t, bnh.BlockNumber)
			},
			true,
		},
		{
			"String input with block number",
			[]byte("\"0x35\""),
			func() {
				require.Equal(t, *bnh.BlockNumber, BlockNumber(0x35))
				require.Nil(t, bnh.BlockHash)
			},
			true,
		},
		{
			"String input with block number latest",
			[]byte("\"latest\""),
			func() {
				require.Equal(t, *bnh.BlockNumber, EthLatestBlockNumber)
				require.Nil(t, bnh.BlockHash)
			},
			true,
		},
		{
			"String input with block number overflow",
			[]byte("\"0xffffffffffffffffffffffffffffffffffffff\""),
			func() {
			},
			false,
		},
	}

	for _, tc := range testCases {
		fmt.Printf("Case %s", tc.msg)
		// reset input
		bnh = new(BlockNumberOrHash)
		err := bnh.UnmarshalJSON(tc.input)
		tc.malleate()
		if tc.expPass {
			require.NoError(t, err)
		} else {
			require.Error(t, err)
		}
	}
}

// TestBlockNumberUnmarshalJSONInvalidString probes JSON strings that are not
// block tags. A string without the 0x prefix must parse as a decimal block
// number, and anything else must be rejected with an error.
func TestBlockNumberUnmarshalJSONInvalidString(t *testing.T) {
	testCases := []struct {
		name    string
		input   []byte
		want    BlockNumber
		expPass bool
	}{
		{
			name:  "non numeric string",
			input: []byte(`"abc"`),
		},
		{
			name:  "fractional string",
			input: []byte(`"1.5"`),
		},
		{
			name:  "invalid hex digits",
			input: []byte(`"0xzz"`),
		},
		{
			name:  "wrong tag case",
			input: []byte(`"Latest"`),
		},
		{
			name:  "negative",
			input: []byte(`"-1"`),
		},
		{
			name:  "trailing junk",
			input: []byte(`"12abc"`),
		},
		{
			name:    "decimal string",
			input:   []byte(`"10"`),
			want:    10,
			expPass: true,
		},
		{
			name:    "hex string",
			input:   []byte(`"0x10"`),
			want:    16,
			expPass: true,
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			var bn BlockNumber
			err := bn.UnmarshalJSON(tc.input)
			if tc.expPass {
				require.NoError(t, err)
				require.Equal(t, tc.want, bn)
			} else {
				require.Error(t, err)
			}
		})
	}
}
