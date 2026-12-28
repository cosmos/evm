package config

// DefaultEVMConfigTemplate defines the configuration template for the EVM RPC configuration.
const DefaultEVMConfigTemplate = `
###############################################################################
###                             EVM Configuration                           ###
###############################################################################

[evm]

# Tracer defines the 'vm.Tracer' type that the EVM will use when the node is run in
# debug mode. To enable tracing use the '--evm.tracer' flag when starting your node.
# Valid types are: json|struct|access_list|markdown
tracer = "{{ .EVM.Tracer }}"

# MaxTxGasWanted defines the gas wanted for each eth tx returned in ante handler in check tx mode.
max-tx-gas-wanted = {{ .EVM.MaxTxGasWanted }}

# EnablePreimageRecording enables tracking of SHA3 preimages in the VM
cache-preimage = {{ .EVM.EnablePreimageRecording }}

# EVMChainID is the EIP-155 compatible replay protection chain ID. This is separate from the Cosmos chain ID.
evm-chain-id = {{ .EVM.EVMChainID }}

# MinTip defines the minimum priority fee for the mempool.
min-tip = {{ .EVM.MinTip }}

# GethMetricsAddress defines the addr to bind the geth metrics server to. Default 127.0.0.1:8100.
geth-metrics-address = "{{ .EVM.GethMetricsAddress }}"

# Mempool configuration for EVM transactions
[evm.mempool]

# PriceLimit is the minimum gas price to enforce for acceptance into the pool (in wei)
price-limit = {{ .EVM.Mempool.PriceLimit }}

# PriceBump is the minimum price bump percentage to replace an already existing transaction (nonce)
price-bump = {{ .EVM.Mempool.PriceBump }}

# AccountSlots is the number of executable transaction slots guaranteed per account
account-slots = {{ .EVM.Mempool.AccountSlots }}

# GlobalSlots is the maximum number of executable transaction slots for all accounts
global-slots = {{ .EVM.Mempool.GlobalSlots }}

# AccountQueue is the maximum number of non-executable transaction slots permitted per account
account-queue = {{ .EVM.Mempool.AccountQueue }}

# GlobalQueue is the maximum number of non-executable transaction slots for all accounts
global-queue = {{ .EVM.Mempool.GlobalQueue }}

# Lifetime is the maximum amount of time non-executable transaction are queued
lifetime = "{{ .EVM.Mempool.Lifetime }}"

# IncludedNonceCacheSize is the maximum amount of evm txs that can be tracked for
# removal via nonce invalidation. This should be >= the number of txs that can
# be included in a block.
included-nonce-cache-size = {{ .EVM.Mempool.IncludedNonceCacheSize }}

# PendingTxProposalTimeout is the amount of time to spend waiting for rechecking of the mempool to complete when creating a proposal
pending-tx-proposal-timeout = "{{ .EVM.Mempool.PendingTxProposalTimeout }}"

# CheckTxTimeout is the timeout for async CheckTx handler.
check-tx-timeout = "{{ .EVM.Mempool.CheckTxTimeout }}"

# InsertQueueSize is the maximum number of transactions that can be in the insert queue at once (0 means unbounded)
insert-queue-size = "{{ .EVM.Mempool.InsertQueueSize }}"

# EnableTxTracker enables per-tx lifecycle telemetry from the mempool
# (queued/pending/included latencies). Disabled by default.
enable-tx-tracker = {{ .EVM.Mempool.EnableTxTracker }}

###############################################################################
###                           JSON RPC Configuration                        ###
###############################################################################

[json-rpc]

# Enable defines if the JSONRPC server should be enabled.
enable = {{ .JSONRPC.Enable }}

# Address defines the EVM RPC HTTP server address to bind to.
address = "{{ .JSONRPC.Address }}"

# Address defines the EVM WebSocket server address to bind to.
ws-address = "{{ .JSONRPC.WsAddress }}"

# WSOrigins defines the allowed origins for WebSocket connections.
# Example: ["localhost", "127.0.0.1", "myapp.example.com"]
ws-origins = [{{range $index, $elmt := .JSONRPC.WSOrigins}}{{if $index}}, {{end}}"{{$elmt}}"{{end}}]

# API defines a list of JSON-RPC namespaces that should be enabled
# Example: "eth,txpool,personal,net,debug,web3"
api = "{{range $index, $elmt := .JSONRPC.API}}{{if $index}},{{$elmt}}{{else}}{{$elmt}}{{end}}{{end}}"

# GasCap sets a cap on gas that can be used in eth_call/estimateGas (0=infinite). Default: 25,000,000.
gas-cap = {{ .JSONRPC.GasCap }}

# Allow insecure account unlocking when account-related RPCs are exposed by http
allow-insecure-unlock = {{ .JSONRPC.AllowInsecureUnlock }}

# EVMTimeout is the global timeout for eth_call and eth_estimateGas. Default: 5s.
evm-timeout = "{{ .JSONRPC.EVMTimeout }}"

# TxFeeCap is the global tx-fee cap for send transaction. Default: 1eth.
txfee-cap = {{ .JSONRPC.TxFeeCap }}

# FilterTimeout defines when an idle filter expires.
# Filters are reclaimed via this idle sweep (matching upstream go-ethereum);
# front the JSON-RPC server with a reverse proxy if you need rate limiting.
filter-timeout = "{{ .JSONRPC.FilterTimeout }}"

# FilterCleanupInterval defines how often expired filters are cleaned up.
filter-cleanup-interval = "{{ .JSONRPC.FilterCleanupInterval }}"

# FeeHistoryCap sets the global cap for total number of blocks that can be fetched
feehistory-cap = {{ .JSONRPC.FeeHistoryCap }}

# LogsCap defines the max number of results can be returned from single 'eth_getLogs' query.
logs-cap = {{ .JSONRPC.LogsCap }}

# BlockRangeCap defines the max block range allowed for 'eth_getLogs' query.
block-range-cap = {{ .JSONRPC.BlockRangeCap }}

# HTTPTimeout is the read/write timeout of http json-rpc server.
http-timeout = "{{ .JSONRPC.HTTPTimeout }}"

# HTTPIdleTimeout is the idle timeout of http json-rpc server.
http-idle-timeout = "{{ .JSONRPC.HTTPIdleTimeout }}"

# HTTPBodyLimit is the maximum request body size in bytes for json-rpc http server.
http-body-limit = {{ .JSONRPC.HTTPBodyLimit }}

# AllowUnprotectedTxs restricts unprotected (non EIP155 signed) transactions to be submitted via
# the node's RPC when the global parameter is disabled.
allow-unprotected-txs = {{ .JSONRPC.AllowUnprotectedTxs }}

# MaxOpenConnections sets the maximum number of simultaneous connections
# for the server listener.
max-open-connections = {{ .JSONRPC.MaxOpenConnections }}

# EnableIndexer enables the custom transaction indexer for the EVM (ethereum transactions).
enable-indexer = {{ .JSONRPC.EnableIndexer }}

# MetricsAddress defines the EVM Metrics server address to bind to. Pass --metrics in CLI to enable
# Prometheus metrics path: /debug/metrics/prometheus
metrics-address = "{{ .JSONRPC.MetricsAddress }}"

# Maximum number of requests in a batch.
batch-request-limit = {{ .JSONRPC.BatchRequestLimit }}

# Maximum number of bytes returned from a batched call.
batch-response-max-size = {{ .JSONRPC.BatchResponseMaxSize }}

# Enabled profiling in the debug namespace
enable-profiling = {{ .JSONRPC.EnableProfiling }}

# Allow trace queries to evaluate custom JavaScript tracer code. The tracer constructor runs before the
# trace timeout applies and cannot be interrupted, so this SHOULD NOT be enabled on nodes that serve
# untrusted trace requests.
enable-custom-js-tracers = {{ .JSONRPC.EnableCustomJSTracers }}

###############################################################################
###                             TLS Configuration                           ###
###############################################################################

[tls]

# Certificate path defines the cert.pem file path for the TLS configuration.
certificate-path = "{{ .TLS.CertificatePath }}"

# Key path defines the key.pem file path for the TLS configuration.
key-path = "{{ .TLS.KeyPath }}"
`
