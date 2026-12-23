package repositories

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"sort"
	"strings"
	"time"

	"github.com/developer-overheid-nl/don-oss-register/pkg/oss_client/helpers/util"
	"github.com/developer-overheid-nl/don-oss-register/pkg/oss_client/models"
	commonfilters "github.com/developer-overheid-nl/don-register-common/v2/filters"
	commonpagination "github.com/developer-overheid-nl/don-register-common/v2/pagination"
	commonquery "github.com/developer-overheid-nl/don-register-common/v2/query"
	"gorm.io/gorm"
)

type RepositoriesRepository interface {
	GetRepositorys(ctx context.Context, page, perPage int, p *models.RepositoryFiltersParams, sorting models.RepositorySort) ([]models.Repository, models.Pagination, error)
	GetRepositoryByID(ctx context.Context, oasUrl string) (*models.Repository, error)
	SaveRepository(ctx context.Context, repository *models.Repository) error
	SearchRepositorys(ctx context.Context, page, perPage int, organisations []string, query string) ([]models.Repository, models.Pagination, error)
	SaveOrganisatie(organisation *models.Organisation) error
	AllRepositorys(ctx context.Context) ([]models.Repository, error)
	GetOrganisations(ctx context.Context, page, perPage int) ([]models.Organisation, models.Pagination, error)
	FindOrganisationByURI(ctx context.Context, uri string) (*models.Organisation, error)
	GetGitOrganisations(ctx context.Context, page, perPage int, organisations []string) ([]models.GitOrganisatie, models.Pagination, error)
	FindGitOrganisationByURL(ctx context.Context, url string) (*models.GitOrganisatie, error)
	SaveGitOrganisatie(ctx context.Context, gitOrg *models.GitOrganisatie) error
	GetRepositoryFilterCounts(ctx context.Context, p *models.RepositoryFiltersParams) (*models.RepositoryFilterCounts, error)
}

type repositoriesRepository struct {
	db *gorm.DB
}

type repositoryFilterMatcher struct {
	params            *models.RepositoryFiltersParams
	organisations     map[string]bool
	query             string
	lastActivityAfter *time.Time
}

func NewRepositoriesRepository(db *gorm.DB) RepositoriesRepository {
	return &repositoriesRepository{db: db}
}

func (r *repositoriesRepository) SaveRepository(ctx context.Context, repository *models.Repository) error {
	var existing models.Repository
	found := false
	if repository.Id != "" {
		if err := r.db.WithContext(ctx).Where("id = ?", repository.Id).First(&existing).Error; err != nil {
			if !errors.Is(err, gorm.ErrRecordNotFound) {
				return err
			}
		} else {
			found = true
		}
	}

	if !found && repository.Url != "" {
		err := r.db.WithContext(ctx).Where("repository_url = ?", repository.Url).First(&existing).Error
		if err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
			return err
		}
		if err == nil {
			slog.DebugContext(
				ctx,
				"existing repository matched by URL",
				"component", "repository_store",
				"operation", "match_existing",
				"repository_id", existing.Id,
				"repository_url", repository.Url,
			)
			found = true
		}
	}

	// if found && repository.Id != existing.Id {
	// 	return problem.NewBadRequest("Repository already exists; use PUT instead of POST")
	// }

	if found {
		repository.Id = existing.Id
		if repository.CreatedAt.IsZero() {
			repository.CreatedAt = existing.CreatedAt
		}
		if repository.OrganisationID == nil {
			repository.OrganisationID = existing.OrganisationID
		}

		return r.db.WithContext(ctx).Save(repository).Error
	}

	return r.db.WithContext(ctx).Create(repository).Error
}

func (r *repositoriesRepository) GetRepositorys(ctx context.Context, page, perPage int, p *models.RepositoryFiltersParams, sorting models.RepositorySort) ([]models.Repository, models.Pagination, error) {
	if page < 1 {
		page = 1
	}
	if perPage <= 0 {
		perPage = 20
	}
	matcher, err := compileRepositoryFilters(p, true)
	if err != nil {
		return nil, models.Pagination{}, err
	}

	query := applyArchivedRepositoryFilter(r.db.WithContext(ctx).Where("(active IS NULL OR active = ?)", true), p)

	var repositories []models.Repository
	if err := query.Preload("Organisation").Find(&repositories).Error; err != nil {
		return nil, models.Pagination{}, err
	}

	filtered := make([]models.Repository, 0, len(repositories))
	for _, repo := range repositories {
		if repoMatchesCompiledFilters(repo, matcher, "") {
			filtered = append(filtered, repo)
		}
	}
	sortRepositories(filtered, sorting)

	totalRecords := len(filtered)
	pagination := commonpagination.New(page, perPage, totalRecords)

	offset := (page - 1) * perPage
	if offset >= totalRecords {
		return []models.Repository{}, pagination, nil
	}

	end := offset + perPage
	if end > totalRecords {
		end = totalRecords
	}

	return filtered[offset:end], pagination, nil
}

func (r *repositoriesRepository) GetGitOrganisations(ctx context.Context, page, perPage int, organisations []string) ([]models.GitOrganisatie, models.Pagination, error) {
	if page < 1 {
		page = 1
	}
	if perPage <= 0 {
		perPage = 20
	}
	offset := (page - 1) * perPage

	db := whereOrganisationIn(r.db.WithContext(ctx), organisations)

	var totalRecords int64
	if err := db.Model(&models.GitOrganisatie{}).Count(&totalRecords).Error; err != nil {
		return nil, models.Pagination{}, err
	}

	var gitOrganisations []models.GitOrganisatie
	if err := db.Limit(perPage).Preload("Organisation").Offset(offset).Find(&gitOrganisations).Error; err != nil {
		return nil, models.Pagination{}, err
	}

	pagination := commonpagination.New(page, perPage, int(totalRecords))

	return gitOrganisations, pagination, nil
}

// whereOrganisationIn limits a query to the given organisations; without any
// organisation it leaves the query unchanged.
func whereOrganisationIn(db *gorm.DB, organisations []string) *gorm.DB {
	selected := commonfilters.SelectedSet(organisations)
	if len(selected) == 0 {
		return db
	}
	values := make([]string, 0, len(selected))
	for value := range selected {
		values = append(values, value)
	}
	sort.Strings(values)
	return db.Where("organisation_id IN ?", values)
}

func (r *repositoriesRepository) GetRepositoryByID(ctx context.Context, id string) (*models.Repository, error) {
	var api models.Repository
	if err := r.db.WithContext(ctx).Preload("Organisation").First(&api, "id = ?", id).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, nil
		}
		return nil, err
	}
	return &api, nil
}

func (r *repositoriesRepository) SearchRepositorys(ctx context.Context, page, perPage int, organisations []string, query string) ([]models.Repository, models.Pagination, error) {
	trimmed := strings.TrimSpace(query)
	if page < 1 {
		page = 1
	}
	if perPage <= 0 {
		perPage = 20
	}
	if trimmed == "" {
		return []models.Repository{}, models.Pagination{
			CurrentPage:    page,
			RecordsPerPage: perPage,
		}, nil
	}

	pattern := fmt.Sprintf("%%%s%%", commonquery.EscapeSQLLike(strings.ToLower(trimmed)))
	applySearchFilters := func(db *gorm.DB) *gorm.DB {
		db = whereOrganisationIn(db.Where("(active IS NULL OR active = ?)", true), organisations)
		return db.Where("(LOWER(name) LIKE ? ESCAPE '\\' OR LOWER(short_description) LIKE ? ESCAPE '\\' OR LOWER(long_description) LIKE ? ESCAPE '\\')", pattern, pattern, pattern)
	}

	var totalRecords int64
	if err := applySearchFilters(r.db.WithContext(ctx).Model(&models.Repository{})).Count(&totalRecords).Error; err != nil {
		return nil, models.Pagination{}, err
	}

	var repositories []models.Repository
	if err := applyRepositoryOrdering(applySearchFilters(r.db.WithContext(ctx))).
		Preload("Organisation").
		Offset((page - 1) * perPage).
		Limit(perPage).
		Find(&repositories).Error; err != nil {
		return nil, models.Pagination{}, err
	}

	pagination := commonpagination.New(page, perPage, int(totalRecords))

	return repositories, pagination, nil
}

func (r *repositoriesRepository) SaveOrganisatie(organisation *models.Organisation) error {
	return r.db.Save(organisation).Error
}

func (r *repositoriesRepository) AllRepositorys(ctx context.Context) ([]models.Repository, error) {
	var repositories []models.Repository
	if err := r.db.WithContext(ctx).Preload("Organisation").Find(&repositories).Error; err != nil {
		return nil, err
	}
	return repositories, nil
}

func (r *repositoriesRepository) GetOrganisations(ctx context.Context, page, perPage int) ([]models.Organisation, models.Pagination, error) {
	if page < 1 {
		page = 1
	}
	if perPage <= 0 {
		perPage = 20
	}
	offset := (page - 1) * perPage

	var organisations []models.Organisation
	if err := r.db.WithContext(ctx).Order("label asc").Offset(offset).Limit(perPage).Find(&organisations).Error; err != nil {
		return nil, models.Pagination{}, err
	}

	var totalRecords int64
	if err := r.db.Model(&models.Organisation{}).Count(&totalRecords).Error; err != nil {
		return nil, models.Pagination{}, err
	}

	pagination := commonpagination.New(page, perPage, int(totalRecords))

	return organisations, pagination, nil
}

func (r *repositoriesRepository) FindOrganisationByURI(ctx context.Context, uri string) (*models.Organisation, error) {
	var org models.Organisation
	if err := r.db.WithContext(ctx).Where("uri = ?", uri).First(&org).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, nil
		}
		return nil, err
	}
	return &org, nil
}

func (r *repositoriesRepository) SaveGitOrganisatie(ctx context.Context, gitOrg *models.GitOrganisatie) error {
	return r.db.WithContext(ctx).Save(gitOrg).Error
}

func (r *repositoriesRepository) FindGitOrganisationByURL(ctx context.Context, url string) (*models.GitOrganisatie, error) {
	var gitOrg models.GitOrganisatie
	err := r.db.WithContext(ctx).
		Preload("Organisation").
		Where("url = ?", url).
		First(&gitOrg).Error
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, nil
		}
		return nil, err
	}
	return &gitOrg, nil
}

func applyRepositoryOrdering(db *gorm.DB) *gorm.DB {
	return db.Order("(public_code_url IS NOT NULL AND public_code_url <> '') DESC").
		Order("last_activity_at DESC").
		Order("name")
}

func (r *repositoriesRepository) GetRepositoryFilterCounts(ctx context.Context, p *models.RepositoryFiltersParams) (*models.RepositoryFilterCounts, error) {
	matcher, err := compileRepositoryFilters(p, true)
	if err != nil {
		return nil, err
	}
	query := applyArchivedRepositoryFilter(r.db.WithContext(ctx).Where("(active IS NULL OR active = ?)", true), p)

	var allRepos []models.Repository
	if err := query.Preload("Organisation").Find(&allRepos).Error; err != nil {
		return nil, err
	}
	var archivedRepos []models.Repository
	if err := r.db.WithContext(ctx).
		Where("(active IS NULL OR active = ?)", true).
		Where("archived = ?", true).
		Preload("Organisation").
		Find(&archivedRepos).Error; err != nil {
		return nil, err
	}

	result := &models.RepositoryFilterCounts{}

	result.PublicCode = countReposWithFilters(allRepos, matcher, "publiccode", func(repo models.Repository) bool {
		return repo.PublicCodeUrl != ""
	})
	result.Archived = countReposWithFilters(archivedRepos, matcher, "archived", func(repo models.Repository) bool {
		return repo.Archived
	})
	result.Mirror = countReposWithFilters(allRepos, matcher, "mirror", repoIsMirror)

	if matcher.lastActivityAfter != nil {
		n := countReposWithFilters(allRepos, matcher, "lastActivityAfter", func(repo models.Repository) bool {
			return !repo.LastActivityAt.Before(*matcher.lastActivityAfter)
		})
		result.LastActivityAfter = &n
	}

	result.SoftwareType = countByFieldWithFilters(allRepos, matcher, "softwareType", func(repo models.Repository) string {
		if repo.PublicCode == nil {
			return ""
		}
		return repo.PublicCode.SoftwareType
	})

	result.DevelopmentStatus = countByFieldWithFilters(allRepos, matcher, "developmentStatus", func(repo models.Repository) string {
		if repo.PublicCode == nil {
			return ""
		}
		return repo.PublicCode.DevelopmentStatus
	})

	result.MaintenanceType = countByFieldWithFilters(allRepos, matcher, "maintenanceType", func(repo models.Repository) string {
		if repo.PublicCode == nil || repo.PublicCode.Maintenance == nil {
			return ""
		}
		return repo.PublicCode.Maintenance.Type
	})

	result.License = countByFieldWithFilters(allRepos, matcher, "license", func(repo models.Repository) string {
		if repo.PublicCode == nil || repo.PublicCode.Legal == nil {
			return ""
		}
		return repo.PublicCode.Legal.License
	})

	result.Platforms = countByArrayFieldWithFilters(allRepos, matcher, "platforms", func(repo models.Repository) []string {
		if repo.PublicCode == nil {
			return nil
		}
		return repo.PublicCode.Platforms
	})

	result.AvailableLanguages = countByArrayFieldWithFilters(allRepos, matcher, "availableLanguages", func(repo models.Repository) []string {
		if repo.PublicCode == nil || repo.PublicCode.Localisation == nil {
			return nil
		}
		return repo.PublicCode.Localisation.AvailableLanguages
	})

	orgCounts := make(map[string]*models.OrgFilterCount)
	for _, repo := range allRepos {
		if !repoMatchesCompiledFilters(repo, matcher, "organisation") {
			continue
		}
		if repo.OrganisationID == nil || *repo.OrganisationID == "" {
			continue
		}
		orgID := *repo.OrganisationID
		if _, ok := orgCounts[orgID]; !ok {
			label := orgID
			if repo.Organisation != nil {
				label = repo.Organisation.Label
			}
			orgCounts[orgID] = &models.OrgFilterCount{Value: orgID, Label: label}
		}
		orgCounts[orgID].Count++
	}
	for _, fc := range orgCounts {
		result.Organisation = append(result.Organisation, *fc)
	}
	sort.Slice(result.Organisation, func(i, j int) bool {
		left := strings.ToLower(result.Organisation[i].Label)
		right := strings.ToLower(result.Organisation[j].Label)
		if left == right {
			return result.Organisation[i].Value < result.Organisation[j].Value
		}
		return left < right
	})

	return result, nil
}

func countRepos(repos []models.Repository, p *models.RepositoryFiltersParams, exclude string, match func(models.Repository) bool) int {
	matcher, _ := compileRepositoryFilters(p, false)
	return countReposWithFilters(repos, matcher, exclude, match)
}

func countReposWithFilters(repos []models.Repository, matcher *repositoryFilterMatcher, exclude string, match func(models.Repository) bool) int {
	count := 0
	for _, repo := range repos {
		if repoMatchesCompiledFilters(repo, matcher, exclude) && match(repo) {
			count++
		}
	}
	return count
}

func countByField(repos []models.Repository, p *models.RepositoryFiltersParams, exclude string, getValue func(models.Repository) string) []models.FilterCount {
	matcher, _ := compileRepositoryFilters(p, false)
	return countByFieldWithFilters(repos, matcher, exclude, getValue)
}

func countByFieldWithFilters(repos []models.Repository, matcher *repositoryFilterMatcher, exclude string, getValue func(models.Repository) string) []models.FilterCount {
	counts := make(map[string]int)
	for _, repo := range repos {
		if !repoMatchesCompiledFilters(repo, matcher, exclude) {
			continue
		}
		if val := getValue(repo); val != "" {
			counts[val]++
		}
	}
	result := make([]models.FilterCount, 0, len(counts))
	for val, count := range counts {
		result = append(result, models.FilterCount{Value: val, Count: count})
	}
	sort.Slice(result, func(i, j int) bool {
		return strings.ToLower(result[i].Value) < strings.ToLower(result[j].Value)
	})
	return result
}

func countByArrayField(repos []models.Repository, p *models.RepositoryFiltersParams, exclude string, getValues func(models.Repository) []string) []models.FilterCount {
	matcher, _ := compileRepositoryFilters(p, false)
	return countByArrayFieldWithFilters(repos, matcher, exclude, getValues)
}

func countByArrayFieldWithFilters(repos []models.Repository, matcher *repositoryFilterMatcher, exclude string, getValues func(models.Repository) []string) []models.FilterCount {
	counts := make(map[string]int)
	for _, repo := range repos {
		if !repoMatchesCompiledFilters(repo, matcher, exclude) {
			continue
		}
		for _, val := range getValues(repo) {
			if val != "" {
				counts[val]++
			}
		}
	}
	result := make([]models.FilterCount, 0, len(counts))
	for val, count := range counts {
		result = append(result, models.FilterCount{Value: val, Count: count})
	}
	sort.Slice(result, func(i, j int) bool {
		return strings.ToLower(result[i].Value) < strings.ToLower(result[j].Value)
	})
	return result
}

func repoMatchesFilters(repo models.Repository, p *models.RepositoryFiltersParams, exclude string) bool {
	matcher, _ := compileRepositoryFilters(p, false)
	return repoMatchesCompiledFilters(repo, matcher, exclude)
}

func compileRepositoryFilters(p *models.RepositoryFiltersParams, validate bool) (*repositoryFilterMatcher, error) {
	if p == nil {
		p = &models.RepositoryFiltersParams{}
	}

	matcher := &repositoryFilterMatcher{params: p, organisations: commonfilters.SelectedSet(p.Organisation)}
	matcher.query = strings.ToLower(strings.TrimSpace(p.Query))
	if p.LastActivityAfter != nil {
		trimmed := strings.TrimSpace(*p.LastActivityAfter)
		if trimmed != "" {
			date, err := time.Parse("2006-01-02", trimmed)
			if err != nil {
				if validate {
					return nil, fmt.Errorf("invalid lastActivityAfter format, expected YYYY-MM-DD: %w", err)
				}
			} else {
				matcher.lastActivityAfter = &date
			}
		}
	}

	return matcher, nil
}

func repoMatchesCompiledFilters(repo models.Repository, matcher *repositoryFilterMatcher, exclude string) bool {
	if matcher == nil || matcher.params == nil {
		return true
	}
	p := matcher.params
	if exclude != "organisation" && len(matcher.organisations) > 0 {
		if repo.OrganisationID == nil || !matcher.organisations[*repo.OrganisationID] {
			return false
		}
	}
	if matcher.query != "" && !repoMatchesQuery(repo, matcher.query) {
		return false
	}
	if exclude != "publiccode" {
		hasPublicCode := repo.PublicCodeUrl != ""
		if publicCodeFilterValue(p) != hasPublicCode {
			return false
		}
	}
	if exclude != "mirror" && mirrorFilterValue(p) != repoIsMirror(repo) {
		return false
	}
	if exclude != "lastActivityAfter" && matcher.lastActivityAfter != nil {
		if repo.LastActivityAt.Before(*matcher.lastActivityAfter) {
			return false
		}
	}
	if exclude != "softwareType" && len(p.SoftwareType) > 0 {
		st := ""
		if repo.PublicCode != nil {
			st = repo.PublicCode.SoftwareType
		}
		if !containsStr(p.SoftwareType, st) {
			return false
		}
	}
	if exclude != "developmentStatus" && len(p.DevelopmentStatus) > 0 {
		ds := ""
		if repo.PublicCode != nil {
			ds = repo.PublicCode.DevelopmentStatus
		}
		if !containsStr(p.DevelopmentStatus, ds) {
			return false
		}
	}
	if exclude != "maintenanceType" && len(p.MaintenanceType) > 0 {
		mt := ""
		if repo.PublicCode != nil && repo.PublicCode.Maintenance != nil {
			mt = repo.PublicCode.Maintenance.Type
		}
		if !containsStr(p.MaintenanceType, mt) {
			return false
		}
	}
	if exclude != "license" && len(p.License) > 0 {
		lic := ""
		if repo.PublicCode != nil && repo.PublicCode.Legal != nil {
			lic = repo.PublicCode.Legal.License
		}
		if !containsStr(p.License, lic) {
			return false
		}
	}
	if exclude != "platforms" && len(p.Platforms) > 0 {
		var repoPlatforms []string
		if repo.PublicCode != nil {
			repoPlatforms = repo.PublicCode.Platforms
		}
		for _, platform := range p.Platforms {
			if !containsStr(repoPlatforms, platform) {
				return false
			}
		}
	}
	if exclude != "availableLanguages" && len(p.AvailableLanguages) > 0 {
		var repoLangs []string
		if repo.PublicCode != nil && repo.PublicCode.Localisation != nil {
			repoLangs = repo.PublicCode.Localisation.AvailableLanguages
		}
		for _, lang := range p.AvailableLanguages {
			if !containsStr(repoLangs, lang) {
				return false
			}
		}
	}
	return true
}

func publicCodeFilterValue(p *models.RepositoryFiltersParams) bool {
	if p == nil || p.PublicCode == nil {
		return true
	}
	return *p.PublicCode
}

// mirrorFilterValue reports whether the list shows mirrors. Like archived
// repositories, mirrors are hidden unless mirror=true; then only mirrors are
// returned.
func mirrorFilterValue(p *models.RepositoryFiltersParams) bool {
	return p != nil && p.Mirror != nil && *p.Mirror
}

// repoIsMirror reports whether the repository is classified as a mirror: by
// the code hosting provider, x-mirrors in a publiccode.yml or the fallback
// rules for code.overheid.nl.
func repoIsMirror(repo models.Repository) bool {
	return util.DetectRepositoryForkType(&repo) == models.RepositoryForkTypeMirror
}

func applyArchivedRepositoryFilter(db *gorm.DB, p *models.RepositoryFiltersParams) *gorm.DB {
	if p != nil && p.Archived != nil && *p.Archived {
		return db.Where("archived = ?", true)
	}
	return db.Where("(archived IS NULL OR archived = ?)", false)
}

func repoMatchesQuery(repo models.Repository, query string) bool {
	if query == "" {
		return true
	}
	if strings.Contains(strings.ToLower(repo.Name), query) ||
		strings.Contains(strings.ToLower(repo.ShortDescription), query) ||
		strings.Contains(strings.ToLower(repo.LongDescription), query) {
		return true
	}
	if repo.PublicCode == nil {
		return false
	}
	return strings.Contains(strings.ToLower(repo.PublicCode.Url), query) ||
		strings.Contains(strings.ToLower(repo.PublicCode.LandingUrl), query)
}

func containsStr(slice []string, val string) bool {
	for _, s := range slice {
		if s == val {
			return true
		}
	}
	return false
}
