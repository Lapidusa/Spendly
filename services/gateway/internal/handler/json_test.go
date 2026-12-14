package handler

import (
	"math"
	"testing"
)

func TestStrictStringsAndNumbers(t *testing.T) {
	for _, tc := range []struct {
		data, want string
		valid      bool
	}{
		{`{"value":"\uD800"}`, "", false},
		{`{"value":"\uDC00"}`, "", false},
		{`{"value":"\uD83D\uDE00"}`, "😀", true},
		{`{"value":"\\uD800"}`, `\uD800`, true},
		{`{"value":"\uFFFD"}`, "�", true},
		{`{"value":"x","\u0076alue":"y"}`, "", false},
		{`{"value":"x"}{}`, "", false},
	} {
		var value string
		ok := decodeObject([]byte(tc.data), map[string]any{"value": &value})
		if ok != tc.valid || ok && value != tc.want {
			t.Errorf("valid=%t for %s", ok, tc.data)
		}
	}
	var amount int64
	if !decodeObject([]byte(`{"value":9223372036854775807}`), map[string]any{"value": &amount}) || amount != math.MaxInt64 {
		t.Fatal("int64 precision lost")
	}
}
