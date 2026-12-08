package api

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/nuulab/goflow/pkg/trace"
)

func TestSkipTracing(t *testing.T) {
	req := func(method, path string, hdr ...string) *http.Request {
		r := httptest.NewRequest(method, path, nil)
		for i := 0; i+1 < len(hdr); i += 2 {
			r.Header.Set(hdr[i], hdr[i+1])
		}
		return r
	}
	for _, c := range []struct {
		r    *http.Request
		skip bool
	}{
		{req(http.MethodGet, "/console/"), true},
		{req(http.MethodGet, "/console/assets/index.js"), true},
		{req(http.MethodGet, "/api/traces"), true},
		{req(http.MethodGet, "/api/traces/abc"), true},
		{req(http.MethodGet, "/api/jobs", trace.ClientHeader, "console"), true},
		{req(http.MethodGet, "/api/workflows/x/stream"), true},
		{req(http.MethodGet, "/api/jobs"), false},
		{req(http.MethodPost, "/api/jobs", trace.ClientHeader, "console"), false},
		{req(http.MethodPost, "/console/api/session"), false},
	} {
		if got := skipTracing(c.r); got != c.skip {
			t.Errorf("%s %s (%v) skip = %v, want %v", c.r.Method, c.r.URL.Path, c.r.Header, got, c.skip)
		}
	}
}
