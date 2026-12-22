package oss_client_test

import (
	"bytes"
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"testing"
	"time"

	oss_client "github.com/developer-overheid-nl/don-oss-register/pkg/oss_client"
	"github.com/developer-overheid-nl/don-oss-register/pkg/oss_client/handler"
	httpclient "github.com/developer-overheid-nl/don-oss-register/pkg/oss_client/helpers/httpclient"
	problem "github.com/developer-overheid-nl/don-oss-register/pkg/oss_client/helpers/problem"
	"github.com/developer-overheid-nl/don-oss-register/pkg/oss_client/models"
	"github.com/developer-overheid-nl/don-oss-register/pkg/oss_client/repositories"
	"github.com/developer-overheid-nl/don-oss-register/pkg/oss_client/services"
	commonlogging "github.com/developer-overheid-nl/don-register-common/logging"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

func TestRouterEmitsStructuredHTTPAccessLogWithoutQueryString(t *testing.T) {
	var output bytes.Buffer
	structuredLogger, err := commonlogging.NewJSONLogger(&output, "oss-register", "info")
	require.NoError(t, err)
	previousLogger := slog.Default()
	slog.SetDefault(structuredLogger)
	t.Cleanup(func() {
		slog.SetDefault(previousLogger)
	})

	env := newIntegrationEnv(t)
	resp := env.doRequest(t, http.MethodGet, "/missing?token=must-not-be-logged")
	require.Equal(t, http.StatusNotFound, resp.StatusCode)
	_ = resp.Body.Close()

	var event map[string]any
	require.NoError(t, json.Unmarshal(output.Bytes(), &event))
	assert.Equal(t, "INFO", event["level"])
	assert.Equal(t, "oss-register", event["app"])
	assert.Equal(t, "http_server", event["component"])
	assert.Equal(t, "request", event["operation"])
	assert.Equal(t, "/missing", event["path"])
	assert.Equal(t, float64(http.StatusNotFound), event["status_code"])
	assert.NotContains(t, output.String(), "must-not-be-logged")
}

type integrationEnv struct {
	server  *httptest.Server
	repo    repositories.RepositoriesRepository
	service *services.RepositoryService
	client  *http.Client
}

func newIntegrationEnv(t *testing.T) *integrationEnv {
	t.Helper()

	gin.SetMode(gin.TestMode)

	dsn := "file:" + url.QueryEscape(t.Name()) + "?mode=memory&cache=shared"
	db, err := gorm.Open(sqlite.Open(dsn), &gorm.Config{
		Logger: logger.Default.LogMode(logger.Silent),
	})
	require.NoError(t, err)
	// Met de laatste verbinding verdwijnt de gedeelde in-memory database, zodat
	// een herhaalde run (-count) met dezelfde testnaam leeg begint.
	sqlDB, err := db.DB()
	require.NoError(t, err)
	t.Cleanup(func() { _ = sqlDB.Close() })
	require.NoError(t, db.AutoMigrate(&models.Organisation{}, &models.Repository{}, &models.GitOrganisatie{}, &models.RepositoryScan{}))

	repo := repositories.NewRepositoriesRepository(db)
	svc := services.NewRepositoryService(repo).WithScans(repositories.NewScansRepository(db))
	controller := handler.NewOSSController(svc)
	router := oss_client.NewRouter("test-version", controller)

	server := httptest.NewServer(router)
	t.Cleanup(func() { server.Close() })

	return &integrationEnv{
		server:  server,
		repo:    repo,
		service: svc,
		client:  &http.Client{Timeout: 2 * time.Second},
	}
}

func (e *integrationEnv) doRequest(t *testing.T, method, path string) *http.Response {
	t.Helper()
	req, err := http.NewRequest(method, e.server.URL+path, nil)
	require.NoError(t, err)
	resp, err := e.client.Do(req)
	require.NoError(t, err)
	return resp
}

func (e *integrationEnv) doJSONRequest(t *testing.T, method, path string, payload any) *http.Response {
	t.Helper()
	var buf bytes.Buffer
	if payload != nil {
		require.NoError(t, json.NewEncoder(&buf).Encode(payload))
	}
	req, err := http.NewRequest(method, e.server.URL+path, &buf)
	require.NoError(t, err)
	req.Header.Set("Content-Type", "application/json")
	resp, err := e.client.Do(req)
	require.NoError(t, err)
	return resp
}

func (e *integrationEnv) doJSONRequestWithHeaders(t *testing.T, method, path string, payload any, headers map[string]string) *http.Response {
	t.Helper()
	var buf bytes.Buffer
	if payload != nil {
		require.NoError(t, json.NewEncoder(&buf).Encode(payload))
	}
	req, err := http.NewRequest(method, e.server.URL+path, &buf)
	require.NoError(t, err)
	req.Header.Set("Content-Type", "application/json")
	for key, value := range headers {
		req.Header.Set(key, value)
	}
	resp, err := e.client.Do(req)
	require.NoError(t, err)
	return resp
}

func decodeBody[T any](t *testing.T, resp *http.Response) T {
	t.Helper()
	defer func() {
		if err := resp.Body.Close(); err != nil {
			t.Errorf("close response body: %v", err)
		}
	}()
	var out T
	require.NoError(t, json.NewDecoder(resp.Body).Decode(&out))
	return out
}

func TestCreateOrganisationResolvesTOOILabelOverHTTP(t *testing.T) {
	env := newIntegrationEnv(t)
	tooiURI := "https://identifier.overheid.nl/tooi/id/gemeente/gm0142"
	tooiLabel := "Gemeente Almelo"
	tooiServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/ld+json")
		_ = json.NewEncoder(w).Encode([]httpclient.TooIGraph{{
			Graph: []httpclient.TooIObject{{
				ID: tooiURI,
				Label: []struct {
					Value    string `json:"@value"`
					Language string `json:"@language"`
				}{{Value: tooiLabel, Language: "nl"}},
			}},
		}})
	}))
	defer tooiServer.Close()

	orig := httpclient.HTTPClient
	defer func() { httpclient.HTTPClient = orig }()
	httpclient.HTTPClient = &http.Client{
		Transport: rewriteHostTransport(tooiServer.URL),
	}

	resp := env.doJSONRequestWithHeaders(t, http.MethodPost, "/v1/organisations", map[string]string{
		"uri": tooiURI,
	}, map[string]string{
		"Accept":        "application/json, application/problem+json",
		"Authorization": "Bearer abc",
	})
	require.Equal(t, http.StatusCreated, resp.StatusCode)

	body := decodeBody[models.OrganisationSummary](t, resp)
	require.Equal(t, tooiURI, body.Uri)
	require.Equal(t, tooiLabel, body.Label)

	saved, err := env.repo.FindOrganisationByURI(context.Background(), tooiURI)
	require.NoError(t, err)
	require.NotNil(t, saved)
	require.Equal(t, tooiLabel, saved.Label)
}

func TestCreateOrganisationFallsBackToRequestLabelOverHTTP(t *testing.T) {
	env := newIntegrationEnv(t)
	tooiURI := "https://identifier.overheid.nl/tooi/id/oorg/oorg99999"
	tooiServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNotFound)
	}))
	defer tooiServer.Close()

	orig := httpclient.HTTPClient
	defer func() { httpclient.HTTPClient = orig }()
	httpclient.HTTPClient = &http.Client{
		Transport: rewriteHostTransport(tooiServer.URL),
	}

	resp := env.doJSONRequestWithHeaders(t, http.MethodPost, "/v1/organisations", map[string]string{
		"uri":   tooiURI,
		"label": "Fallback label",
	}, map[string]string{
		"Accept":        "application/json, application/problem+json",
		"Authorization": "Bearer abc",
	})
	require.Equal(t, http.StatusCreated, resp.StatusCode)

	body := decodeBody[models.OrganisationSummary](t, resp)
	require.Equal(t, tooiURI, body.Uri)
	require.Equal(t, "Fallback label", body.Label)

	saved, err := env.repo.FindOrganisationByURI(context.Background(), tooiURI)
	require.NoError(t, err)
	require.NotNil(t, saved)
	require.Equal(t, "Fallback label", saved.Label)
}

func TestListRepositories_SortsLastActivityBeforePaginationAndPreservesQuery(t *testing.T) {
	env := newIntegrationEnv(t)
	ctx := context.Background()
	org := &models.Organisation{Uri: "https://example.org/organisations/sorting", Label: "Sorting Org"}
	require.NoError(t, env.repo.SaveOrganisatie(org))

	repositoriesToSave := []*models.Repository{
		{
			Id:             "newest-activity",
			Name:           "Zulu",
			OrganisationID: &org.Uri,
			PublicCodeUrl:  "https://example.org/newest/publiccode.yml",
			LastActivityAt: time.Date(2025, 1, 1, 0, 0, 0, 0, time.UTC),
			LastCrawledAt:  time.Date(2023, 1, 1, 0, 0, 0, 0, time.UTC),
			Active:         true,
		},
		{
			Id:             "middle-activity",
			Name:           "Bravo",
			OrganisationID: &org.Uri,
			PublicCodeUrl:  "https://example.org/middle/publiccode.yml",
			LastActivityAt: time.Date(2024, 1, 1, 0, 0, 0, 0, time.UTC),
			LastCrawledAt:  time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC),
			Active:         true,
		},
		{
			Id:             "oldest-activity",
			Name:           "Alpha",
			OrganisationID: &org.Uri,
			PublicCodeUrl:  "https://example.org/oldest/publiccode.yml",
			LastActivityAt: time.Date(2023, 1, 1, 0, 0, 0, 0, time.UTC),
			LastCrawledAt:  time.Date(2025, 1, 1, 0, 0, 0, 0, time.UTC),
			Active:         true,
		},
	}
	for _, repository := range repositoriesToSave {
		require.NoError(t, env.repo.SaveRepository(ctx, repository))
	}

	path := "/v1/repositories?organisation=" + url.QueryEscape(org.Uri) + "&sortBy=lastActivity&sortOrder=desc&page=1&perPage=2"
	resp := env.doRequest(t, http.MethodGet, path)

	require.Equal(t, http.StatusOK, resp.StatusCode)
	link := resp.Header.Get("Link")
	require.Contains(t, link, "sortBy=lastActivity")
	require.Contains(t, link, "sortOrder=desc")
	results := decodeBody[[]models.RepositorySummary](t, resp)
	require.Len(t, results, 2)
	assert.Equal(t, []string{"newest-activity", "middle-activity"}, []string{results[0].Id, results[1].Id})
}

func TestListRepositories_RejectsInvalidSorting(t *testing.T) {
	env := newIntegrationEnv(t)
	tests := []struct {
		name     string
		path     string
		location string
	}{
		{name: "sort field", path: "/v1/repositories?sortBy=lastCrawled", location: "sortBy"},
		{name: "sort order", path: "/v1/repositories?sortOrder=sideways", location: "sortOrder"},
		{name: "empty sort field", path: "/v1/repositories?sortBy=", location: "sortBy"},
		{name: "empty sort order", path: "/v1/repositories?sortOrder=", location: "sortOrder"},
		{name: "empty then valid sort field", path: "/v1/repositories?sortBy=&sortBy=title", location: "sortBy"},
		{name: "valid then empty sort field", path: "/v1/repositories?sortBy=title&sortBy=", location: "sortBy"},
		{name: "empty then valid sort order", path: "/v1/repositories?sortOrder=&sortOrder=asc", location: "sortOrder"},
		{name: "valid then empty sort order", path: "/v1/repositories?sortOrder=asc&sortOrder=", location: "sortOrder"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			resp := env.doRequest(t, http.MethodGet, tt.path)

			require.Equal(t, http.StatusBadRequest, resp.StatusCode)
			require.Contains(t, resp.Header.Get("Content-Type"), "application/problem+json")
			apiErr := decodeBody[problem.ProblemJSON](t, resp)
			require.Len(t, apiErr.Errors, 1)
			assert.Equal(t, http.StatusBadRequest, apiErr.Status)
			assert.NotEmpty(t, apiErr.Title)
			assert.Equal(t, apiErr.Errors[0].Detail, apiErr.Detail)
			assert.Equal(t, "query", apiErr.Errors[0].In)
			assert.Equal(t, tt.location, apiErr.Errors[0].Location)
		})
	}
}

func rewriteHostTransport(targetBase string) http.RoundTripper {
	return &rewriteTransport{
		base:   http.DefaultTransport,
		target: targetBase,
	}
}

type rewriteTransport struct {
	base   http.RoundTripper
	target string
}

func (t *rewriteTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	u, _ := url.Parse(t.target)
	req.URL.Scheme = u.Scheme
	req.URL.Host = u.Host
	return t.base.RoundTrip(req)
}

func TestRepositoriesEndpoints(t *testing.T) {
	env := newIntegrationEnv(t)
	ctx := context.Background()

	org := &models.Organisation{
		Uri:   "https://example.org/organisations/integration",
		Label: "Integration Org",
	}
	require.NoError(t, env.repo.SaveOrganisatie(org))

	repoModel := &models.Repository{
		Id:               "repo-1",
		Name:             "Integration Repo",
		ShortDescription: "Integratietest repository",
		LongDescription:  "Integratietest repository",
		OrganisationID:   &org.Uri,
		Url:              "https://example.org/repos/repo-1",
		IsFork:           true,
		PublicCodeUrl:    "https://publiccode.net/repo-1",
		LastActivityAt:   time.Date(2024, 5, 10, 12, 0, 0, 0, time.UTC),
		Active:           true,
	}
	require.NoError(t, env.repo.SaveRepository(ctx, repoModel))

	repoWithoutPublicCode := &models.Repository{
		Id:               "repo-without-publiccode",
		Name:             "Repository zonder publiccode",
		ShortDescription: "Geen publiccode.yml",
		OrganisationID:   &org.Uri,
		Url:              "https://example.org/repos/repo-without-publiccode",
		LastActivityAt:   time.Date(2024, 5, 11, 12, 0, 0, 0, time.UTC),
		Active:           true,
	}
	require.NoError(t, env.repo.SaveRepository(ctx, repoWithoutPublicCode))

	archivedRepo := &models.Repository{
		Id:               "archived-repo",
		Name:             "Archived Repo",
		ShortDescription: "Archived repository",
		OrganisationID:   &org.Uri,
		Url:              "https://example.org/repos/archived-repo",
		PublicCodeUrl:    "https://publiccode.net/archived-repo",
		LastActivityAt:   time.Date(2024, 5, 12, 12, 0, 0, 0, time.UTC),
		Active:           true,
		Archived:         true,
	}
	require.NoError(t, env.repo.SaveRepository(ctx, archivedRepo))

	t.Run("list repositories", func(t *testing.T) {
		resp := env.doRequest(t, http.MethodGet, "/v1/repositories")
		require.Equal(t, http.StatusOK, resp.StatusCode)
		require.Equal(t, "test-version", resp.Header.Get("API-Version"))
		require.Equal(t, "1", resp.Header.Get("Total-Count"))

		body := decodeBody[[]models.RepositorySummary](t, resp)
		require.Len(t, body, 1)
		require.Equal(t, "repo-1", body[0].Id)
		require.Equal(t, repoModel.Url, body[0].Url)
		require.Equal(t, models.RepositoryForkTypeGitFork, body[0].ForkType)
		require.NotNil(t, body[0].Organisation)
		require.Equal(t, repoModel.LastActivityAt, body[0].LastActivityAt)
	})

	t.Run("list repositories supports archived true", func(t *testing.T) {
		resp := env.doRequest(t, http.MethodGet, "/v1/repositories?archived=true")
		require.Equal(t, http.StatusOK, resp.StatusCode)
		require.Equal(t, "1", resp.Header.Get("Total-Count"))

		body := decodeBody[[]models.RepositorySummary](t, resp)
		require.Len(t, body, 1)
		require.Equal(t, "archived-repo", body[0].Id)
		require.True(t, body[0].Archived)
	})

	t.Run("list repositories combines publiccode and archived filters", func(t *testing.T) {
		resp := env.doRequest(t, http.MethodGet, "/v1/repositories?publiccode=true&archived=true")
		require.Equal(t, http.StatusOK, resp.StatusCode)
		require.Equal(t, "1", resp.Header.Get("Total-Count"))

		body := decodeBody[[]models.RepositorySummary](t, resp)
		require.Len(t, body, 1)
		require.Equal(t, "archived-repo", body[0].Id)
		require.True(t, body[0].Archived)
	})

	t.Run("retrieve repository", func(t *testing.T) {
		resp := env.doRequest(t, http.MethodGet, "/v1/repositories/repo-1")
		require.Equal(t, http.StatusOK, resp.StatusCode)
		require.Equal(t, "test-version", resp.Header.Get("API-Version"))

		body := decodeBody[models.RepositoryDetail](t, resp)
		require.Equal(t, "repo-1", body.Id)
		require.Equal(t, models.RepositoryForkTypeGitFork, body.ForkType)
		require.NotNil(t, body.Organisation)
		require.Equal(t, repoModel.LastActivityAt, body.LastActivityAt)
	})

	t.Run("search repositories", func(t *testing.T) {
		resp := env.doRequest(t, http.MethodGet, "/v1/repositories?q=Integration")
		require.Equal(t, http.StatusOK, resp.StatusCode)
		require.Equal(t, "1", resp.Header.Get("Total-Count"))

		body := decodeBody[[]models.RepositorySummary](t, resp)
		require.Len(t, body, 1)
		require.Equal(t, "repo-1", body[0].Id)
	})

	t.Run("list repositories supports publiccode false", func(t *testing.T) {
		resp := env.doRequest(t, http.MethodGet, "/v1/repositories?publiccode=false")
		require.Equal(t, http.StatusOK, resp.StatusCode)
		require.Equal(t, "1", resp.Header.Get("Total-Count"))

		body := decodeBody[[]models.RepositorySummary](t, resp)
		require.Len(t, body, 1)
		require.Equal(t, "repo-without-publiccode", body[0].Id)
	})

	t.Run("list repositories rejects repeated publiccode values", func(t *testing.T) {
		resp := env.doRequest(t, http.MethodGet, "/v1/repositories?publiccode=true&publiccode=false")
		require.Equal(t, http.StatusBadRequest, resp.StatusCode)
		require.NoError(t, resp.Body.Close())
	})

	t.Run("list repositories rejects repeated archived values", func(t *testing.T) {
		resp := env.doRequest(t, http.MethodGet, "/v1/repositories?archived=true&archived=false")
		require.Equal(t, http.StatusBadRequest, resp.StatusCode)
		require.NoError(t, resp.Body.Close())
	})

	t.Run("repository filters preserve publiccode false", func(t *testing.T) {
		resp := env.doRequest(t, http.MethodGet, "/v1/repositories/filters?publiccode=false")
		require.Equal(t, http.StatusOK, resp.StatusCode)

		body := decodeBody[[]models.FilterGroup](t, resp)
		require.NotEmpty(t, body)
		require.Equal(t, "publiccode", body[0].Key)
		require.Equal(t, false, body[0].Value)
	})

	t.Run("repository filters preserve archived true", func(t *testing.T) {
		resp := env.doRequest(t, http.MethodGet, "/v1/repositories/filters?archived=true")
		require.Equal(t, http.StatusOK, resp.StatusCode)

		body := decodeBody[[]models.FilterGroup](t, resp)
		require.NotEmpty(t, body)
		var archivedGroup *models.FilterGroup
		for i := range body {
			if body[i].Key == "archived" {
				archivedGroup = &body[i]
			}
		}
		require.NotNil(t, archivedGroup)
		require.Equal(t, true, archivedGroup.Value)
	})

	t.Run("repository filters reject repeated publiccode values", func(t *testing.T) {
		resp := env.doRequest(t, http.MethodGet, "/v1/repositories/filters?publiccode=true&publiccode=false")
		require.Equal(t, http.StatusBadRequest, resp.StatusCode)
		require.NoError(t, resp.Body.Close())
	})

	t.Run("repository filters reject repeated archived values", func(t *testing.T) {
		resp := env.doRequest(t, http.MethodGet, "/v1/repositories/filters?archived=true&archived=false")
		require.Equal(t, http.StatusBadRequest, resp.StatusCode)
		require.NoError(t, resp.Body.Close())
	})

	t.Run("legacy search path remains available", func(t *testing.T) {
		resp := env.doRequest(t, http.MethodGet, "/v1/repositories/_search?q=Integration")
		require.Equal(t, http.StatusOK, resp.StatusCode)
		require.Equal(t, "1", resp.Header.Get("Total-Count"))

		body := decodeBody[[]models.RepositorySummary](t, resp)
		require.Len(t, body, 1)
		require.Equal(t, "repo-1", body[0].Id)
	})

	t.Run("list repositories supports filter endpoint query params", func(t *testing.T) {
		repoWithPublicCode := &models.Repository{
			Id:             "repo-2",
			Name:           "Library Repo",
			OrganisationID: &org.Uri,
			Url:            "https://example.org/repos/repo-2",
			PublicCodeUrl:  "https://publiccode.net/repo-2",
			PublicCode: &models.PublicCode{
				SoftwareType:      "library",
				DevelopmentStatus: "stable",
			},
			Active: true,
		}
		repoWithoutMatch := &models.Repository{
			Id:             "repo-3",
			Name:           "Other Repo",
			OrganisationID: &org.Uri,
			Url:            "https://example.org/repos/repo-3",
			PublicCodeUrl:  "https://publiccode.net/repo-3",
			PublicCode: &models.PublicCode{
				SoftwareType:      "library",
				DevelopmentStatus: "stable",
			},
			Active: true,
		}
		require.NoError(t, env.repo.SaveRepository(ctx, repoWithPublicCode))
		require.NoError(t, env.repo.SaveRepository(ctx, repoWithoutMatch))

		resp := env.doRequest(t, http.MethodGet, "/v1/repositories?q=Library&softwareType=library&developmentStatus=stable")
		require.Equal(t, http.StatusOK, resp.StatusCode)
		require.Equal(t, "1", resp.Header.Get("Total-Count"))

		body := decodeBody[[]models.RepositorySummary](t, resp)
		require.Len(t, body, 1)
		require.Equal(t, "repo-2", body[0].Id)
	})

	t.Run("list organisations", func(t *testing.T) {
		resp := env.doRequest(t, http.MethodGet, "/v1/organisations")
		require.Equal(t, http.StatusOK, resp.StatusCode)
		require.Equal(t, "1", resp.Header.Get("Total-Count"))

		body := decodeBody[[]models.OrganisationSummary](t, resp)
		require.Len(t, body, 1)
		require.Equal(t, org.Uri, body[0].Uri)
	})

	t.Run("openapi marks legacy search path deprecated", func(t *testing.T) {
		data, err := os.ReadFile("../../api/openapi.json")
		require.NoError(t, err)

		var spec map[string]any
		require.NoError(t, json.Unmarshal(data, &spec))
		paths := spec["paths"].(map[string]any)
		searchPath := paths["/repositories/_search"].(map[string]any)
		searchGet := searchPath["get"].(map[string]any)
		require.Equal(t, true, searchGet["deprecated"])
		require.Equal(t, "searchRepositories", searchGet["operationId"])
		params := searchGet["parameters"].([]any)
		qParam := params[len(params)-1].(map[string]any)
		require.Equal(t, "q", qParam["name"])
		require.Equal(t, true, qParam["required"])
	})

	t.Run("create organisation validation", func(t *testing.T) {
		resp := env.doJSONRequest(t, http.MethodPost, "/v1/organisations", map[string]string{
			"uri":   "notaurl",
			"label": "Test",
		})
		require.Equal(t, http.StatusBadRequest, resp.StatusCode)
	})

	t.Run("method not allowed returns 405 with RFC7807 envelope", func(t *testing.T) {
		// Send a PATCH request to an existing route that only supports GET
		resp := env.doRequest(t, http.MethodPatch, "/v1/repositories")
		require.Equal(t, http.StatusMethodNotAllowed, resp.StatusCode)
		require.Equal(t, "test-version", resp.Header.Get("API-Version"))
		require.Equal(t, "application/problem+json", resp.Header.Get("Content-Type"))

		// Decode and verify RFC7807 problem response
		type problemResponse struct {
			Status int    `json:"status"`
			Title  string `json:"title"`
			Detail string `json:"detail"`
		}
		body := decodeBody[problemResponse](t, resp)
		require.Equal(t, http.StatusMethodNotAllowed, body.Status)
		require.Equal(t, "Method not allowed", body.Title)
		require.NotEmpty(t, body.Detail)
	})
}

func TestAPIVersionMiddlewareSetsHeader(t *testing.T) {
	gin.SetMode(gin.TestMode)
	router := gin.New()
	router.Use(oss_client.APIVersionMiddleware("2024-07-01"))
	router.GET("/ping", func(c *gin.Context) {
		c.Status(http.StatusNoContent)
	})

	resp := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/ping", nil)
	router.ServeHTTP(resp, req)

	require.Equal(t, http.StatusNoContent, resp.Code)
	require.Equal(t, "2024-07-01", resp.Header().Get("API-Version"))
}
