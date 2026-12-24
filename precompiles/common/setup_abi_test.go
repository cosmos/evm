package common

import (
	"math/big"
	"strings"
	"testing"

	"github.com/ethereum/go-ethereum/accounts/abi"
	ethcommon "github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/core/vm"
	"github.com/holiman/uint256"
	"github.com/stretchr/testify/require"
)

const setupABIJSON = `[
	{"type":"function","name":"nonpayableMethod","stateMutability":"nonpayable","inputs":[],"outputs":[]},
	{"type":"function","name":"payableMethod","stateMutability":"payable","inputs":[],"outputs":[]},
	{"type":"function","name":"viewMethod","stateMutability":"view","inputs":[],"outputs":[]}
]`

func setupABIContract(t *testing.T, value *big.Int, input []byte) *vm.Contract {
	t.Helper()
	caller := ethcommon.HexToAddress("0x1000000000000000000000000000000000000001")
	precompileAddr := ethcommon.HexToAddress("0x2000000000000000000000000000000000000002")
	v, overflow := uint256.FromBig(value)
	require.False(t, overflow)
	contract := vm.NewContract(caller, precompileAddr, v, 30_000_000, nil)
	contract.Input = input
	return contract
}

func setupABIMethodID(t *testing.T, api abi.ABI, name string) []byte {
	t.Helper()
	m, ok := api.Methods[name]
	require.True(t, ok)
	id := make([]byte, 4)
	copy(id, m.ID)
	return id
}

// TestSetupABIValuePayability checks that SetupABI enforces ABI payability:
// attaching value to a non-payable method must revert, per Ethereum semantics.
func TestSetupABIValuePayability(t *testing.T) {
	api, err := abi.JSON(strings.NewReader(setupABIJSON))
	require.NoError(t, err)

	isTx := func(m *abi.Method) bool { return !m.Constant }

	// value + nonpayable method: must be rejected
	contract := setupABIContract(t, big.NewInt(1), setupABIMethodID(t, api, "nonpayableMethod"))
	_, _, err = SetupABI(api, contract, false, isTx)
	require.Error(t, err, "nonzero value sent to a nonpayable method must revert")

	// value + view method: must be rejected as well
	contract = setupABIContract(t, big.NewInt(1), setupABIMethodID(t, api, "viewMethod"))
	_, _, err = SetupABI(api, contract, false, isTx)
	require.Error(t, err, "nonzero value sent to a view method must revert")

	// value + payable method: allowed
	contract = setupABIContract(t, big.NewInt(1), setupABIMethodID(t, api, "payableMethod"))
	method, _, err := SetupABI(api, contract, false, isTx)
	require.NoError(t, err)
	require.Equal(t, "payableMethod", method.Name)

	// no value + nonpayable method: still fine
	contract = setupABIContract(t, big.NewInt(0), setupABIMethodID(t, api, "nonpayableMethod"))
	method, _, err = SetupABI(api, contract, false, isTx)
	require.NoError(t, err)
	require.Equal(t, "nonpayableMethod", method.Name)
}
