package models

import "strings"

// CompanyDirectory defines navigation scopes, not separate company entities.
type CompanyDirectory struct {
	TypeID      int
	Path        string
	Label       string
	Description string
}

func CompanyDirectories() []CompanyDirectory {
	return []CompanyDirectory{
		{3, "/companies/vendors", "Vendors", "Find your media owners and inventory partners."},
		{2, "/companies/agencies", "Agencies", "Find your agency partners and their contacts."},
		{1, "/companies/clients", "Clients", "Find your clients and advertisers and their contacts."},
		{0, "/companies", "All companies", "Your vendors, agencies and clients in one place."},
	}
}

func CompanyDirectoryForPath(path string) CompanyDirectory {
	path = strings.TrimPrefix(path, "/api/v1")
	for _, scope := range CompanyDirectories() {
		if scope.Path == path {
			return scope
		}
	}
	return CompanyDirectoryForType(0)
}

func CompanyDirectoryForType(id int) CompanyDirectory {
	for _, scope := range CompanyDirectories() {
		if scope.TypeID == id {
			return scope
		}
	}
	return CompanyDirectory{Path: "/companies", Label: "All companies", Description: "Your vendors, agencies and clients in one place."}
}
