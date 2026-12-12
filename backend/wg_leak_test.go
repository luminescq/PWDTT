package backend

import (
	"reflect"
	"testing"
)

func TestSplitWGAddresses(t *testing.T) {
	cases := map[string][]string{
		"":                             nil,
		"10.8.0.2/24":                  {"10.8.0.2/24"},
		"10.8.0.2/24, fd00::2/64":      {"10.8.0.2/24", "fd00::2/64"},
		" 10.8.0.2/24 ,, fd00::2/64  ": {"10.8.0.2/24", "fd00::2/64"},
		"fd00::2/64":                   {"fd00::2/64"},
	}
	for in, want := range cases {
		if got := splitWGAddresses(in); !reflect.DeepEqual(got, want) {
			t.Errorf("splitWGAddresses(%q) = %v, want %v", in, got, want)
		}
	}
}

func TestIsIPv6CIDR(t *testing.T) {
	cases := map[string]bool{
		"10.0.0.0/8": false,
		"0.0.0.0/0":  false,
		"fd00::/64":  true,
		"::/0":       true,
		"::1":        true,
	}
	for in, want := range cases {
		if got := isIPv6CIDR(in); got != want {
			t.Errorf("isIPv6CIDR(%q) = %v, want %v", in, got, want)
		}
	}
}

func TestPlanLinuxAllowedRoutes(t *testing.T) {
	cases := []struct {
		name           string
		allowed        []string
		wantV4, wantV6 []string
		wantNeedDef    bool
	}{
		{
			name:        "только IPv4 — нужен защитный default",
			allowed:     []string{"0.0.0.0/0"},
			wantV4:      []string{"0.0.0.0/0"},
			wantV6:      nil,
			wantNeedDef: true,
		},
		{
			name:        "IPv4 + IPv6-префиксы — нужен защитный default",
			allowed:     []string{"0.0.0.0/0", "fd00::/64"},
			wantV4:      []string{"0.0.0.0/0"},
			wantV6:      []string{"fd00::/64"},
			wantNeedDef: true,
		},
		{
			name:        "IPv6 default из конфига — защита не нужна",
			allowed:     []string{"0.0.0.0/0", "::/0"},
			wantV4:      []string{"0.0.0.0/0"},
			wantV6:      []string{"::/0"},
			wantNeedDef: false,
		},
		{
			name:        "пусто — защитный default нужен",
			allowed:     nil,
			wantV4:      nil,
			wantV6:      nil,
			wantNeedDef: true,
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			v4, v6, need := planLinuxAllowedRoutes(c.allowed)
			if !reflect.DeepEqual(v4, c.wantV4) {
				t.Errorf("v4 = %v, want %v", v4, c.wantV4)
			}
			if !reflect.DeepEqual(v6, c.wantV6) {
				t.Errorf("v6 = %v, want %v", v6, c.wantV6)
			}
			if need != c.wantNeedDef {
				t.Errorf("needV6Default = %v, want %v", need, c.wantNeedDef)
			}
		})
	}
}
