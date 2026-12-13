package contracts

import (
	_ "embed"
	"html"
	"strings"
)

//go:embed vendor-terms.html
var vendorTerms string

func VendorTerms(issuer, vendor string) string {
	return strings.NewReplacer("{{issuer}}", html.EscapeString(issuer), "{{vendor}}", html.EscapeString(vendor)).Replace(vendorTerms)
}

//go:embed agency-terms.html
var agencyTerms string

func AgencyTerms(issuer string) string {
	return strings.ReplaceAll(agencyTerms, "{{issuer}}", html.EscapeString(issuer))
}
