package serdser

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestProjectionPreservesNilAndEmpty(t *testing.T) {
	f := func(i int) int { return i + 1 }
	require.Nil(t, MapSlice([]int(nil), f))
	require.Equal(t, []int{}, MapSlice([]int{}, f))
	require.Equal(t, []int{2, 3}, MapSlice([]int{1, 2}, f))
	require.Nil(t, MapOptional((*int)(nil), f))
	a := 1
	require.Equal(t, 2, *MapOptional(&a, f))
}
