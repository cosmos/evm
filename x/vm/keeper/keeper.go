package keeper

import (
	"encoding/binary"
	"math/big"

	"github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/core"
	"github.com/ethereum/go-ethereum/core/tracing"
	ethtypes "github.com/ethereum/go-ethereum/core/types"
	"github.com/ethereum/go-ethereum/core/vm"
	ethparams "github.com/ethereum/go-ethereum/params"
	"github.com/holiman/uint256"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/trace"

	evmtrace "github.com/cosmos/evm/trace"
	"github.com/cosmos/evm/utils"
	"github.com/cosmos/evm/x/vm/statedb"
	"github.com/cosmos/evm/x/vm/types"
	"github.com/cosmos/evm/x/vm/wrappers"

	errorsmod "cosmossdk.io/errors"
	"cosmossdk.io/log/v2"
	"cosmossdk.io/math"

	"github.com/cosmos/cosmos-sdk/codec"
	"github.com/cosmos/cosmos-sdk/store/v2/prefix"
	storetypes "github.com/cosmos/cosmos-sdk/store/v2/types"
	sdk "github.com/cosmos/cosmos-sdk/types"
)

var tracer = otel.Tracer("evm/x/vm/keeper")

// Keeper grants access to the EVM module state and implements the go-ethereum StateDB interface.
type Keeper struct {
	// Protobuf codec
	cdc codec.BinaryCodec
	// Store key required for the EVM Prefix KVStore. It is required by:
	// - storing account's Storage State
	// - storing account's Code
	// - storing transaction Logs
	// - storing Bloom filters by block height. Needed for the Web3 API.
	storeKey storetypes.StoreKey

	// key to access the object store, which is reset on every block during Commit
	objectKey storetypes.StoreKey

	// Store Keys for modules wired to app
	storeKeys map[string]storetypes.StoreKey

	// the address capable of executing a MsgUpdateParams message. Typically, this should be the x/gov module account.
	authority sdk.AccAddress

	// access to account state
	accountKeeper types.AccountKeeper

	// bankWrapper is used to convert the Cosmos SDK coin used in the EVM to the
	// proper decimal representation.
	bankWrapper types.BankWrapper

	// access historical headers for EVM state transition execution
	stakingKeeper types.StakingKeeper
	// fetch EIP1559 base fee and parameters
	feeMarketWrapper *wrappers.FeeMarketWrapper
	// optional erc20Keeper interface needed to instantiate erc20 precompiles
	erc20Keeper types.Erc20Keeper
	// consensusKeeper is used to get consensus params during query contexts.
	// This is needed as block.gasLimit is expected to be available in eth_call, which is routed through Cosmos SDK's
	// grpc query router. This query router builds a context WITHOUT consensus params, so we manually supply the context
	// with consensus params when not set in context.
	consensusKeeper types.ConsensusParamsKeeper

	// Tracer used to collect execution traces from the EVM transaction execution
	tracer string

	hooks types.EvmHooks
	// EVM Hooks for tx post-processing

	// precompiles defines the map of all available precompiled smart contracts.
	// Some of these precompiled contracts might not be active depending on the EVM
	// parameters.
	precompiles map[common.Address]vm.PrecompiledContract

	// virtualFeeCollection enabling will use "Virtual" methods from the bank module to accumulate
	// fees to the fee collector module in the endBlocker instead of using regular sends during tx execution.
	virtualFeeCollection bool
}

// NewKeeper generates new evm module keeper
func NewKeeper(
	cdc codec.BinaryCodec,
	storeKey, objectKey storetypes.StoreKey,
	keys []storetypes.StoreKey,
	authority sdk.AccAddress,
	ak types.AccountKeeper,
	bankKeeper types.BankKeeper,
	sk types.StakingKeeper,
	fmk types.FeeMarketKeeper,
	consensusKeeper types.ConsensusParamsKeeper,
	erc20Keeper types.Erc20Keeper,
	evmChainID uint64,
	tracer string,
) *Keeper {
	// ensure evm module account is set
	if addr := ak.GetModuleAddress(types.ModuleName); addr == nil {
		panic("the EVM module account has not been set")
	}

	// ensure the authority account is correct
	if err := sdk.VerifyAddressFormat(authority); err != nil {
		panic(err)
	}

	bankWrapper := wrappers.NewBankWrapper(bankKeeper)
	feeMarketWrapper := wrappers.NewFeeMarketWrapper(fmk)
	storeKeys := make(map[string]storetypes.StoreKey)
	for _, k := range keys {
		storeKeys[k.Name()] = k
	}

	// set global chain config
	ethCfg := types.DefaultChainConfig(evmChainID)
	if err := types.SetChainConfig(ethCfg); err != nil {
		panic(err)
	}

	// NOTE: we pass in the parameter space to the CommitStateDB in order to use custom denominations for the EVM operations
	return &Keeper{
		cdc:              cdc,
		authority:        authority,
		accountKeeper:    ak,
		bankWrapper:      bankWrapper,
		stakingKeeper:    sk,
		feeMarketWrapper: feeMarketWrapper,
		storeKey:         storeKey,
		objectKey:        objectKey,
		tracer:           tracer,
		consensusKeeper:  consensusKeeper,
		erc20Keeper:      erc20Keeper,
		storeKeys:        storeKeys,
	}
}

// EnableVirtualFeeCollection switches fee deduction for evm transactions to use the virtual fee collection of the
// bank keeper via the object store.
// Note: Do NOT use this if your chain does not have an 18 decimal point precision gas token.
func (k *Keeper) EnableVirtualFeeCollection() {
	k.virtualFeeCollection = true
}

// Logger returns a module-specific logger.
func (k Keeper) Logger(ctx sdk.Context) log.Logger {
	return ctx.Logger().With("module", types.ModuleName)
}

// ----------------------------------------------------------------------------
// Block Bloom
// Required by Web3 API.
// ----------------------------------------------------------------------------

// EmitBlockBloomEvent emit block bloom events
func (k Keeper) EmitBlockBloomEvent(ctx sdk.Context, bloom []byte) {
	ctx.EventManager().EmitEvent(
		sdk.NewEvent(
			types.EventTypeBlockBloom,
			sdk.NewAttribute(types.AttributeKeyEthereumBloom, string(bloom)),
		),
	)
}

// GetAuthority returns the x/evm module authority address
func (k Keeper) GetAuthority() sdk.AccAddress {
	return k.authority
}

// CollectTxBloom collects all tx blooms and emit a single block bloom event
func (k Keeper) CollectTxBloom(ctx sdk.Context) {
	ctx, span := ctx.StartSpan(tracer, "CollectTxBloom", trace.WithAttributes(
		attribute.Int64("block_height", ctx.BlockHeight()),
	))
	defer span.End()
	store := prefix.NewObjStore(ctx.ObjectStore(k.objectKey), types.KeyPrefixObjectBloom)
	it := store.Iterator(nil, nil)
	defer it.Close()

	bloom := new(big.Int)
	for ; it.Valid(); it.Next() {
		bloom.Or(bloom, it.Value().(*big.Int))
		store.Delete(it.Key())
	}

	k.EmitBlockBloomEvent(ctx, bloom.Bytes())
}

// SetTxBloom sets the given bloom bytes to the object store. This value is reset on
// every block.
func (k Keeper) SetTxBloom(ctx sdk.Context, bloom *big.Int) {
	ctx, span := ctx.StartSpan(tracer, "SetTxBloom", trace.WithAttributes(
		attribute.Int("tx_index", ctx.TxIndex()),
		attribute.Int("msg_index", ctx.MsgIndex()),
	))
	defer span.End()
	store := ctx.ObjectStore(k.objectKey)
	store.Set(types.ObjectBloomKey(ctx.TxIndex(), ctx.MsgIndex()), bloom)
}

// ----------------------------------------------------------------------------
// Hooks
// ----------------------------------------------------------------------------

// SetHooks sets the hooks for the EVM module
// Called only once during initialization, panics if called more than once.
func (k *Keeper) SetHooks(eh types.EvmHooks) *Keeper {
	if k.hooks != nil {
		panic("cannot set evm hooks twice")
	}

	k.hooks = eh
	return k
}

// PostTxProcessing delegates the call to the hooks.
// If no hook has been registered, this function returns with a `nil` error
func (k *Keeper) PostTxProcessing(
	ctx sdk.Context,
	sender common.Address,
	msg core.Message,
	receipt *ethtypes.Receipt,
) (err error) {
	ctx, span := ctx.StartSpan(tracer, "PostTxProcessing", trace.WithAttributes(
		attribute.String("sender", sender.Hex()),
		attribute.String("tx_hash", receipt.TxHash.Hex()),
	))
	defer func() { evmtrace.EndSpanErr(span, err) }()
	if k.hooks == nil {
		return nil
	}
	return k.hooks.PostTxProcessing(ctx, sender, msg, receipt)
}

// HasHooks returns true if hooks are set
func (k *Keeper) HasHooks() bool {
	return k.hooks != nil
}

// ----------------------------------------------------------------------------
// Storage
// ----------------------------------------------------------------------------

// GetAccountStorage return state storage associated with an account
func (k Keeper) GetAccountStorage(ctx sdk.Context, address common.Address) types.Storage {
	ctx, span := ctx.StartSpan(tracer, "GetAccountStorage", trace.WithAttributes(attribute.String("address", address.Hex())))
	defer span.End()
	storage := types.Storage{}

	k.ForEachStorage(ctx, address, func(key, value common.Hash) bool {
		storage = append(storage, types.NewState(key, value))
		return true
	})

	return storage
}

// ----------------------------------------------------------------------------
// Account
// ----------------------------------------------------------------------------

// Tracer return a default vm.Tracer based on current keeper state
func (k Keeper) Tracer(ctx sdk.Context, msg core.Message, ethCfg *ethparams.ChainConfig) *tracing.Hooks {
	return types.NewTracer(k.tracer, msg, ethCfg, ctx.BlockHeight(), uint64(ctx.BlockTime().Unix())) //#nosec G115 -- int overflow is not a concern here
}

// GetAccountWithoutBalance load nonce and codehash without balance,
// more efficient in cases where balance is not needed.
func (k *Keeper) GetAccountWithoutBalance(ctx sdk.Context, addr common.Address) *statedb.Account {
	ctx, span := ctx.StartSpan(tracer, "GetAccountWithoutBalance", trace.WithAttributes(attribute.String("address", addr.Hex())))
	defer span.End()
	cosmosAddr := sdk.AccAddress(addr.Bytes())
	acct := k.accountKeeper.GetAccount(ctx, cosmosAddr)
	if acct == nil {
		return nil
	}

	codeHashBz := k.GetCodeHash(ctx, addr).Bytes()

	return &statedb.Account{
		Nonce:    acct.GetSequence(),
		CodeHash: codeHashBz,
	}
}

// GetAccountOrEmpty returns empty account if not exist.
func (k *Keeper) GetAccountOrEmpty(ctx sdk.Context, addr common.Address) statedb.Account {
	ctx, span := ctx.StartSpan(tracer, "GetAccountOrEmpty", trace.WithAttributes(attribute.String("address", addr.Hex())))
	defer span.End()
	acct := k.GetAccount(ctx, addr)
	if acct != nil {
		return *acct
	}

	// empty account
	return statedb.Account{
		Balance:  new(uint256.Int),
		CodeHash: types.EmptyCodeHash,
	}
}

// GetNonce returns the sequence number of an account, returns 0 if not exists.
func (k *Keeper) GetNonce(ctx sdk.Context, addr common.Address) uint64 {
	ctx, span := ctx.StartSpan(tracer, "GetNonce", trace.WithAttributes(attribute.String("address", addr.Hex())))
	defer span.End()
	cosmosAddr := sdk.AccAddress(addr.Bytes())
	acct := k.accountKeeper.GetAccount(ctx, cosmosAddr)
	if acct == nil {
		return 0
	}

	return acct.GetSequence()
}

// SpendableCoin load account's balance of gas token.
func (k *Keeper) SpendableCoin(ctx sdk.Context, addr common.Address) *uint256.Int {
	ctx, span := ctx.StartSpan(tracer, "SpendableCoin", trace.WithAttributes(attribute.String("address", addr.Hex())))
	defer span.End()
	cosmosAddr := sdk.AccAddress(addr.Bytes())

	// Get the balance via bank wrapper to convert it to 18 decimals if needed.
	coin := k.bankWrapper.SpendableCoin(ctx, cosmosAddr, types.GetEVMCoinDenom())

	result, err := utils.Uint256FromBigInt(coin.Amount.BigInt())
	if err != nil {
		return nil
	}

	return result
}

// lockedCoin loads account's locked balance of the gas token.
func (k *Keeper) lockedCoin(ctx sdk.Context, addr common.Address) *big.Int {
	ctx, span := ctx.StartSpan(tracer, "LockedCoin", trace.WithAttributes(attribute.String("address", addr.Hex())))
	defer span.End()
	cosmosAddr := sdk.AccAddress(addr.Bytes())

	lockedCoins := k.bankWrapper.LockedCoins(ctx, cosmosAddr)
	lockedGasCoin := lockedCoins.AmountOf(types.GetEVMCoinDenom())

	return lockedGasCoin.BigInt()
}

// GetBalance load account's balance of gas token.
func (k *Keeper) GetBalance(ctx sdk.Context, addr common.Address) *uint256.Int {
	ctx, span := ctx.StartSpan(tracer, "GetBalance", trace.WithAttributes(attribute.String("address", addr.Hex())))
	defer span.End()
	cosmosAddr := sdk.AccAddress(addr.Bytes())

	// Get the balance via bank wrapper to convert it to 18 decimals if needed.
	coin := k.bankWrapper.GetBalance(ctx, cosmosAddr, types.GetEVMCoinDenom())

	result, err := utils.Uint256FromBigInt(coin.Amount.BigInt())
	if err != nil {
		return nil
	}

	return result
}

// GetBaseFee returns current base fee, return values:
// - `nil`: london hardfork not enabled.
// - `0`: london hardfork enabled but feemarket is not enabled.
// - `n`: both london hardfork and feemarket are enabled.
func (k Keeper) GetBaseFee(ctx sdk.Context) *big.Int {
	ctx, span := ctx.StartSpan(tracer, "GetBaseFee", trace.WithAttributes(attribute.Int64("block_height", ctx.BlockHeight())))
	defer span.End()
	ethCfg := types.GetEthChainConfig()
	if !types.IsLondon(ethCfg, ctx.BlockHeight()) {
		return nil
	}
	coinInfo := k.GetEvmCoinInfo(ctx)
	baseFee := k.feeMarketWrapper.GetBaseFee(ctx, types.Decimals(coinInfo.Decimals))
	if baseFee == nil {
		// return 0 if feemarket not enabled.
		baseFee = big.NewInt(0)
	}
	return baseFee
}

// GetMinGasPrice returns the MinGasPrice param from the fee market module
// adapted according to the evm denom decimals
func (k Keeper) GetMinGasPrice(ctx sdk.Context) math.LegacyDec {
	return k.feeMarketWrapper.GetParams(ctx).MinGasPrice
}

// GetTransientGasUsed returns the gas used by current cosmos tx.
func (k Keeper) GetTransientGasUsed(ctx sdk.Context) uint64 {
	store := ctx.ObjectStore(k.objectKey)
	v := store.Get(types.ObjectGasUsedKey(ctx.TxIndex()))
	if v == nil {
		return 0
	}
	return v.(uint64)
}

// SetTransientGasUsed sets the gas used by current cosmos tx.
func (k Keeper) SetTransientGasUsed(ctx sdk.Context, gasUsed uint64) {
	store := ctx.ObjectStore(k.objectKey)
	store.Set(types.ObjectGasUsedKey(ctx.TxIndex()), gasUsed)
}

// AddTransientGasUsed accumulate gas used by each eth msgs included in current cosmos tx.
func (k Keeper) AddTransientGasUsed(ctx sdk.Context, gasUsed uint64) (uint64, error) {
	result := k.GetTransientGasUsed(ctx) + gasUsed
	if result < gasUsed {
		return 0, errorsmod.Wrap(types.ErrGasOverflow, "transient gas used")
	}
	k.SetTransientGasUsed(ctx, result)
	return result, nil
}

// SetAnteVerifiedSender records that the EVM ante handler verified and charged
// the Ethereum tx with the given hash, in the tx the context is delivering, on
// behalf of the given sender.
func (k Keeper) SetAnteVerifiedSender(ctx sdk.Context, ethTxHash common.Hash, verifiedSender common.Address) {
	objectStore := ctx.ObjectStore(k.objectKey)
	anteVerifiedSenderKey := types.ObjectAnteVerifiedSenderKey(ctx.TxIndex(), ethTxHash)

	objectStore.Set(anteVerifiedSenderKey, verifiedSender)
}

// ConsumeAnteVerifiedSender returns the sender the EVM ante handler verified
// for the Ethereum tx with the given hash in the tx the context is delivering,
// and removes the record. It reports false when no sender is recorded.
func (k Keeper) ConsumeAnteVerifiedSender(ctx sdk.Context, ethTxHash common.Hash) (common.Address, bool) {
	objectStore := ctx.ObjectStore(k.objectKey)

	// The key includes the index of the tx in the block, because removing the
	// record below is rolled back when the message fails while the ante
	// handler's write is kept. A record left behind that way must not let a
	// later tx in the block execute the same Ethereum tx.
	anteVerifiedSenderKey := types.ObjectAnteVerifiedSenderKey(ctx.TxIndex(), ethTxHash)

	verifiedSender, wasAnteVerified := objectStore.Get(anteVerifiedSenderKey).(common.Address)
	if !wasAnteVerified {
		return common.Address{}, false
	}

	// The record is single use: one pass through the ante handler pays for
	// one execution, so a second delivery of the same tx finds nothing.
	objectStore.Delete(anteVerifiedSenderKey)

	return verifiedSender, true
}

// KVStoreKeys returns KVStore keys injected to keeper
func (k Keeper) KVStoreKeys() map[string]storetypes.StoreKey {
	return k.storeKeys
}

// SetHeaderHash stores the hash of the parent block into the EIP-2935 compatible
// storage contract, like the EIP does at the start of each block. Storing the hash of
// the current block instead would overwrite the oldest height that the contract still
// serves, since a ring buffer of 8191 slots holds exactly the last 8191 parents.
// The block header doesn't carry the parent hash, so the hash of each block is kept
// aside until the next block begins.
func (k Keeper) SetHeaderHash(ctx sdk.Context) {
	ctx, span := ctx.StartSpan(tracer, "SetHeaderHash", trace.WithAttributes(
		attribute.Int64("block_height", ctx.BlockHeight()),
	))
	defer span.End()
	window := historyServeWindow(k.GetParams(ctx))
	height := uint64(ctx.BlockHeight()) //nolint:gosec // G115 // won't exceed uint64

	store := ctx.KVStore(k.storeKey)
	if pending := store.Get(types.KeyPrefixPendingHeaderHash); height > 0 && len(pending) == 8+common.HashLength &&
		binary.BigEndian.Uint64(pending) == height-1 && k.hasHistoryStorageContract(ctx) {
		// set parent block hash in the contract storage, compatible with EIP-2935
		k.SetState(ctx, ethparams.HistoryStorageAddress, historyStorageKey(height-1, window), pending[8:])
	}

	if hash := ctx.HeaderHash(); len(hash) == common.HashLength {
		store.Set(types.KeyPrefixPendingHeaderHash, append(binary.BigEndian.AppendUint64(nil, height), hash...))
	}
}

// GetHeaderHash sets block hash into EIP-2935 compatible storage contract.
func (k Keeper) GetHeaderHash(ctx sdk.Context, height uint64) common.Hash {
	ctx, span := ctx.StartSpan(tracer, "GetHeaderHash", trace.WithAttributes(
		attribute.Int64("height", int64(height)), //nolint:gosec // G115
	))
	defer span.End()
	window := historyServeWindow(k.GetParams(ctx))
	return k.GetState(ctx, ethparams.HistoryStorageAddress, historyStorageKey(height, window))
}

// reindexHeaderHashes moves the block hashes stored in the EIP-2935 history storage
// contract from a ring buffer of oldWindow slots to one of newWindow slots. It keeps
// the hashes of the last min(oldWindow, newWindow) heights up to and including the
// parent of the current block (the newest one stored), so that BLOCKHASH and the
// contract keep returning the right hashes after the history serve window param changes. Every other slot of the new ring
// buffer is cleared, so that no hash stored under the old layout can be read for
// another height. The work is bounded by types.MaxHistoryServeWindow.
func (k Keeper) reindexHeaderHashes(ctx sdk.Context, oldWindow, newWindow uint64) {
	if oldWindow == newWindow || ctx.BlockHeight() <= 1 || !k.hasHistoryStorageContract(ctx) {
		return
	}

	// the newest stored hash is the one of the parent block
	current := uint64(ctx.BlockHeight() - 1) //nolint:gosec // G115 // positive, checked above
	first := uint64(1)
	if n := min(oldWindow, newWindow); current >= n {
		first = current - n + 1
	}

	// read everything first: both layouts share the same slots
	hashes := make([]common.Hash, 0, current-first+1)
	for height := first; height <= current; height++ {
		hashes = append(hashes, k.GetState(ctx, ethparams.HistoryStorageAddress, historyStorageKey(height, oldWindow)))
	}
	for slot := uint64(0); slot < newWindow; slot++ {
		k.DeleteState(ctx, ethparams.HistoryStorageAddress, historyStorageKey(slot, newWindow))
	}
	for i, hash := range hashes {
		if hash == (common.Hash{}) {
			continue
		}
		k.SetState(ctx, ethparams.HistoryStorageAddress, historyStorageKey(first+uint64(i), newWindow), hash.Bytes())
	}
}

func (k Keeper) hasHistoryStorageContract(ctx sdk.Context) bool {
	return k.GetAccount(ctx, ethparams.HistoryStorageAddress) != nil && k.IsContract(ctx, ethparams.HistoryStorageAddress)
}

// historyServeWindow returns the size of the EIP-2935 ring buffer for the given params.
func historyServeWindow(params types.Params) uint64 {
	if params.HistoryServeWindow > 0 {
		return params.HistoryServeWindow
	}
	return types.UnsetHistoryServeWindow
}

// historyStorageKey returns the EIP-2935 storage slot of the given height.
func historyStorageKey(height, window uint64) common.Hash {
	var key common.Hash
	binary.BigEndian.PutUint64(key[24:], height%window)
	return key
}
