package statedb

import (
	"github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/core/tracing"
	"github.com/holiman/uint256"

	vmtracer "github.com/cosmos/evm/x/vm/tracer"

	sdk "github.com/cosmos/cosmos-sdk/types"
)

// AttachTracerContext carries execution-scoped context values into the StateDB
// and any existing cache context, preserving each SDK context's stores, events,
// and gas meters.
func (s *StateDB) AttachTracerContext(ctx sdk.Context) {
	s.ctx = s.ctx.WithContext(ctx.Context())
	if s.writeCache != nil {
		s.cacheCtx = s.cacheCtx.WithContext(ctx.Context())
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
