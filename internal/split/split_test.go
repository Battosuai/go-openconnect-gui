package split

import (
	"errors"
	"net/netip"
	"testing"
)

func TestParseEntry(t *testing.T) {
	nets := map[string]string{
		"10.1.2.3/8":              "10.0.0.0/8",
		" 192.0.2.7 ":             "192.0.2.7/32",
		"2001:db8::1/32":          "2001:db8::/32",
		"[2001:db8::1]:443":       "2001:db8::1/128",
		"http://192.0.2.9:8080/x": "192.0.2.9/32",
	}
	for in, want := range nets {
		got, err := ParseEntry(in)
		if err != nil || got.Net.String() != want {
			t.Errorf("%q: got %v %v, want %s", in, got, err, want)
		}
	}
	hosts := map[string]string{
		"https://gitlab.example.io":               "gitlab.example.io",
		"https://user@Git.Example.com:8443/a/b?c": "git.example.com",
		"git.example.com.":                        "git.example.com",
	}
	for in, want := range hosts {
		got, err := ParseEntry(in)
		if err != nil || got.Host != want {
			t.Errorf("%q: got %v %v, want %s", in, got, err, want)
		}
	}
	for _, bad := range []string{"10.0.0.0/33", "not a host", "rm -rf;", "", "-x.com"} {
		if _, err := ParseEntry(bad); err == nil {
			t.Errorf("%q accepted", bad)
		}
	}
}

func TestResolve(t *testing.T) {
	lookup = func(h string) ([]string, error) {
		if h == "git.example.com" {
			return []string{"192.0.2.5", "2001:db8::5"}, nil
		}
		return nil, errors.New("nxdomain")
	}
	nets, notes := Resolve([]string{"10.0.0.0/8", "", "10.9.9.9/8", "git.example.com", "gone.example.com", "bad entry"})
	want := []netip.Prefix{
		netip.MustParsePrefix("10.0.0.0/8"),
		netip.MustParsePrefix("192.0.2.5/32"),
		netip.MustParsePrefix("2001:db8::5/128"),
	}
	if len(nets) != len(want) {
		t.Fatalf("nets: %v", nets)
	}
	for i := range want {
		if nets[i] != want[i] {
			t.Errorf("nets[%d] = %v, want %v", i, nets[i], want[i])
		}
	}
	if len(notes) != 3 {
		t.Errorf("notes: %q", notes)
	}
}
