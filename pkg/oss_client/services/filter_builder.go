package services

import (
	"github.com/developer-overheid-nl/don-oss-register/pkg/oss_client/models"
	commonfilters "github.com/developer-overheid-nl/don-register-common/v2/filters"
)

func buildPublicCodeGroup(p *models.RepositoryFiltersParams, counts *models.RepositoryFilterCounts) models.FilterGroup {
	value := p == nil || p.PublicCode == nil || *p.PublicCode
	return models.FilterGroup{
		Key:         "publiccode",
		Label:       "Heeft publiccode.yml",
		Description: "Filter repositories op aanwezigheid van een publiccode.yml bestand.",
		Type:        "toggle",
		Value:       value,
		Count:       &counts.PublicCode,
	}
}

func buildArchivedGroup(p *models.RepositoryFiltersParams, counts *models.RepositoryFilterCounts) models.FilterGroup {
	value := p != nil && p.Archived != nil && *p.Archived
	return models.FilterGroup{
		Key:         "archived",
		Label:       "Toon archived repos",
		Description: "Toon repositories die als archived zijn gemarkeerd.",
		Type:        "toggle",
		Value:       value,
		Count:       &counts.Archived,
	}
}

func buildMirrorGroup(p *models.RepositoryFiltersParams, counts *models.RepositoryFilterCounts) models.FilterGroup {
	value := p != nil && p.Mirror != nil && *p.Mirror
	return models.FilterGroup{
		Key:         "mirror",
		Label:       "Toon mirrors",
		Description: "Toon repositories die een kopie zijn van een repository elders, zoals de mirrors op code.overheid.nl.",
		Type:        "toggle",
		Value:       value,
		Count:       &counts.Mirror,
	}
}

func buildLastActivityGroup(p *models.RepositoryFiltersParams, counts *models.RepositoryFilterCounts) models.FilterGroup {
	var value any
	if p.LastActivityAfter != nil {
		value = *p.LastActivityAfter
	}
	return models.FilterGroup{
		Key:         "lastActivityAfter",
		Label:       "Actief na",
		Description: "Toon repositories die na de opgegeven datum nog activiteit hebben gehad.",
		Type:        "date",
		Value:       value,
		Count:       counts.LastActivityAfter,
	}
}

func buildSoftwareTypeGroup(p *models.RepositoryFiltersParams, counts *models.RepositoryFilterCounts) models.FilterGroup {
	return models.FilterGroup{
		Key:         "softwareType",
		Label:       "Software type",
		Description: "Het type software zoals gedefinieerd in publiccode.yml.",
		Type:        "multi-select",
		Options:     buildMultiSelectOptions(counts.SoftwareType, selectedSet(p.SoftwareType), models.SoftwareTypeLabels),
	}
}

func buildDevelopmentStatusGroup(p *models.RepositoryFiltersParams, counts *models.RepositoryFilterCounts) models.FilterGroup {
	return models.FilterGroup{
		Key:         "developmentStatus",
		Label:       "Ontwikkelstatus",
		Description: "De huidige ontwikkelstatus van de software.",
		Type:        "multi-select",
		Options:     buildMultiSelectOptions(counts.DevelopmentStatus, selectedSet(p.DevelopmentStatus), models.DevelopmentStatusLabels),
	}
}

func buildMaintenanceTypeGroup(p *models.RepositoryFiltersParams, counts *models.RepositoryFilterCounts) models.FilterGroup {
	return models.FilterGroup{
		Key:         "maintenanceType",
		Label:       "Onderhoud",
		Description: "Hoe het onderhoud van de software is georganiseerd.",
		Type:        "multi-select",
		Options:     buildMultiSelectOptions(counts.MaintenanceType, selectedSet(p.MaintenanceType), models.MaintenanceTypeLabels),
	}
}

func buildPlatformsGroup(p *models.RepositoryFiltersParams, counts *models.RepositoryFilterCounts) models.FilterGroup {
	return models.FilterGroup{
		Key:         "platforms",
		Label:       "Platforms",
		Description: "De platforms waarop de software beschikbaar is.",
		Type:        "multi-select",
		Options:     buildMultiSelectOptions(counts.Platforms, selectedSet(p.Platforms), models.PlatformLabels),
	}
}

func buildAvailableLanguagesGroup(p *models.RepositoryFiltersParams, counts *models.RepositoryFilterCounts) models.FilterGroup {
	selected := selectedSet(p.AvailableLanguages)
	options := make([]models.FilterOption, 0, len(counts.AvailableLanguages))
	for _, fc := range counts.AvailableLanguages {
		options = append(options, models.FilterOption{
			Value:    fc.Value,
			Label:    languageLabel(fc.Value),
			Count:    fc.Count,
			Selected: selected[fc.Value],
		})
	}
	options = appendMissingSelectedOptions(options, selected, func(value string) models.FilterOption {
		return models.FilterOption{
			Value:    value,
			Label:    languageLabel(value),
			Selected: true,
		}
	})
	sortFilterOptions(options)
	return models.FilterGroup{
		Key:         "availableLanguages",
		Label:       "Beschikbare talen",
		Description: "De talen waarin de software beschikbaar is.",
		Type:        "multi-select",
		Options:     options,
	}
}

func buildLicenseGroup(p *models.RepositoryFiltersParams, counts *models.RepositoryFilterCounts) models.FilterGroup {
	selected := selectedSet(p.License)
	options := make([]models.FilterOption, 0, len(counts.License))
	for _, fc := range counts.License {
		options = append(options, models.FilterOption{
			Value:    fc.Value,
			Label:    fc.Value,
			Count:    fc.Count,
			Selected: selected[fc.Value],
		})
	}
	options = appendMissingSelectedOptions(options, selected, func(value string) models.FilterOption {
		return models.FilterOption{
			Value:    value,
			Label:    value,
			Selected: true,
		}
	})
	sortFilterOptions(options)
	return models.FilterGroup{
		Key:         "license",
		Label:       "Licentie",
		Description: "De open source licentie van de software (SPDX-identifier).",
		Type:        "multi-select",
		Options:     options,
	}
}

// organisationShowTop is how many organisations the filter shows before the
// user searches or expands the list.
const organisationShowTop = 10

func buildOrganisationGroup(p *models.RepositoryFiltersParams, counts *models.RepositoryFilterCounts) models.FilterGroup {
	selected := selectedSet(p.Organisation)
	options := make([]models.FilterOption, 0, len(counts.Organisation))
	for _, fc := range counts.Organisation {
		options = append(options, models.FilterOption{
			Value:    fc.Value,
			Label:    fc.Label,
			Count:    fc.Count,
			Selected: selected[fc.Value],
		})
	}
	options = appendMissingSelectedOptions(options, selected, func(value string) models.FilterOption {
		return models.FilterOption{
			Value:    value,
			Label:    value,
			Selected: true,
		}
	})
	// A search-multi-select shows only the first options, so the largest go first.
	commonfilters.SortOptionsByCount(options)
	showTop := organisationShowTop
	return models.FilterGroup{
		Key:         "organisation",
		Label:       "Organisatie",
		Description: "De overheidsorganisatie die de repository beheert.",
		Type:        commonfilters.TypeSearchMultiSelect,
		Options:     options,
		ShowTop:     &showTop,
	}
}

func buildMultiSelectOptions(counts []models.FilterCount, selected map[string]bool, labels map[string][2]string) []models.FilterOption {
	return commonfilters.LabeledOptions(counts, selected, labels, true)
}

func appendMissingSelectedOptions(options []models.FilterOption, selected map[string]bool, build func(string) models.FilterOption) []models.FilterOption {
	return commonfilters.AppendMissingSelectedOptions(options, selected, build)
}

func languageLabel(value string) string {
	if label, ok := models.LanguageLabels[value]; ok {
		return label
	}
	return value
}

func selectedSet(values []string) map[string]bool {
	return commonfilters.SelectedSet(values)
}

func sortFilterOptions(options []models.FilterOption) {
	commonfilters.SortOptions(options)
}
