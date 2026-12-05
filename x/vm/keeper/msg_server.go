package keeper

import (
	"bytes"
	"context"
	"encoding/hex"
	"fmt"
	"strconv"

	"github.com/hashicorp/go-metrics"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/trace"

	cmttypes "github.com/cometbft/cometbft/types"

	evmtrace "github.com/cosmos/evm/trace"
	"github.com/cosmos/evm/x/vm/types"

	errorsmod "cosmossdk.io/errors"
	"cosmossdk.io/math"

	"github.com/cosmos/cosmos-sdk/telemetry"
	sdk "github.com/cosmos/cosmos-sdk/types"
	errortypes "github.com/cosmos/cosmos-sdk/types/errors"
)

var _ types.MsgServer = &Keeper{}

// EthereumTx implements the gRPC MsgServer interface. It receives a transaction which is then
// executed (i.e applied) against the go-ethereum EVM. The provided SDK Context is set to the Keeper
// so that it can implements and call the StateDB methods without receiving it as a function
// parameter.
func (k *Keeper) EthereumTx(goCtx context.Context, msg *types.MsgEthereumTx) (_ *types.MsgEthereumTxResponse, err error) {
	goCtx, span := tracer.Start(goCtx, "EthereumTx", trace.WithAttributes(
		attribute.String("tx_hash", msg.Hash().Hex()),
	))
	defer func() { evmtrace.EndSpanErr(span, err) }()
	ctx := sdk.UnwrapSDKContext(goCtx)

	tx := msg.AsTransaction()

	if err := k.requireAnteVerifiedSender(ctx, msg); err != nil {
		return nil, err
	}

	labels := []metrics.Label{
		telemetry.NewLabel("tx_type", fmt.Sprintf("%d", tx.Type())),
	}
	if tx.To() == nil {
		labels = append(labels, telemetry.NewLabel("execution", "create"))
	} else {
		labels = append(labels, telemetry.NewLabel("execution", "call"))
	}

	response, err := k.ApplyTransaction(ctx, msg.AsTransaction())
	if err != nil {
		return nil, errorsmod.Wrap(err, "failed to apply transaction")
	}

	defer func() {
		telemetry.IncrCounterWithLabels(
			[]string{"tx", "msg", "ethereum_tx", "total"},
			1,
			labels,
		)

		if response.GasUsed != 0 {
			telemetry.IncrCounterWithLabels(
				[]string{"tx", "msg", "ethereum_tx", "gas_used", "total"},
				float32(response.GasUsed),
				labels,
			)

			// Observe which users define a gas limit >> gas used. Note, that
			// gas_limit and gas_used are always > 0
			gasLimit := math.LegacyNewDec(int64(tx.Gas()))                        //#nosec G115 -- int overflow is not a concern here -- tx gas is not going to exceed int64 max value
			gasRatio, err := gasLimit.QuoInt64(int64(response.GasUsed)).Float64() //#nosec G115 -- int overflow is not a concern here -- gas used is not going to exceed int64 max value
			if err == nil {
				telemetry.SetGaugeWithLabels(
					[]string{"tx", "msg", "ethereum_tx", "gas_limit", "per", "gas_used"},
					float32(gasRatio),
					labels,
				)
			}
		}
	}()

	attrs := []sdk.Attribute{
		sdk.NewAttribute(sdk.AttributeKeyAmount, tx.Value().String()),
		// add event for ethereum transaction hash format
		sdk.NewAttribute(types.AttributeKeyEthereumTxHash, response.Hash),
		// add event for eth tx gas used, we can't get it from cosmos tx result when it contains multiple eth tx msgs.
		sdk.NewAttribute(types.AttributeKeyTxGasUsed, strconv.FormatUint(response.GasUsed, 10)),
	}

	if len(ctx.TxBytes()) > 0 {
		// add event for CometBFT transaction hash format
		hash := cmttypes.Tx(ctx.TxBytes()).Hash()
		attrs = append(attrs, sdk.NewAttribute(types.AttributeKeyTxHash, hex.EncodeToString(hash)))
	}

	if to := tx.To(); to != nil {
		attrs = append(attrs, sdk.NewAttribute(types.AttributeKeyRecipient, to.Hex()))
	}

	if response.Failed() {
		attrs = append(attrs, sdk.NewAttribute(types.AttributeKeyEthereumTxFailed, response.VmError))
	}

	// emit events
	ctx.EventManager().EmitEvents(sdk.Events{
		sdk.NewEvent(
			types.EventTypeEthereumTx,
			attrs...,
		),
		sdk.NewEvent(
			sdk.EventTypeMessage,
			sdk.NewAttribute(sdk.AttributeKeyModule, types.AttributeValueCategory),
			sdk.NewAttribute(sdk.AttributeKeySender, types.HexAddress(msg.From)),
			sdk.NewAttribute(types.AttributeKeyTxType, fmt.Sprintf("%d", tx.Type())),
		),
	})

	return response, nil
}

// requireAnteVerifiedSender returns an error unless the EVM ante handler
// verified and charged the given message for its From address.
func (k *Keeper) requireAnteVerifiedSender(ctx sdk.Context, ethereumTxMsg *types.MsgEthereumTx) error {
	// Signature, nonce and fee are only checked by the EVM ante handler, which
	// does not run for messages dispatched by another message (authz, gov,
	// interchain accounts, ...). Those arrive here without a record.
	verifiedSender, wasAnteVerified := k.ConsumeAnteVerifiedSender(ctx, ethereumTxMsg.Hash())
	if !wasAnteVerified {
		return errorsmod.Wrap(
			errortypes.ErrUnauthorized,
			"MsgEthereumTx is only executable as the single message of an Ethereum tx and cannot be dispatched by another message",
		)
	}

	// The tx hash does not cover From, so the record alone does not vouch for
	// the From address other modules use as the signer of this message.
	if !bytes.Equal(ethereumTxMsg.From, verifiedSender.Bytes()) {
		return errorsmod.Wrapf(
			errortypes.ErrorInvalidSigner,
			"sender 0x%x is not the sender %s verified by the ante handler",
			ethereumTxMsg.From, verifiedSender.Hex(),
		)
	}

	return nil
}

// UpdateParams implements the gRPC MsgServer interface. When an UpdateParams
// proposal passes, it updates the module parameters. The update can only be
// performed if the requested authority is the Cosmos SDK governance module
// account.
func (k *Keeper) UpdateParams(goCtx context.Context, req *types.MsgUpdateParams) (_ *types.MsgUpdateParamsResponse, err error) {
	ctx := sdk.UnwrapSDKContext(goCtx)
	ctx, span := ctx.StartSpan(tracer, "UpdateParams", trace.WithAttributes(
		attribute.String("authority", req.Authority),
		attribute.String("params", req.Params.String()),
	))
	defer func() { evmtrace.EndSpanErr(span, err) }()

	if err := sdk.ValidateAuthority(ctx, k.authority.String(), req.Authority); err != nil {
		return nil, err
	}

	oldWindow := historyServeWindow(k.GetParams(ctx))
	if err := k.SetParams(ctx, req.Params); err != nil {
		return nil, err
	}
	k.reindexHeaderHashes(ctx, oldWindow, historyServeWindow(req.Params))

	return &types.MsgUpdateParamsResponse{}, nil
}

// RegisterPreinstalls implements the gRPC MsgServer interface. When a RegisterPreinstalls
// proposal passes, it creates the preinstalls. The registration can only be
// performed if the requested authority is the Cosmos SDK governance module
// account.
func (k *Keeper) RegisterPreinstalls(goCtx context.Context, req *types.MsgRegisterPreinstalls) (
	_ *types.MsgRegisterPreinstallsResponse, err error,
) {
	ctx := sdk.UnwrapSDKContext(goCtx)
	ctx, span := ctx.StartSpan(tracer, "RegisterPreinstalls", trace.WithAttributes(
		attribute.String("authority", req.Authority),
	))
	defer func() { evmtrace.EndSpanErr(span, err) }()
	if err := sdk.ValidateAuthority(ctx, k.authority.String(), req.Authority); err != nil {
		return nil, err
	}

	if err := k.AddPreinstalls(ctx, req.Preinstalls); err != nil {
		return nil, err
	}

	return &types.MsgRegisterPreinstallsResponse{}, nil
}
