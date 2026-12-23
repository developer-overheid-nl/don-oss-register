package models

import (
	commonfilters "github.com/developer-overheid-nl/don-register-common/v2/filters"
	commonpagination "github.com/developer-overheid-nl/don-register-common/v2/pagination"
)

type ListRepositorysSearchParams struct {
	Page         int
	PerPage      int
	Organisation []string
	Query        string
}

type ListRepositorysParams struct {
	Page               int
	PerPage            int
	Organisation       []string
	Query              string
	PublicCode         *bool
	Archived           *bool
	Mirror             *bool
	LastActivityAfter  *string
	SoftwareType       []string
	DevelopmentStatus  []string
	AvailableLanguages []string
	MaintenanceType    []string
	License            []string
	Platforms          []string
	SortBy             *string
	SortOrder          *string
}

func (p *ListRepositorysParams) RepositoryFilters() *RepositoryFiltersParams {
	if p == nil {
		return &RepositoryFiltersParams{}
	}
	return &RepositoryFiltersParams{
		Organisation:       append([]string(nil), p.Organisation...),
		Query:              p.Query,
		PublicCode:         p.PublicCode,
		Archived:           p.Archived,
		Mirror:             p.Mirror,
		LastActivityAfter:  p.LastActivityAfter,
		SoftwareType:       append([]string(nil), p.SoftwareType...),
		DevelopmentStatus:  append([]string(nil), p.DevelopmentStatus...),
		AvailableLanguages: append([]string(nil), p.AvailableLanguages...),
		MaintenanceType:    append([]string(nil), p.MaintenanceType...),
		License:            append([]string(nil), p.License...),
		Platforms:          append([]string(nil), p.Platforms...),
	}
}

type Pagination = commonpagination.Pagination

type FilterOption = commonfilters.FilterOption

type FilterGroup = commonfilters.FilterGroup

type FilterCount = commonfilters.FilterCount

type OrgFilterCount = commonfilters.FilterCount

type RepositoryFilterCounts struct {
	PublicCode         int
	Archived           int
	Mirror             int
	LastActivityAfter  *int
	SoftwareType       []FilterCount
	DevelopmentStatus  []FilterCount
	MaintenanceType    []FilterCount
	License            []FilterCount
	Platforms          []FilterCount
	AvailableLanguages []FilterCount
	Organisation       []OrgFilterCount
}

type RepositoryFiltersParams struct {
	Organisation       []string
	Query              string
	PublicCode         *bool
	Archived           *bool
	Mirror             *bool
	LastActivityAfter  *string
	SoftwareType       []string
	DevelopmentStatus  []string
	AvailableLanguages []string
	MaintenanceType    []string
	License            []string
	Platforms          []string
}
