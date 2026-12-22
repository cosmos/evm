package vm

import (
	"encoding/base64"
	"encoding/json"
	"math/big"

	"github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/common/hexutil"
	"github.com/ethereum/go-ethereum/core/vm"
	ethlogger "github.com/ethereum/go-ethereum/eth/tracers/logger"

	"github.com/cosmos/evm/precompiles/staking"
	"github.com/cosmos/evm/server/config"
	"github.com/cosmos/evm/x/vm/keeper/testdata"
	"github.com/cosmos/evm/x/vm/types"

	"github.com/cosmos/cosmos-sdk/crypto/keys/ed25519"
	sdk "github.com/cosmos/cosmos-sdk/types"
	authtypes "github.com/cosmos/cosmos-sdk/x/auth/types"
	consensustypes "github.com/cosmos/cosmos-sdk/x/consensus/types"
	govtypes "github.com/cosmos/cosmos-sdk/x/gov/types"
)

// TestQueriesApplyConsensusParams checks that eth_call, gas estimation and tracing run precompiles with
// the chain's consensus params, as a delivered transaction does. The SDK's query context carries none,
// so without them x/staking skipped its check of the allowed validator key types and the queries
// reported success for a createValidator call that reverts on chain.
func (s *KeeperTestSuite) TestQueriesApplyConsensusParams() {
	testCases := []struct {
		name        string
		pubKeyTypes []string
		expFail     bool
	}{
		{"ed25519 key allowed", []string{"ed25519"}, false},
		{"ed25519 key not allowed", []string{"ml_dsa_65"}, true},
	}

	for _, tc := range testCases {
		s.Run(tc.name, func() {
			s.SetupTest()
			s.setValidatorPubKeyTypes(tc.pubKeyTypes)

			sender := s.Keyring.GetKey(0)
			to := common.HexToAddress(types.StakingPrecompileAddress)
			input, err := staking.ABI.Pack(
				staking.CreateValidatorMethod,
				staking.Description{Moniker: "query-test"},
				staking.Commission{
					Rate:          big.NewInt(100_000_000_000_000_000),
					MaxRate:       big.NewInt(200_000_000_000_000_000),
					MaxChangeRate: big.NewInt(10_000_000_000_000_000),
				},
				big.NewInt(1),
				sender.Addr,
				base64.StdEncoding.EncodeToString(ed25519.GenPrivKey().PubKey().Bytes()),
				big.NewInt(1_000_000_000_000_000_000),
			)
			s.Require().NoError(err)

			gas := hexutil.Uint64(3_000_000)
			args, err := json.Marshal(&types.TransactionArgs{From: &sender.Addr, To: &to, Data: (*hexutil.Bytes)(&input), Gas: &gas})
			s.Require().NoError(err)
			msg, err := s.Factory.GenerateSignedMsgEthereumTx(sender.Priv, types.EvmTxArgs{To: &to, Input: input, GasLimit: uint64(gas)})
			s.Require().NoError(err)

			k := s.Network.App.GetEVMKeeper()
			queryCtx := s.Network.GetQueryContext()
			header := queryCtx.BlockHeader()
			proposer := sdk.ConsAddress(header.ProposerAddress)
			chainID := s.Network.GetEIP155ChainID().Int64()
			blockMaxGas := s.Network.GetContext().ConsensusParams().Block.MaxGas

			ethCall, err := k.EthCall(queryCtx, &types.EthCallRequest{Args: args, GasCap: config.DefaultGasCap, ProposerAddress: proposer, ChainId: chainID})
			s.Require().NoError(err)
			s.Require().Equal(tc.expFail, ethCall.Failed(), "eth_call: %s", ethCall.VmError)

			// A revert comes back in the response, and the JSON-RPC backend turns it into an error.
			estimate, err := k.EstimateGas(s.Network.GetQueryContext(), &types.EthCallRequest{Args: args, GasCap: config.DefaultGasCap, ProposerAddress: proposer, ChainId: chainID})
			s.Require().NoError(err)
			if tc.expFail {
				s.Require().Equal(vm.ErrExecutionReverted.Error(), estimate.VmError)
				s.Require().Contains(string(estimate.Ret), "validator pubkey type is not supported")
			} else {
				s.Require().Empty(estimate.VmError)
				s.Require().Positive(estimate.Gas)
			}

			traceCall, err := k.TraceCall(s.Network.GetQueryContext(), &types.QueryTraceCallRequest{
				Args: args, TraceConfig: &types.TraceConfig{}, BlockNumber: header.Height, BlockTime: header.Time,
				ProposerAddress: proposer, ChainId: chainID,
			})
			s.Require().NoError(err)
			s.Require().Equal(tc.expFail, traceFailed(s, traceCall.Data), "debug_traceCall")

			traceTx, err := k.TraceTx(s.Network.GetQueryContext(), &types.QueryTraceTxRequest{
				Msg: &msg, TraceConfig: &types.TraceConfig{}, BlockNumber: header.Height, BlockTime: header.Time,
				ProposerAddress: proposer, ChainId: chainID, BlockMaxGas: blockMaxGas,
			})
			s.Require().NoError(err)
			s.Require().Equal(tc.expFail, traceFailed(s, traceTx.Data), "debug_traceTransaction")

			traceBlock, err := k.TraceBlock(s.Network.GetQueryContext(), &types.QueryTraceBlockRequest{
				Txs: []*types.MsgEthereumTx{&msg}, TraceConfig: &types.TraceConfig{}, BlockNumber: header.Height,
				BlockTime: header.Time, ProposerAddress: proposer, ChainId: chainID, BlockMaxGas: blockMaxGas,
			})
			s.Require().NoError(err)
			var results []struct {
				Result json.RawMessage `json:"result"`
			}
			s.Require().NoError(json.Unmarshal(traceBlock.Data, &results))
			s.Require().Len(results, 1)
			s.Require().Equal(tc.expFail, traceFailed(s, results[0].Result), "debug_traceBlock")
		})
	}
}

// TestEstimateGasAllowanceUnchanged checks that loading the consensus params for queries does not change
// the gas allowance of an estimate: with a query context it is still the gas cap, not the block max gas.
func (s *KeeperTestSuite) TestEstimateGasAllowanceUnchanged() {
	s.SetupTest()
	ck := s.Network.App.GetConsensusParamsKeeper()
	res, err := ck.Params(s.Network.GetContext(), &consensustypes.QueryParamsRequest{})
	s.Require().NoError(err)
	cp := res.Params
	cp.Block.MaxGas = 100_000
	_, err = ck.UpdateParams(s.Network.GetContext(), &consensustypes.MsgUpdateParams{
		Authority: authtypes.NewModuleAddress(govtypes.ModuleName).String(),
		Block:     cp.Block,
		Evidence:  cp.Evidence,
		Validator: cp.Validator,
		Abci:      cp.Abci,
	})
	s.Require().NoError(err)

	erc20Contract, err := testdata.LoadERC20Contract()
	s.Require().NoError(err)
	sender := s.Keyring.GetAddr(0)
	ctorArgs, err := erc20Contract.ABI.Pack("", sender, big.NewInt(1000))
	s.Require().NoError(err)
	data := erc20Contract.Bin
	data = append(data, ctorArgs...)
	args, err := json.Marshal(&types.TransactionArgs{From: &sender, Data: (*hexutil.Bytes)(&data)})
	s.Require().NoError(err)

	queryCtx := s.Network.GetQueryContext()
	estimate, err := s.Network.App.GetEVMKeeper().EstimateGas(queryCtx, &types.EthCallRequest{
		Args: args, GasCap: config.DefaultGasCap, ProposerAddress: sdk.ConsAddress(queryCtx.BlockHeader().ProposerAddress),
		ChainId: s.Network.GetEIP155ChainID().Int64(),
	})
	s.Require().NoError(err)
	s.Require().Empty(estimate.VmError)
	s.Require().Greater(estimate.Gas, uint64(100_000))
}

// setValidatorPubKeyTypes stores consensus params that allow only the given validator key types.
func (s *KeeperTestSuite) setValidatorPubKeyTypes(pubKeyTypes []string) {
	ck := s.Network.App.GetConsensusParamsKeeper()
	res, err := ck.Params(s.Network.GetContext(), &consensustypes.QueryParamsRequest{})
	s.Require().NoError(err)
	cp := res.Params
	cp.Validator.PubKeyTypes = pubKeyTypes
	_, err = ck.UpdateParams(s.Network.GetContext(), &consensustypes.MsgUpdateParams{
		Authority: authtypes.NewModuleAddress(govtypes.ModuleName).String(),
		Block:     cp.Block,
		Evidence:  cp.Evidence,
		Validator: cp.Validator,
		Abci:      cp.Abci,
	})
	s.Require().NoError(err)
}

// traceFailed reads the default (struct logger) tracer's result.
func traceFailed(s *KeeperTestSuite, data []byte) bool {
	var result ethlogger.ExecutionResult
	s.Require().NoError(json.Unmarshal(data, &result))
	return result.Failed
}
