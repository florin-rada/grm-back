package insight

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestJSONMap_Value(t *testing.T) {
	v, err := JSONMap{"value": 1}.Value()
	require.NoError(t, err)
	require.JSONEq(t, `{"value":1}`, v.(string))

	v, err = JSONMap(nil).Value()
	require.NoError(t, err)
	require.Equal(t, "{}", v)
}

func TestJSONMap_Scan(t *testing.T) {
	var m JSONMap
	require.NoError(t, m.Scan([]byte(`{"a":"b"}`)))
	require.Equal(t, JSONMap{"a": "b"}, m)

	m = nil
	require.NoError(t, m.Scan(`{"n":2}`))
	require.Equal(t, JSONMap{"n": float64(2)}, m)

	m = JSONMap{"x": 1}
	require.NoError(t, m.Scan(nil))
	require.Nil(t, m)

	require.Error(t, m.Scan(42))
	require.Error(t, m.Scan([]byte(`{bad`)))
}
