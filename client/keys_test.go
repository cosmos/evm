package client

import (
	"slices"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/cosmos/evm/crypto/ethsecp256k1"
	"github.com/cosmos/evm/crypto/hd"
	"github.com/cosmos/evm/encoding"
	"github.com/cosmos/evm/server/config"

	"github.com/cosmos/cosmos-sdk/client"
	sdkhd "github.com/cosmos/cosmos-sdk/crypto/hd"
	"github.com/cosmos/cosmos-sdk/crypto/keyring"
	"github.com/cosmos/cosmos-sdk/crypto/keys/mldsa65"
	cryptotypes "github.com/cosmos/cosmos-sdk/crypto/types"
	clitestutil "github.com/cosmos/cosmos-sdk/testutil/cli"
)

// TestKeysAddKeyringOptions checks that `keys add` and its --dry-run use the
// app's keyring options, and eth_secp256k1 if it set none.
func TestKeysAddKeyringOptions(t *testing.T) {
	enc := encoding.MakeConfig(config.DefaultEVMChainID)
	home := t.TempDir()
	opts := []keyring.Option{hd.EthSecp256k1Option(), func(options *keyring.Options) {
		options.SupportedAlgos = append(slices.Clone(options.SupportedAlgos), sdkhd.MlDsa65)
	}}
	kr, err := keyring.New("test", keyring.BackendTest, home, nil, enc.Codec, opts...)
	require.NoError(t, err)

	keysAdd := func(appOpts []keyring.Option, name string, flags ...string) error {
		ctx := client.Context{}.WithCodec(enc.Codec).WithInterfaceRegistry(enc.InterfaceRegistry).WithKeyringOptions(appOpts...)
		args := append([]string{"add", name, "--keyring-backend", keyring.BackendTest, "--home", home}, flags...)
		_, err := clitestutil.ExecTestCLICmd(ctx, KeyCommands(home, true), args)
		return err
	}
	pubKey := func(name string) cryptotypes.PubKey {
		record, err := kr.Key(name)
		require.NoError(t, err)
		pub, err := record.GetPubKey()
		require.NoError(t, err)
		return pub
	}
	keyType := string(sdkhd.MlDsa65Type)

	require.NoError(t, keysAdd(opts, "pq", "--key-type", keyType))
	require.IsType(t, &mldsa65.PubKey{}, pubKey("pq"))
	require.NoError(t, keysAdd(opts, "preview", "--key-type", keyType, "--dry-run"))
	_, err = kr.Key("preview")
	require.Error(t, err, "--dry-run must not store the key")

	require.NoError(t, keysAdd(nil, "eth"))
	require.IsType(t, &ethsecp256k1.PubKey{}, pubKey("eth"))
	require.ErrorContains(t, keysAdd(nil, "pq2", "--key-type", keyType), "unsupported signing algo")
}
