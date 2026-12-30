package action

import (
	"slices"
	"strings"
	"testing"
)

// A cache choice is one variable of the launch, over one the shell pfm runs in exports; no choice adds nothing.
func TestPlanOMPCarriesTheCacheChoice(t *testing.T) {
	for _, test := range []struct {
		name   string
		choice *bool
		want   string // of the chat, born in a shell that exports the other choice
	}{
		{"1h", new(true), "long"},
		{"5m", new(false), "short"},
		{"none", nil, ""},
	} {
		t.Run(test.name, func(t *testing.T) {
			request := ompRequest(t)
			request.Cache1H = test.choice
			plan, err := PlanOMP(request)
			if err != nil {
				t.Fatal(err)
			}
			if got := lastEnvironmentValueNative(plan.SeatRun.Env, EnvOMPCache); got != test.want {
				t.Errorf("planned %s = %q, want %q", EnvOMPCache, got, test.want)
			}
			if got := launchEnv(t, plan.Run)[EnvOMPCache]; got != test.want {
				t.Errorf("command line %s = %q, want %q", EnvOMPCache, got, test.want)
			}
			if slices.Contains(plan.SeatRun.Unset, EnvOMPCache) {
				t.Errorf("the launch strips its own %s", EnvOMPCache)
			}
			if test.choice == nil {
				return
			}
			inherited := OMPCacheEnv(!*test.choice)
			got := slices.DeleteFunc(plan.SeatRun.Environ([]string{"HOME=/h", inherited}), func(entry string) bool {
				return !strings.HasPrefix(entry, EnvOMPCache+"=")
			})
			if want := []string{OMPCacheEnv(*test.choice)}; !slices.Equal(got, want) {
				t.Errorf("over an inherited %s the chat gets %q, want %q", inherited, got, want)
			}
		})
	}
}

func TestOMPCacheReadsBackWhatItWrote(t *testing.T) {
	for _, choice := range []bool{true, false} {
		if got := OMPCacheIn([]string{OMPCacheEnv(!choice), "A=b", OMPCacheEnv(choice)}); got == nil || *got != choice {
			t.Errorf("OMPCacheIn of %v = %v", choice, got)
		}
	}
	for _, env := range [][]string{nil, {EnvOMPCache + "=none"}, {EnvOMPCache + "="}} {
		if got := OMPCacheIn(env); got != nil {
			t.Errorf("OMPCacheIn(%q) = %v, want no choice", env, *got)
		}
	}
}
