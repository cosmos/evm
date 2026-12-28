package mempool

import (
	sdk "github.com/cosmos/cosmos-sdk/types"
	sdkerrors "github.com/cosmos/cosmos-sdk/types/errors"
)

// ValidateBasicTxMsgs runs the same stateless message checks that BaseApp's
// runTx performs (validateBasicTxMsgs): the tx must contain at least one
// message and every message implementing sdk.HasValidateBasic must pass
// ValidateBasic.
func ValidateBasicTxMsgs(tx sdk.Tx) error {
	msgs := tx.GetMsgs()
	if len(msgs) == 0 {
		return sdkerrors.ErrInvalidRequest.Wrap("must contain at least one message")
	}

	for _, msg := range msgs {
		m, ok := msg.(sdk.HasValidateBasic)
		if !ok {
			continue
		}

		if err := m.ValidateBasic(); err != nil {
			return err
		}
	}

	return nil
}
