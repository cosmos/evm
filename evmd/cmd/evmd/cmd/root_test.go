package cmd

import (
	"bytes"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/cosmos/evm/crypto/ethsecp256k1"
	"github.com/cosmos/evm/encoding"
	"github.com/cosmos/evm/server/config"

	sdkhd "github.com/cosmos/cosmos-sdk/crypto/hd"
	"github.com/cosmos/cosmos-sdk/crypto/keyring"
	"github.com/cosmos/cosmos-sdk/crypto/keys/mldsa65"
	cryptotypes "github.com/cosmos/cosmos-sdk/crypto/types"
	svrcmd "github.com/cosmos/cosmos-sdk/server/cmd"
)

// TestKeysAddMlDsa65 checks that evmd's `keys add` creates ML-DSA-65 keys,
// with and without --dry-run, and that eth_secp256k1 stays the default.
func TestKeysAddMlDsa65(t *testing.T) {
	home := t.TempDir()
	keysAdd := func(name string, flags ...string) error {
		rootCmd := NewRootCmd()
		var out bytes.Buffer
		rootCmd.SetOut(&out)
		rootCmd.SetErr(&out)
		rootCmd.SetArgs(append([]string{"keys", "add", name, "--keyring-backend", keyring.BackendTest, "--home", home}, flags...))
		return svrcmd.Execute(rootCmd, "", home)
	}

	enc := encoding.MakeConfig(config.DefaultEVMChainID)
	kr, err := keyring.New("test", keyring.BackendTest, home, nil, enc.Codec)
	require.NoError(t, err)
	pubKey := func(name string) cryptotypes.PubKey {
		record, err := kr.Key(name)
		require.NoError(t, err)
		pub, err := record.GetPubKey()
		require.NoError(t, err)
		return pub
	}
	keyType := string(sdkhd.MlDsa65Type)

	require.NoError(t, keysAdd("pq", "--key-type", keyType))
	require.IsType(t, &mldsa65.PubKey{}, pubKey("pq"))

	require.NoError(t, keysAdd("preview", "--key-type", keyType, "--dry-run"))
	_, err = kr.Key("preview")
	require.Error(t, err, "--dry-run must not store the key")

	require.NoError(t, keysAdd("eth"))
	require.IsType(t, &ethsecp256k1.PubKey{}, pubKey("eth"))
}
