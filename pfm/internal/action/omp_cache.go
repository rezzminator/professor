package action

import "strings"

// EnvOMPCache is omp's variable for how long the main chat's prompt cache lives. omp reads it while its own
// providers.cacheRetention setting is auto, the default.
const EnvOMPCache = "PI_CACHE_RETENTION"

const (
	ompCacheLong  = "long"  // 1h
	ompCacheShort = "short" // 5m
)

// OMPCacheEnv is a launch's environment entry for a cache choice, true for 1h.
func OMPCacheEnv(cache1H bool) string {
	if cache1H {
		return EnvOMPCache + "=" + ompCacheLong
	}
	return EnvOMPCache + "=" + ompCacheShort
}

// OMPCacheAsked is the cache choice omp's own variable in given asks for, true for 1h, nil for none.
func OMPCacheAsked(given func(name string) string) *bool {
	switch given(EnvOMPCache) {
	case ompCacheLong:
		return new(true)
	case ompCacheShort:
		return new(false)
	}
	return nil
}

// OMPCacheIn is OMPCacheAsked of a recipe's environment, whose last entry of a name counts.
func OMPCacheIn(env []string) *bool {
	return OMPCacheAsked(func(name string) string {
		value := ""
		for _, entry := range env {
			if set, found := strings.CutPrefix(entry, name+"="); found {
				value = set
			}
		}
		return value
	})
}
