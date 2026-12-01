package services

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/url"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/developer-overheid-nl/don-oss-register/pkg/oss_client/helpers/httpclient"
	problem "github.com/developer-overheid-nl/don-oss-register/pkg/oss_client/helpers/problem"
	util "github.com/developer-overheid-nl/don-oss-register/pkg/oss_client/helpers/util"
	"github.com/developer-overheid-nl/don-oss-register/pkg/oss_client/models"
	"github.com/developer-overheid-nl/don-oss-register/pkg/oss_client/repositories"
	typesense "github.com/developer-overheid-nl/don-oss-register/pkg/oss_client/services/typesense"
	"github.com/google/uuid"
)

// RepositoryService implementeert RepositoriesServicer met de benodigde repository
type RepositoryService struct {
	repo  repositories.RepositoriesRepository
	scans repositories.ScansRepository
}

// NewRepositoryService Constructor-functie
func NewRepositoryService(repo repositories.RepositoriesRepository) *RepositoryService {
	return &RepositoryService{
		repo: repo,
	}
}

func (s *RepositoryService) ListRepositorys(ctx context.Context, p *models.ListRepositorysParams) ([]models.RepositorySummary, models.Pagination, error) {
	if p == nil {
		p = &models.ListRepositorysParams{}
	}

	sorting, err := models.ParseRepositorySort(p.SortBy, p.SortOrder)
	if err != nil {
		var invalid models.InvalidRepositorySortError
		if errors.As(err, &invalid) {
			return nil, models.Pagination{}, problem.New(http.StatusBadRequest, "Request validation failed", problem.ErrorDetail{
				In:       "query",
				Location: invalid.Parameter,
				Code:     invalid.Parameter,
				Detail:   invalid.Error(),
			})
		}
		return nil, models.Pagination{}, err
	}

	repositories, pagination, err := s.repo.GetRepositorys(ctx, p.Page, p.PerPage, p.RepositoryFilters(), sorting)
	if err != nil {
		return nil, models.Pagination{}, err
	}

	dtos := make([]models.RepositorySummary, len(repositories))
	for i, repository := range repositories {
		dtos[i] = util.ToRepositorySummary(&repository)
	}
	if err := s.attachScanSummaries(ctx, dtos); err != nil {
		return nil, models.Pagination{}, err
	}

	return dtos, pagination, nil
}

func (s *RepositoryService) ListGitOrganisations(ctx context.Context, p *models.ListGitOrganisationsParams) ([]models.GitOrganisatieSummary, models.Pagination, error) {
	gitOrganisations, pagination, err := s.repo.GetGitOrganisations(ctx, p.Page, p.PerPage, p.Organisation)
	if err != nil {
		return nil, models.Pagination{}, err
	}

	dtos := make([]models.GitOrganisatieSummary, len(gitOrganisations))
	for i, gitOrganisation := range gitOrganisations {
		dtos[i] = util.ToGitOrganisatieSummary(&gitOrganisation)
	}
	return dtos, pagination, nil
}

func (s *RepositoryService) CreateGitOrganisatie(ctx context.Context, requestBody models.GitOrganisationInput) (*models.GitOrganisatie, error) {
	gitURL := strings.TrimSpace(requestBody.Url)
	orgURL := strings.TrimSpace(requestBody.OrganisationUri)

	if _, err := url.ParseRequestURI(gitURL); err != nil {
		return nil, problem.NewBadRequest("Invalid input",
			bodyError("url", "url", "must be a valid URL"),
		)
	}
	if _, err := url.ParseRequestURI(orgURL); err != nil {
		return nil, problem.NewBadRequest("Invalid input",
			bodyError("organisationUri", "url", "must be a valid URL"),
		)
	}

	organisation, err := s.repo.FindOrganisationByURI(ctx, orgURL)
	if err != nil {
		return nil, err
	}
	if organisation == nil {
		return nil, problem.NewNotFound("Resource does not exist")
	}

	existingByURL, err := s.repo.FindGitOrganisationByURL(ctx, gitURL)
	if err != nil {
		return nil, err
	}
	if existingByURL != nil {
		return existingByURL, nil
	}

	gitOrg := &models.GitOrganisatie{
		Id:             uuid.NewString(),
		OrganisationID: &organisation.Uri,
		Organisation:   organisation,
		Url:            gitURL,
	}
	if err := s.repo.SaveGitOrganisatie(ctx, gitOrg); err != nil {
		return nil, err
	}

	return gitOrg, nil
}

func (s *RepositoryService) RetrieveRepository(ctx context.Context, id string) (*models.RepositoryDetail, error) {
	if err := validateRepositoryID(id); err != nil {
		return nil, err
	}
	api, err := s.repo.GetRepositoryByID(ctx, id)
	if err != nil || api == nil {
		return nil, err
	}
	detail := util.ToRepositoryDetail(api)
	if err := s.attachScanDetail(ctx, detail); err != nil {
		return nil, err
	}
	return detail, nil
}

func (s *RepositoryService) SearchRepositorys(ctx context.Context, p *models.ListRepositorysSearchParams) ([]models.RepositorySummary, models.Pagination, error) {
	if p == nil {
		p = &models.ListRepositorysSearchParams{}
	}
	trimmed := strings.TrimSpace(p.Query)
	if trimmed == "" {
		return nil, models.Pagination{}, problem.NewBadRequest("Invalid input",
			queryError("q", "required", "q is required"),
		)
	}
	repositories, pagination, err := s.repo.SearchRepositorys(ctx, p.Page, p.PerPage, p.Organisation, trimmed)
	if err != nil {
		return nil, models.Pagination{}, err
	}
	results := make([]models.RepositorySummary, len(repositories))
	for i := range repositories {
		results[i] = util.ToRepositorySummary(&repositories[i])
	}
	return results, pagination, nil
}

func (s *RepositoryService) CreateRepository(ctx context.Context, requestBody models.RepositoryInput) (*models.RepositoryDetail, error) {
	if err := validateRepositoryInputType(requestBody.Type); err != nil {
		return nil, err
	}
	repo := util.ApplyRepositoryInput(nil, &requestBody)
	repo.Active = true

	repoURL := strings.TrimSpace(repo.Url)
	if repoURL == "" {
		return nil, problem.NewBadRequest("Invalid input",
			bodyError("url", "required", "url is required"),
		)
	}
	if _, err := url.ParseRequestURI(repoURL); err != nil {
		return nil, problem.NewBadRequest("Invalid input",
			bodyError("url", "url", "must be a valid URL"),
		)
	}

	orgURL := trimPtr(requestBody.OrganisationUri)
	if orgURL == "" {
		return nil, problem.NewBadRequest("Invalid input",
			bodyError("organisationUri", "required", "organisationUri is required"),
		)
	}
	if _, err := url.ParseRequestURI(orgURL); err != nil {
		return nil, problem.NewBadRequest("Invalid input",
			bodyError("organisationUri", "url", "must be a valid URL"),
		)
	}

	org, err := s.repo.FindOrganisationByURI(ctx, orgURL)
	if err != nil {
		return nil, err
	}
	if org == nil {
		return nil, problem.NewNotFound("Resource does not exist")
	}

	repo.OrganisationID = &org.Uri
	repo.Organisation = org
	if err := s.repo.SaveRepository(ctx, repo); err != nil {
		return nil, err
	}

	if typesense.Enabled() {
		repoCopy := *repo
		go s.publishToTypesense(repoCopy)
	}

	return util.ToRepositoryDetail(repo), nil
}

func (s *RepositoryService) UpdateRepository(ctx context.Context, id string, requestBody models.RepositoryInput) (*models.RepositoryDetail, error) {
	if err := validateRepositoryID(id); err != nil {
		return nil, err
	}
	if err := validateRepositoryInputType(requestBody.Type); err != nil {
		return nil, err
	}
	existing, err := s.repo.GetRepositoryByID(ctx, id)
	if err != nil {
		return nil, err
	}
	if existing == nil {
		return nil, problem.NewNotFound("Resource does not exist")
	}

	updated := util.ApplyRepositoryInput(existing, &requestBody)
	updated.Id = id
	updated.Active = true

	repoURL := strings.TrimSpace(updated.Url)
	if repoURL == "" {
		return nil, problem.NewBadRequest("Invalid input",
			bodyError("url", "required", "url is required"),
		)
	}
	if _, err := url.ParseRequestURI(repoURL); err != nil {
		return nil, problem.NewBadRequest("Invalid input",
			bodyError("url", "url", "must be a valid URL"),
		)
	}

	orgURL := trimPtr(requestBody.OrganisationUri)
	if orgURL != "" {
		if _, err := url.ParseRequestURI(orgURL); err != nil {
			return nil, problem.NewBadRequest("Invalid input",
				bodyError("organisationUri", "url", "must be a valid URL"),
			)
		}

		org, err := s.repo.FindOrganisationByURI(ctx, orgURL)
		if err != nil {
			return nil, err
		}
		if org == nil {
			return nil, problem.NewNotFound("Resource does not exist")
		}
		updated.OrganisationID = &org.Uri
		updated.Organisation = org
	}

	if err := s.repo.SaveRepository(ctx, updated); err != nil {
		return nil, err
	}

	if typesense.Enabled() {
		updatedCopy := *updated
		go s.publishToTypesense(updatedCopy)
	}

	return util.ToRepositoryDetail(updated), nil
}

func (s *RepositoryService) ListOrganisations(ctx context.Context, p *models.ListOrganisationsParams) ([]models.OrganisationSummary, models.Pagination, error) {
	organisations, pagination, err := s.repo.GetOrganisations(ctx, p.Page, p.PerPage)
	if err != nil {
		return nil, models.Pagination{}, err
	}

	orgSummaries := make([]models.OrganisationSummary, len(organisations))
	for i, org := range organisations {
		orgSummaries[i] = models.OrganisationSummary(org)
	}

	return orgSummaries, pagination, nil
}

// CreateOrganisation validates and stores a new organisation
func (s *RepositoryService) CreateOrganisation(ctx context.Context, org *models.Organisation) (*models.Organisation, error) {
	org.Uri = strings.TrimSpace(org.Uri)
	org.Label = strings.TrimSpace(org.Label)

	if _, err := url.ParseRequestURI(org.Uri); err != nil {
		return nil, problem.NewBadRequest("Invalid input",
			bodyError("uri", "url", "must be a valid URL"),
		)
	}
	existing, err := s.repo.FindOrganisationByURI(ctx, org.Uri)
	if err != nil {
		return nil, err
	}
	if existing != nil {
		return nil, problem.New(http.StatusConflict, "Organisation already exists",
			bodyError("uri", "conflict", "organisation already exists"),
		)
	}

	label, labelErr := httpclient.FetchOrganisationLabel(ctx, org.Uri)
	if labelErr != nil && strings.HasPrefix(org.Uri, "https://identifier.overheid.nl/tooi/id/") {
		organisationURI := logURLWithoutQuery(org.Uri)
		slog.WarnContext(
			ctx,
			"organisation label lookup failed; using request label",
			"component", "organisation",
			"operation", "resolve_label",
			"organisation_uri", organisationURI,
			"error", strings.ReplaceAll(labelErr.Error(), org.Uri, organisationURI),
		)
	} else if strings.TrimSpace(label) != "" {
		org.Label = strings.TrimSpace(label)
	}
	if org.Label == "" {
		return nil, problem.NewBadRequest("Invalid input",
			bodyError("label", "required", "label is required when TOOI does not provide one"),
		)
	}

	if err := s.repo.SaveOrganisatie(org); err != nil {
		return nil, err
	}
	return org, nil
}

func logURLWithoutQuery(rawURL string) string {
	parsed, err := url.Parse(rawURL)
	if err != nil {
		return rawURL
	}

	parsed.RawQuery = ""
	parsed.ForceQuery = false
	parsed.Fragment = ""
	parsed.User = nil
	return parsed.String()
}

func (s *RepositoryService) publishToTypesense(repository models.Repository) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	if err := typesense.PublishRepository(ctx, &repository); err != nil {
		if errors.Is(err, typesense.ErrDisabled) {
			return
		}
		slog.ErrorContext(
			ctx,
			"Typesense indexing failed",
			"component", "typesense",
			"operation", "index_repository",
			"repository_id", repository.Id,
			"error", err,
		)
	}
}

// PublishAllRepositoriesToTypesense pushes every active stored repository to Typesense.
func (s *RepositoryService) PublishAllRepositoriesToTypesense(ctx context.Context) error {
	if !typesense.Enabled() {
		slog.InfoContext(
			ctx,
			"Typesense indexing disabled; skipping bulk publish",
			"component", "typesense",
			"operation", "bulk_index",
		)
		return nil
	}

	repos, err := s.repo.AllRepositorys(ctx)
	if err != nil {
		return err
	}

	for _, repository := range repos {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if !repository.Active {
			continue
		}

		repoCopy := repository
		itemCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
		err := typesense.PublishRepository(itemCtx, &repoCopy)
		cancel()
		if err != nil {
			if errors.Is(err, typesense.ErrDisabled) {
				slog.InfoContext(
					ctx,
					"Typesense indexing disabled during bulk publish",
					"component", "typesense",
					"operation", "bulk_index",
				)
				return nil
			}
			slog.ErrorContext(
				ctx,
				"Typesense bulk indexing failed for repository",
				"component", "typesense",
				"operation", "bulk_index",
				"repository_id", repoCopy.Id,
				"error", err,
			)
		}
	}
	return nil
}

func (s *RepositoryService) GetRepositoryFilters(ctx context.Context, p *models.RepositoryFiltersParams) ([]models.FilterGroup, error) {
	counts, err := s.repo.GetRepositoryFilterCounts(ctx, p)
	if err != nil {
		return nil, err
	}
	if p == nil {
		p = &models.RepositoryFiltersParams{}
	}
	groups := []models.FilterGroup{
		buildPublicCodeGroup(p, counts),
		buildArchivedGroup(p, counts),
		buildMirrorGroup(p, counts),
		buildLastActivityGroup(p, counts),
		buildSoftwareTypeGroup(p, counts),
		buildDevelopmentStatusGroup(p, counts),
		buildMaintenanceTypeGroup(p, counts),
		buildPlatformsGroup(p, counts),
		buildAvailableLanguagesGroup(p, counts),
		buildLicenseGroup(p, counts),
		buildOrganisationGroup(p, counts),
	}
	if p.PublicCode != nil && !*p.PublicCode {
		groups = []models.FilterGroup{
			buildPublicCodeGroup(p, counts),
			buildArchivedGroup(p, counts),
			buildMirrorGroup(p, counts),
			buildOrganisationGroup(p, counts),
		}
	}
	for _, g := range groups {
		if err := g.Validate(); err != nil {
			return nil, err
		}
	}
	return groups, nil
}

func bodyError(field, code, detail string) problem.ErrorDetail {
	return problem.ErrorDetail{
		In:       "body",
		Location: fmt.Sprintf("#/%s", field),
		Code:     code,
		Detail:   detail,
	}
}

func pathError(field, code, detail string) problem.ErrorDetail {
	return problem.ErrorDetail{
		In:       "path",
		Location: fmt.Sprintf("#/%s", field),
		Code:     code,
		Detail:   detail,
	}
}

func queryError(field, code, detail string) problem.ErrorDetail {
	return problem.ErrorDetail{
		In:       "query",
		Location: fmt.Sprintf("#/%s", field),
		Code:     code,
		Detail:   detail,
	}
}

func trimPtr(val *string) string {
	if val == nil {
		return ""
	}
	return strings.TrimSpace(*val)
}

func validateRepositoryID(id string) error {
	if id == "" {
		return problem.NewBadRequest("Invalid input",
			pathError("id", "required", "id is required"),
		)
	}
	if strings.ContainsRune(id, 0) {
		return problem.NewBadRequest("Invalid input",
			pathError("id", "invalid", "id must not contain NUL bytes"),
		)
	}
	if !utf8.ValidString(id) {
		return problem.NewBadRequest("Invalid input",
			pathError("id", "invalid", "id must be valid UTF-8"),
		)
	}
	return nil
}

func validateRepositoryInputType(t *string) error {
	if util.ValidRepositoryInputType(t) {
		return nil
	}
	return problem.NewBadRequest("Invalid input",
		bodyError("type", "oneof", "must be FORK or MIRROR"),
	)
}
