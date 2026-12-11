package statedb

import (
	"errors"
	"fmt"
	"math/big"
	"slices"
	"sort"

	"github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/core/state"
	"github.com/ethereum/go-ethereum/core/stateless"
	"github.com/ethereum/go-ethereum/core/tracing"
	ethtypes "github.com/ethereum/go-ethereum/core/types"
	"github.com/ethereum/go-ethereum/core/vm"
	"github.com/ethereum/go-ethereum/crypto"
	"github.com/ethereum/go-ethereum/params"
	"github.com/ethereum/go-ethereum/trie"
	"github.com/holiman/uint256"

	"github.com/cosmos/evm/x/vm/store/snapshotmulti"
	vmstoretypes "github.com/cosmos/evm/x/vm/store/types"
	"github.com/cosmos/evm/x/vm/types"

	errorsmod "cosmossdk.io/errors"

	storetypes "github.com/cosmos/cosmos-sdk/store/v2/types"
	sdk "github.com/cosmos/cosmos-sdk/types"
)

// revision is the identifier of a version of state.
// it consists of an auto-increment id and a journal index.
// it's safer to use than using journal index alone.
type revision struct {
	id           int
	journalIndex int
}

var _ vm.StateDB = &StateDB{}

// StateDB structs within the ethereum protocol are used to store anything
// within the merkle trie. StateDBs take care of caching and storing
// nested states. It's the general query interface to retrieve:
// * Contracts
// * Accounts
type StateDB struct {
	keeper Keeper
	ctx    sdk.Context
	// cacheCtx is used on precompile calls. It allows to commit the current journal
	// entries to get the updated state in for the precompile call.
	cacheCtx sdk.Context
	// writeCache function contains all the changes related to precompile calls.
	writeCache func()
	// snapshotter is used for snapshot creation and revert
	// this snapshot is used for precompile call
	snapshotter vmstoretypes.Snapshotter

	// Transient storage
	transientStorage transientStorage

	// Journal of state modifications. This is the backbone of
	// Snapshot and RevertToSnapshot.
	journal        *journal
	validRevisions []revision
	nextRevisionID int

	stateObjects map[common.Address]*stateObject

	txConfig TxConfig

	// The refund counter, also used by state transitioning.
	refund uint64

	// Per-transaction logs
	logs []*ethtypes.Log

	// Per-transaction access list
	accessList *accessList

	// The precompile call limit shared with the top-level StateDB and every
	// StateDB nested in its precompile calls
	precompileScope precompileCallScope

	// processedEventsCount tracks how many events have been
	// processed by BalanceHandler. Events are processed sequentially starting
	// from index 0. Event counter tracks events to avoid having them reprocessed.
	// On revert, this counter is rewound to the snapshot's event count.
	processedEventsCount int

	// destroyedBalance is the net x/bank balance drop of the dirty accounts
	// over all the commits and flushes of this tx. The EVM never moves value
	// out of accounts without crediting another one, except when it destroys
	// it (e.g. SELFDESTRUCT), so this is the value to burn from the total
	// supply on the final Commit.
	destroyedBalance *big.Int
}

// precompileCallScopeKey is the sdk.Context value key of the
// precompileCallScope of the StateDB that owns the context.
type precompileCallScopeKey struct{}

// precompileCallScope tracks the precompile calls of a top-level StateDB
// and every StateDB nested in its precompile calls.
type precompileCallScope struct {
	// calls is the number of precompile calls, shared by the top-level
	// StateDB and every StateDB nested in it.
	calls *uint64
}

// supplyKeeper is implemented by keepers that hold the EVM coin in x/bank. It
// is used to measure and burn the value the EVM destroys, which reaches x/bank
// as plain balance writes that leave the total supply unchanged.
type supplyKeeper interface {
	GetBalance(ctx sdk.Context, addr common.Address) *uint256.Int
	BurnDestroyedBalance(ctx sdk.Context, amount *big.Int) error
}

func (s *StateDB) CreateContract(address common.Address) {
	obj := s.getStateObject(address)
	if !obj.newContract {
		obj.newContract = true
		s.journal.append(createContractChange{
			&address,
		})
	}
}

// IsNewContract reports whether the contract at the given address was deployed
// during the current transaction.
func (s *StateDB) IsNewContract(addr common.Address) bool {
	obj := s.getStateObject(addr)
	if obj == nil {
		return false
	}
	return obj.newContract
}

// GetStorageRoot calculates the hash of the trie root by iterating through all storage objects for a given account
func (s *StateDB) GetStorageRoot(addr common.Address) common.Hash {
	sr := trie.NewStackTrie(nil)
	s.keeper.ForEachStorage(s.ctx, addr, func(key, value common.Hash) bool {
		if err := sr.Update(key.Bytes(), value.Bytes()); err != nil {
			s.ctx.Logger().Error("failed adding state during storage root hash", "err", err.Error())
			return false
		}
		return true
	})
	return sr.Hash()
}

func (s *StateDB) IsStorageEmpty(addr common.Address) bool {
	empty := true
	s.keeper.ForEachStorage(s.ctx, addr, func(key, value common.Hash) bool {
		empty = false
		return false
	})
	return empty
}

func (s *StateDB) Witness() *stateless.Witness {
	// TODO support verkle tries?
	return nil
}

func (s *StateDB) AccessEvents() *state.AccessEvents {
	return nil
}

type removedAccountWithBalance struct {
	address common.Address
	balance *uint256.Int
}

// EmitLogsForBurnAccounts emits the eth burn logs for accounts scheduled for
// removal which still have positive balance. The purpose of this function is
// to handle a corner case of EIP-7708 where a self-destructed account might
// still receive funds between sending/burning its previous balance and actual
// removal. In this case the burning of these remaining balances still need to
// be logged.
// Specification EIP-7708: https://eips.ethereum.org/EIPS/eip-7708
//
// This function should only be invoked at the transaction boundary, specifically
// before the Finalise.
func (s *StateDB) EmitLogsForBurnAccounts() {
	var list []removedAccountWithBalance
	for addr := range s.journal.dirties {
		if obj, exist := s.stateObjects[addr]; exist && obj.selfDestructed && !obj.Balance().IsZero() {
			list = append(list, removedAccountWithBalance{
				address: obj.address,
				balance: obj.Balance(),
			})
		}
	}
	if list != nil {
		sort.Slice(list, func(i, j int) bool {
			return list[i].address.Cmp(list[j].address) < 0
		})
	}
	for _, acct := range list {
		s.AddLog(ethtypes.EthBurnLog(acct.address, acct.balance))
	}
}

func (s *StateDB) Finalise(deleteEmptyObjects bool) {
	for addr := range s.journal.dirties {
		obj, exist := s.stateObjects[addr]
		if !exist {
			continue
		}
		if obj.selfDestructed || (deleteEmptyObjects && obj.empty()) {
			delete(s.stateObjects, obj.address)
		}
	}
}

// New creates a new state from a given trie.
func New(ctx sdk.Context, keeper Keeper, txConfig TxConfig) *StateDB {
	// A StateDB created from the context of another StateDB (e.g. by a
	// precompile call) shares its precompile call counter, so the limit
	// applies to a top-level StateDB and every StateDB nested in its precompile
	// calls. A context that carries no scope starts a new top-level counter.
	scope := precompileCallScope{calls: new(uint64)}
	if ctx.Context() != nil {
		if parent, ok := ctx.Value(precompileCallScopeKey{}).(precompileCallScope); ok {
			scope = parent
		}
		ctx = ctx.WithValue(precompileCallScopeKey{}, scope)
	}

	return &StateDB{
		precompileScope:      scope,
		keeper:               keeper,
		ctx:                  ctx,
		stateObjects:         make(map[common.Address]*stateObject),
		journal:              newJournal(),
		accessList:           newAccessList(),
		transientStorage:     newTransientStorage(),
		txConfig:             txConfig,
		processedEventsCount: len(ctx.EventManager().Events()),
	}
}

// Keeper returns the underlying `Keeper`
func (s *StateDB) Keeper() Keeper {
	return s.keeper
}

// GetContext returns the transaction Context.
func (s *StateDB) GetContext() sdk.Context {
	return s.ctx
}

// GetCacheContext returns the stateDB CacheContext.
func (s *StateDB) GetCacheContext() (sdk.Context, error) {
	if s.writeCache == nil {
		err := s.cache()
		if err != nil {
			return s.ctx, err
		}
	}
	return s.cacheCtx, nil
}

// MultiStoreSnapshot snapshots stateDB CacheMultiStore
// and returns snapshot index
func (s *StateDB) MultiStoreSnapshot() int {
	return s.snapshotter.Snapshot()
}

func (s *StateDB) RevertMultiStore(snapshot int) {
	s.snapshotter.RevertToSnapshot(snapshot)
}

// cache creates the stateDB cache context
func (s *StateDB) cache() error {
	if s.ctx.MultiStore() == nil {
		return errors.New("ctx has no multi store")
	}
	s.cacheCtx, _ = s.ctx.CacheContext()

	// Get KVStores for modules wired to app
	cms := s.cacheCtx.MultiStore()
	storeKeys := s.keeper.KVStoreKeys()

	// Create and set snapshot store to stateDB
	snapshotStore := snapshotmulti.NewStore(cms, storeKeys)
	s.snapshotter = snapshotStore
	s.cacheCtx = s.cacheCtx.WithMultiStore(snapshotStore)
	s.writeCache = func() {
		eventsToEmit := s.cacheCtx.EventManager().Events()
		s.ctx.EventManager().EmitEvents(eventsToEmit)
		s.cacheCtx.MultiStore().(storetypes.CacheMultiStore).Write()
	}

	return nil
}

// AddLog adds a log, called by evm.
func (s *StateDB) AddLog(log *ethtypes.Log) {
	s.journal.append(addLogChange{})

	log.TxIndex = s.txConfig.TxIndex
	log.Index = uint(len(s.logs))
	s.logs = append(s.logs, log)
}

// Logs returns the logs of current transaction.
func (s *StateDB) Logs() []*ethtypes.Log {
	return s.logs
}

// AddRefund adds gas to the refund counter
func (s *StateDB) AddRefund(gas uint64) {
	s.journal.append(refundChange{prev: s.refund})
	s.refund += gas
}

// SubRefund removes gas from the refund counter.
// This method will panic if the refund counter goes below zero
func (s *StateDB) SubRefund(gas uint64) {
	s.journal.append(refundChange{prev: s.refund})
	if gas > s.refund {
		panic(fmt.Sprintf("Refund counter below zero (gas: %d > refund: %d)", gas, s.refund))
	}
	s.refund -= gas
}

// Exist reports whether the given account address exists in the state.
// Notably this also returns true for self-destructed accounts.
func (s *StateDB) Exist(addr common.Address) bool {
	return s.getStateObject(addr) != nil
}

// Empty returns whether the state object is either non-existent
// or empty according to the EIP161 specification (balance = nonce = code = 0)
func (s *StateDB) Empty(addr common.Address) bool {
	so := s.getStateObject(addr)
	return so == nil || so.empty()
}

// GetBalance retrieves the balance from the given address or 0 if object not found
func (s *StateDB) GetBalance(addr common.Address) *uint256.Int {
	stateObject := s.getStateObject(addr)
	if stateObject != nil {
		return stateObject.Balance()
	}
	return common.U2560
}

// GetNonce returns the nonce of account, 0 if not exists.
func (s *StateDB) GetNonce(addr common.Address) uint64 {
	stateObject := s.getStateObject(addr)
	if stateObject != nil {
		return stateObject.Nonce()
	}

	return 0
}

// GetCode returns the code of account, nil if not exists.
func (s *StateDB) GetCode(addr common.Address) []byte {
	stateObject := s.getStateObject(addr)
	if stateObject != nil {
		return stateObject.Code()
	}
	return nil
}

// GetCodeSize returns the code size of account.
func (s *StateDB) GetCodeSize(addr common.Address) int {
	stateObject := s.getStateObject(addr)
	if stateObject != nil {
		return stateObject.CodeSize()
	}
	return 0
}

// GetCodeHash returns the code hash of account.
func (s *StateDB) GetCodeHash(addr common.Address) common.Hash {
	stateObject := s.getStateObject(addr)
	if stateObject == nil {
		return common.Hash{}
	}
	return common.BytesToHash(stateObject.CodeHash())
}

// GetState retrieves a value from the given account's storage trie.
func (s *StateDB) GetState(addr common.Address, hash common.Hash) common.Hash {
	stateObject := s.getStateObject(addr)
	if stateObject != nil {
		return stateObject.GetState(hash)
	}
	return common.Hash{}
}

// GetCommittedState retrieves a value from the given account's committed storage trie.
func (s *StateDB) GetCommittedState(addr common.Address, hash common.Hash) common.Hash {
	stateObject := s.getStateObject(addr)
	if stateObject != nil {
		return stateObject.GetCommittedState(hash)
	}
	return common.Hash{}
}

// GetStateAndCommittedState returns the current value and the original value.
func (s *StateDB) GetStateAndCommittedState(addr common.Address, hash common.Hash) (common.Hash, common.Hash) {
	stateObject := s.getStateObject(addr)
	if stateObject != nil {
		return stateObject.GetState(hash), stateObject.GetCommittedState(hash)
	}
	return common.Hash{}, common.Hash{}
}

// GetRefund returns the current value of the refund counter.
func (s *StateDB) GetRefund() uint64 {
	return s.refund
}

// AddPreimage records a SHA3 preimage seen by the VM.
// AddPreimage performs a no-op since the EnablePreimageRecording flag is disabled
// on the vm.Config during state transitions. No store trie preimages are written
// to the database.
func (s *StateDB) AddPreimage(_ common.Hash, _ []byte) {}

// getStateObject retrieves a state object given by the address, returning nil if
// the object is not found.
func (s *StateDB) getStateObject(addr common.Address) *stateObject {
	// Prefer live objects if any is available
	if obj := s.stateObjects[addr]; obj != nil {
		return obj
	}
	// If no live objects are available, load it from keeper
	account := s.keeper.GetAccount(s.ctx, addr)
	if account == nil {
		return nil
	}
	// Insert into the live set
	obj := newObject(s, addr, *account)
	s.setStateObject(obj)
	return obj
}

// getOrNewStateObject retrieves a state object or create a new state object if nil.
func (s *StateDB) getOrNewStateObject(addr common.Address) *stateObject {
	stateObject := s.getStateObject(addr)
	if stateObject == nil {
		stateObject = s.createObject(addr)
	}
	return stateObject
}

// createObject creates a new state object. The assumption is held there is no
// existing account with the given address, otherwise it will be silently overwritten.
func (s *StateDB) createObject(addr common.Address) *stateObject {
	obj := newObject(s, addr, Account{})
	s.journal.append(createObjectChange{account: &addr})
	s.setStateObject(obj)
	return obj
}

// CreateAccount explicitly creates a new state object, assuming that the
// account did not previously exist in the state. If the account already
// exists, this function will silently overwrite it which might lead to a
// consensus bug eventually.
//
// The EVM only calls CreateAccount when Exist(addr) is false, immediately
// followed by CreateContract to set the EIP-6780 newContract flag, so the
// pre-funded-then-deployed flow is preserved without any balance carry-over
// here. See go-ethereum PR #29520.
func (s *StateDB) CreateAccount(addr common.Address) {
	s.createObject(addr)
}

// ForEachStorage iterate the contract storage, the iteration order is not defined.
func (s *StateDB) ForEachStorage(addr common.Address, cb func(key, value common.Hash) bool) error {
	so := s.getStateObject(addr)
	if so == nil {
		return nil
	}
	s.keeper.ForEachStorage(s.ctx, addr, func(key, value common.Hash) bool {
		if value, dirty := so.dirtyStorage[key]; dirty {
			return cb(key, value)
		}
		if len(value) > 0 {
			return cb(key, value)
		}
		return true
	})
	return nil
}

func (s *StateDB) setStateObject(object *stateObject) {
	s.stateObjects[object.Address()] = object
}

/*
 * SETTERS
 */

// AddPrecompileFn adds a precompileCall journal entry
// with a snapshot of the multi-store and events previous
// to the precompile call.
func (s *StateDB) AddPrecompileFn(snapshot int) error {
	// Capture events before the precompile call
	prevEvents := s.cacheCtx.EventManager().Events()

	// Reject before mutating the counter so that rejected calls cannot
	// advance (and eventually wrap) it back into the accepted range.
	if s.precompileScope.calls == nil {
		s.precompileScope.calls = new(uint64)
	}
	if *s.precompileScope.calls >= types.MaxPrecompileCalls {
		return fmt.Errorf("max calls to precompiles (%d) reached", types.MaxPrecompileCalls)
	}

	s.journal.append(precompileCallChange{
		snapshot:                snapshot,
		prevEvents:              prevEvents,
		prevProcessedEventCount: s.processedEventsCount,
	})
	*s.precompileScope.calls++
	return nil
}

// MarkEventProcessed records that the event at the given index
// has been seen by BalanceHandler. Events must be marked sequentially.
func (s *StateDB) MarkEventProcessed(idx int) {
	// Events must be processed sequentially - idx should equal current count
	if idx != s.processedEventsCount {
		panic(fmt.Sprintf("balance events must be processed sequentially: expected %d, got %d",
			s.processedEventsCount, idx))
	}
	s.processedEventsCount++
}

// IsEventProcessed reports whether the event at idx has already been
// seen by a previous AfterBalanceChange invocation.
func (s *StateDB) IsEventProcessed(idx int) bool {
	return idx < s.processedEventsCount
}

// AddBalance adds amount to the account associated with addr.
func (s *StateDB) AddBalance(addr common.Address, amount *uint256.Int, reason tracing.BalanceChangeReason) uint256.Int {
	stateObject := s.getOrNewStateObject(addr)
	if stateObject == nil {
		return uint256.Int{}
	}
	return stateObject.AddBalance(amount)
}

// SubBalance subtracts amount from the account associated with addr.
func (s *StateDB) SubBalance(addr common.Address, amount *uint256.Int, reason tracing.BalanceChangeReason) uint256.Int {
	stateObject := s.getOrNewStateObject(addr)
	if stateObject == nil {
		return uint256.Int{}
	}
	if amount.IsZero() {
		return *(stateObject.Balance())
	}
	return stateObject.SubBalance(amount)
}

// SetNonce sets the nonce of account.
func (s *StateDB) SetNonce(addr common.Address, nonce uint64, reason tracing.NonceChangeReason) {
	stateObject := s.getOrNewStateObject(addr)
	if stateObject != nil {
		stateObject.SetNonce(nonce)
	}
}

// SetCode sets the code of account.
func (s *StateDB) SetCode(addr common.Address, code []byte, reason tracing.CodeChangeReason) []byte {
	stateObject := s.getOrNewStateObject(addr)
	var prev []byte
	if stateObject != nil {
		prev = slices.Clone(stateObject.code)
		stateObject.SetCode(crypto.Keccak256Hash(code), code)
	}
	return prev
}

// SetState sets the contract state.
func (s *StateDB) SetState(addr common.Address, key, value common.Hash) common.Hash {
	if stateObject := s.getOrNewStateObject(addr); stateObject != nil {
		return stateObject.SetState(key, value)
	}
	return common.Hash{}
}

// SetBalance sets the balance of account associated with addr to amount.
func (s *StateDB) SetBalance(addr common.Address, amount *uint256.Int, reason tracing.BalanceChangeReason) {
	stateObject := s.getOrNewStateObject(addr)
	if stateObject != nil {
		stateObject.SetBalance(amount)
	}
}

// SetStorage replaces the entire storage for the specified account with given
// storage. This function should only be used for debugging and the mutations
// must be discarded afterwards.
func (s *StateDB) SetStorage(addr common.Address, storage Storage) {
	stateObject := s.getOrNewStateObject(addr)
	stateObject.SetStorage(storage)
}

// SelfDestruct marks the given account as self-destructed.
//
// The account's state object is still available until the state is committed,
// getStateObject will return a non-nil account after SelfDestruct.
func (s *StateDB) SelfDestruct(addr common.Address) {
	stateObject := s.getStateObject(addr)
	if stateObject == nil {
		return
	}
	s.journal.append(selfDestructChange{
		account: &addr,
	})
	stateObject.markSelfDestructed()
}

// HasSelfDestructed returns if the contract is self-destructed in current transaction.
func (s *StateDB) HasSelfDestructed(addr common.Address) bool {
	stateObject := s.getStateObject(addr)
	if stateObject != nil {
		return stateObject.selfDestructed
	}
	return false
}

// SetTransientState sets transient storage for a given account. It
// adds the change to the journal so that it can be rolled back
// to its previous value if there is a revert.
func (s *StateDB) SetTransientState(addr common.Address, key, value common.Hash) {
	prev := s.GetTransientState(addr, key)
	if prev == value {
		return
	}
	s.journal.append(transientStorageChange{
		account:  &addr,
		key:      key,
		prevalue: prev,
	})
	s.setTransientState(addr, key, value)
}

// setTransientState is a lower level setter for transient storage. It
// is called during a revert to prevent modifications to the journal.
func (s *StateDB) setTransientState(addr common.Address, key, value common.Hash) {
	s.transientStorage.Set(addr, key, value)
}

// GetTransientState gets transient storage for a given account.
func (s *StateDB) GetTransientState(addr common.Address, key common.Hash) common.Hash {
	return s.transientStorage.Get(addr, key)
}

// Prepare handles the preparatory steps for executing a state transition with.
// This method must be invoked before state transition.
//
// Berlin fork:
// - Add sender to access list (2929)
// - Add destination to access list (2929)
// - Add precompiles to access list (2929)
// - Add the contents of the optional tx access list (2930)
//
// Potential EIPs:
// - Reset access list (Berlin)
// - Add coinbase to access list (EIP-3651)
// - Reset transient storage (EIP-1153)
func (s *StateDB) Prepare(rules params.Rules, sender, coinbase common.Address, dst *common.Address,
	precompiles []common.Address, list ethtypes.AccessList,
) {
	if rules.IsEIP2929 && rules.IsEIP4762 {
		panic("eip2929 and eip4762 are both activated")
	}
	if rules.IsEIP2929 {
		// Clear out any leftover from previous executions
		al := newAccessList()
		s.accessList = al

		al.AddAddress(sender)
		if dst != nil {
			al.AddAddress(*dst)
			// If it's a create-tx, the destination will be added inside evm.create
		}
		for _, addr := range precompiles {
			al.AddAddress(addr)
		}
		for _, el := range list {
			al.AddAddress(el.Address)
			for _, key := range el.StorageKeys {
				al.AddSlot(el.Address, key)
			}
		}
		if rules.IsShanghai { // EIP-3651: warm coinbase
			al.AddAddress(coinbase)
		}
	}
	// Reset transient storage at the beginning of transaction execution
	s.transientStorage = newTransientStorage()
}

// AddAddressToAccessList adds the given address to the access list
func (s *StateDB) AddAddressToAccessList(addr common.Address) {
	if s.accessList.AddAddress(addr) {
		s.journal.append(accessListAddAccountChange{&addr})
	}
}

// AddSlotToAccessList adds the given (address, slot)-tuple to the access list
func (s *StateDB) AddSlotToAccessList(addr common.Address, slot common.Hash) {
	addrMod, slotMod := s.accessList.AddSlot(addr, slot)
	if addrMod {
		// In practice, this should not happen, since there is no way to enter the
		// scope of 'address' without having the 'address' become already added
		// to the access list (via call-variant, create, etc).
		// Better safe than sorry, though
		s.journal.append(accessListAddAccountChange{&addr})
	}
	if slotMod {
		s.journal.append(accessListAddSlotChange{
			address: &addr,
			slot:    &slot,
		})
	}
}

// AddressInAccessList returns true if the given address is in the access list.
func (s *StateDB) AddressInAccessList(addr common.Address) bool {
	return s.accessList.ContainsAddress(addr)
}

// SlotInAccessList returns true if the given (address, slot)-tuple is in the access list.
func (s *StateDB) SlotInAccessList(addr common.Address, slot common.Hash) (addressPresent bool, slotPresent bool) {
	return s.accessList.Contains(addr, slot)
}

// Snapshot returns an identifier for the current revision of the state.
func (s *StateDB) Snapshot() int {
	id := s.nextRevisionID
	s.nextRevisionID++
	s.validRevisions = append(s.validRevisions, revision{id, s.journal.length()})
	return id
}

// RevertToSnapshot reverts all state changes made since the given revision.
func (s *StateDB) RevertToSnapshot(revid int) {
	// Find the snapshot in the stack of valid snapshots.
	idx := sort.Search(len(s.validRevisions), func(i int) bool {
		return s.validRevisions[i].id >= revid
	})
	if idx == len(s.validRevisions) || s.validRevisions[idx].id != revid {
		panic(fmt.Errorf("revision id %v cannot be reverted", revid))
	}
	snapshot := s.validRevisions[idx].journalIndex

	// Replay the journal to undo changes and remove invalidated snapshots
	// Event restoration is handled by precompileCallChange.Revert()
	s.journal.Revert(s, snapshot)
	s.validRevisions = s.validRevisions[:idx]
}

// Commit writes the dirty states to keeper.
// The StateDB object should be discarded after being committed.
func (s *StateDB) Commit() error {
	// writeCache func will exist only when there's a call to a precompile.
	// It applies all the store updates preformed by precompile calls.
	if s.writeCache != nil {
		// fold the remaining dirty set into the precompile cache so the
		// state changes are atomic.
		if err := s.commitWithCtx(s.cacheCtx); err != nil {
			return err
		}
		if err := s.burnDestroyedBalance(s.cacheCtx); err != nil {
			return err
		}
		s.writeCache()
		return nil
	}

	// stage writes here so a late failure leaves s.ctx untouched.
	cacheCtx, writeCache := s.ctx.CacheContext()
	if err := s.commitWithCtx(cacheCtx); err != nil {
		return err
	}
	if err := s.burnDestroyedBalance(cacheCtx); err != nil {
		return err
	}
	writeCache()
	return nil
}

// FlushToCacheCtx writes the dirty states to keeper using the cacheCtx.
// This function is used before any precompile call to make sure the cacheCtx
// is updated with the latest changes within the tx (StateDB's journal entries).
//
// Error contract: FlushToCacheCtx is not atomic. commitWithCtx returns on the
// first failure, so a non-nil error leaves s.cacheCtx torn: the dirty accounts
// ordered before the failing one have already been written into it. Nothing
// reaches s.ctx at this point, because the cache context is only promoted by
// writeCache (via Commit). Callers must therefore treat a non-nil error as
// fatal to the current precompile call frame: return the error and never
// continue executing on, or promote, the cache context. Rolling the multistore
// back to a snapshot taken before the flush (as precompileCallChange.Revert
// does on an EVM revert) discards the partial writes, but does not restore
// events emitted before the failure; that is left to the caller-level revert.
func (s *StateDB) FlushToCacheCtx() error {
	if err := s.commitWithCtx(s.cacheCtx); err != nil {
		return err
	}

	// Set counter to event count - all flushed events (from mint/burn during commit) are now accounted for.
	// This prevents the balance handler from re-adding already flushed events.
	s.processedEventsCount = len(s.cacheCtx.EventManager().Events())

	return nil
}

// commitWithCtx writes the dirty states to keeper
// using the provided context
func (s *StateDB) commitWithCtx(ctx sdk.Context) error {
	sk, measureSupply := s.keeper.(supplyKeeper)
	destroyed := new(big.Int)
	for _, addr := range s.journal.sortedDirties() {
		obj := s.stateObjects[addr]
		var balanceBefore *uint256.Int
		if measureSupply {
			balanceBefore = sk.GetBalance(ctx, addr)
		}
		if obj.selfDestructed {
			// For EIP-6780 same-tx self-destruct: persist code+account first so DeleteAccount's
			// IsContract check can verify it, then immediately delete everything
			if obj.code != nil && obj.dirtyCode && len(obj.code) > 0 {
				s.keeper.SetCode(ctx, obj.CodeHash(), obj.code)
				if err := s.keeper.SetAccount(ctx, obj.Address(), obj.account); err != nil {
					return errorsmod.Wrap(err, "failed to set account before delete")
				}
			}
			if err := s.keeper.DeleteAccount(ctx, obj.Address()); err != nil {
				return errorsmod.Wrapf(err, "failed to delete account %s", obj.Address())
			}
		} else {
			if obj.code != nil && obj.dirtyCode {
				if len(obj.code) == 0 {
					s.keeper.DeleteCode(ctx, obj.CodeHash())
				} else {
					s.keeper.SetCode(ctx, obj.CodeHash(), obj.code)
				}
			}
			if err := s.keeper.SetAccount(ctx, obj.Address(), obj.account); err != nil {
				return errorsmod.Wrap(err, "failed to set account")
			}

			for _, key := range obj.dirtyStorage.SortedKeys() {
				valueBytes := obj.dirtyStorage[key].Bytes()
				if len(valueBytes) == 0 {
					s.keeper.DeleteState(ctx, obj.Address(), key)
				} else {
					s.keeper.SetState(ctx, obj.Address(), key, valueBytes)
				}
			}
		}
		if measureSupply {
			destroyed.Add(destroyed, balanceBefore.ToBig())
			destroyed.Sub(destroyed, sk.GetBalance(ctx, addr).ToBig())
		}
	}
	if destroyed.Sign() != 0 {
		s.journal.append(destroyedBalanceChange{prev: s.destroyedBalance})
		if s.destroyedBalance != nil {
			destroyed.Add(destroyed, s.destroyedBalance)
		}
		s.destroyedBalance = destroyed
	}
	return nil
}

// burnDestroyedBalance burns the value the EVM destroyed in this tx from the
// x/bank total supply. It runs on the final Commit only: value measured at an
// intermediate flush can still come back later in the tx, e.g. when a
// self-destructed contract deleted by the flush sends out a balance it still
// holds in memory.
func (s *StateDB) burnDestroyedBalance(ctx sdk.Context) error {
	if s.destroyedBalance == nil || s.destroyedBalance.Sign() <= 0 {
		return nil
	}
	// destroyedBalance is only set when the keeper implements supplyKeeper.
	if err := s.keeper.(supplyKeeper).BurnDestroyedBalance(ctx, s.destroyedBalance); err != nil {
		return errorsmod.Wrap(err, "failed to burn destroyed balance")
	}
	s.destroyedBalance = nil
	return nil
}
