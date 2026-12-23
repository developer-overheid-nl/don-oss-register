package main

import (
	"context"
	"encoding/json"
	"net/http"
	"os"
	"strings"
	"testing"

	"github.com/pb33f/libopenapi"
	validator "github.com/pb33f/libopenapi-validator"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// knownRequestDeviations zijn requests waarbij de server en api/openapi.json
// het (nog) oneens zijn over geldigheid. Het gedrag is bewust gelijk
// gehouden aan de gin-implementatie; rechttrekken is een vervolgstap.
var knownRequestDeviations = map[string]string{
	// Server is soepeler dan de OAS.
	"repositories organisatie niet ge-encode":  "niet-ge-encode URI in ?organisation (reserved characters)",
	"repositories organisatie komma":           "komma in een explode-parameter wordt niet gesplitst maar als één waarde gezocht",
	"repositories publiccode leeg":             "lege boolean betekent 'niet opgegeven'",
	"repositories perPage 0":                   "0 betekent 'niet opgegeven'; OAS zegt minimum 1",
	"repositories page 0":                      "0 betekent 'niet opgegeven'; OAS zegt minimum 1",
	"repositories page leeg":                   "lege waarde betekent 'niet opgegeven'",
	"repository bijwerken type kleine letters": "type wordt hoofdletterongevoelig vergeleken; OAS-enum is FORK/MIRROR",
	"repository aanmaken zonder content-type":  "body wordt altijd als JSON gelezen",
	"repository aanmaken text/plain":           "idem",
	// Server is strenger dan de OAS.
	"repositories publiccode dubbel":                  "herhaalde scalaire parameter",
	"repositories archived dubbel":                    "herhaalde scalaire parameter",
	"repositories archived dubbel gelijk":             "herhaalde scalaire parameter, ook met gelijke waarden",
	"repositories lastActivityAfter dubbel":           "herhaalde scalaire parameter",
	"repositories sortBy dubbel":                      "herhaalde scalaire parameter",
	"repositories page dubbel":                        "herhaalde scalaire parameter",
	"repositories q dubbel":                           "herhaalde scalaire parameter",
	"search q dubbel":                                 "herhaalde scalaire parameter",
	"filters publiccode dubbel":                       "herhaalde scalaire parameter",
	"filters archived dubbel":                         "herhaalde scalaire parameter",
	"search lege q":                                   "OAS staat een lege string toe; server eist een niet-lege q",
	"search q spaties":                                "idem, q wordt getrimd",
	"repository id met NUL":                           "id wordt op NUL-bytes gecontroleerd",
	"repository id ongeldige utf-8":                   "id wordt op geldige UTF-8 gecontroleerd",
	"repository bijwerken zonder organisatie":         "RepositoryInput heeft in de OAS geen verplichte velden; de server eist url en organisationUri",
	"repository bijwerken zonder url":                 "idem",
	"repository bijwerken leeg object":                "idem",
	"repository aanmaken zonder organisatie":          "idem",
	"repository aanmaken zonder url":                  "idem",
	"repository aanmaken leeg object":                 "idem",
	"repository bijwerken url geen url":               "format: uri wordt door de validator niet afgedwongen",
	"repository aanmaken url geen url":                "idem",
	"repository aanmaken lege url":                    "idem",
	"repository aanmaken organisationUri geen url":    "idem",
	"organisatie geen url":                            "idem",
	"git-organisatie url geen url":                    "idem",
	"repository bijwerken publicCodeUrl geen url":     "publicCodeUrl heeft in de OAS geen format; de server eist een url",
	"repository aanmaken publicCodeUrl geen url":      "idem",
	"repository aanmaken ongeldige datum":             "format: date-time wordt door de validator niet afgedwongen",
	"organisatie aanmaken tooi onbekend zonder label": "label is verplicht als TOOI er geen levert",
	"organisatie aanmaken niet-tooi zonder label":     "idem",
	"organisatie lege body":                           "OAS: requestBody niet verplicht; server eist een uri",
	"git-organisatie zonder organisatie":              "GitOrganisationInput heeft in de OAS geen verplichte velden",
	"git-organisatie leeg object":                     "idem",
}

// TestRequestsMatchOpenAPI controleert per contractcase dat de OAS en de
// server het eens zijn: een request dat volgens api/openapi.json geldig is,
// krijgt geen 400, en een ongeldig request wel.
func TestRequestsMatchOpenAPI(t *testing.T) {
	spec, err := os.ReadFile("../api/openapi.json")
	require.NoError(t, err)
	doc, err := libopenapi.NewDocument(spec)
	require.NoError(t, err)
	v, errs := validator.NewValidator(doc)
	require.Empty(t, errs)

	raw, err := os.ReadFile(contractGolden)
	require.NoError(t, err)
	var golden map[string]contractResponse
	require.NoError(t, json.Unmarshal(raw, &golden))

	seen := map[string]bool{}
	for _, tc := range contractCases() {
		status := golden[tc.name].Status
		// Alleen requests die een handler bereiken.
		// openapi.json staat niet in de eigen spec.
		if tc.server != "" || tc.method == http.MethodOptions || tc.headers["Origin"] != "" ||
			strings.HasPrefix(tc.path, "/v1/openapi.json") ||
			(status != http.StatusOK && status != http.StatusCreated && status != http.StatusBadRequest && status != http.StatusConflict) {
			continue
		}
		t.Run(tc.name, func(t *testing.T) {
			body := strings.ReplaceAll(tc.body, "{publiccode}", "https://example.org")
			req, err := http.NewRequestWithContext(context.Background(), tc.method, "https://api.developer.overheid.nl/oss-register"+tc.path, strings.NewReader(body))
			require.NoError(t, err)
			for k, h := range tc.headers {
				req.Header.Set(k, h)
			}
			validByOAS, verrs := v.ValidateHttpRequest(req)
			acceptedByServer := status != http.StatusBadRequest

			if reason, known := knownRequestDeviations[tc.name]; known {
				seen[tc.name] = true
				assert.NotEqual(t, validByOAS, acceptedByServer, "afwijking is opgelost (%s): haal hem uit knownRequestDeviations", reason)
				return
			}
			msgs := make([]string, 0, len(verrs))
			for _, e := range verrs {
				msgs = append(msgs, e.Message+": "+e.Reason)
			}
			assert.Equal(t, validByOAS, acceptedByServer, "OAS geldig=%v, server status=%d; %s", validByOAS, status, strings.Join(msgs, "; "))
		})
	}
	for name := range knownRequestDeviations {
		assert.True(t, seen[name], "onbekende case in knownRequestDeviations: %s", name)
	}
}
