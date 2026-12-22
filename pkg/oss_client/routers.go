package oss_client

import (
	"net/http"

	"github.com/developer-overheid-nl/don-oss-register/pkg/oss_client/handler"
	"github.com/developer-overheid-nl/don-register-common/v2/httpserver"
)

// openAPIPath is het pad van de OAS: api/openapi.json is het contract en
// wordt ongewijzigd geserveerd.
const openAPIPath = "./api/openapi.json"

// NewRouter bouwt de HTTP API op de gedeelde httpserver-router (net/http met
// CORS, API-Version, logging, recovery en problem+json voor 404/405). Paden,
// methodes en statuscodes staan in api/openapi.json; TestContract en
// TestRequestsMatchOpenAPI in cmd bewaken dat de implementatie daaraan
// voldoet.
func NewRouter(apiVersion string, controller *handler.OSSController) *httpserver.Router {
	rt := httpserver.New(apiVersion, httpserver.Options{
		CORS: httpserver.CORSOptions{
			AllowHeaders:  []string{"Origin", "Content-Length", "Content-Type", "Authorization", "API-Version", "X-Api-Key"},
			ExposeHeaders: []string{"API-Version", "Link", "Total-Count", "Total-Pages", "Per-Page", "Current-Page"},
		},
	})
	opt := httpserver.WithErrorWriter(WriteError)

	// Repositories
	rt.Handle(http.MethodGet, "/v1/repositories",
		httpserver.Endpoint(http.StatusOK, httpserver.FromRequest(bindListRepositorysParams), controller.ListRepositorys, opt))
	rt.Handle(http.MethodGet, "/v1/repositories/_search",
		httpserver.Endpoint(http.StatusOK, httpserver.FromRequest(bindListRepositorysSearchParams), controller.SearchRepositorys, opt))
	rt.Handle(http.MethodGet, "/v1/repositories/filters",
		httpserver.Endpoint(http.StatusOK, httpserver.FromRequest(bindRepositoryFiltersParams), controller.ListRepositoryFilters, opt))
	rt.Handle(http.MethodGet, "/v1/repositories/{id}",
		httpserver.Endpoint(http.StatusOK, httpserver.FromRequest(bindRepositoryParams), controller.RetrieveRepository, opt))
	rt.Handle(http.MethodPut, "/v1/repositories/{id}",
		httpserver.Endpoint(http.StatusOK, bindUpdateRepositoryRequest, controller.UpdateRepository, opt))
	rt.Handle(http.MethodPost, "/v1/repositories",
		httpserver.Endpoint(http.StatusCreated, bindRepositoryInput, controller.CreateRepository, opt))

	// Scans
	rt.Handle(http.MethodPost, "/v1/scans",
		httpserver.Endpoint(http.StatusCreated, bindScanSubmission, controller.SubmitScan, opt))

	// Git organisations
	rt.Handle(http.MethodGet, "/v1/git-organisations",
		httpserver.Endpoint(http.StatusOK, httpserver.FromRequest(bindListGitOrganisationsParams), controller.ListGitOrganisations, opt))
	rt.Handle(http.MethodPost, "/v1/git-organisations",
		httpserver.Endpoint(http.StatusCreated, bindGitOrganisationInput, controller.CreateGitOrganisation, opt))

	// Organisations
	rt.Handle(http.MethodGet, "/v1/organisations",
		httpserver.Endpoint(http.StatusOK, httpserver.FromRequest(bindListOrganisationsParams), controller.ListOrganisations, opt))
	rt.Handle(http.MethodPost, "/v1/organisations",
		httpserver.Endpoint(http.StatusCreated, bindOrganisation, controller.CreateOrganisation, opt))

	// OAS, ook voor HEAD.
	rt.HandleFunc(http.MethodGet, "/v1/openapi.json", func(w http.ResponseWriter, r *http.Request) {
		http.ServeFile(w, r, openAPIPath)
	})
	rt.AllowHead("/v1/openapi.json")

	return rt
}
