# CHANGELOG

## UNRELEASED

### DEPENDENCIES

### API-BREAKING

### IMPROVEMENTS

### FEATURES

### BUG FIXES

- [\#1304](https://github.com/cosmos/evm/pull/1304) Use the EIP-2935 window of the preinstalled history storage contract (8191) as the default `history_serve_window`, cap the param at 8192, and re-index the stored block hashes when `MsgUpdateParams` changes the window, so the contract's `get` and `BLOCKHASH` return the same hash. The begin block now stores the hash of the parent block, as EIP-2935 does, so the oldest height served by the contract isn't overwritten. Existing chains keep their window (an unset one still means 8192) until they update the param; see `docs/migrations/v0.7.x_to_v0.8.0.md`.

## v0.8.0

Follow the [migration document](docs/migrations/v0.7.x_to_v0.8.0.md) for upgrade instructions.

### DEPENDENCIES

- [\#1362](https://github.com/cosmos/evm/pull/1362) Bump Cosmos SDK to `v0.55.2`, CometBFT to `v0.40.1` and IAVL to `v1.2.9`. Bump `ibc-go` to `v11.3.0`. The minimum Go version rises to 1.26.12.
- [\#1398](https://github.com/cosmos/evm/pull/1398) Bump Go dependencies: `go.opentelemetry.io/otel` `v1.46.0` -> `v1.48.0` (with `otel/log` `v0.19.0` -> `v1.48.0` and the rest of the OpenTelemetry family moved to match), `google.golang.org/grpc` `v1.83.2` -> `v1.85.1`, `google.golang.org/protobuf` `v1.36.11` -> `v1.36.12`, `golang.org/x/net` `v0.58.0` -> `v0.65.0`, `golang.org/x/sys` `v0.47.0` -> `v0.51.0`, `golang.org/x/crypto` `v0.55.0` -> `v0.61.0`, `golang.org/x/sync` `v0.22.0` -> `v0.25.0`, `golang.org/x/text` `v0.41.0` -> `v0.45.0`, `github.com/hashicorp/go-metrics` `v0.5.4` -> `v0.7.0`, `github.com/gammazero/deque` `v1.2.1` -> `v1.2.4`, `github.com/tidwall/gjson` `v1.18.0` -> `v1.21.3`, `github.com/tidwall/sjson` `v1.2.5` -> `v1.2.12`, `github.com/onsi/ginkgo/v2` `v2.23.4` -> `v2.36.0`, `github.com/onsi/gomega` `v1.38.0` -> `v1.45.0`, and in the JSON-RPC simulator `github.com/fatih/color` `v1.16.0` -> `v1.19.0` and `github.com/status-im/keycard-go` `v0.2.0` -> `v0.3.3`.
- [\#1398](https://github.com/cosmos/evm/pull/1398) Bump npm dependencies: `hardhat` `2.29.0` -> `2.30.0`, `@nomicfoundation/hardhat-verify` `2.1.3` -> `2.1.4`, `undici` `6.28.1` -> `6.29.1`, `adm-zip` `0.4.16` -> `0.6.1`, `follow-redirects` `1.16.0` -> `1.16.3`, `handlebars` `4.7.9` -> `4.7.10`, `pbkdf2` `3.1.5` -> `3.1.7`, `serialize-javascript` `7.1.2` -> `7.1.5`, `body-parser` `1.20.8` -> `1.20.9` and `qs` `6.15.3` -> `6.15.4`.
- [\#1371](https://github.com/cosmos/evm/pull/1371) Bump `grpc` to `v1.83.2` (GO-2026-6348, GO-2026-6443) and `sonic` to `v1.15.5` for Go 1.27 builds.
- [\#1345](https://github.com/cosmos/evm/pull/1345) Bump Go to 1.26.10, which adds the `crypto/x509` denylist for the compromised eMudhra intermediate CAs (CVE-2026-111943).
- [\#1232](https://github.com/cosmos/evm/pull/1232) Bump `ibc-go` to `v11.1.0`.
- [\#1250](https://github.com/cosmos/evm/pull/1250) Require Node.js `>=22` to compile the Solidity contracts and run the JavaScript test suites (`contracts/`, `tests/contracts/`, `tests/evm-tools-compatibility/*`).

### API-BREAKING

- [\#1362](https://github.com/cosmos/evm/pull/1362) `Mempool.Insert` and `NoOpMempool.Insert` take an `sdkmempool.InsertOption` argument, the mempool iterators' `Tx()` returns `sdkmempool.PooledTx` instead of `sdk.Tx`, and `Mempool.SelectBy` takes a `func(sdkmempool.PooledTx) bool` filter, following Cosmos SDK v0.55.
- [\#1178](https://github.com/cosmos/evm/pull/1178) Remove the deprecated `contrib/x/precisebank` module. The EVM gas token requires 18 decimals.
- [\#1362](https://github.com/cosmos/evm/pull/1362) Add `stakingtypes.KeyRotationFeePoolName` with the `Burner` permission to the evmd module account permissions. Chains on SDK v0.55 require it for validator consensus key rotation.

### IMPROVEMENTS

- Sign raw bytes through the keyring with `SIGN_MODE_LEGACY_AMINO_JSON` instead of `SIGN_MODE_TEXTUAL`, and stop enabling `SIGN_MODE_TEXTUAL` in evmd, ahead of Cosmos SDK v0.55 removing it.
- [\#1220](https://github.com/cosmos/evm/pull/1220) Use latest block for setting txn defaults in rpc call.
- [\#1362](https://github.com/cosmos/evm/pull/1362) Keep a signer's later transactions in the recheck pool when a transaction fails recheck on its timeout height or timestamp. Each later transaction is rechecked on its own.
- [\#1362](https://github.com/cosmos/evm/pull/1362) Keep consensus params in the genesis files written by the `testnet` command.

### FEATURES

- [\#1228](https://github.com/cosmos/evm/pull/1228) Respect `ctx.IsSigverifyTx()` in EVM signature verification, mirroring x/auth to allow applications skip redundant ecrecover for txs the node already verified.

### BUG FIXES

- [\#1392](https://github.com/cosmos/evm/pull/1392) Stop websocket `eth_subscribe` subscriptions (`newHeads`, `logs`, `newPendingTransactions`) from dropping events: start each subscription when it is created rather than when its goroutine first runs, and fix a lost wake-up in `stream.ReadBlocking` that left a subscriber asleep until the next event.
- [\#1316](https://github.com/cosmos/evm/pull/1316) Set the fee recipient module when building the ante handler so a restarted node doesn't panic on its first EVM tx before any Cosmos tx has run.
- [\#1302](https://github.com/cosmos/evm/pull/1302) Stop leaking the `eth_feeHistory` block fetcher goroutines when more than one fetch of a batch fails.
- [\#1336](https://github.com/cosmos/evm/pull/1336) (state-breaking) Bech32 precompile: `bech32ToHex` rejects addresses that are not 20 bytes instead of truncating them (for example a 32-byte module or ICA address) to an unrelated 20-byte address.
- [\#1275](https://github.com/cosmos/evm/pull/1275) Serve JSON-RPC without the EVM mempool instead of refusing to start; tx submission then returns `ErrMempoolDisabled`.
- [\#1287](https://github.com/cosmos/evm/pull/1287) Return an `unknown block` error from `eth_getLogs` / `eth_getFilterLogs` for the zero `blockHash` instead of crashing the handler with a nil pointer dereference.
- [\#1271](https://github.com/cosmos/evm/pull/1271) Return `null` from `eth_getTransactionReceipt` for unmined txs instead of retrying for up to ~51s, past `json-rpc.http-timeout`.
- [\#1265](https://github.com/cosmos/evm/pull/1265) Apply `json-rpc.evm-timeout` to `eth_estimateGas`, matching `eth_call`.
- [\#1214](https://github.com/cosmos/evm/pull/1214) Emit the canonical CometBFT block hash in the `newHeads` subscription so it matches `eth_getBlockByNumber` (completes [\#725](https://github.com/cosmos/evm/pull/725)).
- [\#1216](https://github.com/cosmos/evm/pull/1216) Fix blocking on mempool event bus unsubscribe.
- [\#1348](https://github.com/cosmos/evm/pull/1348) Return an error instead of panicking when the ICS02 `updateClient` precompile receives an empty client message.
- [\#1350](https://github.com/cosmos/evm/pull/1350) Fix a data race on the latest block height in the EVM JSON-RPC indexer service.
- [\#1324](https://github.com/cosmos/evm/pull/1324) Retry blocks the EVM JSON-RPC indexer fails to fetch or index instead of skipping them, and resume after a fetch error instead of stopping until restart.
- [GHSA-9mxw-68w9-5fxv](https://github.com/cosmos/evm/security/advisories/GHSA-9mxw-68w9-5fxv) Convert nested EIP-712 message fields in a single linear pass. The 32-message payload limit shipped in v0.7.5.

## v0.7.5

### API-BREAKING

- Remove the RIP-7212 `precompiles/p256` precompile, `crypto/secp256r1`, `StaticPrecompiles.WithP256Precompile` and `P256PrecompileAddress` in favor of go-ethereum's Osaka `P256VERIFY` precompile at the same address, and rename `StaticPrecompiles.WithPraguePrecompiles` to `WithOsakaPrecompiles`. Existing `0x100` entries in `ActiveStaticPrecompiles` remain valid and need no migration.

### BUG FIXES

- [GHSA-98f2-79f2-3p5p](https://github.com/cosmos/evm/security/advisories/GHSA-98f2-79f2-3p5p) Run the erc20 IBC error-ack/timeout reconversion of native ERC20 coins in a cached context, so a failed conversion leaves the refunded coins with the sender instead of escrowed in the erc20 module account. Cap and charge the reconversion gas on every path; propagate out-of-gas panics when the transaction's remaining gas is below the cap so an underfunded relay fails and can be retried.
- [GHSA-vpqf-rvwx-h9gr](https://github.com/cosmos/evm/security/advisories/GHSA-vpqf-rvwx-h9gr) (state-breaking) Reject an Ethereum transaction unless its bytes equal the Cosmos transaction envelope rebuilt from its signed `MsgEthereumTx`, so unsigned envelope data (unknown fields, extra fee coins, tips, memos, or `unordered` and `timeout_timestamp` settings) cannot bypass block-byte accounting or alter signed gas and fee limits.
- [GHSA-g4j8-fp3x-266f](https://github.com/cosmos/evm/security/advisories/GHSA-g4j8-fp3x-266f) (state-breaking) Charge the gas used by a failed EVM call in the IBC callbacks keeper to the callback gas meter, so a callback that runs out of gas on a relay with less than its commit gas limit reverts the acknowledgement or timeout tx for retry instead of completing with the callback skipped.
- [GHSA-qcm4-6mc8-8gwc](https://github.com/cosmos/evm/security/advisories/GHSA-qcm4-6mc8-8gwc) (state-breaking) Charge the SDK gas consumed by a stateful precompile's native action even when the action fails, so a reverting precompile call (for example an ICS20 transfer whose ERC20 conversion runs nested EVM calls) can no longer return its unused gas to the caller after doing unpaid work. Share the precompile call limit between a top-level StateDB and every StateDB nested in its precompile calls.
- [GHSA-r4w8-cwq3-38v3](https://github.com/cosmos/evm/security/advisories/GHSA-r4w8-cwq3-38v3) (state-breaking) Require gov precompile `submitProposal` messages to be in the codec's canonical JSON form, rejecting messages that set more than one member of a protobuf oneof and could be decoded differently across validators.

- [GHSA-g43m-jhw6-7whg](https://github.com/cosmos/evm/security/advisories/GHSA-g43m-jhw6-7whg) (state-breaking) Enforce the ibc-go v2 relayer allowlist (`AllowedRelayers`) in the ICS02 precompile's `updateClient`, mirroring the SDK `MsgUpdateClient` msg-server check, so a caller that is not on a client's allowlist can no longer advance or freeze the client through the precompile.
- [GHSA-jm8v-28c7-5pf6](https://github.com/cosmos/evm/security/advisories/GHSA-jm8v-28c7-5pf6) (state-breaking) Revert the EVM state to an explicit snapshot after running the governance precompile's `getTallyResult` query so the SDK tally, which deletes the votes of active proposals, can no longer erase live governance votes when invoked through a signed EVM transaction.
- [GHSA-6h3f-9jpj-8v6j](https://github.com/cosmos/evm/security/advisories/GHSA-6h3f-9jpj-8v6j) (state-breaking) Fix IBC receive callback post-execution balance check to only require the current packet's amount to be consumed, preventing a one-unit pre-fund of the derived receiver from persistently denying later callbacks.
- [GHSA-pxv8-9vr5-j8w9](https://github.com/cosmos/evm/security/advisories/GHSA-pxv8-9vr5-j8w9) Reserve a Cosmos tx's fee payer and fee granter in the mempool address reserver, preventing a pair of txs backed by the same granter balance from being admitted across the EVM and Cosmos pools and halting block production in ProcessProposal.
- [GHSA-w34r-rx2v-f69q](https://github.com/cosmos/evm/security/advisories/GHSA-w34r-rx2v-f69q) Run the ante handlers on every tx in evmd's `PrepareProposal` instead of only encoding it, so txs that have expired at the proposal's height or time (`timeout_height` below the proposal height, or `timeout_timestamp` before the proposal time) are left out of the proposal along with every later tx from the same sender. The mempool validates txs against the latest committed block, so such a tx was proposed, every validator rejected the proposal in `ProcessProposal`, and block finalization stalled. `NoCheckProposalTxVerifier` is removed.
- [GHSA-rr88-2jvc-fqwm](https://github.com/cosmos/evm/security/advisories/GHSA-rr88-2jvc-fqwm) (state-breaking) Reject a `MsgEthereumTx` in its msg handler unless the EVM ante handler verified it for the same sender in the same tx, so it can no longer be executed through paths that bypass the ante handlers (interchain accounts, governance proposals, authz, or any other module that dispatches msgs). Chains with a custom EVM ante handler must call `SetAnteVerifiedSender`, see the [v0.7.5 migration guide](docs/migrations/v0.7.4_to_v0.7.5.md). Also add `DenyListMsgRouter`, a message router that returns no handler for a list of denied msg types, for chains whose ante handler enforces rules on other msg types that must not be dispatched by another module. It is not needed for `MsgEthereumTx` and evmd does not use it.
- [GHSA-7cxm-ggr3-5j9j](https://github.com/cosmos/evm/security/advisories/GHSA-7cxm-ggr3-5j9j) (state-breaking) Enable the Osaka hardfork in the default EVM chain config, and update evmd to use Ethereum mainnet's default block gas limit (60M) instead of CometBFT's unlimited `-1`. `eth_estimateGas` caps its search at the Osaka transaction gas limit (2^24) while the fork is active.
- [GHSA-gmmv-9r53-wg5g](https://github.com/cosmos/evm/security/advisories/GHSA-gmmv-9r53-wg5g) Cap the `eth_feeHistory` `rewardPercentiles` count at 100 and reject duplicate percentiles, restoring the upstream `maxQueryLimit` guard so a single JSON-RPC request can no longer allocate a multi-gigabyte reward matrix.
- [GHSA-wgpp-mgq4-63f9](https://github.com/cosmos/evm/security/advisories/GHSA-wgpp-mgq4-63f9) Revert the multistore snapshot when a precompile call is rejected by the per-transaction call limit, so rejected calls no longer leak cache layers that are only written at commit time and delay block production.
- [GHSA-mr4v-c2v7-jcfx](https://github.com/cosmos/evm/security/advisories/GHSA-mr4v-c2v7-jcfx) Reject Cosmos transactions with no messages or with an invalid message at mempool admission.
- [GHSA-8cxx-vw6q-h8r8](https://github.com/cosmos/evm/security/advisories/GHSA-8cxx-vw6q-h8r8) Recover panics in the recheck mempool's ante handler calls so a pooled transaction that panics during CheckTx/ReCheck (e.g. an IBC timeout refund converting into a malicious ERC20) is rejected or dropped instead of crashing the node.
- [GHSA-pqc8-5qh6-qxjg](https://github.com/cosmos/evm/security/advisories/GHSA-pqc8-5qh6-qxjg) Stop applying the StateDB gas refund counter to internal EVM calls (e.g. from precompiles, the ERC20 module, or other native modules).
- [GHSA-r2rq-4qfm-5rqc](https://github.com/cosmos/evm/security/advisories/GHSA-r2rq-4qfm-5rqc) (state-breaking) Burn the native balance the EVM destroys on `StateDB` commit, so the `x/bank` total supply keeps matching the sum of balances.
- [GHSA-2999-w3cc-ccf6](https://github.com/cosmos/evm/security/advisories/GHSA-2999-w3cc-ccf6) Disable caller-supplied JavaScript tracer code in trace queries by default, including for `muxTracer` children. Operators can re-enable it with the new `json-rpc.enable-custom-js-tracers` app config option. The trace timeout is now parsed, and required to be positive, before any tracer is constructed.
- [GHSA-wprr-wxv3-pj87](https://github.com/cosmos/evm/security/advisories/GHSA-wprr-wxv3-pj87) Cap `eth_getProof` at 1024 storage keys and honor request cancellation between storage proof queries, preventing unauthenticated memory-exhaustion of the node.
- [GHSA-8jm6-pcc3-chx9](https://github.com/cosmos/evm/security/advisories/GHSA-8jm6-pcc3-chx9) (state-breaking) Reject precompile inputs whose decoded ABI representation exceeds the encoded input size before unpacking, so repeated tuple offsets aliasing one dynamic tail can no longer expand a small transaction into an unbounded amount of retained Go memory during block execution.
- [GHSA-9mxw-68w9-5fxv](https://github.com/cosmos/evm/security/advisories/GHSA-9mxw-68w9-5fxv) (state-breaking) Reject EIP-712 payloads containing more than 32 messages before conversion, since the superlinear cost of converting large payloads lets a single default-size transaction burn minutes of CPU in signature verification.
- [GHSA-m8j9-7x4m-73vw](https://github.com/cosmos/evm/security/advisories/GHSA-m8j9-7x4m-73vw) (state-breaking) Refuse EVM account and balance writes to any module account address regardless of amount, and check the reservation before persisting the account, so a reserved-but-never-materialized module address cannot be squatted by a plain `BaseAccount`.
- [GHSA-792f-p698-4rg8](https://github.com/cosmos/evm/security/advisories/GHSA-792f-p698-4rg8) (state-breaking) Skip bank balance events with addresses that are not exactly 20 bytes when mirroring precompile balance changes into the EVM StateDB, preventing long Cosmos addresses from crediting or debiting the 20-byte account sharing their suffix.
- (state-breaking) Use the Osaka precompile set: MODEXP enforces the EIP-7823 input bound and EIP-7883 pricing, and `P256VERIFY` (EIP-7951) is always available at `0x100` for 6900 gas, including after calls to other precompiles.
- Apply the EIP-7825 transaction gas limit cap in mempool validation.

## v0.7.4

### BUG FIXES
- [GHSA-9xwc-4fgh-f64f](https://github.com/cosmos/evm/security/advisories/GHSA-9xwc-4fgh-f64f) Avoid node crash from panics in the mempool insert queue.
- [GHSA-2m6r-q6x4-4w5g](https://github.com/cosmos/evm/security/advisories/GHSA-2m6r-q6x4-4w5g) Clamp the EIP-1559 priority tip cap against the fee cap before adding the base fee in the dynamic fee checker, so a transaction with a tip cap near `LegacyDec`'s upper limit no longer panics on overflow during mempool recheck, and recover panics in the mempool rechecker so a failing recheck rejects the transaction.
- [GHSA-7xxp-gq2c-x47x](https://github.com/cosmos/evm/security/advisories/GHSA-7xxp-gq2c-x47x) Reject EIP-712 signed transactions that set `timeout_timestamp`, `unordered`, a fee granter, or a fee payer, since these fields are excluded from the EIP-712 typed data and are not covered by the signature.
- [GHSA-c6xv-pppp-rjw6](https://github.com/cosmos/evm/security/advisories/GHSA-c6xv-pppp-rjw6) Refuse to self-destruct a contract that still has delegations, redelegations or unbonding delegations.
- [GHSA-p8x8-4gg6-prcc](https://github.com/cosmos/evm/security/advisories/GHSA-p8x8-4gg6-prcc) Cap an internal EVM call's gas limit at the gas remaining on the transaction's gas meter, and charge the EVM gas it used to the Cosmos gas meter when the post-execution `StateDB` commit or flush fails.
- [GHSA-wm4f-qpxp-rch4](https://github.com/cosmos/evm/security/advisories/GHSA-wm4f-qpxp-rch4) Check the precompile call limit before incrementing the counter and widen it to `uint64`, so rejected calls can no longer wrap it and reopen call slots. Reverted precompile calls still count against the limit.
- [\#1277](https://github.com/cosmos/evm/pull/1277) Reject invalid addresses in `tx evm send` instead of silently building a `MsgSend` to a mangled recipient, and pass bech32 recipients through unchanged.

## v0.7.2

### IMPROVEMENTS
- [\#1243](https://github.com/cosmos/evm/pull/1243) Deploy contracts from an EOA rather than a module account in the test helpers. It is also now required: contract creation bumps the sender's nonce, `SetAccount` persists nonce and balance together, and the EVM commit path may not write a module account's balance.

## v0.7.1

### IMPROVEMENTS
- [\#1239](https://github.com/cosmos/evm/pull/1239) Validate ICS-20 acknowledgement encoding in the erc20 IBC v2 middleware.

### BUG FIXES
- [\#1223](https://github.com/cosmos/evm/pull/1223) Reject EVM txs below the base fee at mempool insert instead of silently queuing them.

## v0.7.0

Follow the [migration document](docs/migrations/v0.6.x_to_v0.7.0.md) for upgrade instructions.

### API-BREAKING
- [\#1146](https://github.com/cosmos/evm/pull/1146) Remove `EndBlocker` based mempool updates, use `PrepareCheckStater` instead.

### IMPROVEMENTS

- [\#758](https://github.com/cosmos/evm/pull/758) Cleanup precompiles abi.json.
- [\#810](https://github.com/cosmos/evm/pull/810) Fix integration test suite to resolve lock contention problem from external app injection
- [\#811](https://github.com/cosmos/evm/pull/811) Use sdk's DefaultBondDenom for default evm denom in genesis.
- [\#823](https://github.com/cosmos/evm/pull/823) Remove authz dependency from test suite and EvmApp interface
- [\#829](https://github.com/cosmos/evm/pull/829) Seperate test app interface
- [\#968](https://github.com/cosmos/evm/pull/968) Use normal gas config in ibc transfer to prevent potential DoS attack
- [\#1029](https://github.com/cosmos/evm/pull/1029) Mark EvmCoinInfo.Decimals field as deprecated
- [\#1079](https://github.com/cosmos/evm/pull/1079) Access Control List is now case-insensitive
- [\#1103](https://github.com/cosmos/evm/pull/1103) Align normal gas metering in ibc erc20 callback.
- [\#1108](https://github.com/cosmos/evm/pull/1108) Add json-rpc http server request body limit.
- [\#1118](https://github.com/cosmos/evm/pull/1118) Cache chain denom for evm mempool
- [\#1008](https://github.com/cosmos/evm/pull/1008) Stop enforcing JSON-RPC global filter cap and allow reclaim filters via configurable idle timeout.
- [\#1130](https://github.com/cosmos/evm/pull/1130) Use `sdk.ValidateAuthority` in `x/vm`, `x/erc20`, and `x/feemarket` `MsgServer` handlers so authority can optionally be centralized via the consensus `AuthorityParams` introduced in cosmos-sdk v0.54.
- [\#1164](https://github.com/cosmos/evm/pull/1164) Remove zero gas config from `ics20.transferWithStateDB` so inner KV ops in ICS20 transfer execution are metered, mirroring [\#1103](https://github.com/cosmos/evm/pull/1103).

### FEATURES

- New application evm+cosmos mempool ("Krakatoa")
- [\#589](https://github.com/cosmos/evm/pull/589) Remove parallelization blockers via migration from transient to object store, refactoring of gas, indexing, and bloom utilities.
- [\#768](https://github.com/cosmos/evm/pull/768) Added ICS-02 Client Router precompile
- [\#815](https://github.com/cosmos/evm/pull/815) Support for multi gRPC query clients serve with old binary.
- [\#1082](https://github.com/cosmos/evm/pull/1082) Enable incarnation cache for verify result.
- [\#1096](https://github.com/cosmos/evm/pull/1096) Allow eth_call overrides work with static precompiles.

### BUG FIXES

- [GHSA-24g9-c87x-5662](https://github.com/cosmos/evm/security/advisories/GHSA-24g9-c87x-5662) Decode the stored validator operator address with the staking keeper's address codec (instead of the bech32-only global decoder) when deriving `block.coinbase`, in the distribution precompile's `claimRewards`, in the staking precompile's validator queries, and in `evmd`'s zero-height export, so a validator registered with a hex operator address no longer makes every EVM transaction in its blocks fail after the ante fee was charged.
- [\#1047](https://github.com/cosmos/evm/pull/1047) Resolve EthTxIndex -1 sentinel before uint cast in ReceiptsFromCometBlock, preventing transactionIndex overflow to MaxUint64.
- [\#965](https://github.com/cosmos/evm/pull/965) Fix gas double charging on EVM calls in IBCOnTimeoutPacketCallback.
- [\#869](https://github.com/cosmos/evm/pull/869) Fix erc20 IBC callbacks to check for native token transfer before parsing recipient.
- [\#860](https://github.com/cosmos/evm/pull/860) Fix EIP-712 signature verification to use configured EVM chain ID instead of parsing cosmos chain ID string and replace legacytx.StdSignBytes with the aminojson sign mode handler.
- [\#794](https://github.com/cosmos/evm/pull/794) Fix mempool.max-txs flag not using desired default of 0
- [\#748](https://github.com/cosmos/evm/pull/748) Fix DynamicFeeChecker in Cosmos ante handler to respect NoBaseFee feemarkets' parameter.
- [\#690](https://github.com/cosmos/evm/pull/690) Fix Ledger hardware wallet support for coin type 60.
- [\#769](https://github.com/cosmos/evm/pull/769) Fix erc20 ibc middleware to not to validate sender address format.
- [\#756](https://github.com/cosmos/evm/pull/756) Fix error message typo in NewMsgCancelProposal.
- [\#772](https://github.com/cosmos/evm/pull/772) Avoid panic on close if evm mempool not used.
- [\#774](https://github.com/cosmos/evm/pull/774) Emit proper allowance amount in erc20 event.
- [\#790](https://github.com/cosmos/evm/pull/790) fix panic in historical query due to missing EvmCoinInfo.
- [\#800](https://github.com/cosmos/evm/pull/800) Fix denom exponent validation in virtual fee deduct in vm module.
- [\#1132](https://github.com/cosmos/evm/pull/1132) Patch block-cumulative `log.Index` and eth-only `log.TxIndex` post-execution to fix indexing under BlockSTM.
- [\#817](https://github.com/cosmos/evm/pull/817) Align GetCoinbaseAddress to handle empty proposer address in contexts like CheckTx where proposer doesn't exist.
- [\#814](https://github.com/cosmos/evm/pull/814) Fix duplicated events in post tx processor.
- [\#816](https://github.com/cosmos/evm/pull/816) Avoid nil pointer when RPC requests execute before evmCoinInfo initialization in PreBlock with defaultEvmCoinInfo fallback.
- [\#828](https://github.com/cosmos/evm/pull/828) Validate decimals before conversion to prevent panic when coininfo is missing in historical queries.
- [\#905](https://github.com/cosmos/evm/pull/905) Fix EIP-6780 selfdestruct to properly delete contracts at pre-funded addresses by persisting code and account before DeleteAccount's IsContract check.
- [\#920](https://github.com/cosmos/evm/pull/920) Fix GetCoinbaseAddress to correctly convert validator operator address from Bech32 format to Ethereum address for block.coinbase opcode.
- [\#705](https://github.com/cosmos/evm/pull/705) Fix dynamic precompiles being disabled when EVM state overrides are used in eth_call.
- [\#967](https://github.com/cosmos/evm/pull/967) Fix return value of erc20 ibcv2 middleware to properly reflect application success and middleware failure.
- [\#992](https://github.com/cosmos/evm/pull/992) Respect the provided `gasCap` in `CallEVMWithData` instead of always used the default cap.
- [\#993](https://github.com/cosmos/evm/pull/993) Enforce `src_callback` contract address to match the packet sender for IBC acknowledgement and timeout callbacks to prevent arbitrary contract execution.
- [\#1061](https://github.com/cosmos/evm/pull/1061) Block nested ICS20 forwarding in source callbacks.
- [\#1050](https://github.com/cosmos/evm/pull/1050) Align precompile gas calculation with expected EVM gas semantics.
- [\#1107](https://github.com/cosmos/evm/pull/1107) Skip StateDB commit error transactions during receipt conversion to prevent `invalid message index` errors in block RPCs.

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
- [\#723](https://github.com/cosmos/evm/pull/723), [\#806](https://github.com/cosmos/evm/pull/806) Fix TransactionIndex in receipt generation to use actual EthTxIndex instead of loop index.
- [\#729](https://github.com/cosmos/evm/pull/729) Remove non-deterministic state mutation from EVM pre-blocker.
- [\#725](https://github.com/cosmos/evm/pull/725) Fix inconsistent block hash in json-rpc.
- [\#727](https://github.com/cosmos/evm/pull/727) Avoid nil pointer for `tx evm raw` due to uninitialized EVM coin info.
- [\#730](https://github.com/cosmos/evm/pull/730) Fix panic if evm mempool not used.
- [\#733](https://github.com/cosmos/evm/pull/733) Avoid rejecting tx with unsupported extension option for ExtensionOptionDynamicFeeTx.
- [\#736](https://github.com/cosmos/evm/pull/736) Add InitEvmCoinInfo upgrade to avoid panic when denom is not registered.
- [\#732](https://github.com/cosmos/evm/pull/732) Fix gas meter race condition in integration tests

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
- [\#720](https://github.com/cosmos/evm/pull/720) Refactor systemtests
- [\#734](https://github.com/cosmos/evm/pull/734) Disable evm mempool if max-txs set to -1.
- [\#743](https://github.com/cosmos/evm/pull/743) Apply state overrides to eth_estimateGas api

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
