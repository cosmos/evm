package backend

import (
	"errors"
	"fmt"

	"github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/common/hexutil"
	ethtypes "github.com/ethereum/go-ethereum/core/types"
	goethcrypto "github.com/ethereum/go-ethereum/crypto"
	"github.com/ethereum/go-ethereum/signer/core/apitypes"
	"google.golang.org/grpc/metadata"

	"github.com/cosmos/evm/crypto/ethsecp256k1"
	rpcbackend "github.com/cosmos/evm/rpc/backend"
	"github.com/cosmos/evm/rpc/backend/mocks"
	utiltx "github.com/cosmos/evm/testutil/tx"
	evmtypes "github.com/cosmos/evm/x/vm/types"

	"cosmossdk.io/math"

	"github.com/cosmos/cosmos-sdk/crypto"
	"github.com/cosmos/cosmos-sdk/crypto/keys/secp256k1"
	sdk "github.com/cosmos/cosmos-sdk/types"
	signingtypes "github.com/cosmos/cosmos-sdk/types/tx/signing"
	"github.com/cosmos/cosmos-sdk/x/auth/signing"
)

const MinIntrinsicGas = 21000

func (s *TestSuite) TestSendTransaction() {
	gasPrice := new(hexutil.Big)
	gas := hexutil.Uint64(MinIntrinsicGas)
	zeroGas := hexutil.Uint64(0)
	toAddr := utiltx.GenerateAddress()
	priv, _ := ethsecp256k1.GenerateKey()
	from := common.BytesToAddress(priv.PubKey().Address().Bytes())
	nonce := hexutil.Uint64(1)
	baseFee := math.NewInt(1)
	callArgsDefault := evmtypes.TransactionArgs{
		From:     &from,
		To:       &toAddr,
		GasPrice: gasPrice,
		Gas:      &gas,
		Nonce:    &nonce,
	}

	hash := common.Hash{}
	height := int64(1)
	testCases := []struct {
		name         string
		registerMock func()
		args         evmtypes.TransactionArgs
		expHash      common.Hash
		expPass      bool
	}{
		{
			"fail - Can't find account in Keyring",
			func() {},
			evmtypes.TransactionArgs{},
			hash,
			false,
		},
		{
			"fail - Block error can't set Tx defaults",
			func() {
				var header metadata.MD
				QueryClient := s.backend.QueryClient.QueryClient.(*mocks.EVMQueryClient)
				client := s.backend.ClientCtx.Client.(*mocks.Client)
				armor := crypto.EncryptArmorPrivKey(priv, "", "eth_secp256k1")
				err := s.backend.ClientCtx.Keyring.ImportPrivKey("test_key", armor, "")
				s.Require().NoError(err)
				RegisterParams(QueryClient, &header, height)
				RegisterBlockError(client, height)
			},
			callArgsDefault,
			hash,
			false,
		},
		{
			"fail - Cannot validate transaction gas set to 0",
			func() {
				var header metadata.MD
				QueryClient := s.backend.QueryClient.QueryClient.(*mocks.EVMQueryClient)
				client := s.backend.ClientCtx.Client.(*mocks.Client)
				armor := crypto.EncryptArmorPrivKey(priv, "", "eth_secp256k1")
				err := s.backend.ClientCtx.Keyring.ImportPrivKey("test_key", armor, "")
				s.Require().NoError(err)
				RegisterParams(QueryClient, &header, height)
				RegisterBlock(client, height, nil)
				RegisterBlockResults(client, 1)
				RegisterBaseFee(QueryClient, baseFee)
				RegisterValidatorAccount(QueryClient, sdk.AccAddress(utiltx.GenerateAddress().Bytes()))
				RegisterConsensusParams(client, height)
			},
			evmtypes.TransactionArgs{
				From:     &from,
				To:       &toAddr,
				GasPrice: gasPrice,
				Gas:      &zeroGas,
				Nonce:    &nonce,
			},
			hash,
			false,
		},
		{
			"fail - Cannot broadcast transaction",
			func() {
				_, _ = buildBroadcastTx(s, priv, baseFee, callArgsDefault)
				RegisterMempoolInsert(s.T(), s.Mempool(), nil, errors.New("queue is full"))
			},
			callArgsDefault,
			common.Hash{},
			false,
		},
		{
			"pass - Return the transaction hash",
			func() {
				_, tx := buildBroadcastTx(s, priv, baseFee, callArgsDefault)
				RegisterMempoolInsert(s.T(), s.Mempool(), tx, nil)
			},
			callArgsDefault,
			hash,
			true,
		},
		{
			"fail - no EVM mempool",
			func() {
				_, _ = buildBroadcastTx(s, priv, baseFee, callArgsDefault)
				s.backend.Mempool = rpcbackend.NoOpMempool{}
			},
			callArgsDefault,
			common.Hash{},
			false,
		},
	}

	for _, tc := range testCases {
		s.Run(fmt.Sprintf("case %s", tc.name), func() {
			s.SetupTest() // reset test and queries
			tc.registerMock()

			if tc.expPass {
				// Sign the transaction and get the hash

				ethSigner := ethtypes.LatestSigner(s.backend.ChainConfig())
				msg := evmtypes.NewTxFromArgs(&callArgsDefault)
				err := msg.Sign(ethSigner, s.backend.ClientCtx.Keyring)
				s.Require().NoError(err)
				tc.expHash = msg.AsTransaction().Hash()
			}
			responseHash, err := s.backend.SendTransaction(s.Ctx(), tc.args)
			if tc.expPass {
				s.Require().NoError(err)
				s.Require().Equal(tc.expHash, responseHash)
			} else {
				s.T().Logf("error: %v", err)
				s.Require().Error(err)
			}
		})
	}
}

func (s *TestSuite) TestSign() {
	from, priv := utiltx.NewAddrKey()
	cosmosKey := secp256k1.GenPrivKey()
	testCases := []struct {
		name         string
		registerMock func()
		fromAddr     common.Address
		inputBz      hexutil.Bytes
		expPass      bool
	}{
		{
			"fail - can't find key in Keyring",
			func() {},
			from,
			nil,
			false,
		},
		{
			"pass - sign nil data",
			func() {
				armor := crypto.EncryptArmorPrivKey(priv, "", "eth_secp256k1")
				err := s.backend.ClientCtx.Keyring.ImportPrivKey("test_key", armor, "")
				s.Require().NoError(err)
			},
			from,
			nil,
			true,
		},
		{
			"fail - key makes no Ethereum signature",
			func() {
				armor := crypto.EncryptArmorPrivKey(cosmosKey, "", "secp256k1")
				err := s.backend.ClientCtx.Keyring.ImportPrivKey("cosmos_key", armor, "")
				s.Require().NoError(err)
			},
			common.BytesToAddress(cosmosKey.PubKey().Address()),
			nil,
			false,
		},
	}

	for _, tc := range testCases {
		s.Run(fmt.Sprintf("case %s", tc.name), func() {
			s.SetupTest() // reset test and queries
			tc.registerMock()

			responseBz, err := s.backend.Sign(tc.fromAddr, tc.inputBz)
			if tc.expPass {
				signature, _, err := s.backend.ClientCtx.Keyring.SignByAddress((sdk.AccAddress)(from.Bytes()), tc.inputBz, signingtypes.SignMode_SIGN_MODE_LEGACY_AMINO_JSON)
				signature[goethcrypto.RecoveryIDOffset] += 27
				s.Require().NoError(err)
				s.Require().Equal((hexutil.Bytes)(signature), responseBz)
			} else {
				s.Require().Error(err)
			}
		})
	}
}

func (s *TestSuite) TestSignTypedData() {
	from, priv := utiltx.NewAddrKey()
	cosmosKey := secp256k1.GenPrivKey()
	typedData := apitypes.TypedData{
		Types: apitypes.Types{
			"EIP712Domain": {{Name: "name", Type: "string"}},
			"Msg":          {{Name: "text", Type: "string"}},
		},
		PrimaryType: "Msg",
		Domain:      apitypes.TypedDataDomain{Name: "test"},
		Message:     apitypes.TypedDataMessage{"text": "hello"},
	}
	testCases := []struct {
		name           string
		registerMock   func()
		fromAddr       common.Address
		inputTypedData apitypes.TypedData
		expPass        bool
	}{
		{
			"fail - can't find key in Keyring",
			func() {},
			from,
			apitypes.TypedData{},
			false,
		},
		{
			"fail - empty TypeData",
			func() {
				armor := crypto.EncryptArmorPrivKey(priv, "", "eth_secp256k1")
				err := s.backend.ClientCtx.Keyring.ImportPrivKey("test_key", armor, "")
				s.Require().NoError(err)
			},
			from,
			apitypes.TypedData{},
			false,
		},
		{
			"pass - sign TypedData",
			func() {
				armor := crypto.EncryptArmorPrivKey(priv, "", "eth_secp256k1")
				err := s.backend.ClientCtx.Keyring.ImportPrivKey("test_key", armor, "")
				s.Require().NoError(err)
			},
			from,
			typedData,
			true,
		},
		{
			"fail - key makes no Ethereum signature",
			func() {
				armor := crypto.EncryptArmorPrivKey(cosmosKey, "", "secp256k1")
				err := s.backend.ClientCtx.Keyring.ImportPrivKey("cosmos_key", armor, "")
				s.Require().NoError(err)
			},
			common.BytesToAddress(cosmosKey.PubKey().Address()),
			typedData,
			false,
		},
	}

	for _, tc := range testCases {
		s.Run(fmt.Sprintf("case %s", tc.name), func() {
			s.SetupTest() // reset test and queries
			tc.registerMock()

			responseBz, err := s.backend.SignTypedData(tc.fromAddr, tc.inputTypedData)

			if tc.expPass {
				sigHash, _, _ := apitypes.TypedDataAndHash(tc.inputTypedData)
				signature, _, err := s.backend.ClientCtx.Keyring.SignByAddress((sdk.AccAddress)(from.Bytes()), sigHash, signingtypes.SignMode_SIGN_MODE_LEGACY_AMINO_JSON)
				signature[goethcrypto.RecoveryIDOffset] += 27
				s.Require().NoError(err)
				s.Require().Equal((hexutil.Bytes)(signature), responseBz)
			} else {
				s.Require().Error(err)
			}
		})
	}
}

//nolint:unparam
func buildBroadcastTx(suite *TestSuite, priv *ethsecp256k1.PrivKey, baseFee math.Int, callArgsDefault evmtypes.TransactionArgs) (*mocks.Client, signing.Tx) {
	var header metadata.MD

	evmQueryClient := suite.backend.QueryClient.QueryClient.(*mocks.EVMQueryClient)
	client := suite.backend.ClientCtx.Client.(*mocks.Client)
	armor := crypto.EncryptArmorPrivKey(priv, "", "eth_secp256k1")
	_ = suite.backend.ClientCtx.Keyring.ImportPrivKey("test_key", armor, "")
	height := int64(1)

	RegisterParams(evmQueryClient, &header, height)
	RegisterBlock(client, height, nil)
	RegisterBlockResults(client, height)
	RegisterBaseFee(evmQueryClient, baseFee)
	RegisterValidatorAccount(evmQueryClient, sdk.AccAddress(utiltx.GenerateAddress().Bytes()))
	RegisterConsensusParams(client, height)

	ethSigner := ethtypes.LatestSigner(suite.backend.ChainConfig())
	msg := evmtypes.NewTxFromArgs(&callArgsDefault)

	err := msg.Sign(ethSigner, suite.backend.ClientCtx.Keyring)
	suite.Require().NoError(err)

	tx, _ := msg.BuildTx(
		suite.backend.ClientCtx.TxConfig.NewTxBuilder(),
		evmtypes.GetEVMCoinDenom(),
	)

	return client, tx
}
