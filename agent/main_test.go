package main

import (
	"reflect"
	"testing"
)

func TestParseZones(t *testing.T) {
	cases := []struct {
		in   string
		want []string
	}{
		{"asia-shanghai", []string{"asia-shanghai"}},
		{"asia-shanghai, asia-shanghai-win,asia-shanghai,", []string{"asia-shanghai", "asia-shanghai-win"}},
		{"  ,  ", []string{}},
	}
	for _, tc := range cases {
		got := parseZones(tc.in)
		if !reflect.DeepEqual(got, tc.want) {
			t.Fatalf("parseZones(%q) = %v, want %v", tc.in, got, tc.want)
		}
	}
}
