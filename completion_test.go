package main

import (
	"slices"
	"testing"
)

func TestCompletion(t *testing.T) {
	for _, tc := range []struct{ prev, want, skip []string }{
		{nil, []string{"server", "manager", "--watch", "completion"}, []string{"all", "main"}},
		{[]string{"server", "-w"}, []string{"manager"}, []string{"server", "--watch", "-w"}},
		{[]string{"manager"}, []string{"server"}, []string{"manager", "apk", "msix"}},
		{[]string{"apk"}, []string{"msix", "website"}, []string{"manager", "apk"}},
		{[]string{"completion"}, []string{"powershell", "bash", "zsh", "fish"}, []string{"manager"}},
	} {
		got := completions(tc.prev)
		for _, w := range tc.want {
			if !slices.Contains(got, w) {
				t.Errorf("missing %q in %v", w, got)
			}
		}
		for _, w := range tc.skip {
			if slices.Contains(got, w) {
				t.Errorf("unexpected %q in %v", w, got)
			}
		}
	}
}
