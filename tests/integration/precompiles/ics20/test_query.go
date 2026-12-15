package ics20

import (
	"fmt"

	"github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/core/vm"

	"github.com/cosmos/evm"
	cmn "github.com/cosmos/evm/precompiles/common"
	"github.com/cosmos/evm/precompiles/ics20"
	precompiletestutil "github.com/cosmos/evm/precompiles/testutil"
	transfertypes "github.com/cosmos/ibc-go/v11/modules/apps/transfer/types"

	storetypes "github.com/cosmos/cosmos-sdk/store/v2/types"
	sdk "github.com/cosmos/cosmos-sdk/types"
	"github.com/cosmos/cosmos-sdk/types/query"
)

func (s *PrecompileTestSuite) TestDenoms() {
	method := s.chainAPrecompile.Methods[ics20.DenomsMethod]
	gas := uint64(100000)

	denom := precompiletestutil.UosmoDenom

	setDenom := func(ctx sdk.Context) {
		evmApp := s.chainA.App.(evm.EvmApp)
		keeper := evmApp.GetTransferKeeper()
		keeper.SetDenom(ctx, denom)
	}
	// query.Paginate panics on a reverse page request whose key is the last
	// key in the store.
	reverseFromLastKey := func(ctx sdk.Context) []interface{} {
		evmApp := s.chainA.App.(evm.EvmApp)
		denoms := evmApp.GetTransferKeeper().GetAllDenoms(ctx)
		s.Require().NotEmpty(denoms)
		lastKey := denoms[len(denoms)-1].Hash()
		return []interface{}{query.PageRequest{Key: lastKey, Limit: 10, Reverse: true}}
	}

	for _, tc := range []struct {
		name     string
		args     []interface{}
		getArgs  func(ctx sdk.Context) []interface{}
		malleate func(ctx sdk.Context)
		// contractGas overrides the gas given to the contract, if set
		contractGas uint64
		// gasMeterLimit replaces the infinite gas meter of the context with
		// a limited one, if set
		gasMeterLimit    uint64
		expErr           bool
		errContains      string
		expGasCharged    bool
		expOutOfGasPanic bool
		expDenom         transfertypes.Denom
	}{
		{
			name:        "fail - invalid number of arguments",
			args:        []interface{}{},
			malleate:    func(ctx sdk.Context) {},
			expErr:      true,
			errContains: fmt.Sprintf(cmn.ErrInvalidNumberOfArgs, 1, 0),
		},
		{
			name:        "fail - invalid arg type",
			args:        []interface{}{true},
			malleate:    func(ctx sdk.Context) {},
			expErr:      true,
			errContains: "NumField on bool Value",
		},
		{
			name: "success",
			args: []interface{}{query.PageRequest{Limit: 10, CountTotal: true}},
			malleate: func(ctx sdk.Context) {
				evmApp := s.chainA.App.(evm.EvmApp)
				keeper := evmApp.GetTransferKeeper()
				keeper.SetDenom(ctx, denom)
			},
			expDenom: denom,
		},
		{
			name:          "fail - reverse pagination from the last key",
			malleate:      setDenom,
			getArgs:       reverseFromLastKey,
			expErr:        true,
			errContains:   "failed to query denoms",
			expGasCharged: true,
		},
		{
			// the contract cannot pay for the store reads made before the
			// recovered panic
			name:        "fail - reverse pagination from the last key with insufficient contract gas",
			malleate:    setDenom,
			getArgs:     reverseFromLastKey,
			contractGas: 1,
			expErr:      true,
			errContains: vm.ErrOutOfGas.Error(),
		},
		{
			// an out of gas panic from the store is not recovered as a query
			// error, it is re-raised for HandleGasError
			name:             "fail - out of gas panic is re-raised",
			malleate:         setDenom,
			getArgs:          reverseFromLastKey,
			gasMeterLimit:    1,
			expOutOfGasPanic: true,
		},
	} {
		s.Run(tc.name, func() {
			s.SetupTest()
			ctx := s.chainA.GetContext()
			if tc.malleate != nil {
				tc.malleate(ctx)
			}
			args := tc.args
			if tc.getArgs != nil {
				args = tc.getArgs(ctx)
			}
			caller := common.BytesToAddress(s.chainA.SenderAccount.GetAddress().Bytes())
			contractGas := gas
			if tc.contractGas != 0 {
				contractGas = tc.contractGas
			}
			contract, ctx := precompiletestutil.NewPrecompileContract(s.T(), ctx, caller, s.chainAPrecompile.Address(), contractGas)
			if tc.gasMeterLimit != 0 {
				ctx = ctx.WithGasMeter(storetypes.NewGasMeter(tc.gasMeterLimit))
			}

			if tc.expOutOfGasPanic {
				defer func() {
					r := recover()
					s.Require().IsType(storetypes.ErrorOutOfGas{}, r)
					// the gas is left for HandleGasError to charge
					s.Require().Equal(contractGas, contract.Gas)
				}()
				_, _ = s.chainAPrecompile.Denoms(ctx, contract, &method, args)
				s.Require().FailNow("expected an out of gas panic")
			}

			bz, err := s.chainAPrecompile.Denoms(ctx, contract, &method, args)

			if tc.expErr {
				s.Require().Error(err)
				s.Require().Contains(err.Error(), tc.errContains)
				if tc.contractGas != 0 {
					// the contract could not cover the store reads
					s.Require().ErrorIs(err, vm.ErrOutOfGas)
					s.Require().Greater(ctx.GasMeter().GasConsumed(), contractGas)
				}
				if tc.expGasCharged {
					// the store reads made before the recovered panic are
					// charged to the contract
					usedGas := ctx.GasMeter().GasConsumed()
					s.Require().NotZero(usedGas)
					s.Require().Equal(gas-usedGas, contract.Gas)
				}
			} else {
				s.Require().NoError(err)
				var out ics20.DenomsResponse
				err = s.chainAPrecompile.UnpackIntoInterface(&out, ics20.DenomsMethod, bz)
				s.Require().NoError(err)
				s.Require().NotEmpty(out.Denoms)
				s.Require().Equal(tc.expDenom, out.Denoms[0])
			}
		})
	}
}

func (s *PrecompileTestSuite) TestDenom() {
	method := s.chainAPrecompile.Methods[ics20.DenomMethod]
	gas := uint64(100000)

	denom := precompiletestutil.UosmoDenom

	for _, tc := range []struct {
		name        string
		arg         interface{}
		malleate    func(ctx sdk.Context)
		expErr      bool
		errContains string
		expDenom    transfertypes.Denom
	}{
		{
			name:        "fail - invalid number of arguments",
			arg:         nil,
			malleate:    func(ctx sdk.Context) {},
			expErr:      true,
			errContains: "invalid input arguments",
		},
		{
			name:        "fail - invalid type",
			arg:         1,
			malleate:    func(ctx sdk.Context) {},
			expErr:      true,
			errContains: "invalid hash",
		},
		{
			name: "success - denom found",
			arg:  denom.Hash().String(),
			malleate: func(ctx sdk.Context) {
				evmApp := s.chainA.App.(evm.EvmApp)
				keeper := evmApp.GetTransferKeeper()
				keeper.SetDenom(ctx, denom)
			},
			expDenom: denom,
		},
		{
			name:     "success - denom not found",
			arg:      "0000000000000000000000000000000000000000000000000000000000000000",
			malleate: func(ctx sdk.Context) {},
			expDenom: transfertypes.Denom{Base: "", Trace: []transfertypes.Hop{}},
		},
		{
			name:        "fail - invalid hash",
			arg:         "INVALID-DENOM-HASH",
			malleate:    func(ctx sdk.Context) {},
			expErr:      true,
			errContains: "invalid denom trace hash",
		},
	} {
		s.Run(tc.name, func() {
			s.SetupTest()
			ctx := s.chainA.GetContext()
			if tc.malleate != nil {
				tc.malleate(ctx)
			}
			caller := common.BytesToAddress(s.chainA.SenderAccount.GetAddress().Bytes())
			contract, ctx := precompiletestutil.NewPrecompileContract(s.T(), ctx, caller, s.chainAPrecompile.Address(), gas)

			args := []interface{}{}
			if tc.arg != nil {
				args = append(args, tc.arg)
			}

			bz, err := s.chainAPrecompile.Denom(ctx, contract, &method, args)

			if tc.expErr {
				s.Require().Error(err)
				s.Require().Contains(err.Error(), tc.errContains)
			} else {
				s.Require().NoError(err)
				var out ics20.DenomResponse
				err = s.chainAPrecompile.UnpackIntoInterface(&out, ics20.DenomMethod, bz)
				s.Require().NoError(err)
				s.Require().Equal(tc.expDenom, out.Denom)
			}
		})
	}
}

func (s *PrecompileTestSuite) TestDenomHash() {
	method := s.chainAPrecompile.Methods[ics20.DenomHashMethod]
	gas := uint64(100000)

	denom := precompiletestutil.UosmoDenom

	for _, tc := range []struct {
		name        string
		arg         interface{}
		malleate    func(ctx sdk.Context)
		expErr      bool
		errContains string
		expHash     string
	}{
		{
			name:        "fail - invalid number of arguments",
			arg:         nil,
			malleate:    func(ctx sdk.Context) {},
			expErr:      true,
			errContains: "invalid input arguments",
		},
		{
			name:        "fail - invalid type",
			arg:         1,
			malleate:    func(ctx sdk.Context) {},
			expErr:      true,
			errContains: "invalid trace",
		},
		{
			name: "success",
			arg:  denom.Path(),
			malleate: func(ctx sdk.Context) {
				evmApp := s.chainA.App.(evm.EvmApp)
				keeper := evmApp.GetTransferKeeper()
				keeper.SetDenom(ctx, denom)
			},
			expHash: denom.Hash().String(),
		},
		{
			name:     "success - not found",
			arg:      "transfer/channel-0/erc20:not-exists-case",
			malleate: func(ctx sdk.Context) {},
			expHash:  "",
		},
		{
			name:        "fail - invalid denom",
			arg:         "",
			malleate:    func(ctx sdk.Context) {},
			expErr:      true,
			errContains: "invalid denomination for cross-chain transfer",
		},
	} {
		s.Run(tc.name, func() {
			s.SetupTest()
			ctx := s.chainA.GetContext()
			if tc.malleate != nil {
				tc.malleate(ctx)
			}
			caller := common.BytesToAddress(s.chainA.SenderAccount.GetAddress().Bytes())
			contract, ctx := precompiletestutil.NewPrecompileContract(s.T(), ctx, caller, s.chainAPrecompile.Address(), gas)

			args := []interface{}{}
			if tc.arg != nil {
				args = append(args, tc.arg)
			}

			bz, err := s.chainAPrecompile.DenomHash(ctx, contract, &method, args)

			if tc.expErr {
				s.Require().Error(err)
				s.Require().Contains(err.Error(), tc.errContains)
			} else {
				s.Require().NoError(err)
				var out transfertypes.QueryDenomHashResponse
				err = s.chainAPrecompile.UnpackIntoInterface(&out, ics20.DenomHashMethod, bz)
				s.Require().NoError(err)
				s.Require().Equal(tc.expHash, out.Hash)
			}
		})
	}
}
