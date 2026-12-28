package backend

import (
	gomath "math"
	"testing"

	"github.com/ethereum/go-ethereum/common/math"
	"github.com/stretchr/testify/require"
)

func TestValidateFeeHistoryBlockCount(t *testing.T) {
	testCases := []struct {
		name           string
		userBlockCount math.HexOrDecimal64
		maxBlockCount  int32
		expected       int64
		expectError    bool
	}{
		{
			name:           "zero",
			userBlockCount: 0,
			maxBlockCount:  100,
			expected:       0,
		},
		{
			name:           "at cap",
			userBlockCount: 100,
			maxBlockCount:  100,
			expected:       100,
		},
		{
			name:           "above cap",
			userBlockCount: 101,
			maxBlockCount:  100,
			expectError:    true,
		},
		{
			name:           "uint64 above int64 range",
			userBlockCount: math.HexOrDecimal64(uint64(1) << 63),
			maxBlockCount:  100,
			expectError:    true,
		},
		{
			name:           "max uint64",
			userBlockCount: math.HexOrDecimal64(gomath.MaxUint64),
			maxBlockCount:  100,
			expectError:    true,
		},
		{
			name:           "negative cap",
			userBlockCount: 0,
			maxBlockCount:  -1,
			expectError:    true,
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := validateFeeHistoryBlockCount(tc.userBlockCount, tc.maxBlockCount)
			if tc.expectError {
				require.Error(t, err)
				return
			}
			require.NoError(t, err)
			require.Equal(t, tc.expected, got)
		})
	}
}
