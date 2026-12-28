package ibc

import (
	"fmt"
	"math/big"
	"testing"
	"time"

	"github.com/ethereum/go-ethereum/accounts/abi"
	"github.com/stretchr/testify/suite"

	abci "github.com/cometbft/cometbft/abci/types"

	"github.com/cosmos/evm/evmd"
	"github.com/cosmos/evm/evmd/tests/integration"
	"github.com/cosmos/evm/precompiles/ics02"
	evmibctesting "github.com/cosmos/evm/testutil/ibc"
	evmtypes "github.com/cosmos/evm/x/vm/types"
	"github.com/cosmos/gogoproto/proto"
	clienttypes "github.com/cosmos/ibc-go/v11/modules/core/02-client/types"
	clientv2types "github.com/cosmos/ibc-go/v11/modules/core/02-client/v2/types"
	commitmenttypesv2 "github.com/cosmos/ibc-go/v11/modules/core/23-commitment/types/v2"
	ibchost "github.com/cosmos/ibc-go/v11/modules/core/24-host"
	ibcexported "github.com/cosmos/ibc-go/v11/modules/core/exported"
	ibctm "github.com/cosmos/ibc-go/v11/modules/light-clients/07-tendermint"
	localhost "github.com/cosmos/ibc-go/v11/modules/light-clients/09-localhost"
	ibctesting "github.com/cosmos/ibc-go/v11/testing"

	storetypes "github.com/cosmos/cosmos-sdk/store/v2/types"
	sdk "github.com/cosmos/cosmos-sdk/types"
)

type ICS02ClientTestSuite struct {
	suite.Suite

	coordinator *evmibctesting.Coordinator

	// testing chains used for convenience and readability
	chainA           *evmibctesting.TestChain
	chainAPrecompile *ics02.Precompile
	chainB           *evmibctesting.TestChain
	chainBPrecompile *ics02.Precompile

	pathBToA *evmibctesting.Path
}

func (s *ICS02ClientTestSuite) SetupTest() {
	s.coordinator = evmibctesting.NewCoordinator(s.T(), 2, 0, integration.SetupEvmd)
	s.chainA = s.coordinator.GetChain(evmibctesting.GetEvmChainID(1))
	s.chainB = s.coordinator.GetChain(evmibctesting.GetEvmChainID(2))

	s.pathBToA = evmibctesting.NewTransferPath(s.chainB, s.chainA)
	s.pathBToA.Setup()

	evmAppA := s.chainA.App.(*evmd.EVMD)
	s.chainAPrecompile = ics02.NewPrecompile(
		evmAppA.AppCodec(),
		evmAppA.IBCKeeper.ClientKeeper,
		evmAppA.IBCKeeper.ClientV2Keeper,
	)
	evmAppB := s.chainB.App.(*evmd.EVMD)
	s.chainBPrecompile = ics02.NewPrecompile(
		evmAppA.AppCodec(),
		evmAppB.IBCKeeper.ClientKeeper,
		evmAppB.IBCKeeper.ClientV2Keeper,
	)
}

func (s *ICS02ClientTestSuite) TestGetClientState() {
	var (
		calldata       []byte
		expClientState []byte
		expErr         bool
	)

	testCases := []struct {
		name     string
		malleate func()
	}{
		{
			name: "success",
			malleate: func() {
				clientID := ibctesting.FirstClientID
				clientState, found := s.chainA.App.(*evmd.EVMD).IBCKeeper.ClientKeeper.GetClientState(
					s.chainA.GetContext(),
					clientID,
				)
				s.Require().True(found)

				var err error
				calldata, err = s.chainAPrecompile.Pack(ics02.GetClientStateMethod, clientID)
				s.Require().NoError(err)

				expClientState, err = proto.Marshal(clientState)
				s.Require().NoError(err)
			},
		},
		{
			name: "failure: invalid client ID",
			malleate: func() {
				var err error
				calldata, err = s.chainAPrecompile.Pack(ics02.GetClientStateMethod, ibctesting.InvalidID)
				s.Require().NoError(err)
				expErr = true
			},
		},
		{
			name: "failure: client not found",
			malleate: func() {
				var err error
				calldata, err = s.chainAPrecompile.Pack(ics02.GetClientStateMethod, ibctesting.SecondClientID)
				s.Require().NoError(err)
				expErr = true
			},
		},
		{
			name: "failure: invalid calldata",
			malleate: func() {
				calldata = []byte(ibctesting.InvalidID)
				expErr = true
			},
		},
	}

	for _, tc := range testCases {
		s.Run(tc.name, func() {
			// == reset test state ==
			s.SetupTest()

			expClientState = nil
			expErr = false
			// ====

			senderIdx := 1
			senderAccount := s.chainA.SenderAccounts[senderIdx]

			// setup
			tc.malleate()

			_, _, resp, err := s.chainA.SendEvmTx(senderAccount, senderIdx, s.chainAPrecompile.Address(), big.NewInt(0), calldata, 100_000)
			if expErr {
				s.Require().Error(err)
				return
			}
			s.Require().NoError(err)

			// decode result
			out, err := s.chainAPrecompile.Unpack(ics02.GetClientStateMethod, resp.Ret)
			s.Require().NoError(err)

			clientStateBz, ok := out[0].([]byte)
			s.Require().True(ok)
			s.Require().Equal(expClientState, clientStateBz)
		})
	}
}

func (s *ICS02ClientTestSuite) TestUpdateClient() {
	var (
		expResult uint8
		calldata  []byte
		expErr    bool
	)

	testCases := []struct {
		name     string
		malleate func()
	}{
		{
			name: "success: update client",
			malleate: func() {
				clientID := ibctesting.FirstClientID
				// == construct update header ==
				// 1. Update chain B to have new header
				s.chainB.Coordinator.CommitBlock(s.chainB, s.chainA)
				// 2. Construct update header
				trustedHeight := s.chainA.App.(*evmd.EVMD).IBCKeeper.ClientKeeper.GetClientLatestHeight(
					s.chainA.GetContext(),
					clientID,
				)
				header, err := s.pathBToA.EndpointA.Chain.IBCClientHeader(s.pathBToA.EndpointA.Chain.LatestCommittedHeader, trustedHeight)
				s.Require().NoError(err)

				anyHeader, err := clienttypes.PackClientMessage(header)
				s.Require().NoError(err)

				updateBz, err := anyHeader.Marshal()
				s.Require().NoError(err)

				calldata, err = s.chainAPrecompile.Pack(ics02.UpdateClientMethod, clientID, updateBz)
				s.Require().NoError(err)
				// ====

				expResult = ics02.UpdateResultSuccess
			},
		},
		{
			name: "success: noop",
			malleate: func() {
				clientID := ibctesting.FirstClientID
				// == construct update header ==
				// 1. Update chain B to have new header
				s.chainB.Coordinator.CommitBlock(s.chainB, s.chainA)
				// 2. Construct update header
				trustedHeight := s.chainA.App.(*evmd.EVMD).IBCKeeper.ClientKeeper.GetClientLatestHeight(
					s.chainA.GetContext(),
					clientID,
				)
				header, err := s.pathBToA.EndpointA.Chain.IBCClientHeader(s.pathBToA.EndpointA.Chain.LatestCommittedHeader, trustedHeight)
				s.Require().NoError(err)

				anyHeader, err := clienttypes.PackClientMessage(header)
				s.Require().NoError(err)

				updateBz, err := anyHeader.Marshal()
				s.Require().NoError(err)

				calldata, err = s.chainAPrecompile.Pack(ics02.UpdateClientMethod, clientID, updateBz)
				s.Require().NoError(err)
				// ====

				err = s.chainA.App.(*evmd.EVMD).IBCKeeper.ClientKeeper.UpdateClient(s.chainA.GetContext(), clientID, header)
				s.Require().NoError(err)

				expResult = ics02.UpdateResultSuccess
			},
		},
		{
			name: "success: valid fork misbehaviour",
			malleate: func() {
				clientID := ibctesting.FirstClientID
				// == construct update header ==
				trustedHeight := s.chainA.App.(*evmd.EVMD).IBCKeeper.ClientKeeper.GetClientLatestHeight(
					s.chainA.GetContext(),
					clientID,
				)
				trustedVals, ok := s.chainB.TrustedValidators[trustedHeight.RevisionHeight]
				s.Require().True(ok)

				err := s.pathBToA.EndpointB.UpdateClient()
				s.Require().NoError(err)

				height := s.chainA.App.(*evmd.EVMD).IBCKeeper.ClientKeeper.GetClientLatestHeight(
					s.chainA.GetContext(),
					clientID,
				)

				misbehaviour := &ibctm.Misbehaviour{
					ClientId: clientID,
					Header1:  s.chainB.CreateTMClientHeader(s.chainB.ChainID, int64(height.RevisionHeight), trustedHeight, s.chainB.ProposedHeader.Time.Add(time.Minute), s.chainB.Vals, s.chainB.NextVals, trustedVals, s.chainB.Signers),
					Header2:  s.chainB.CreateTMClientHeader(s.chainB.ChainID, int64(height.RevisionHeight), trustedHeight, s.chainB.ProposedHeader.Time, s.chainB.Vals, s.chainB.NextVals, trustedVals, s.chainB.Signers),
				}

				anyMisbehavior, err := clienttypes.PackClientMessage(misbehaviour)
				s.Require().NoError(err)

				updateBz, err := anyMisbehavior.Marshal()
				s.Require().NoError(err)

				calldata, err = s.chainAPrecompile.Pack(ics02.UpdateClientMethod, clientID, updateBz)
				s.Require().NoError(err)
				// ====

				expResult = ics02.UpdateResultMisbehaviour
			},
		},
		{
			name: "failure: invalid client ID",
			malleate: func() {
				clientID := ibctesting.FirstClientID
				// == construct update header ==
				// 1. Update chain B to have new header
				s.chainB.Coordinator.CommitBlock(s.chainB, s.chainA)
				// 2. Construct update header
				trustedHeight := s.chainA.App.(*evmd.EVMD).IBCKeeper.ClientKeeper.GetClientLatestHeight(
					s.chainA.GetContext(),
					clientID,
				)
				header, err := s.pathBToA.EndpointA.Chain.IBCClientHeader(s.pathBToA.EndpointA.Chain.LatestCommittedHeader, trustedHeight)
				s.Require().NoError(err)

				anyHeader, err := clienttypes.PackClientMessage(header)
				s.Require().NoError(err)

				updateBz, err := anyHeader.Marshal()
				s.Require().NoError(err)

				// use invalid client ID
				calldata, err = s.chainAPrecompile.Pack(ics02.UpdateClientMethod, ibctesting.InvalidID, updateBz)
				s.Require().NoError(err)
				// ====
				expErr = true
			},
		},
		{
			name: "failure: invalid client message",
			malleate: func() {
				clientID := ibctesting.FirstClientID

				var err error
				calldata, err = s.chainAPrecompile.Pack(ics02.UpdateClientMethod, clientID, []byte(ibctesting.InvalidID))
				s.Require().NoError(err)
				// ====
				expErr = true
			},
		},
		{
			name: "failure: invalid calldata",
			malleate: func() {
				calldata = []byte(ibctesting.InvalidID)
				expErr = true
			},
		},
		{
			name: "failure: invalid header update",
			malleate: func() {
				clientID := ibctesting.FirstClientID
				// == construct update header ==
				// 1. Update chain B to have new header
				s.chainB.Coordinator.CommitBlock(s.chainB, s.chainA)
				// 2. Construct update header
				trustedHeight := s.chainA.App.(*evmd.EVMD).IBCKeeper.ClientKeeper.GetClientLatestHeight(
					s.chainA.GetContext(),
					clientID,
				)
				header, err := s.pathBToA.EndpointA.Chain.IBCClientHeader(s.pathBToA.EndpointA.Chain.LatestCommittedHeader, trustedHeight)
				s.Require().NoError(err)

				// modify header to be invalid
				header.Header.Time = header.Header.Time.Add(10 * time.Second)

				anyHeader, err := clienttypes.PackClientMessage(header)
				s.Require().NoError(err)

				updateBz, err := anyHeader.Marshal()
				s.Require().NoError(err)

				calldata, err = s.chainAPrecompile.Pack(ics02.UpdateClientMethod, clientID, updateBz)
				s.Require().NoError(err)
				// ====

				expErr = true
			},
		},
		{
			name: "failure: relayer not in allowlist",
			malleate: func() {
				clientID := ibctesting.FirstClientID
				// restrict the client to a relayer that is not the tx sender
				allowedRelayer := sdk.AccAddress("allowed-relayer-address")
				evmAppA := s.chainA.App.(*evmd.EVMD)
				evmAppA.IBCKeeper.ClientV2Keeper.SetConfig(
					s.chainA.GetContext(),
					clientID,
					clientv2types.NewConfig(allowedRelayer.String()),
				)

				// == construct update header ==
				s.chainB.Coordinator.CommitBlock(s.chainB, s.chainA)
				trustedHeight := evmAppA.IBCKeeper.ClientKeeper.GetClientLatestHeight(
					s.chainA.GetContext(),
					clientID,
				)
				header, err := s.pathBToA.EndpointA.Chain.IBCClientHeader(s.pathBToA.EndpointA.Chain.LatestCommittedHeader, trustedHeight)
				s.Require().NoError(err)

				anyHeader, err := clienttypes.PackClientMessage(header)
				s.Require().NoError(err)

				updateBz, err := anyHeader.Marshal()
				s.Require().NoError(err)

				calldata, err = s.chainAPrecompile.Pack(ics02.UpdateClientMethod, clientID, updateBz)
				s.Require().NoError(err)
				// ====

				expErr = true
			},
		},
	}

	for _, tc := range testCases {
		s.Run(tc.name, func() {
			// == reset test state ==
			s.SetupTest()

			expResult = 0
			expErr = false
			calldata = nil
			// ====

			senderIdx := 1
			senderAccount := s.chainA.SenderAccounts[senderIdx]

			// setup
			tc.malleate()

			_, _, resp, err := s.chainA.SendEvmTx(senderAccount, senderIdx, s.chainAPrecompile.Address(), big.NewInt(0), calldata, 500_000)
			if expErr {
				s.Require().Error(err)
				return
			}
			if err != nil {
				s.FailNow("failed to send tx", "error: %v", err, "vmerror: %v", resp.VmError)
			}

			// decode result
			out, err := s.chainAPrecompile.Unpack(ics02.UpdateClientMethod, resp.Ret)
			s.Require().NoError(err)

			res, ok := out[0].(uint8)
			s.Require().True(ok)
			s.Require().Equal(expResult, res)
		})
	}
}

func (s *ICS02ClientTestSuite) TestVerifyMembership() {
	var (
		calldata  []byte
		expErr    bool
		expResult *big.Int
	)

	testCases := []struct {
		name     string
		malleate func()
	}{
		{
			name: "success: prove membership of clientState",
			malleate: func() {
				clientID := ibctesting.FirstClientID
				trustedHeight := s.chainA.App.(*evmd.EVMD).IBCKeeper.ClientKeeper.GetClientLatestHeight(
					s.chainA.GetContext(),
					clientID,
				)

				clientKey := ibchost.FullClientStateKey(clientID)
				clientProof, proofHeight := s.pathBToA.EndpointA.QueryProofAtHeight(clientKey, trustedHeight.RevisionHeight)

				// get pure value from chain B
				res, err := s.chainB.App.Query(
					s.chainB.GetContext().Context(),
					&abci.RequestQuery{
						Path:   fmt.Sprintf("store/%s/key", ibcexported.StoreKey),
						Height: int64(trustedHeight.RevisionHeight - 1), //nolint:gosec
						Data:   clientKey,
					})
				s.Require().NoError(err)
				value := res.Value

				pathBz := [][]byte{[]byte(ibcexported.StoreKey), clientKey}
				calldata, err = s.chainAPrecompile.Pack(ics02.VerifyMembershipMethod,
					clientID,
					clientProof,
					trustedHeight,
					pathBz,
					value,
				)
				s.Require().NoError(err)

				timestampNano, err := s.chainA.App.(*evmd.EVMD).IBCKeeper.ClientKeeper.GetClientTimestampAtHeight(s.chainA.GetContext(), clientID, proofHeight)
				s.Require().NoError(err)

				expResult = big.NewInt(int64(timestampNano / 1_000_000_000)) //nolint:gosec

				// verify membership on-chain to ensure proof is valid
				path := commitmenttypesv2.NewMerklePath(pathBz...)
				err = s.chainA.App.(*evmd.EVMD).IBCKeeper.ClientKeeper.VerifyMembership(
					s.chainA.GetContext(),
					clientID,
					proofHeight,
					0,
					0,
					clientProof,
					path,
					value,
				)
				s.Require().NoError(err)
			},
		},
		{
			name: "failure: pass non-membership proof as membership proof",
			malleate: func() {
				existingClientID := ibctesting.FirstClientID
				missingClientID := ibctesting.SecondClientID // NOTE: use a non-existent client ID
				trustedHeight := s.chainA.App.(*evmd.EVMD).IBCKeeper.ClientKeeper.GetClientLatestHeight(
					s.chainA.GetContext(),
					existingClientID,
				)

				clientKey := ibchost.FullClientStateKey(missingClientID)
				clientProof, _ := s.pathBToA.EndpointA.QueryProofAtHeight(clientKey, trustedHeight.RevisionHeight)

				// get pure value from chain B (for the existing client)
				res, err := s.chainB.App.Query(
					s.chainB.GetContext().Context(),
					&abci.RequestQuery{
						Path:   fmt.Sprintf("store/%s/key", ibcexported.StoreKey),
						Height: int64(trustedHeight.RevisionHeight - 1), //nolint:gosec
						Data:   ibchost.FullClientStateKey(existingClientID),
					})
				s.Require().NoError(err)
				value := res.Value

				pathBz := [][]byte{[]byte(ibcexported.StoreKey), clientKey}
				calldata, err = s.chainAPrecompile.Pack(ics02.VerifyMembershipMethod,
					existingClientID,
					clientProof,
					trustedHeight,
					pathBz,
					value,
				)
				s.Require().NoError(err)

				expErr = true
			},
		},
		{
			name: "failure: invalid client ID",
			malleate: func() {
				clientID := ibctesting.FirstClientID
				trustedHeight := s.chainA.App.(*evmd.EVMD).IBCKeeper.ClientKeeper.GetClientLatestHeight(
					s.chainA.GetContext(),
					clientID,
				)

				clientKey := ibchost.FullClientStateKey(clientID)
				clientProof, _ := s.pathBToA.EndpointA.QueryProofAtHeight(clientKey, trustedHeight.RevisionHeight)

				// get pure value from chain B
				res, err := s.chainB.App.Query(
					s.chainB.GetContext().Context(),
					&abci.RequestQuery{
						Path:   fmt.Sprintf("store/%s/key", ibcexported.StoreKey),
						Height: int64(trustedHeight.RevisionHeight - 1), //nolint:gosec
						Data:   clientKey,
					})
				s.Require().NoError(err)
				value := res.Value

				pathBz := [][]byte{[]byte(ibcexported.StoreKey), clientKey}
				calldata, err = s.chainAPrecompile.Pack(ics02.VerifyMembershipMethod,
					ibctesting.InvalidID, // use invalid client ID
					clientProof,
					trustedHeight,
					pathBz,
					value,
				)
				s.Require().NoError(err)

				expErr = true
			},
		},
		{
			name: "failure: invalid proof",
			malleate: func() {
				clientID := ibctesting.FirstClientID
				trustedHeight := s.chainA.App.(*evmd.EVMD).IBCKeeper.ClientKeeper.GetClientLatestHeight(
					s.chainA.GetContext(),
					clientID,
				)

				clientKey := ibchost.FullClientStateKey(clientID)
				// get pure value from chain B
				res, err := s.chainB.App.Query(
					s.chainB.GetContext().Context(),
					&abci.RequestQuery{
						Path:   fmt.Sprintf("store/%s/key", ibcexported.StoreKey),
						Height: int64(trustedHeight.RevisionHeight - 1), //nolint:gosec
						Data:   clientKey,
					})
				s.Require().NoError(err)
				value := res.Value

				pathBz := [][]byte{[]byte(ibcexported.StoreKey), clientKey}
				calldata, err = s.chainAPrecompile.Pack(ics02.VerifyMembershipMethod,
					clientID,
					[]byte(ibctesting.InvalidID), // use invalid client proof
					trustedHeight,
					pathBz,
					value,
				)
				s.Require().NoError(err)

				expErr = true
			},
		},
		{
			name: "failure: invalid height",
			malleate: func() {
				clientID := ibctesting.FirstClientID
				trustedHeight := s.chainA.App.(*evmd.EVMD).IBCKeeper.ClientKeeper.GetClientLatestHeight(
					s.chainA.GetContext(),
					clientID,
				)

				clientKey := ibchost.FullClientStateKey(clientID)
				clientProof, _ := s.pathBToA.EndpointA.QueryProofAtHeight(clientKey, trustedHeight.RevisionHeight)

				// get pure value from chain B
				res, err := s.chainB.App.Query(
					s.chainB.GetContext().Context(),
					&abci.RequestQuery{
						Path:   fmt.Sprintf("store/%s/key", ibcexported.StoreKey),
						Height: int64(trustedHeight.RevisionHeight - 1), //nolint:gosec
						Data:   clientKey,
					})
				s.Require().NoError(err)
				value := res.Value

				pathBz := [][]byte{[]byte(ibcexported.StoreKey), clientKey}
				calldata, err = s.chainAPrecompile.Pack(ics02.VerifyMembershipMethod,
					clientID,
					clientProof,
					clienttypes.NewHeight(69, 420), // use invalid height
					pathBz,
					value,
				)
				s.Require().NoError(err)

				expErr = true
			},
		},
		{
			name: "failure: invalid path",
			malleate: func() {
				clientID := ibctesting.FirstClientID
				trustedHeight := s.chainA.App.(*evmd.EVMD).IBCKeeper.ClientKeeper.GetClientLatestHeight(
					s.chainA.GetContext(),
					clientID,
				)

				clientKey := ibchost.FullClientStateKey(clientID)
				clientProof, _ := s.pathBToA.EndpointA.QueryProofAtHeight(clientKey, trustedHeight.RevisionHeight)

				// get pure value from chain B
				res, err := s.chainB.App.Query(
					s.chainB.GetContext().Context(),
					&abci.RequestQuery{
						Path:   fmt.Sprintf("store/%s/key", ibcexported.StoreKey),
						Height: int64(trustedHeight.RevisionHeight - 1), //nolint:gosec
						Data:   clientKey,
					})
				s.Require().NoError(err)
				value := res.Value

				pathBz := [][]byte{[]byte(ibctesting.InvalidID), clientKey} // use invalid path
				calldata, err = s.chainAPrecompile.Pack(ics02.VerifyMembershipMethod,
					clientID,
					clientProof,
					trustedHeight,
					pathBz,
					value,
				)
				s.Require().NoError(err)

				expErr = true
			},
		},
		{
			name: "failure: invalid value",
			malleate: func() {
				clientID := ibctesting.FirstClientID
				trustedHeight := s.chainA.App.(*evmd.EVMD).IBCKeeper.ClientKeeper.GetClientLatestHeight(
					s.chainA.GetContext(),
					clientID,
				)

				clientKey := ibchost.FullClientStateKey(clientID)
				clientProof, _ := s.pathBToA.EndpointA.QueryProofAtHeight(clientKey, trustedHeight.RevisionHeight)

				pathBz := [][]byte{[]byte(ibcexported.StoreKey), clientKey}
				var err error
				calldata, err = s.chainAPrecompile.Pack(ics02.VerifyMembershipMethod,
					clientID,
					clientProof,
					trustedHeight,
					pathBz,
					[]byte(ibctesting.InvalidID), // use invalid value
				)
				s.Require().NoError(err)

				expErr = true
			},
		},
		{
			name: "failure: invalid calldata",
			malleate: func() {
				calldata = []byte(ibctesting.InvalidID)
				expErr = true
			},
		},
	}

	for _, tc := range testCases {
		s.Run(tc.name, func() {
			// == reset test state ==
			s.SetupTest()

			expErr = false
			calldata = nil
			// ====

			senderIdx := 1
			senderAccount := s.chainA.SenderAccounts[senderIdx]

			// setup
			tc.malleate()

			_, _, resp, err := s.chainA.SendEvmTx(senderAccount, senderIdx, s.chainAPrecompile.Address(), big.NewInt(0), calldata, 100_000)
			if expErr {
				s.Require().Error(err)
				return
			}
			s.Require().NoError(err)

			// decode result
			out, err := s.chainAPrecompile.Unpack(ics02.VerifyMembershipMethod, resp.Ret)
			s.Require().NoError(err)

			res, ok := out[0].(*big.Int)
			s.Require().True(ok)
			s.Require().Equal(expResult, res)
		})
	}
}

func (s *ICS02ClientTestSuite) TestVerifyNonMembership() {
	var (
		calldata  []byte
		expErr    bool
		expResult *big.Int
	)

	testCases := []struct {
		name     string
		malleate func()
	}{
		{
			name: "success: prove non-membership of clientState",
			malleate: func() {
				existingClientID := ibctesting.FirstClientID
				missingClientID := ibctesting.SecondClientID // NOTE: use a non-existent client ID
				trustedHeight := s.chainA.App.(*evmd.EVMD).IBCKeeper.ClientKeeper.GetClientLatestHeight(
					s.chainA.GetContext(),
					existingClientID,
				)

				clientKey := ibchost.FullClientStateKey(missingClientID)
				clientProof, proofHeight := s.pathBToA.EndpointA.QueryProofAtHeight(clientKey, trustedHeight.RevisionHeight)

				pathBz := [][]byte{[]byte(ibcexported.StoreKey), clientKey}
				var err error
				calldata, err = s.chainAPrecompile.Pack(ics02.VerifyNonMembershipMethod,
					existingClientID,
					clientProof,
					trustedHeight,
					pathBz,
				)
				s.Require().NoError(err)

				timestampNano, err := s.chainA.App.(*evmd.EVMD).IBCKeeper.ClientKeeper.GetClientTimestampAtHeight(s.chainA.GetContext(), existingClientID, proofHeight)
				s.Require().NoError(err)

				expResult = big.NewInt(int64(timestampNano / 1_000_000_000)) //nolint:gosec

				// verify non-membership on-chain to ensure proof is valid
				path := commitmenttypesv2.NewMerklePath(pathBz...)
				err = s.chainA.App.(*evmd.EVMD).IBCKeeper.ClientKeeper.VerifyNonMembership(
					s.chainA.GetContext(),
					existingClientID,
					proofHeight,
					0,
					0,
					clientProof,
					path,
				)
				s.Require().NoError(err)
			},
		},
		{
			name: "failure: pass membership proof as non-membership proof",
			malleate: func() {
				clientID := ibctesting.FirstClientID
				trustedHeight := s.chainA.App.(*evmd.EVMD).IBCKeeper.ClientKeeper.GetClientLatestHeight(
					s.chainA.GetContext(),
					clientID,
				)

				clientKey := ibchost.FullClientStateKey(clientID)
				clientProof, _ := s.pathBToA.EndpointA.QueryProofAtHeight(clientKey, trustedHeight.RevisionHeight)

				pathBz := [][]byte{[]byte(ibcexported.StoreKey), clientKey}
				var err error
				calldata, err = s.chainAPrecompile.Pack(ics02.VerifyNonMembershipMethod,
					clientID,
					clientProof,
					trustedHeight,
					pathBz,
				)
				s.Require().NoError(err)

				expErr = true
			},
		},
		{
			name: "failure: invalid client ID",
			malleate: func() {
				existingClientID := ibctesting.FirstClientID
				missingClientID := ibctesting.SecondClientID // NOTE: use a non-existent client ID
				trustedHeight := s.chainA.App.(*evmd.EVMD).IBCKeeper.ClientKeeper.GetClientLatestHeight(
					s.chainA.GetContext(),
					existingClientID,
				)

				clientKey := ibchost.FullClientStateKey(missingClientID)
				clientProof, _ := s.pathBToA.EndpointA.QueryProofAtHeight(clientKey, trustedHeight.RevisionHeight)

				pathBz := [][]byte{[]byte(ibcexported.StoreKey), clientKey}
				var err error
				calldata, err = s.chainAPrecompile.Pack(ics02.VerifyNonMembershipMethod,
					ibctesting.InvalidID, // use invalid client ID
					clientProof,
					trustedHeight,
					pathBz,
				)
				s.Require().NoError(err)

				expErr = true
			},
		},
		{
			name: "failure: invalid proof",
			malleate: func() {
				existingClientID := ibctesting.FirstClientID
				missingClientID := ibctesting.SecondClientID // NOTE: use a non-existent client ID
				trustedHeight := s.chainA.App.(*evmd.EVMD).IBCKeeper.ClientKeeper.GetClientLatestHeight(
					s.chainA.GetContext(),
					existingClientID,
				)

				clientKey := ibchost.FullClientStateKey(missingClientID)
				pathBz := [][]byte{[]byte(ibcexported.StoreKey), clientKey}
				var err error
				calldata, err = s.chainAPrecompile.Pack(ics02.VerifyNonMembershipMethod,
					existingClientID,
					[]byte(ibctesting.InvalidID), // use invalid client proof
					trustedHeight,
					pathBz,
				)
				s.Require().NoError(err)

				expErr = true
			},
		},
		{
			name: "failure: invalid height",
			malleate: func() {
				existingClientID := ibctesting.FirstClientID
				missingClientID := ibctesting.SecondClientID // NOTE: use a non-existent client ID
				trustedHeight := s.chainA.App.(*evmd.EVMD).IBCKeeper.ClientKeeper.GetClientLatestHeight(
					s.chainA.GetContext(),
					existingClientID,
				)

				clientKey := ibchost.FullClientStateKey(missingClientID)
				clientProof, _ := s.pathBToA.EndpointA.QueryProofAtHeight(clientKey, trustedHeight.RevisionHeight)

				pathBz := [][]byte{[]byte(ibcexported.StoreKey), clientKey}
				var err error
				calldata, err = s.chainAPrecompile.Pack(ics02.VerifyNonMembershipMethod,
					existingClientID,
					clientProof,
					clienttypes.NewHeight(69, 420), // use invalid height
					pathBz,
				)
				s.Require().NoError(err)

				expErr = true
			},
		},
		{
			name: "failure: invalid path",
			malleate: func() {
				existingClientID := ibctesting.FirstClientID
				missingClientID := ibctesting.SecondClientID // NOTE: use a non-existent client ID
				trustedHeight := s.chainA.App.(*evmd.EVMD).IBCKeeper.ClientKeeper.GetClientLatestHeight(
					s.chainA.GetContext(),
					existingClientID,
				)

				clientKey := ibchost.FullClientStateKey(missingClientID)
				clientProof, _ := s.pathBToA.EndpointA.QueryProofAtHeight(clientKey, trustedHeight.RevisionHeight)

				pathBz := [][]byte{[]byte(ibctesting.InvalidID), clientKey} // use invalid path
				var err error
				calldata, err = s.chainAPrecompile.Pack(ics02.VerifyNonMembershipMethod,
					existingClientID,
					clientProof,
					trustedHeight,
					pathBz,
				)
				s.Require().NoError(err)

				expErr = true
			},
		},
	}

	for _, tc := range testCases {
		s.Run(tc.name, func() {
			// == reset test state ==
			s.SetupTest()

			expErr = false
			calldata = nil
			// ====

			senderIdx := 1
			senderAccount := s.chainA.SenderAccounts[senderIdx]

			// setup
			tc.malleate()

			_, _, resp, err := s.chainA.SendEvmTx(senderAccount, senderIdx, s.chainAPrecompile.Address(), big.NewInt(0), calldata, 100_000)
			if expErr {
				s.Require().Error(err)
				return
			}
			s.Require().NoError(err)

			// decode result
			out, err := s.chainAPrecompile.Unpack(ics02.VerifyNonMembershipMethod, resp.Ret)
			s.Require().NoError(err)

			res, ok := out[0].(*big.Int)
			s.Require().True(ok)
			s.Require().Equal(expResult, res)
		})
	}
}

func (s *ICS02ClientTestSuite) TestFalseMisbehaviourClientFreezeAttack() {
	clientID := ibctesting.FirstClientID
	evmAppA := s.chainA.App.(*evmd.EVMD)

	// ---------------------------------------------------------------
	// Step 1: Record the current trusted height (the client's latest
	// consensus state) and the trusted validators at that height.
	// ---------------------------------------------------------------
	trustedHeight := evmAppA.IBCKeeper.ClientKeeper.GetClientLatestHeight(
		s.chainA.GetContext(), clientID,
	)
	trustedVals, ok := s.chainB.TrustedValidators[trustedHeight.RevisionHeight]
	s.Require().True(ok, "must have trusted validators at the client's latest height")

	// ---------------------------------------------------------------
	// Step 2: Create Header 1 at height H (= trustedHeight + 1).
	// This is a perfectly legitimate header from chainB, signed by
	// chainB's current validator set.
	// ---------------------------------------------------------------
	heightH := int64(trustedHeight.RevisionHeight) + 1
	timeH := s.chainB.ProposedHeader.Time.Add(1 * time.Minute)

	header1 := s.chainB.CreateTMClientHeader(
		s.chainB.ChainID,
		heightH,
		clienttypes.Height(trustedHeight),
		timeH,
		s.chainB.Vals,
		s.chainB.NextVals,
		trustedVals,
		s.chainB.Signers,
	)

	// ---------------------------------------------------------------
	// Step 3: Create Header 2 at height H+1 (higher than Header 1)
	// with a later timestamp (normal BFT monotonic time).
	// Both headers reference the same trustedHeight.
	// ---------------------------------------------------------------
	heightH1 := heightH + 1
	timeH1 := timeH.Add(1 * time.Minute) // later time for higher height (normal)

	header2 := s.chainB.CreateTMClientHeader(
		s.chainB.ChainID,
		heightH1,
		clienttypes.Height(trustedHeight),
		timeH1,
		s.chainB.Vals,
		s.chainB.NextVals,
		trustedVals,
		s.chainB.Signers,
	)

	// ---------------------------------------------------------------
	// Step 4: Build the Misbehaviour with REVERSED ordering.
	//
	// Header1 = header at height H   (LOWER)
	// Header2 = header at height H+1 (HIGHER)
	//
	// ValidateBasic() requires Header1.Height >= Header2.Height.
	// Here Header1.Height < Header2.Height -- invalid ordering.
	// ---------------------------------------------------------------
	misbehaviour := &ibctm.Misbehaviour{
		ClientId: clientID,
		Header1:  header1, // height H   (lower)
		Header2:  header2, // height H+1 (higher)
	}

	// ---------------------------------------------------------------
	// Step 5: Serialize the misbehaviour as protobuf Any and marshal
	// to bytes, exactly as the precompile will receive it.
	// ---------------------------------------------------------------
	anyMisbehaviour, err := clienttypes.PackClientMessage(misbehaviour)
	s.Require().NoError(err)

	updateBz, err := anyMisbehaviour.Marshal()
	s.Require().NoError(err)

	// ABI-encode the precompile call
	calldata, err := s.chainAPrecompile.Pack(
		ics02.UpdateClientMethod, clientID, updateBz,
	)
	s.Require().NoError(err)

	// ---------------------------------------------------------------
	// Step 6: Submit via an EVM transaction to the ICS02 precompile.
	// The precompile deserializes the bytes and calls
	// keeper.UpdateClient WITHOUT calling ValidateBasic().
	// ---------------------------------------------------------------
	senderIdx := 1
	senderAccount := s.chainA.SenderAccounts[senderIdx]

	_, _, _, err = s.chainA.SendEvmTx(
		senderAccount, senderIdx,
		s.chainAPrecompile.Address(),
		big.NewInt(0),
		calldata,
		200_000,
	)

	// ---------------------------------------------------------------
	// Step 7: Assert the attack failed.
	// ---------------------------------------------------------------
	s.Require().Error(err, "ValidateBasic error should be returned by precompile")

	// ---------------------------------------------------------------
	// Step 8: Assert the client is still active (not frozen).
	// ---------------------------------------------------------------
	status := evmAppA.IBCKeeper.ClientKeeper.GetClientStatus(
		s.chainA.GetContext(), clientID,
	)
	s.Require().Equal(ibcexported.Active, status,
		"client must be active after the failed attack")
}

// TestVerifyLocalhostInvalidPath checks that verifyMembership and
// verifyNonMembership revert, instead of panicking, when the localhost client
// would read an empty or oversized key from the store.
func (s *ICS02ClientTestSuite) TestVerifyLocalhostInvalidPath() {
	proofHeight := clienttypes.NewHeight(0, 1)
	prefix := []byte(ibcexported.StoreKey)

	testCases := []struct {
		name string
		key  []byte
	}{
		{name: "empty key", key: []byte{}},
		{name: "oversized key", key: make([]byte, storetypes.MaxKeyLength+1)},
	}

	for _, tc := range testCases {
		for _, method := range []string{ics02.VerifyMembershipMethod, ics02.VerifyNonMembershipMethod} {
			s.Run(method+" "+tc.name, func() {
				s.SetupTest()

				args := []interface{}{ibcexported.LocalhostClientID, localhost.SentinelProof, proofHeight, [][]byte{prefix, tc.key}}
				if method == ics02.VerifyMembershipMethod {
					args = append(args, []byte{0x01})
				}
				calldata, err := s.chainAPrecompile.Pack(method, args...)
				s.Require().NoError(err)

				senderIdx := 1
				senderAccount := s.chainA.SenderAccounts[senderIdx]
				txResult, _, resp, err := s.chainA.SendEvmTx(senderAccount, senderIdx, s.chainAPrecompile.Address(), big.NewInt(0), calldata, 10_000_000)
				s.Require().Zero(txResult.Code, txResult.Log)
				s.Require().ErrorIs(err, evmtypes.ErrVMExecution)
				reason, err := abi.UnpackRevert(resp.Ret)
				s.Require().NoError(err)
				s.Require().Contains(reason, ibchost.ErrInvalidPath.Error())
			})
		}
	}

	s.Run("success: localhost non-membership of a missing key", func() {
		s.SetupTest()

		calldata, err := s.chainAPrecompile.Pack(
			ics02.VerifyNonMembershipMethod,
			ibcexported.LocalhostClientID,
			localhost.SentinelProof,
			proofHeight,
			[][]byte{prefix, ibchost.FullClientStateKey(ibctesting.SecondClientID)},
		)
		s.Require().NoError(err)

		senderIdx := 1
		senderAccount := s.chainA.SenderAccounts[senderIdx]
		_, _, _, err = s.chainA.SendEvmTx(senderAccount, senderIdx, s.chainAPrecompile.Address(), big.NewInt(0), calldata, 100_000)
		s.Require().NoError(err)
	})
}

func TestICS02ClientTestSuite(t *testing.T) {
	suite.Run(t, new(ICS02ClientTestSuite))
}
