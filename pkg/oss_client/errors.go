package oss_client

import (
	"errors"
	"log/slog"
	"net/http"

	problem "github.com/developer-overheid-nl/don-oss-register/pkg/oss_client/helpers/problem"
	"github.com/developer-overheid-nl/don-register-common/v2/httpserver"
)

// WriteError zet een fout van een binder of handler om in een problem+json
// response, met dezelfde uitvoer als de vroegere tonic error hook:
//   - een bind- of validatiefout wordt 400 "Request validation failed" met
//     één foutregel (in "query" bij GET, anders "body"; location "#/", code
//     "invalid", detail de ruwe foutmelding);
//   - een problem.ProblemJSON gaat ongewijzigd door;
//   - al het andere wordt gelogd en 500 "Internal server error".
func WriteError(w http.ResponseWriter, r *http.Request, err error) {
	var be httpserver.BindError
	if errors.As(err, &be) {
		httpserver.WriteProblem(w, problem.NewBadRequest("Request validation failed", problem.ErrorDetail{
			In:       httpserver.ErrorLocation(r),
			Location: "#/",
			Code:     "invalid",
			Detail:   be.Error(),
		}))
		return
	}

	var apiErr problem.ProblemJSON
	if errors.As(err, &apiErr) {
		httpserver.WriteProblem(w, apiErr)
		return
	}

	slog.ErrorContext(r.Context(), "HTTP request failed",
		"component", "http_server",
		"operation", "handle_error",
		"error", err,
	)
	httpserver.WriteProblem(w, problem.NewInternalServerError("Internal server error"))
}
