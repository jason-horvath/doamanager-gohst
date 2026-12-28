package services

import "testing"

func TestReturnPath(t *testing.T) {
	for _, path := range []string{"https://outside.test/", "//outside.test/", "/%2foutside.test/", "/%5coutside.test/", "/auth/login", "/api/v1/account", "relative", "/dashboard#fragment", "/%0d%0aLocation:outside"} {
		if got := ReturnPath(path); got != "/dashboard" {
			t.Errorf("unsafe destination %q accepted as %q", path, got)
		}
	}
	for _, path := range []string{"/dashboard", "/campaigns/123?tab=flights", "/portal/companies/42/campaigns/123/rfp"} {
		if got := ReturnPath(path); got != path {
			t.Errorf("lost local destination: got %q, want %q", got, path)
		}
	}
}
