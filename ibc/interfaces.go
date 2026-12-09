package ibc

import (
	ibctypes "github.com/lfdt-ibc/ibc-go/v11/modules/apps/transfer/types"
	clientv2types "github.com/lfdt-ibc/ibc-go/v11/modules/core/02-client/v2/types"
	ibcexported "github.com/lfdt-ibc/ibc-go/v11/modules/core/exported"

	cmtbytes "github.com/cometbft/cometbft/libs/bytes"

	sdk "github.com/cosmos/cosmos-sdk/types"
)

type TransferKeeper interface {
	GetDenom(ctx sdk.Context, denomHash cmtbytes.HexBytes) (ibctypes.Denom, bool)
}

// ClientV2Keeper defines the subset of the ibc-go v2 client keeper needed to
// enforce the per-client relayer allowlist (AllowedRelayers).
type ClientV2Keeper interface {
	// GetConfig returns the v2 client configuration for the given client ID.
	// An empty configuration means the client is permissionless.
	GetConfig(ctx sdk.Context, clientID string) clientv2types.Config
}

type ClientKeeper interface {
	// VerifyMembership retrieves the light client module for the clientID and verifies the proof of the existence of a key-value pair at a specified height.
	VerifyMembership(ctx sdk.Context, clientID string, height ibcexported.Height, delayTimePeriod uint64, delayBlockPeriod uint64, proof []byte, path ibcexported.Path, value []byte) error
	// VerifyNonMembership retrieves the light client module for the clientID and verifies the absence of a given key at a specified height.
	VerifyNonMembership(ctx sdk.Context, clientID string, height ibcexported.Height, delayTimePeriod uint64, delayBlockPeriod uint64, proof []byte, path ibcexported.Path) error
	// UpdateClient updates the light client state with a new header
	UpdateClient(ctx sdk.Context, clientID string, clientMsg ibcexported.ClientMessage) error
	// GetClientStatus returns the status of a client given the client ID
	GetClientStatus(ctx sdk.Context, clientID string) ibcexported.Status
	// GetClientTimestampAtHeight returns the timestamp for a given height on the client
	// given its client ID and height
	GetClientTimestampAtHeight(ctx sdk.Context, clientID string, height ibcexported.Height) (uint64, error)
	// GetClientState gets a particular client from the store
	GetClientState(ctx sdk.Context, clientID string) (ibcexported.ClientState, bool)
}
