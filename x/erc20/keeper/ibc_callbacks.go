package keeper

import (
	"errors"
	"strings"

	"github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/core"
	"github.com/hashicorp/go-metrics"
	transfertypes "github.com/lfdt-ibc/ibc-go/v11/modules/apps/transfer/types"
	channeltypes "github.com/lfdt-ibc/ibc-go/v11/modules/core/04-channel/types"
	"github.com/lfdt-ibc/ibc-go/v11/modules/core/exported"

	"github.com/cosmos/evm/ibc"
	"github.com/cosmos/evm/x/erc20/types"

	errorsmod "cosmossdk.io/errors"
	"cosmossdk.io/math"

	storetypes "github.com/cosmos/cosmos-sdk/store/v2/types"
	"github.com/cosmos/cosmos-sdk/telemetry"
	sdk "github.com/cosmos/cosmos-sdk/types"
	errortypes "github.com/cosmos/cosmos-sdk/types/errors"
)

// maxRefundConversionGas caps the gas the reconversion of refunded coins may use.
// A reverted EVM call uses up its whole meter, so this is also what a failed
// conversion costs the relayer. It leaves room for a proxied token such as USDC,
// whose reconversion was measured at about 560,000 gas.
const maxRefundConversionGas uint64 = 1_000_000

// refundConversionGasDescriptor names the reconversion of refunded coins in gas
// charges and out-of-gas errors.
const refundConversionGasDescriptor = "convert coin to erc20 from packet"

// OnRecvPacket performs the ICS20 middleware receive callback for automatically
// converting an IBC Coin to their ERC20 representation.
// For the conversion to succeed, the IBC denomination must have previously been
// registered via governance. Note that the native staking denomination (e.g. "aatom"),
// is excluded from the conversion.
//
// CONTRACT: This middleware MUST be executed transfer after the ICS20 OnRecvPacket
// Return acknowledgement and continue with the next layer of the IBC middleware
// stack if:
// - ERC20s are disabled
// - Denomination is native staking token
// - The base denomination is not registered as ERC20
func (k Keeper) OnRecvPacket(
	ctx sdk.Context,
	packet channeltypes.Packet,
	ack exported.Acknowledgement,
) exported.Acknowledgement {
	// If ERC20 module is disabled no-op
	if !k.IsERC20Enabled(ctx) {
		return ack
	}

	var data transfertypes.FungibleTokenPacketData
	if err := transfertypes.ModuleCdc.UnmarshalJSON(packet.GetData(), &data); err != nil {
		// NOTE: shouldn't happen as the packet has already
		// been decoded on ICS20 transfer logic
		err = errorsmod.Wrapf(errortypes.ErrInvalidType, "cannot unmarshal ICS-20 transfer packet data")
		return channeltypes.NewErrorAcknowledgement(err)
	}

	// Parse the transferred denom early to check for early exit conditions
	// before attempting to parse potentially foreign sender addresses (e.g. Penumbra)
	token := transfertypes.Token{
		Denom:  transfertypes.ExtractDenomFromPath(data.Denom),
		Amount: data.Amount,
	}
	coin := ibc.GetReceivedCoin(packet, token)

	// If the coin denom starts with `factory/` then it is a token factory coin, and we should not convert it
	// NOTE: Check https://docs.osmosis.zone/osmosis-core/modules/tokenfactory/ for more information
	if strings.HasPrefix(data.Denom, "factory/") {
		return ack
	}

	// check if the coin is a native staking token
	bondDenom, err := k.stakingKeeper.BondDenom(ctx)
	if err != nil {
		return channeltypes.NewErrorAcknowledgement(err)
	}
	if coin.Denom == bondDenom {
		// no-op, received coin is the staking denomination
		return ack
	}

	// recipient (local chain address): accept hex or local bech32
	recipientBz, err := k.addrCodec.StringToBytes(data.Receiver)
	if err != nil {
		return channeltypes.NewErrorAcknowledgement(errorsmod.Wrap(err, "invalid recipient"))
	}
	recipient := sdk.AccAddress(recipientBz)

	receiverAcc := k.accountKeeper.GetAccount(ctx, recipient)

	// return acknowledgement without conversion if receiver is a module account
	if types.IsModuleAccount(receiverAcc) {
		return ack
	}

	pairID := k.GetTokenPairID(ctx, coin.Denom)
	pair, found := k.GetTokenPair(ctx, pairID)
	switch {
	// Case 1. token pair is not registered and is an IBC Coin
	// by checking the prefix we ensure that only coins not native from this chain are evaluated.
	case !found && strings.HasPrefix(coin.Denom, "ibc/"):
		tokenPair, err := k.RegisterERC20Extension(ctx, coin.Denom)
		if err != nil {
			return channeltypes.NewErrorAcknowledgement(err)
		}

		ctx.EventManager().EmitEvents(
			sdk.Events{
				sdk.NewEvent(
					types.EventTypeRegisterERC20Extension,
					sdk.NewAttribute(types.AttributeCoinSourceChannel, packet.SourceChannel),
					sdk.NewAttribute(types.AttributeKeyERC20Token, tokenPair.Erc20Address),
					sdk.NewAttribute(types.AttributeKeyCosmosCoin, tokenPair.Denom),
				),
			},
		)
		return ack

	// Case 2. native ERC20 token
	case found && pair.IsNativeERC20():
		// Token pair is disabled -> return
		if !pair.Enabled {
			return ack
		}

		pair, err := k.MintingEnabled(ctx, recipient, coin.Denom)
		if err != nil {
			ctx.EventManager().EmitEvent(
				sdk.NewEvent("erc20_callback_failure",
					sdk.NewAttribute(types.TypeMsgConvertCoin, "mint_failure"),
					sdk.NewAttribute(types.AttributeKeyCosmosCoin, coin.Denom),
					sdk.NewAttribute(types.AttributeKeyReceiver, recipient.String()),
				),
			)
			return channeltypes.NewErrorAcknowledgement(err)
		}

		if err := k.ConvertCoinNativeERC20(ctx, pair, coin.Amount, common.BytesToAddress(recipient.Bytes()), recipient, false); err != nil {
			return channeltypes.NewErrorAcknowledgement(err)
		}

		// For now the only case we are interested in adding telemetry is a successful conversion.
		telemetry.IncrCounterWithLabels(
			[]string{types.ModuleName, "ibc", "on_recv", "total"},
			1,
			[]metrics.Label{
				telemetry.NewLabel("denom", coin.Denom),
				telemetry.NewLabel("source_channel", packet.SourceChannel),
				telemetry.NewLabel("source_port", packet.SourcePort),
			},
		)
	}

	return ack
}

// OnAcknowledgementPacket responds to the success or failure of a packet
// acknowledgement written on the receiving chain. If the acknowledgement was a
// success then nothing occurs. If the acknowledgement failed, then the sender
// is refunded and then the IBC Coins are converted to ERC20.
// If the ERC20 conversion fails for whatever reason, such as an attempt to call
// a self-destructed ERC20 contract or an invalid function, OnAcknowledgementPacket
// still succeeds, but the user receives the corresponding bank token from the
// TokenPair instead. A user may then manually re-attempt the conversion.
func (k Keeper) OnAcknowledgementPacket(
	ctx sdk.Context, _ channeltypes.Packet,
	data transfertypes.FungibleTokenPacketData,
	ack channeltypes.Acknowledgement,
) error {
	switch ack.Response.(type) {
	case *channeltypes.Acknowledgement_Error:
		// convert the token from Cosmos Coin to its ERC20 representation
		return k.ConvertCoinToERC20FromPacket(ctx, data)
	default:
		// the acknowledgement succeeded on the receiving chain so nothing needs to
		// be executed and no error needs to be returned
		return nil
	}
}

// OnTimeoutPacket converts the IBC coin to ERC20 after refunding the sender
// since the original packet sent was never received and has been timed out.
// If the ERC20 conversion fails for whatever reason, such as an attempt to call
// a self-destructed ERC20 contract or an invalid function, OnTimeoutPacket still
// succeeds, but the user receives the corresponding bank token from the TokenPair
// instead. A user may then manually re-attempt the conversion.
func (k Keeper) OnTimeoutPacket(ctx sdk.Context, _ channeltypes.Packet, data transfertypes.FungibleTokenPacketData) error {
	return k.ConvertCoinToERC20FromPacket(ctx, data)
}

// ConvertCoinToERC20FromPacket converts the IBC coin to ERC20 after refunding the sender
// This function is only executed when IBC timeout or an Error ACK happens.
func (k Keeper) ConvertCoinToERC20FromPacket(ctx sdk.Context, data transfertypes.FungibleTokenPacketData) error {
	// Sender is local (source) chain address; accept local bech32 or 0x-hex
	senderBz, err := k.addrCodec.StringToBytes(data.Sender)
	if err != nil {
		return err
	}
	sender := sdk.AccAddress(senderBz)

	pairID := k.GetTokenPairID(ctx, data.Denom)
	pair, found := k.GetTokenPair(ctx, pairID)
	if !found {
		// no-op, token pair is not registered
		return nil
	}

	coin := ibc.GetSentCoin(data.Denom, data.Amount)

	switch {

	// Case 1. if pair is native coin -> no-op
	case pair.IsNativeCoin():
		// no-op, received coin is a  native coin
		return nil

	// Case 2. if pair is native ERC20 -> unescrow
	case pair.IsNativeERC20():
		params := k.GetParams(ctx)
		if !params.EnableErc20 || !k.IsDenomRegistered(ctx, coin.Denom) {
			// no-op, ERC20s are disabled or the denom is not registered
			return nil
		}

		// assume that all module accounts on Cosmos EVM need to have their tokens in the
		// IBC representation as opposed to ERC20
		senderAcc := k.accountKeeper.GetAccount(ctx, sender)
		if types.IsModuleAccount(senderAcc) {
			return nil
		}

		conversionGasBudget := min(ctx.GasMeter().GasRemaining(), maxRefundConversionGas)
		transactionCannotFundFullBudget := conversionGasBudget < maxRefundConversionGas

		starvedOfGas, err := k.attemptRefundConversion(ctx, conversionGasBudget, pair, coin.Amount, sender)

		// The relayer sent too little gas, so the transaction fails and can be retried.
		if starvedOfGas && transactionCannotFundFullBudget {
			panic(storetypes.ErrorOutOfGas{Descriptor: refundConversionGasDescriptor})
		}

		// The token failed on a full budget or for a reason other than gas, so the
		// sender keeps the refunded coins.
		if err != nil {
			// We want to record only the failed attempt to reconvert the coins during IBC.
			defer func() {
				telemetry.IncrCounter(1, types.ModuleName, "ibc", "error", "total")
			}()
			ctx.EventManager().EmitEvents(
				sdk.Events{
					sdk.NewEvent(
						types.EventTypeFailedConvertERC20,
						sdk.NewAttribute(types.AttributeCoinSourceChannel, pair.Denom),
						sdk.NewAttribute(types.AttributeKeyERC20Token, pair.Erc20Address),
						sdk.NewAttribute("error", err.Error()),
					),
				},
			)
			return nil
		}
	}

	return nil
}

// attemptRefundConversion tries to convert refunded coins to their ERC20, keeping
// no state change of a failed attempt. It returns the conversion error and whether
// that failure was for lack of gas.
func (k Keeper) attemptRefundConversion(
	ctx sdk.Context,
	conversionGasBudget uint64,
	tokenPair types.TokenPair,
	refundAmount math.Int,
	refundedAccount sdk.AccAddress,
) (starvedOfGas bool, err error) {
	// The conversion runs on a branch of state that is committed only on success.
	// A reverted EVM call uses up its meter's whole limit, so the conversion
	// cannot share the transaction's meter.
	conversionGasMeter := storetypes.NewGasMeter(conversionGasBudget)
	branchCtx, commitBranch := ctx.WithGasMeter(conversionGasMeter).CacheContext()

	// The transaction pays for the attempt whether or not it succeeds. This is
	// registered first so it runs last, after the recover below, on every path.
	defer func() {
		ctx.GasMeter().ConsumeGas(conversionGasMeter.GasConsumedToLimit(), refundConversionGasDescriptor)
	}()

	defer func() {
		recoveredPanic := recover()
		if recoveredPanic == nil {
			return
		}

		// Only the conversion meter running out is a failed conversion.
		outOfGasPanic, isOutOfGasPanic := recoveredPanic.(storetypes.ErrorOutOfGas)
		if !isOutOfGasPanic || !conversionGasMeter.IsOutOfGas() {
			panic(recoveredPanic)
		}

		starvedOfGas = true
		err = errorsmod.Wrapf(errortypes.ErrOutOfGas, "out of gas in location: %s", outOfGasPanic.Descriptor)
	}()

	refundedAddress := common.BytesToAddress(refundedAccount)

	if err = k.ConvertCoinNativeERC20(branchCtx, tokenPair, refundAmount, refundedAddress, refundedAccount, false); err != nil {
		// A refused EVM call returns before using any gas, so the meter alone
		// does not show that it was short of gas.
		return conversionGasMeter.IsOutOfGas() || evmCallRefusedForGas(err), err
	}

	commitBranch()

	return false, nil
}

// evmCallRefusedForGas reports whether the EVM refused to start a call because
// its gas limit was below the call's intrinsic or floor data gas.
func evmCallRefusedForGas(err error) bool {
	return errors.Is(err, core.ErrIntrinsicGas) || errors.Is(err, core.ErrFloorDataGas)
}
