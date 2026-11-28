package provider

import "testing"

func TestPickIP(t *testing.T) {
	cases := []struct {
		ips        []string
		want, then string
	}{
		{[]string{"192.0.2.1"}, "192.0.2.1", "192.0.2.1"},
		{[]string{"192.0.2.9", "192.0.2.1"}, "192.0.2.1", "192.0.2.1"},
		{[]string{"192.0.2.9"}, "192.0.2.1", "192.0.2.9"},
		{nil, "192.0.2.1", ""},
	}
	for _, c := range cases {
		if got := pickIP(c.ips, c.want); got != c.then {
			t.Errorf("pickIP(%v, %q) = %q, want %q", c.ips, c.want, got, c.then)
		}
	}
}
