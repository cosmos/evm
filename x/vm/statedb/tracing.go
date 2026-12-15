package statedb

import (
	"context"

	"github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/core/tracing"
	"github.com/holiman/uint256"

	vmtracer "github.com/cosmos/evm/x/vm/tracer"

	sdk "github.com/cosmos/cosmos-sdk/types"
)

// AttachTracerContext carries execution-scoped context values into the StateDB
// and any existing cache context, preserving each SDK context's stores, events,
// gas meters, and precompile call scope.
func (s *StateDB) AttachTracerContext(ctx sdk.Context) {
	baseCtx := ctx.Context()
	if s.precompileScope.calls != nil {
		baseCtx = context.WithValue(baseCtx, precompileCallScopeKey{}, s.precompileScope)
	}
	s.ctx = s.ctx.WithContext(baseCtx)
	if s.writeCache != nil {
		s.cacheCtx = s.cacheCtx.WithContext(baseCtx)
	}
}

// Rollback mutates the StateDB journal directly and does not emit fresh balance
// or log observations. Call exit observations carry the rollback decision.
func (s *StateDB) tracingHooks() *tracing.Hooks {
	if manager, ok := vmtracer.FromContext(s.ctx); ok {
		return manager.Hooks()
	}
	return nil
}

func (s *StateDB) traceBalance(addr common.Address, previous, current *uint256.Int, reason tracing.BalanceChangeReason) {
	if previous.Eq(current) {
		return
	}
	if hooks := s.tracingHooks(); hooks != nil && hooks.OnBalanceChange != nil {
		hooks.OnBalanceChange(addr, previous.ToBig(), current.ToBig(), reason)
	}
}
