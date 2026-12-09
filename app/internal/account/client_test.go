package account

import "testing"

func TestClientNetwork(t *testing.T) {
	cases := map[string]string{
		"187.190.111.20":                         "187.190.111.20",
		"::ffff:187.190.111.20":                  "187.190.111.20",
		"2806:2f0:9020:a1b2:1c3d:4e5f:6a7b:8c9d": "2806:2f0:9020:a1b2::/64",
		"2806:2f0:9020:a1b2:ffff:0:0:1":          "2806:2f0:9020:a1b2::/64",
		"no-es-ip":                               "no-es-ip",
	}
	for ip, want := range cases {
		if got := (Client{IP: ip}).Network(); got != want {
			t.Errorf("%s: esperaba %s y salió %s", ip, want, got)
		}
	}
}
