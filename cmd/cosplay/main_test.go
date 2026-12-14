package main

import "testing"

func TestJoinHostPort(t *testing.T) {
	cases := []struct {
		host string
		port int
		want string
	}{
		{"127.0.0.1", 8082, "127.0.0.1:8082"},
		{"localhost", 8082, "localhost:8082"},
		{"::1", 18983, "[::1]:18983"},
		{"[::1]", 18983, "[::1]:18983"},
		{"::", 8082, "[::]:8082"},
	}
	for _, tc := range cases {
		if got := joinHostPort(tc.host, tc.port); got != tc.want {
			t.Errorf("joinHostPort(%q, %d) = %q, want %q", tc.host, tc.port, got, tc.want)
		}
	}
}
