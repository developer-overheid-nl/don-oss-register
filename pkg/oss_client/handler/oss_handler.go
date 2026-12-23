package handler

import (
	"net/http"

	problem "github.com/developer-overheid-nl/don-oss-register/pkg/oss_client/helpers/problem"
	"github.com/developer-overheid-nl/don-oss-register/pkg/oss_client/helpers/util"
	"github.com/developer-overheid-nl/don-oss-register/pkg/oss_client/models"
	"github.com/developer-overheid-nl/don-oss-register/pkg/oss_client/services"
)

// OSSController binds HTTP requests to the OSSController
type OSSController struct {
	Service *services.RepositoryService
}

// newOSSController creates a new controller
func NewOSSController(s *services.RepositoryService) *OSSController {
	return &OSSController{Service: s}
}

// ListRepositorys handles GET /Repositorys
func (c *OSSController) ListRepositorys(w http.ResponseWriter, r *http.Request, p *models.ListRepositorysParams) ([]models.RepositorySummary, error) {
	query := r.URL.Query()
	preserveExplicitEmptyQueryValue(query["sortBy"], &p.SortBy)
	preserveExplicitEmptyQueryValue(query["sortOrder"], &p.SortOrder)
	p.Page, p.PerPage = normalizePagination(p.Page, p.PerPage)
	repos, pagination, err := c.Service.ListRepositorys(r.Context(), p)
	if err != nil {
		return nil, err
	}
	util.SetPaginationHeaders(r, w.Header().Set, pagination)

	return repos, nil
}

func preserveExplicitEmptyQueryValue(values []string, target **string) {
	for _, value := range values {
		if value == "" {
			empty := ""
			*target = &empty
			return
		}
	}
}

// SearchRepositorys handles GET /repositories/_search
func (c *OSSController) SearchRepositorys(w http.ResponseWriter, r *http.Request, p *models.ListRepositorysSearchParams) ([]models.RepositorySummary, error) {
	p.Page, p.PerPage = normalizePagination(p.Page, p.PerPage)
	results, pagination, err := c.Service.SearchRepositorys(r.Context(), p)
	if err != nil {
		return nil, err
	}
	util.SetPaginationHeaders(r, w.Header().Set, pagination)
	return results, nil
}

// RetrieveRepository handles GET /Repositorys/:id
func (c *OSSController) RetrieveRepository(w http.ResponseWriter, r *http.Request, params *models.RepositoryParams) (*models.RepositoryDetail, error) {
	Repository, err := c.Service.RetrieveRepository(r.Context(), params.Id)
	if err != nil {
		return nil, err
	}
	if Repository == nil {
		return nil, problem.NewNotFound("Resource does not exist")
	}
	return Repository, nil
}

// CreateRepository handles POST /Repositorys
func (c *OSSController) CreateRepository(w http.ResponseWriter, r *http.Request, body *models.RepositoryInput) (*models.RepositoryDetail, error) {
	created, err := c.Service.CreateRepository(r.Context(), *body)
	if err != nil {
		return nil, err
	}
	return created, nil
}

// ListOrganisations handles GET /organisations
func (c *OSSController) ListOrganisations(w http.ResponseWriter, r *http.Request, p *models.ListOrganisationsParams) ([]models.OrganisationSummary, error) {
	p.Page, p.PerPage = normalizePagination(p.Page, p.PerPage)
	p.PerPage = 100
	orgs, pagination, err := c.Service.ListOrganisations(r.Context(), p)
	if err != nil {
		return nil, err
	}
	util.SetPaginationHeaders(r, w.Header().Set, pagination)

	return orgs, nil
}

// CreateOrganisation handles POST /organisations
func (c *OSSController) CreateOrganisation(w http.ResponseWriter, r *http.Request, body *models.Organisation) (*models.Organisation, error) {
	created, err := c.Service.CreateOrganisation(r.Context(), body)
	if err != nil {
		return nil, err
	}
	return created, nil
}

// ListGitOrganisations handles GET /GitRepositorys
func (c *OSSController) ListGitOrganisations(w http.ResponseWriter, r *http.Request, p *models.ListGitOrganisationsParams) ([]models.GitOrganisatieSummary, error) {
	p.Page, p.PerPage = normalizePagination(p.Page, p.PerPage)
	gitOrganisations, pagination, err := c.Service.ListGitOrganisations(r.Context(), p)
	if err != nil {
		return nil, err
	}
	util.SetPaginationHeaders(r, w.Header().Set, pagination)

	return gitOrganisations, nil
}

// CreateGitOrganisation handles POST /GitOrganisation
func (c *OSSController) CreateGitOrganisation(w http.ResponseWriter, r *http.Request, body *models.GitOrganisationInput) (*models.GitOrganisatie, error) {
	created, err := c.Service.CreateGitOrganisatie(r.Context(), *body)
	if err != nil {
		return nil, err
	}
	return created, nil
}

// UpdateRepository handles PUT /repositories/:id
func (c *OSSController) UpdateRepository(w http.ResponseWriter, r *http.Request, req *models.UpdateRepositoryRequest) (*models.RepositoryDetail, error) {
	updated, err := c.Service.UpdateRepository(r.Context(), req.Id, req.RepositoryInput)
	if err != nil {
		return nil, err
	}
	return updated, nil
}

// SubmitScan handles POST /scans
func (c *OSSController) SubmitScan(w http.ResponseWriter, r *http.Request, body *models.ScanSubmission) (*models.RepositoryScanDetail, error) {
	return c.Service.SubmitScan(r.Context(), *body)
}

// ListRepositoryFilters handles GET /repositories/filters
func (c *OSSController) ListRepositoryFilters(w http.ResponseWriter, r *http.Request, p *models.RepositoryFiltersParams) ([]models.FilterGroup, error) {
	return c.Service.GetRepositoryFilters(r.Context(), p)
}

func normalizePagination(page, perPage int) (int, int) {
	if page < 1 {
		page = 1
	}
	if perPage < 1 {
		perPage = 20
	}
	if perPage > 100 {
		perPage = 100
	}
	return page, perPage
}
