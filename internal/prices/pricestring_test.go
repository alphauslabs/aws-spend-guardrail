package prices

import "testing"

// A cache rate the Price List doesn't give is written as not listed, never 0.
func TestPriceOfStringCacheNotListed(t *testing.T) {
	for _, tc := range []struct {
		p    PriceOf
		want string
	}{
		{PriceOf{In: 0.001, Out: 0.005}, "in 0.001 / out 0.005 per 1k"},
		{PriceOf{In: 0.00036, Out: 0.00301, CacheRead: 0.00009}, "in 0.00036 / out 0.00301 / cache read 0.00009 / cache write not listed per 1k"},
		{PriceOf{In: 0.002, Out: 0.01, CacheRead: 0.0001, CacheWrite: 0.0025}, "in 0.002 / out 0.01 / cache read 0.0001 / cache write 0.0025 per 1k"},
	} {
		if got := tc.p.String(); got != tc.want {
			t.Errorf("%+v: %q, want %q", tc.p, got, tc.want)
		}
	}
}
