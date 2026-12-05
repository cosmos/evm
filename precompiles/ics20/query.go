package ics20

import (
	"fmt"
	"strings"

	"github.com/ethereum/go-ethereum/accounts/abi"
	"github.com/ethereum/go-ethereum/core/tracing"
	"github.com/ethereum/go-ethereum/core/vm"

	transfertypes "github.com/cosmos/ibc-go/v11/modules/apps/transfer/types"

	storetypes "github.com/cosmos/cosmos-sdk/store/v2/types"
	sdk "github.com/cosmos/cosmos-sdk/types"
)

const (
	// DenomMethod defines the ABI method name for the ICS20 Denom
	// query.
	DenomMethod = "denom"
	// DenomsMethod defines the ABI method name for the ICS20 Denoms
	// query.
	DenomsMethod = "denoms"
	// DenomHashMethod defines the ABI method name for the ICS20 DenomHash
	// query.
	DenomHashMethod = "denomHash"
)

// Denom returns the requested denomination information.
func (p Precompile) Denom(
	ctx sdk.Context,
	_ *vm.Contract,
	method *abi.Method,
	args []interface{},
) ([]byte, error) {
	req, err := NewDenomRequest(args)
	if err != nil {
		return nil, err
	}

	res, err := p.transferKeeper.Denom(ctx, req)
	if err != nil {
		// if the trace does not exist, return empty array
		if strings.Contains(err.Error(), ErrDenomNotFound) {
			return method.Outputs.Pack(transfertypes.Denom{})
		}
		return nil, err
	}

	return method.Outputs.Pack(*res.Denom)
}

// Denoms returns the requested denomination information.
func (p Precompile) Denoms(
	ctx sdk.Context,
	contract *vm.Contract,
	method *abi.Method,
	args []interface{},
) ([]byte, error) {
	req, err := NewDenomsRequest(method, args)
	if err != nil {
		return nil, err
	}

	res, err := p.queryDenoms(ctx, contract, req)
	if err != nil {
		return nil, err
	}

	return method.Outputs.Pack(res.Denoms, res.Pagination)
}

// queryDenoms calls the transfer keeper Denoms query and returns a panic
// raised during the query as an error, so the precompile call reverts instead
// of failing the whole transaction. For example, query.Paginate panics on a
// reverse page request whose key is the last key in the store. Out of gas
// panics are re-raised so that HandleGasError handles them.
//
// RunNativeAction only charges the gas consumed by the native action when the
// action succeeds, so the gas consumed by the store reads before the panic is
// charged to the contract here.
func (p Precompile) queryDenoms(
	ctx sdk.Context,
	contract *vm.Contract,
	req *transfertypes.QueryDenomsRequest,
) (res *transfertypes.QueryDenomsResponse, err error) {
	gasBefore := ctx.GasMeter().GasConsumed()
	defer func() {
		if r := recover(); r != nil {
			if _, ok := r.(storetypes.ErrorOutOfGas); ok {
				panic(r)
			}
			res = nil
			usedGas := ctx.GasMeter().GasConsumed() - gasBefore
			if !contract.UseGas(usedGas, nil, tracing.GasChangeCallFailedExecution) {
				err = vm.ErrOutOfGas
				return
			}
			err = fmt.Errorf(ErrQueryDenoms, r)
		}
	}()

	return p.transferKeeper.Denoms(ctx, req)
}

// DenomHash returns the denom hash (in hex format) of the denomination information.
func (p Precompile) DenomHash(
	ctx sdk.Context,
	_ *vm.Contract,
	method *abi.Method,
	args []interface{},
) ([]byte, error) {
	req, err := NewDenomHashRequest(args)
	if err != nil {
		return nil, err
	}

	res, err := p.transferKeeper.DenomHash(ctx, req)
	if err != nil {
		// if the denom hash does not exist, return empty string
		if strings.Contains(err.Error(), ErrDenomNotFound) {
			return method.Outputs.Pack("")
		}
		return nil, err
	}

	return method.Outputs.Pack(res.Hash)
}
