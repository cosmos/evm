package testdata

import (
	contractutils "github.com/cosmos/evm/contracts/utils"
	evmtypes "github.com/cosmos/evm/x/vm/types"
)

// LoadTopiclessLogsContract loads the ERC20TopiclessLogs contract.
//
// This is a token whose transfer emits a valid Transfer event followed by a
// topicless log (LOG0) and returns no data, exercising the conversion log
// validation's handling of topicless logs.
func LoadTopiclessLogsContract() (evmtypes.CompiledContract, error) {
	return contractutils.LoadContractFromJSONFile("ERC20TopiclessLogs.json")
}
