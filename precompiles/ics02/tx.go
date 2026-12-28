package ics02

import (
	"fmt"
	"math"
	"math/big"
	"time"

	"github.com/ethereum/go-ethereum/accounts/abi"
	"github.com/ethereum/go-ethereum/core/vm"

	clienttypes "github.com/cosmos/ibc-go/v11/modules/core/02-client/types"
	commitmenttypesv2 "github.com/cosmos/ibc-go/v11/modules/core/23-commitment/types/v2"
	host "github.com/cosmos/ibc-go/v11/modules/core/24-host"
	ibcerrors "github.com/cosmos/ibc-go/v11/modules/core/errors"
	ibcexported "github.com/cosmos/ibc-go/v11/modules/core/exported"

	errorsmod "cosmossdk.io/errors"

	storetypes "github.com/cosmos/cosmos-sdk/store/v2/types"
	sdk "github.com/cosmos/cosmos-sdk/types"
)

const (
	UpdateClientMethod        = "updateClient"
	VerifyMembershipMethod    = "verifyMembership"
	VerifyNonMembershipMethod = "verifyNonMembership"
)

const (
	UpdateResultSuccess      uint8 = 0
	UpdateResultMisbehaviour uint8 = 1
)

// UpdateClient implements the ICS02 UpdateClient transactions.
func (p *Precompile) UpdateClient(
	ctx sdk.Context,
	contract *vm.Contract,
	_ vm.StateDB,
	method *abi.Method,
	args []interface{},
) ([]byte, error) {
	clientID, updateBz, err := ParseUpdateClientArgs(args)
	if err != nil {
		return nil, err
	}

	if host.ClientIdentifierValidator(clientID) != nil {
		return nil, errorsmod.Wrapf(
			clienttypes.ErrInvalidClient,
			"invalid client ID: %s",
			clientID,
		)
	}

	// Enforce the same per-client relayer allowlist that the SDK msg-server
	// enforces for MsgUpdateClient. An empty AllowedRelayers list keeps the
	// client permissionless.
	if p.clientV2Keeper != nil {
		config := p.clientV2Keeper.GetConfig(ctx, clientID)
		relayer := sdk.AccAddress(contract.Caller().Bytes())
		if !config.IsAllowedRelayer(relayer) {
			return nil, errorsmod.Wrapf(
				ibcerrors.ErrUnauthorized,
				"relayer %s is not authorized to update client %s",
				relayer.String(), clientID,
			)
		}
	}

	clientMsg, err := clienttypes.UnmarshalClientMessage(p.cdc, updateBz)
	if err != nil {
		return nil, err
	}

	// UnmarshalClientMessage returns (nil, nil) for empty bytes or an Any with an
	// empty type URL, so reject that here instead of calling ValidateBasic on nil.
	if clientMsg == nil {
		return nil, errorsmod.Wrap(clienttypes.ErrInvalidClientType, "client message cannot be empty")
	}

	if err := clientMsg.ValidateBasic(); err != nil {
		return nil, err
	}

	if err := p.clientKeeper.UpdateClient(ctx, clientID, clientMsg); err != nil {
		return nil, err
	}

	if p.clientKeeper.GetClientStatus(ctx, clientID) == ibcexported.Frozen {
		return method.Outputs.Pack(UpdateResultMisbehaviour)
	}

	return method.Outputs.Pack(UpdateResultSuccess)
}

// VerifyMembership implements the ICS02 VerifyMembership transactions.
func (p *Precompile) VerifyMembership(
	ctx sdk.Context,
	_ *vm.Contract,
	_ vm.StateDB,
	method *abi.Method,
	args []interface{},
) ([]byte, error) {
	clientID, proof, proofHeight, pathBz, value, err := ParseVerifyMembershipArgs(method, args)
	if err != nil {
		return nil, err
	}

	if host.ClientIdentifierValidator(clientID) != nil {
		return nil, errorsmod.Wrapf(
			clienttypes.ErrInvalidClient,
			"invalid client ID: %s",
			clientID,
		)
	}

	path := commitmenttypesv2.NewMerklePath(pathBz...)
	if err := validateMerklePath(clientID, path); err != nil {
		return nil, err
	}

	if err := p.clientKeeper.VerifyMembership(ctx, clientID, proofHeight, 0, 0, proof, path, value); err != nil {
		return nil, err
	}

	timestampNano, err := p.clientKeeper.GetClientTimestampAtHeight(ctx, clientID, proofHeight)
	if err != nil {
		return nil, err
	}
	// Convert nanoseconds to seconds without overflow.
	if timestampNano > math.MaxInt64 {
		return nil, fmt.Errorf("timestamp in nanoseconds exceeds int64 max value")
	}
	timestampSeconds := time.Unix(0, int64(timestampNano)).Unix()

	return method.Outputs.Pack(big.NewInt(timestampSeconds))
}

// VerifyNonMembership implements the ICS02 VerifyNonMembership transactions.
func (p *Precompile) VerifyNonMembership(
	ctx sdk.Context,
	_ *vm.Contract,
	_ vm.StateDB,
	method *abi.Method,
	args []interface{},
) ([]byte, error) {
	clientID, proof, proofHeight, pathBz, err := ParseVerifyNonMembershipArgs(method, args)
	if err != nil {
		return nil, err
	}

	if host.ClientIdentifierValidator(clientID) != nil {
		return nil, errorsmod.Wrapf(
			clienttypes.ErrInvalidClient,
			"invalid client ID: %s",
			clientID,
		)
	}

	path := commitmenttypesv2.NewMerklePath(pathBz...)
	if err := validateMerklePath(clientID, path); err != nil {
		return nil, err
	}

	if err := p.clientKeeper.VerifyNonMembership(ctx, clientID, proofHeight, 0, 0, proof, path); err != nil {
		return nil, err
	}

	timestampNano, err := p.clientKeeper.GetClientTimestampAtHeight(ctx, clientID, proofHeight)
	if err != nil {
		return nil, err
	}
	// Convert nanoseconds to seconds without overflow.
	if timestampNano > math.MaxInt64 {
		return nil, fmt.Errorf("timestamp in nanoseconds exceeds int64 max value")
	}
	timestampSeconds := time.Unix(0, int64(timestampNano)).Unix()

	return method.Outputs.Pack(big.NewInt(timestampSeconds))
}

// validateMerklePath rejects paths with an empty key, and localhost paths whose
// store key is too long. The localhost client reads the second key straight
// from the store, and the store's AssertValidKey panics on both instead of
// returning an error.
func validateMerklePath(clientID string, path commitmenttypesv2.MerklePath) error {
	if err := path.ValidateAsPath(); err != nil {
		return errorsmod.Wrap(host.ErrInvalidPath, err.Error())
	}

	clientType, _, err := clienttypes.ParseClientIdentifier(clientID)
	if err == nil && clientType == ibcexported.Localhost && len(path.KeyPath) == 2 && len(path.KeyPath[1]) > storetypes.MaxKeyLength {
		return errorsmod.Wrapf(host.ErrInvalidPath, "key exceeds max length %d", storetypes.MaxKeyLength)
	}

	return nil
}
