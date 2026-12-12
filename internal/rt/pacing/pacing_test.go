package pacing

import "testing"

func TestSetting(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		v    string
		want bool
	}{
		{"", false}, {"0", false}, {"false", false}, {"off", false}, {"No", false},
		{"1", true}, {"true", true}, {" on ", true}, {"YES", true},
		{"2", false}, {"uncapped", false},
	} {
		if got := Setting(tc.v); got != tc.want {
			t.Errorf("Setting(%q) = %v, want %v", tc.v, got, tc.want)
		}
	}
}
