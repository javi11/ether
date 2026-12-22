package config

import "testing"

func TestResolutionMenu(t *testing.T) {
	for _, tc := range []struct {
		cfg  Resolver
		want bool
	}{
		{Resolver{}, false},
		{Resolver{OneVersionPerResolution: true}, true},
		{Resolver{CombinedVersions: true}, true},
		{Resolver{OneVersionPerResolution: true, CombinedVersions: true}, true},
	} {
		if got := tc.cfg.ResolutionMenu(); got != tc.want {
			t.Errorf("ResolutionMenu(%+v) = %v, want %v", tc.cfg, got, tc.want)
		}
	}
}
