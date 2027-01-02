package config

import "testing"

func TestLoopbackAddrOfAListenAddress(t *testing.T) {
	had := hasIPv6Loopback
	t.Cleanup(func() { hasIPv6Loopback = had })
	for _, tc := range []struct{ listen, with6, without6 string }{
		{"127.0.0.1:6767", "127.0.0.1:6767", "127.0.0.1:6767"},
		{"0.0.0.0:6767", "127.0.0.1:6767", "127.0.0.1:6767"},
		{"[::]:6767", "[::1]:6767", "127.0.0.1:6767"}, // a container without IPv6 has no ::1
		{":6767", "127.0.0.1:6767", "127.0.0.1:6767"},
		{"192.0.2.7:6767", "192.0.2.7:6767", "192.0.2.7:6767"},
	} {
		for has, want := range map[bool]string{true: tc.with6, false: tc.without6} {
			hasIPv6Loopback = func() bool { return has }
			if got := LoopbackAddr(tc.listen); got != want {
				t.Errorf("%s with ::1 %v: got %s want %s", tc.listen, has, got, want)
			}
		}
	}
}
