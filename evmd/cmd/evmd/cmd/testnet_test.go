package cmd

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	svrcmd "github.com/cosmos/cosmos-sdk/server/cmd"
	"github.com/cosmos/cosmos-sdk/x/genutil"
	genutiltypes "github.com/cosmos/cosmos-sdk/x/genutil/types"
)

func TestSetDefaultBlockMaxGas(t *testing.T) {
	genFile := filepath.Join(t.TempDir(), "genesis.json")
	appGenesis := genutiltypes.NewAppGenesisWithVersion("test-1", json.RawMessage("{}"))
	appGenesis.GenesisTime = time.Now()
	require.NoError(t, genutil.ExportGenesisFile(appGenesis, genFile))

	appGenesis, err := genutiltypes.AppGenesisFromFile(genFile)
	require.NoError(t, err)
	require.Equal(t, int64(-1), appGenesis.Consensus.Params.Block.MaxGas)

	require.NoError(t, setDefaultBlockMaxGas(genFile))

	appGenesis, err = genutiltypes.AppGenesisFromFile(genFile)
	require.NoError(t, err)
	require.Equal(t, int64(60_000_000), appGenesis.Consensus.Params.Block.MaxGas)
}

func TestTestnetInitFilesConsensusKeyAlgo(t *testing.T) {
	tests := []struct {
		name    string
		algo    string // empty: flag not set
		keyType string // type in priv_validator_key.json
		pubKey  string // genesis consensus params pub_key_types
		wantErr string
	}{
		{name: "default", keyType: "tendermint/PubKeyEd25519", pubKey: "ed25519"},
		{name: "ml_dsa_65", algo: "ml_dsa_65", keyType: "cometbft/PubKeyMlDsa65", pubKey: "ml_dsa_65"},
		{name: "unknown", algo: "bogus", wantErr: `unsupported validator consensus key type "bogus"`},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dir := filepath.Join(t.TempDir(), "out")
			args := []string{
				"testnet", "init-files", "--validator-count", "2", "--keyring-backend", "test",
				"--output-dir", dir, "--home", t.TempDir(),
			}
			if tt.algo != "" {
				args = append(args, "--consensus-key-algo", tt.algo)
			}
			cmd := NewRootCmd()
			cmd.SetArgs(args)
			err := svrcmd.Execute(cmd, "", dir)

			if tt.wantErr != "" {
				require.ErrorContains(t, err, tt.wantErr)
				require.NoDirExists(t, dir)
				return
			}
			require.NoError(t, err)
			for _, node := range []string{"node0", "node1"} {
				config := filepath.Join(dir, node, "evmd", "config")
				key, err := os.ReadFile(filepath.Join(config, "priv_validator_key.json"))
				require.NoError(t, err)
				require.Contains(t, string(key), tt.keyType)
				appGenesis, err := genutiltypes.AppGenesisFromFile(filepath.Join(config, "genesis.json"))
				require.NoError(t, err)
				require.Equal(t, []string{tt.pubKey}, appGenesis.Consensus.Params.Validator.PubKeyTypes)
				require.Equal(t, int64(60_000_000), appGenesis.Consensus.Params.Block.MaxGas)
			}
		})
	}
}

func TestParseValidatorPowers(t *testing.T) {
	tests := []struct {
		name          string
		powers        []int
		numValidators int
		want          []int64
		wantErr       bool
	}{
		{
			name:          "empty slice - use defaults",
			powers:        []int{},
			numValidators: 4,
			want:          []int64{100, 100, 100, 100},
			wantErr:       false,
		},
		{
			name:          "nil slice - use defaults",
			powers:        nil,
			numValidators: 4,
			want:          []int64{100, 100, 100, 100},
			wantErr:       false,
		},
		{
			name:          "exact number of powers",
			powers:        []int{100, 200, 150, 300},
			numValidators: 4,
			want:          []int64{100, 200, 150, 300},
			wantErr:       false,
		},
		{
			name:          "fewer powers than validators",
			powers:        []int{100, 200},
			numValidators: 5,
			want:          []int64{100, 200, 200, 200, 200},
			wantErr:       false,
		},
		{
			name:          "single power for all validators",
			powers:        []int{500},
			numValidators: 3,
			want:          []int64{500, 500, 500},
			wantErr:       false,
		},
		{
			name:          "more powers than validators",
			powers:        []int{100, 200, 300, 400},
			numValidators: 2,
			want:          []int64{100, 200},
			wantErr:       false,
		},
		{
			name:          "invalid power - negative",
			powers:        []int{100, -200, 300},
			numValidators: 3,
			want:          nil,
			wantErr:       true,
		},
		{
			name:          "invalid power - zero",
			powers:        []int{100, 0, 300},
			numValidators: 3,
			want:          nil,
			wantErr:       true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := parseValidatorPowers(tt.powers, tt.numValidators)
			if tt.wantErr {
				require.Error(t, err)
			} else {
				require.NoError(t, err)
				require.Equal(t, tt.want, got)
			}
		})
	}
}
