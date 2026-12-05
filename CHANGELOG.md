# CHANGELOG

## UNRELEASED

### DEPENDENCIES

### API-BREAKING

### IMPROVEMENTS

- Log `ErrTxNotFound` from the Cosmos lane at debug level in `ExperimentalEVMMempool.Remove`. BaseApp ignores this error during `FinalizeBlock`, and logging it at error level flooded logs with one line per Cosmos tx while a node caught up on blocks.

### FEATURES

### BUG FIXES

## v0.6.6

### DEPENDENCIES

- [\#1372](https://github.com/cosmos/evm/pull/1372) Bump `grpc` to `v1.83.2` (GO-2026-6348, GO-2026-6061) and `sonic` to `v1.15.5`, and build with Go 1.26. Requires Go 1.25 or later.

### API-BREAKING

- Remove the RIP-7212 `precompiles/p256` precompile, `crypto/secp256r1`, `StaticPrecompiles.WithP256Precompile` and `P256PrecompileAddress` in favour of go-ethereum's Osaka `P256VERIFY` precompile at the same address, and rename `StaticPrecompiles.WithPraguePrecompiles` to `WithOsakaPrecompiles`. Existing `0x100` entries in `ActiveStaticPrecompiles` remain valid and need no migration.

### BUG FIXES

- [GHSA-98f2-79f2-3p5p](https://github.com/cosmos/evm/security/advisories/GHSA-98f2-79f2-3p5p) Run the erc20 IBC error-ack/timeout reconversion of native ERC20 coins in a cached context, so a failed conversion leaves the refunded coins with the sender instead of escrowed in the erc20 module account. Cap and charge the reconversion gas on every path; propagate out-of-gas panics when the transaction's remaining gas is below the cap so an underfunded relay fails and can be retried.
- [GHSA-792f-p698-4rg8](https://github.com/cosmos/evm/security/advisories/GHSA-792f-p698-4rg8) (state-breaking) Skip bank balance events with addresses that are not exactly 20 bytes when mirroring precompile balance changes into the EVM StateDB, preventing long Cosmos addresses from crediting or debiting the 20-byte account sharing their suffix.
- [GHSA-vpqf-rvwx-h9gr](https://github.com/cosmos/evm/security/advisories/GHSA-vpqf-rvwx-h9gr) (state-breaking) Reject an Ethereum transaction unless its bytes equal the Cosmos transaction envelope rebuilt from its signed `MsgEthereumTx`, so unsigned envelope data (unknown fields, extra fee coins, tips, memos, or `unordered` and `timeout_timestamp` settings) cannot bypass block-byte accounting or alter signed gas and fee limits.
- [GHSA-g4j8-fp3x-266f](https://github.com/cosmos/evm/security/advisories/GHSA-g4j8-fp3x-266f) (state-breaking) Charge the gas used by a failed EVM call in the IBC callbacks keeper to the callback gas meter, so a callback that runs out of gas on a relay with less than its commit gas limit reverts the acknowledgement or timeout tx for retry instead of completing with the callback skipped.
- [GHSA-qcm4-6mc8-8gwc](https://github.com/cosmos/evm/security/advisories/GHSA-qcm4-6mc8-8gwc) (state-breaking) Charge the SDK gas consumed by a stateful precompile's native action even when the action fails, so a reverting precompile call (for example an ICS20 transfer whose ERC20 conversion runs nested EVM calls) can no longer return its unused gas to the caller after doing unpaid work. Share the precompile call limit between a top-level StateDB and every StateDB nested in its precompile calls.
- [GHSA-r4w8-cwq3-38v3](https://github.com/cosmos/evm/security/advisories/GHSA-r4w8-cwq3-38v3) (state-breaking) Require gov precompile `submitProposal` messages to be in the codec's canonical JSON form, rejecting messages that set more than one member of a protobuf oneof and could be decoded differently across validators.
- [GHSA-jm8v-28c7-5pf6](https://github.com/cosmos/evm/security/advisories/GHSA-jm8v-28c7-5pf6) (state-breaking) Revert the EVM state to an explicit snapshot after running the governance precompile's `getTallyResult` query so the SDK tally, which deletes the votes of active proposals, can no longer erase live governance votes when invoked through a signed EVM transaction.
- [GHSA-6h3f-9jpj-8v6j](https://github.com/cosmos/evm/security/advisories/GHSA-6h3f-9jpj-8v6j) (state-breaking) Fix IBC receive callback post-execution balance check to only require the current packet's amount to be consumed, preventing a one-unit pre-fund of the derived receiver from persistently denying later callbacks.
- [GHSA-2999-w3cc-ccf6](https://github.com/cosmos/evm/security/advisories/GHSA-2999-w3cc-ccf6) Disable caller-supplied JavaScript tracer code in trace queries by default, including for `muxTracer` children. Operators can re-enable it with the new `json-rpc.enable-custom-js-tracers` app config option. The trace timeout is now parsed, and required to be positive, before any tracer is constructed.

- [GHSA-7cxm-ggr3-5j9j](https://github.com/cosmos/evm/security/advisories/GHSA-7cxm-ggr3-5j9j) (state-breaking) Enable the Osaka hardfork in the default EVM chain config, and update evmd to use Ethereum mainnet's default block gas limit (60M) instead of CometBFT's unlimited `-1`. Cap the logs an EVM message can retain at 65,536 entries and 4 MiB of log data; a message that exceeds either limit fails, its state changes are reverted and its full gas limit is consumed.
- [GHSA-gmmv-9r53-wg5g](https://github.com/cosmos/evm/security/advisories/GHSA-gmmv-9r53-wg5g) Cap the `eth_feeHistory` `rewardPercentiles` count at 100 and reject duplicate percentiles, restoring the upstream `maxQueryLimit` guard so a single JSON-RPC request can no longer allocate a multi-gigabyte reward matrix.
- [GHSA-8jm6-pcc3-chx9](https://github.com/cosmos/evm/security/advisories/GHSA-8jm6-pcc3-chx9) (state-breaking) Reject precompile inputs whose decoded ABI representation exceeds the encoded input size before unpacking, so repeated tuple offsets aliasing one dynamic tail can no longer expand a small transaction into an unbounded amount of retained Go memory during block execution.
- [GHSA-wgpp-mgq4-63f9](https://github.com/cosmos/evm/security/advisories/GHSA-wgpp-mgq4-63f9) Revert the multistore snapshot when a precompile call is rejected by the per-transaction call limit, so rejected calls no longer leak cache layers that are only written at commit time and delay block production.
- [GHSA-pqc8-5qh6-qxjg](https://github.com/cosmos/evm/security/advisories/GHSA-pqc8-5qh6-qxjg) Stop applying the StateDB gas refund counter to internal EVM calls (e.g. from precompiles, the ERC20 module, or other native modules).
- [GHSA-wprr-wxv3-pj87](https://github.com/cosmos/evm/security/advisories/GHSA-wprr-wxv3-pj87) Cap `eth_getProof` at 1024 storage keys and honor request cancellation between storage proof queries, preventing unauthenticated memory-exhaustion of the node.
- [GHSA-9mxw-68w9-5fxv](https://github.com/cosmos/evm/security/advisories/GHSA-9mxw-68w9-5fxv) (state-breaking) Reject EIP-712 payloads containing more than 32 messages before conversion, since the superlinear cost of converting large payloads lets a single default-size transaction burn minutes of CPU in signature verification.
- (state-breaking) Use the Osaka precompile set: MODEXP enforces the EIP-7823 input bound and EIP-7883 pricing, and `P256VERIFY` (EIP-7951) is always available at `0x100` for 6900 gas, including after calls to other precompiles.
- Apply the EIP-7825 transaction gas limit cap in mempool validation and `eth_estimateGas`.

## v0.6.5

### BUG FIXES
- [\#1107](https://github.com/cosmos/evm/pull/1107) Skip StateDB commit error transactions during receipt conversion and indexing to prevent `invalid message index` errors in block RPCs. Blocks indexed before this release that contain such a transaction keep their old entries until the EVM indexer is rebuilt.

- [GHSA-rr88-2jvc-fqwm](https://github.com/cosmos/evm/security/advisories/GHSA-rr88-2jvc-fqwm) (state-breaking) Reject a `MsgEthereumTx` in its msg handler unless the EVM ante handler verified it for the same sender in the same tx, so it can no longer be executed through paths that bypass the ante handlers (interchain accounts, governance proposals, authz, or any other module that dispatches msgs). Chains with a custom EVM ante handler must call `SetAnteVerifiedSender`, see the [v0.6.6 migration guide](docs/migrations/v0.6.5_to_v0.6.6.md). Also add `DenyListMsgRouter`, a message router that returns no handler for a list of denied msg types, for chains whose ante handler enforces rules on other msg types that must not be dispatched by another module. It is not needed for `MsgEthereumTx` and evmd does not use it.

## v0.6.4

### BUG FIXES
- [GHSA-p8x8-4gg6-prcc](https://github.com/cosmos/evm/security/advisories/GHSA-p8x8-4gg6-prcc) Cap an internal EVM call's gas limit at the gas remaining on the transaction's gas meter, and charge the EVM gas it used to the Cosmos gas meter when the post-execution `StateDB` commit or flush fails.
- [GHSA-7xxp-gq2c-x47x](https://github.com/cosmos/evm/security/advisories/GHSA-7xxp-gq2c-x47x) Reject EIP-712 signed transactions that set `timeout_timestamp`, `unordered`, a fee granter, or a fee payer, since these fields are excluded from the EIP-712 typed data and are not covered by the signature.
- [GHSA-c6xv-pppp-rjw6](https://github.com/cosmos/evm/security/advisories/GHSA-c6xv-pppp-rjw6) Refuse to self-destruct a contract that still has delegations, redelegations or unbonding delegations.
- [GHSA-wm4f-qpxp-rch4](https://github.com/cosmos/evm/security/advisories/GHSA-wm4f-qpxp-rch4) Check the precompile call limit before incrementing the counter and widen it to `uint64`, so rejected calls can no longer wrap it and reopen call slots. Reverted precompile calls still count against the limit.
- [\#1277](https://github.com/cosmos/evm/pull/1277) Reject invalid addresses in `tx evm send` instead of silently building a `MsgSend` to a mangled recipient, and pass bech32 recipients through unchanged.

- [GHSA-m8j9-7x4m-73vw](https://github.com/cosmos/evm/security/advisories/GHSA-m8j9-7x4m-73vw) (state-breaking) Refuse EVM account and balance writes to any module account address regardless of amount, and check the reservation before persisting the account, so a reserved-but-never-materialised module address cannot be squatted by a plain `BaseAccount`.

## v0.6.2

### IMPROVEMENTS
- [\#1243](https://github.com/cosmos/evm/pull/1243) Deploy contracts from an EOA rather than a module account in the test helpers. It is also now required: contract creation bumps the sender's nonce, `SetAccount` persists nonce and balance together, and the EVM commit path may not write a module account's balance.

### BUG FIXES
- [\#1222](https://github.com/cosmos/evm/pull/1222) Propagate ERC20 conversion ack in IBC v2 `OnRecvPacket`.

## v0.6.1

### IMPROVEMENTS
- [\#1238](https://github.com/cosmos/evm/pull/1238) Validate ICS-20 acknowledgement encoding in the erc20 IBC v2 middleware.

### BUG FIXES
- [\#1223](https://github.com/cosmos/evm/pull/1223) Reject EVM txs below the base fee at mempool insert instead of silently queuing them.
- [\#1050](https://github.com/cosmos/evm/pull/1050) Align precompile gas calculation with expected EVM gas semantics.

## v0.6.0

Follow the [migration document](docs/migrations/v0.5.x_to_v0.6.0.md) for upgrade instructions.

### BREAKING CHANGES
- Removed IBC Transfer wrapper. Users are now required to use the precompile to transfer ERC20 tokens.
- Added StateDB as a parameter to internal EVM calls.

### DEPENDENCIES

### IMPROVEMENTS

### FEATURES

### BUG FIXES

## v0.5.1

### DEPENDENCIES

### IMPROVEMENTS

### FEATURES

### BUG FIXES

- [\#690](https://github.com/cosmos/evm/pull/690) Fix Ledger hardware wallet support for coin type 60.
- [\#769](https://github.com/cosmos/evm/pull/769) Fix erc20 ibc middleware to not to validate sender address format.
- [\#790](https://github.com/cosmos/evm/pull/790) fix panic in historical query due to missing EvmCoinInfo.
- [\#816](https://github.com/cosmos/evm/pull/816) Avoid nil pointer when RPC requests execute before evmCoinInfo initialization in PreBlock with defaultEvmCoinInfo fallback.

## v0.5.0

### DEPENDENCIES

### BUG FIXES

- [\#471](https://github.com/cosmos/evm/pull/471) Notify new block for mempool in time
- [\#492](https://github.com/cosmos/evm/pull/492) Duplicate case switch to avoid empty execution block
- [\#509](https://github.com/cosmos/evm/pull/509) Allow value with slashes when query token_pairs
- [\#495](https://github.com/cosmos/evm/pull/495) Allow immediate SIGINT interrupt when mempool is not empty
- [\#416](https://github.com/cosmos/evm/pull/416) Fix regression in CometBlockResultByNumber when height is 0 to use the latest block. This fixes eth_getFilterLogs RPC.
- [\#545](https://github.com/cosmos/evm/pull/545) Check if mempool is not nil before accepting nonce gap error tx.
- [\#585](https://github.com/cosmos/evm/pull/585) Use zero constructor to avoid nil pointer panic when BaseFee is 0d
- [\#591](https://github.com/cosmos/evm/pull/591) CheckTxHandler should handle "invalid nonce" tx
- [\#642](https://github.com/cosmos/evm/pull/642) "tx not found in mempool" error on chain startup
- [\#643](https://github.com/cosmos/evm/pull/643) Support for mnemonic source (file, stdin,etc) flag in key add command.
- [\#645](https://github.com/cosmos/evm/pull/645) Align precise bank keeper for correct decimal conversion in evmd.
- [\#656](https://github.com/cosmos/evm/pull/656) Fix race condition in concurrent usage of mempool StateAt and NotifyNewBlock methods.
- [\#658](https://github.com/cosmos/evm/pull/658) Fix race condition between legacypool's RemoveTx and runReorg.
- [\#687](https://github.com/cosmos/evm/pull/687) Avoid blocking node shutdown when evm indexer is enabled, log startup failures instead of using errgroup.
- [\#689](https://github.com/cosmos/evm/pull/689) Align debug addr for hex address.
- [\#668](https://github.com/cosmos/evm/pull/668) Fix panic in legacy mempool when Reset() was called with a skipped header between old and new block.
- [\#723](https://github.com/cosmos/evm/pull/723) Fix TransactionIndex in receipt generation to use actual EthTxIndex instead of loop index.
- [\#729](https://github.com/cosmos/evm/pull/729) Remove non-deterministic state mutation from EVM pre-blocker.
- [\#725](https://github.com/cosmos/evm/pull/725) Fix inconsistent block hash in json-rpc.
- [\#727](https://github.com/cosmos/evm/pull/727) Avoid nil pointer for `tx evm raw` due to uninitialized EVM coin info.
- [\#730](https://github.com/cosmos/evm/pull/730) Fix panic if evm mempool not used.
- [\#733](https://github.com/cosmos/evm/pull/733) Avoid rejecting tx with unsupported extension option for ExtensionOptionDynamicFeeTx.
- [\#736](https://github.com/cosmos/evm/pull/736) Add InitEvmCoinInfo upgrade to avoid panic when denom is not registered.
- Add `stateDB` and `callFromPrecompile` parameters to internal EVM messages.
- Fixed an issue with events missing from final transaction result.

### IMPROVEMENTS

- [\#708](https://github.com/cosmos/evm/pull/708) Add configurable testnet validator powers
- [\#698](https://github.com/cosmos/evm/pull/698) Expose mempool configuration flags and move mempool configuration in app.go to helper
- [\#538](https://github.com/cosmos/evm/pull/538) Optimize `eth_estimateGas` gRPC path: short-circuit plain transfers, add optimistic gas bound based on `MaxUsedGas`.
- [\#513](https://github.com/cosmos/evm/pull/513) Replace `TestEncodingConfig` with production `EncodingConfig` in encoding package to remove test dependencies from production code.
- [\#467](https://github.com/cosmos/evm/pull/467) Replace GlobalEVMMempool by passing to JSONRPC on initiate.
- [\#352](https://github.com/cosmos/evm/pull/352) Remove the creation of a Geth EVM instance, stateDB during the AnteHandler balance check.
- [\#496](https://github.com/cosmos/evm/pull/496) Simplify mempool instantiation by using configs instead of objects.
- [\#512](https://github.com/cosmos/evm/pull/512) Add integration test for appside mempool.
- [\#568](https://github.com/cosmos/evm/pull/568) Avoid unnecessary block notifications when the event bus is already set up.
- [\#511](https://github.com/cosmos/evm/pull/511) Minor code cleanup for `AddPrecompileFn`.
- [\#576](https://github.com/cosmos/evm/pull/576) Parse logs from the txResult.Data and avoid emitting EVM events to cosmos-sdk events.
- [\#584](https://github.com/cosmos/evm/pull/584) Fill block hash and timestamp for json rpc.
- [\#582](https://github.com/cosmos/evm/pull/582) Add block max-gas (from genesis.json) and new min-tip (from app.toml/flags) ingestion into mempool config
- [\#580](https://github.com/cosmos/evm/pull/580) add appside mempool e2e test
- [\#598](https://github.com/cosmos/evm/pull/598) Reduce number of times CreateQueryContext in mempool.
- [\#606](https://github.com/cosmos/evm/pull/606) Regenerate mock file for bank keeper related test.
- [\#609](https://github.com/cosmos/evm/pull/609) Make `erc20Keeper` optional in the EVM keeper
- [\#624](https://github.com/cosmos/evm/pull/624) Cleanup unnecessary `fix-revert-gas-refund-height`.
- [\#635](https://github.com/cosmos/evm/pull/635) Move DefaultStaticPrecompiles to /evm and allow projects to set it by default alongside the keeper.
- [\#639](https://github.com/cosmos/evm/pull/639) Remove `/types` and move types into respective folders.
- [\#630](https://github.com/cosmos/evm/pull/630) Reduce feemarket parameter loading to minimize memory allocations.
- [\#577](https://github.com/cosmos/evm/pull/577) Cleanup precompiles boilerplate code.
- [\#648](https://github.com/cosmos/evm/pull/648) Move all `ante` logic such as `NewAnteHandler` from the `evmd` package to `evm/ante` so it can be used as library functions.
- [\#659](https://github.com/cosmos/evm/pull/659) Move configs out of EVMD and deduplicate configs
- [\#664](https://github.com/cosmos/evm/pull/664) Add EIP-7702 integration test
- [\#684](https://github.com/cosmos/evm/pull/684) Add unit test cases for EIP-7702
- [\#685](https://github.com/cosmos/evm/pull/685) Add EIP-7702 e2e test
- [\#680](https://github.com/cosmos/evm/pull/680) Introduce a `StaticPrecompiles` builder
- [\#701](https://github.com/cosmos/evm/pull/701) Add address codec support to ERC20 IBC callbacks to handle hex addresses in addition to bech32 addresses.
- [\#704](https://github.com/cosmos/evm/pull/704) Fix EIP-7702 test cases
- [\#709](https://github.com/cosmos/evm/pull/709) Fix mempool e2e test
- [\#710](https://github.com/cosmos/evm/pull/710) Fix EoA-CA Identification logic
- [\#711](https://github.com/cosmos/evm/pull/711) Add debug_traceCall api
- [\#734](https://github.com/cosmos/evm/pull/734) Disable evm mempool if max-txs set to -1.


### FEATURES

- [\#665](https://github.com/cosmos/evm/pull/665) Add EvmCodec address codec implementation
- [\#346](https://github.com/cosmos/evm/pull/346) Add eth_createAccessList method and implementation
- [\#337](https://github.com/cosmos/evm/pull/337) Support state overrides in eth_call.
- [\#502](https://github.com/cosmos/evm/pull/502) Add block time in derived logs.
- [\#633](https://github.com/cosmos/evm/pull/633) go-ethereum metrics are now emitted on a separate server. default address: 127.0.0.1:8100.
- [\#650](https://github.com/cosmos/evm/pull/650) Make staking precompile queries return the full validators' description structure.

### STATE BREAKING

### API-BREAKING

- [\#477](https://github.com/cosmos/evm/pull/477) Refactor precompile constructors to accept keeper interfaces instead of concrete implementations, breaking the existing `NewPrecompile` function signatures.
- [\#594](https://github.com/cosmos/evm/pull/594) Remove all usage of x/params
- [\#577](https://github.com/cosmos/evm/pull/577) Changed the way to create a stateful precompile based on the cmn.Precompile, change `NewPrecompile` to not return error.
- [\#661](https://github.com/cosmos/evm/pull/661) Removes evmAppOptions from the repository and moves initialization to genesis. Chains must now have a display and denom metadata set for the defined EVM denom in the bank module's metadata.


## v0.4.1

### DEPENDENCIES

- [\#459](https://github.com/cosmos/evm/pull/459) Update `cosmossdk.io/log` to `v1.6.1` to support Go `v1.25.0+`.
- [\#435](https://github.com/cosmos/evm/pull/435) Update Cosmos SDK to `v0.53.4` and CometBFT to `v0.38.18`.

### BUG FIXES

- [\#179](https://github.com/cosmos/evm/pull/179) Fix compilation error in server/start.go
- [\#245](https://github.com/cosmos/evm/pull/245) Use PriorityMempool with signer extractor to prevent missing signers error in tx execution
- [\#289](https://github.com/cosmos/evm/pull/289) Align revert reason format with go-ethereum (return hex-encoded result)
- [\#291](https://github.com/cosmos/evm/pull/291) Use proper address codecs in precompiles for bech32/hex conversion
- [\#296](https://github.com/cosmos/evm/pull/296) Add sanity checks to trace_tx RPC endpoint
- [\#316](https://github.com/cosmos/evm/pull/316) Fix estimate gas to handle missing fields for new transaction types
- [\#330](https://github.com/cosmos/evm/pull/330) Fix error propagation in BlockHash RPCs and address test flakiness
- [\#332](https://github.com/cosmos/evm/pull/332) Fix non-determinism in state transitions
- [\#350](https://github.com/cosmos/evm/pull/350) Fix p256 precompile test flakiness
- [\#376](https://github.com/cosmos/evm/pull/376) Fix precompile initialization for local node development script
- [\#384](https://github.com/cosmos/evm/pull/384) Fix debug_traceTransaction RPC failing with block height mismatch errors
- [\#441](https://github.com/cosmos/evm/pull/441) Align precompiles map with available static check to Prague.
- [\#452](https://github.com/cosmos/evm/pull/452) Cleanup unused cancel function in filter.
- [\#454](https://github.com/cosmos/evm/pull/454) Align multi decode functions instead of string contains check in HexAddressFromBech32String.
- [\#468](https://github.com/cosmos/evm/pull/468) Add pagination flags to `token-pairs` to improve query flexibility.

### IMPROVEMENTS

- [\#294](https://github.com/cosmos/evm/pull/294) Enforce single EVM transaction per Cosmos transaction for security
- [\#299](https://github.com/cosmos/evm/pull/299) Update dependencies for security and performance improvements
- [\#307](https://github.com/cosmos/evm/pull/307) Preallocate EVM access_list for better performance
- [\#317](https://github.com/cosmos/evm/pull/317) Fix EmitApprovalEvent to use owner address instead of precompile address
- [\#345](https://github.com/cosmos/evm/pull/345) Fix gas cap calculation and fee rounding errors in ante handler benchmarks
- [\#347](https://github.com/cosmos/evm/pull/347) Add loop break labels for optimization
- [\#370](https://github.com/cosmos/evm/pull/370) Use larger CI runners for resource-intensive tests
- [\#373](https://github.com/cosmos/evm/pull/373) Apply security audit patches
- [\#377](https://github.com/cosmos/evm/pull/377) Apply audit-related commit 388b5c0
- [\#382](https://github.com/cosmos/evm/pull/382) Post-audit security fixes (batch 1)
- [\#388](https://github.com/cosmos/evm/pull/388) Post-audit security fixes (batch 2)
- [\#389](https://github.com/cosmos/evm/pull/389) Post-audit security fixes (batch 3)
- [\#392](https://github.com/cosmos/evm/pull/392) Post-audit security fixes (batch 5)
- [\#398](https://github.com/cosmos/evm/pull/398) Post-audit security fixes (batch 4)
- [\#442](https://github.com/cosmos/evm/pull/442) Prevent nil pointer by checking error in gov precompile FromResponse.
- [\#387](https://github.com/cosmos/evm/pull/387) (Experimental) EVM-compatible appside mempool
- [\#476](https://github.com/cosmos/evm/pull/476) Add revert error e2e tests for contract and precompile calls
- [\#599](https://github.com/cosmos/evm/pull/599) Align jsonrpc apis with geth v1.16.3

### FEATURES

- [\#253](https://github.com/cosmos/evm/pull/253) Add comprehensive Solidity-based end-to-end tests for precompiles
- [\#301](https://github.com/cosmos/evm/pull/301) Add 4-node localnet infrastructure for testing multi-validator setups
- [\#304](https://github.com/cosmos/evm/pull/304) Add system test framework for integration testing
- [\#344](https://github.com/cosmos/evm/pull/344) Add txpool RPC namespace stubs in preparation for app-side mempool implementation
- [\#440](https://github.com/cosmos/evm/pull/440) Enforce app creator returning application implement AppWithPendingTxStream in build time.

### STATE BREAKING

### API-BREAKING

- [\#456](https://github.com/cosmos/evm/pull/456) Remove non–go-ethereum JSON-RPC methods to align with Geth’s surface
- [\#443](https://github.com/cosmos/evm/pull/443) Move `ante` logic from the `evmd` Go package to the `evm` package to
be exported as a library.
- [\#422](https://github.com/cosmos/evm/pull/422) Align function and package names for consistency.
- [\#305](https://github.com/cosmos/evm/pull/305) Remove evidence precompile due to lack of use cases
