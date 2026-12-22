package oss_client_test

import (
	"bytes"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	oss_client "github.com/developer-overheid-nl/don-oss-register/pkg/oss_client"
	problem "github.com/developer-overheid-nl/don-oss-register/pkg/oss_client/helpers/problem"
	commonlogging "github.com/developer-overheid-nl/don-register-common/v2/logging"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestWriteErrorLogsUnexpectedServerFailure(t *testing.T) {
	var output bytes.Buffer
	logger, err := commonlogging.NewJSONLogger(&output, "oss-register", "info")
	require.NoError(t, err)
	previousLogger := slog.Default()
	slog.SetDefault(logger)
	t.Cleanup(func() { slog.SetDefault(previousLogger) })

	rec := httptest.NewRecorder()
	oss_client.WriteError(rec, httptest.NewRequest(http.MethodGet, "/v1/repositories", nil), errors.New("database unavailable"))
	require.Equal(t, http.StatusInternalServerError, rec.Code)
	assert.Equal(t, "application/problem+json", rec.Header().Get("Content-Type"))

	var event map[string]any
	require.NoError(t, json.Unmarshal(output.Bytes(), &event))
	assert.Equal(t, "ERROR", event["level"])
	assert.Equal(t, "oss-register", event["app"])
	assert.Equal(t, "http_server", event["component"])
	assert.Equal(t, "handle_error", event["operation"])
	assert.Equal(t, "database unavailable", event["error"])
}

func TestWriteErrorPassesProblemThrough(t *testing.T) {
	rec := httptest.NewRecorder()
	oss_client.WriteError(rec, httptest.NewRequest(http.MethodPost, "/v1/repositories", nil), problem.NewNotFound("Resource does not exist"))
	require.Equal(t, http.StatusNotFound, rec.Code)
	assert.JSONEq(t, `{"title":"Resource does not exist","status":404,"detail":"Resource does not exist"}`, rec.Body.String())
}

// Een scan bevat de volledige run.json en mag groot zijn; boven 32 MiB is
// het een bindfout.
func TestRequestBodyLimit(t *testing.T) {
	env := newIntegrationEnv(t)
	seedScanRepository(t, env)

	big := `{"schemaVersion":1,"repositoryId":"repo-1","scan":{"status":"completed","pad":"` + strings.Repeat("a", 2<<20) + `"}}`
	resp := env.doRawRequest(t, http.MethodPost, "/v1/scans", big)
	assert.Equal(t, http.StatusCreated, resp.StatusCode)
	_ = resp.Body.Close()

	tooBig := `{"schemaVersion":1,"repositoryId":"repo-1","scan":{"status":"completed","pad":"` + strings.Repeat("a", 32<<20) + `"}}`
	resp = env.doRawRequest(t, http.MethodPost, "/v1/scans", tooBig)
	require.Equal(t, http.StatusBadRequest, resp.StatusCode)
	body := decodeBody[problem.ProblemJSON](t, resp)
	assert.Equal(t, "binding error: error parsing request body: http: request body too large", body.Detail)
}
