package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"regexp"
	"sort"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	api "github.com/developer-overheid-nl/don-oss-register/pkg/oss_client"
	"github.com/developer-overheid-nl/don-oss-register/pkg/oss_client/handler"
	"github.com/developer-overheid-nl/don-oss-register/pkg/oss_client/helpers/httpclient"
	"github.com/developer-overheid-nl/don-oss-register/pkg/oss_client/helpers/util"
	"github.com/developer-overheid-nl/don-oss-register/pkg/oss_client/models"
	"github.com/developer-overheid-nl/don-oss-register/pkg/oss_client/repositories"
	"github.com/developer-overheid-nl/don-oss-register/pkg/oss_client/services"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

// De contracttests zijn vastgelegd op de gin/tonic-implementatie (toen stond
// de error hook in main.go, vandaar package main) en bewaken dat de
// net/http-implementatie hetzelfde zichtbare gedrag heeft.

// Met -update-contract worden de verwachte responses opnieuw vastgelegd.
var updateContract = flag.Bool("update-contract", false, "leg testdata/contract.golden.json opnieuw vast")

const contractGolden = "testdata/contract.golden.json"

// contractResponse is wat een client van de API ziet: status, alle headers
// en de body, met dynamische waarden (ids, tijden, host) genormaliseerd.
type contractResponse struct {
	Status  int                 `json:"status"`
	Headers map[string][]string `json:"headers"`
	Body    string              `json:"body"`
}

type contractCase struct {
	name    string
	method  string
	path    string
	headers map[string]string
	body    string
	// server bepaalt de opzet: "" (gevulde database), "panic" (controller
	// zonder service) of "dbdown" (gesloten database).
	server string
}

const (
	orgTOOI    = "https://identifier.overheid.nl/tooi/id/oorg/oorg10103"
	orgTOOINew = "https://identifier.overheid.nl/tooi/id/oorg/oorg10000"
	orgTOOIOff = "https://identifier.overheid.nl/tooi/id/oorg/oorg99999"
	orgPlain   = "https://example.org/organisaties/b"
	orgTOOIEnc = "https%3A%2F%2Fidentifier.overheid.nl%2Ftooi%2Fid%2Foorg%2Foorg10103"
	orgPlainQ  = "https%3A%2F%2Fexample.org%2Forganisaties%2Fb"
)

const contractRunReport = `{"schema_version":1,"status":"completed","repository":"https://github.com/org/alpha.git",` +
	`"revision":"cd9f408ae99dcc00eeac08743c2de55f1d32c6a0","config_digest":"sha256:abc","ort_image":"ghcr.io/oss-review-toolkit/ort:92.4.0",` +
	`"runner_version":"3e8ab3b","started_at":"2026-10-20T12:42:52Z","finished_at":"2026-10-20T12:46:30Z","package_count":3,` +
	`"dependencies":{"direct_count":2,"transitive_count":1,"projects":[{"package_manager":"GoMod","definition_file":"go.mod","direct_count":2,"transitive_count":1}]},` +
	`"stages":[{"name":"checkout","status":"completed"}],` +
	`"vulnerabilities":[{"package_id":"Go::golang.org/x/net:0.57.0","id":"GO-2026-6603","summary":"HTTP/2 issue"}],` +
	`"findings":[{"rule":"MISSING_LICENSE_FILE","severity":"ERROR","message":"No LICENSE."},{"rule":"MISSING_CHANGELOG_FILE","severity":"WARNING","message":"No changelog."}],` +
	`"rules":[{"rule":"MISSING_README_FILE","severity":"ERROR","scope":"repository","passed":true},` +
	`{"rule":"MISSING_LICENSE_FILE","severity":"ERROR","scope":"repository","passed":false},` +
	`{"rule":"MISSING_CHANGELOG_FILE","severity":"WARNING","scope":"repository","passed":false}]}`

func scanBody(repositoryID string) string {
	return `{"schemaVersion":1,"repositoryId":"` + repositoryID + `","scan":` + contractRunReport + `}`
}

func contractCases() []contractCase {
	origin := map[string]string{"Origin": "https://developer.overheid.nl"}
	preflight := func(method string) map[string]string {
		return map[string]string{
			"Origin":                         "https://developer.overheid.nl",
			"Access-Control-Request-Method":  method,
			"Access-Control-Request-Headers": "content-type,authorization",
		}
	}
	jsonCT := map[string]string{"Content-Type": "application/json"}
	withCT := func(h map[string]string) map[string]string {
		out := map[string]string{"Content-Type": "application/json"}
		for k, v := range h {
			out[k] = v
		}
		return out
	}
	repoBody := func(fields string) string {
		return `{"url":"https://github.com/org/nieuw","organisationUri":"` + orgTOOI + `"` + fields + `}`
	}

	return []contractCase{
		// GET /v1/repositories
		{name: "repositories lijst", method: "GET", path: "/v1/repositories"},
		{name: "repositories paginering", method: "GET", path: "/v1/repositories?perPage=1"},
		{name: "repositories pagina 2", method: "GET", path: "/v1/repositories?page=2&perPage=1"},
		{name: "repositories pagina voorbij einde", method: "GET", path: "/v1/repositories?page=9&perPage=1"},
		{name: "repositories link behoudt query", method: "GET", path: "/v1/repositories?perPage=1&q=a&sortBy=lastActivity&sortOrder=desc"},
		{name: "repositories link met Forwarded-Proto", method: "GET", path: "/v1/repositories?perPage=1", headers: map[string]string{"Forwarded-Proto": "https"}},
		{name: "repositories link met X-Forwarded-Prefix", method: "GET", path: "/v1/repositories?perPage=1", headers: map[string]string{"X-Forwarded-Prefix": "/oss-register"}},
		{name: "repositories zoekterm", method: "GET", path: "/v1/repositories?q=Alpha"},
		{name: "repositories zoekterm zonder resultaat", method: "GET", path: "/v1/repositories?q=bestaat-niet"},
		{name: "repositories organisatie", method: "GET", path: "/v1/repositories?organisation=" + orgTOOIEnc},
		{name: "repositories organisatie niet ge-encode", method: "GET", path: "/v1/repositories?organisation=" + orgPlain},
		{name: "repositories organisatie herhaald", method: "GET", path: "/v1/repositories?organisation=" + orgTOOIEnc + "&organisation=" + orgPlainQ},
		{name: "repositories organisatie komma", method: "GET", path: "/v1/repositories?organisation=" + orgTOOIEnc + "," + orgPlainQ},
		{name: "repositories organisatie onbekend", method: "GET", path: "/v1/repositories?organisation=https%3A%2F%2Fonbekend.example"},
		{name: "repositories publiccode true", method: "GET", path: "/v1/repositories?publiccode=true"},
		{name: "repositories publiccode false", method: "GET", path: "/v1/repositories?publiccode=false"},
		{name: "repositories publiccode geen boolean", method: "GET", path: "/v1/repositories?publiccode=ja"},
		{name: "repositories publiccode 1", method: "GET", path: "/v1/repositories?publiccode=1"},
		{name: "repositories publiccode leeg", method: "GET", path: "/v1/repositories?publiccode="},
		{name: "repositories publiccode dubbel", method: "GET", path: "/v1/repositories?publiccode=true&publiccode=false"},
		{name: "repositories archived true", method: "GET", path: "/v1/repositories?archived=true"},
		{name: "repositories archived false", method: "GET", path: "/v1/repositories?archived=false"},
		{name: "repositories archived dubbel", method: "GET", path: "/v1/repositories?archived=true&archived=false"},
		{name: "repositories archived dubbel gelijk", method: "GET", path: "/v1/repositories?archived=true&archived=true"},
		{name: "repositories mirror true", method: "GET", path: "/v1/repositories?mirror=true"},
		{name: "repositories mirror false", method: "GET", path: "/v1/repositories?mirror=false"},
		{name: "repositories mirror geen boolean", method: "GET", path: "/v1/repositories?mirror=x"},
		{name: "repositories lastActivityAfter", method: "GET", path: "/v1/repositories?lastActivityAfter=2024-12-01"},
		{name: "repositories lastActivityAfter datetime", method: "GET", path: "/v1/repositories?lastActivityAfter=2024-12-01T00:00:00Z"},
		{name: "repositories lastActivityAfter ongeldig", method: "GET", path: "/v1/repositories?lastActivityAfter=gisteren"},
		{name: "repositories lastActivityAfter dubbel", method: "GET", path: "/v1/repositories?lastActivityAfter=2024-01-01&lastActivityAfter=2025-01-01"},
		{name: "repositories publiccode filters", method: "GET", path: "/v1/repositories?softwareType=library&developmentStatus=stable&maintenanceType=internal&license=EUPL-1.2&platforms=web&availableLanguages=nl"},
		{name: "repositories softwareType herhaald", method: "GET", path: "/v1/repositories?softwareType=library&softwareType=standalone%2Fweb"},
		{name: "repositories softwareType onbekend", method: "GET", path: "/v1/repositories?softwareType=bestaat-niet"},
		{name: "repositories softwareType leeg", method: "GET", path: "/v1/repositories?softwareType="},
		{name: "repositories sortBy lastActivity desc", method: "GET", path: "/v1/repositories?sortBy=lastActivity&sortOrder=desc"},
		{name: "repositories sortBy title desc", method: "GET", path: "/v1/repositories?sortBy=title&sortOrder=desc"},
		{name: "repositories sortBy ongeldig", method: "GET", path: "/v1/repositories?sortBy=lastCrawled"},
		{name: "repositories sortOrder ongeldig", method: "GET", path: "/v1/repositories?sortOrder=sideways"},
		{name: "repositories sortOrder hoofdletters", method: "GET", path: "/v1/repositories?sortOrder=DESC"},
		{name: "repositories sortBy leeg", method: "GET", path: "/v1/repositories?sortBy="},
		{name: "repositories sortOrder leeg", method: "GET", path: "/v1/repositories?sortOrder="},
		{name: "repositories sortBy leeg dan geldig", method: "GET", path: "/v1/repositories?sortBy=&sortBy=title"},
		{name: "repositories sortBy geldig dan leeg", method: "GET", path: "/v1/repositories?sortBy=title&sortBy="},
		{name: "repositories sortOrder leeg dan geldig", method: "GET", path: "/v1/repositories?sortOrder=&sortOrder=asc"},
		{name: "repositories sortBy dubbel", method: "GET", path: "/v1/repositories?sortBy=title&sortBy=lastActivity"},
		{name: "repositories sortBy en sortOrder ongeldig", method: "GET", path: "/v1/repositories?sortBy=x&sortOrder=y"},
		{name: "repositories perPage 0", method: "GET", path: "/v1/repositories?perPage=0"},
		{name: "repositories perPage negatief", method: "GET", path: "/v1/repositories?perPage=-1"},
		{name: "repositories perPage 100", method: "GET", path: "/v1/repositories?perPage=100"},
		{name: "repositories perPage 101", method: "GET", path: "/v1/repositories?perPage=101"},
		{name: "repositories perPage 1000", method: "GET", path: "/v1/repositories?perPage=1000"},
		{name: "repositories perPage geen getal", method: "GET", path: "/v1/repositories?perPage=1.5"},
		{name: "repositories page 0", method: "GET", path: "/v1/repositories?page=0"},
		{name: "repositories page negatief", method: "GET", path: "/v1/repositories?page=-1"},
		{name: "repositories page geen getal", method: "GET", path: "/v1/repositories?page=abc"},
		{name: "repositories page leeg", method: "GET", path: "/v1/repositories?page="},
		{name: "repositories page met plusteken", method: "GET", path: "/v1/repositories?page=%2B1"},
		{name: "repositories page buiten bereik", method: "GET", path: "/v1/repositories?page=99999999999999999999"},
		{name: "repositories page dubbel", method: "GET", path: "/v1/repositories?page=1&page=2"},
		{name: "repositories q dubbel", method: "GET", path: "/v1/repositories?q=Alpha&q=Bravo"},
		{name: "repositories onbekende parameter", method: "GET", path: "/v1/repositories?foo=bar"},
		{name: "repositories Accept xml", method: "GET", path: "/v1/repositories", headers: map[string]string{"Accept": "application/xml"}},

		// GET /v1/repositories/_search (deprecated)
		{name: "search", method: "GET", path: "/v1/repositories/_search?q=Alpha"},
		{name: "search zonder q", method: "GET", path: "/v1/repositories/_search"},
		{name: "search lege q", method: "GET", path: "/v1/repositories/_search?q="},
		{name: "search q spaties", method: "GET", path: "/v1/repositories/_search?q=%20%20"},
		{name: "search met organisatie", method: "GET", path: "/v1/repositories/_search?q=a&organisation=" + orgTOOIEnc},
		{name: "search paginering", method: "GET", path: "/v1/repositories/_search?q=a&page=2&perPage=1"},
		{name: "search perPage negatief", method: "GET", path: "/v1/repositories/_search?q=a&perPage=-1"},
		{name: "search page geen getal", method: "GET", path: "/v1/repositories/_search?q=a&page=abc"},
		{name: "search q dubbel", method: "GET", path: "/v1/repositories/_search?q=Alpha&q=Bravo"},

		// GET /v1/repositories/filters
		{name: "filters", method: "GET", path: "/v1/repositories/filters"},
		{name: "filters zoekterm", method: "GET", path: "/v1/repositories/filters?q=Alpha"},
		{name: "filters zonder resultaten", method: "GET", path: "/v1/repositories/filters?q=bestaat-niet"},
		{name: "filters publiccode false", method: "GET", path: "/v1/repositories/filters?publiccode=false"},
		{name: "filters archived true", method: "GET", path: "/v1/repositories/filters?archived=true"},
		{name: "filters selectie", method: "GET", path: "/v1/repositories/filters?organisation=" + orgTOOIEnc + "&softwareType=library&mirror=true&lastActivityAfter=2024-01-01"},
		{name: "filters publiccode dubbel", method: "GET", path: "/v1/repositories/filters?publiccode=true&publiccode=false"},
		{name: "filters archived dubbel", method: "GET", path: "/v1/repositories/filters?archived=true&archived=false"},
		{name: "filters archived geen boolean", method: "GET", path: "/v1/repositories/filters?archived=nee"},
		{name: "filters lastActivityAfter ongeldig", method: "GET", path: "/v1/repositories/filters?lastActivityAfter=gisteren"},
		{name: "filters negeert page", method: "GET", path: "/v1/repositories/filters?page=abc&sortOrder=sideways"},

		// GET /v1/repositories/{id}
		{name: "repository", method: "GET", path: "/v1/repositories/repo-1"},
		{name: "repository zonder publiccode", method: "GET", path: "/v1/repositories/repo-2"},
		{name: "repository gearchiveerd mirror", method: "GET", path: "/v1/repositories/repo-3"},
		{name: "repository inactief", method: "GET", path: "/v1/repositories/repo-inactief"},
		{name: "repository onbekend", method: "GET", path: "/v1/repositories/bestaat-niet"},
		{name: "repository id met spatie", method: "GET", path: "/v1/repositories/a%20b"},
		{name: "repository id met NUL", method: "GET", path: "/v1/repositories/a%00b"},
		{name: "repository id ongeldige utf-8", method: "GET", path: "/v1/repositories/a%FFb"},
		{name: "repository id met encoded slash", method: "GET", path: "/v1/repositories/a%2Fb"},
		{name: "repository met api key", method: "GET", path: "/v1/repositories/repo-1", headers: map[string]string{"X-Api-Key": "geheim"}},

		// PUT /v1/repositories/{id}
		{name: "repository bijwerken", method: "PUT", path: "/v1/repositories/repo-2", headers: jsonCT,
			body: `{"url":"https://github.com/org/bravo","organisationUri":"` + orgPlain + `","name":"Bravo 2","shortDescription":"  Nieuw  ","archived":true}`},
		{name: "repository bijwerken minimaal", method: "PUT", path: "/v1/repositories/repo-2", headers: jsonCT, body: `{"url":"https://github.com/org/bravo","organisationUri":"` + orgPlain + `"}`},
		{name: "repository bijwerken andere organisatie", method: "PUT", path: "/v1/repositories/repo-2", headers: jsonCT, body: `{"url":"https://github.com/org/bravo","organisationUri":"` + orgTOOI + `"}`},
		{name: "repository bijwerken met publiccode", method: "PUT", path: "/v1/repositories/repo-2", headers: jsonCT,
			body: `{"url":"https://github.com/org/bravo","organisationUri":"` + orgPlain + `","publicCodeUrl":"{publiccode}/publiccode.yml"}`},
		{name: "repository bijwerken publiccode 404", method: "PUT", path: "/v1/repositories/repo-2", headers: jsonCT,
			body: `{"url":"https://github.com/org/bravo","organisationUri":"` + orgPlain + `","publicCodeUrl":"{publiccode}/bestaat-niet.yml"}`},
		{name: "repository bijwerken type kleine letters", method: "PUT", path: "/v1/repositories/repo-2", headers: jsonCT, body: `{"url":"https://github.com/org/bravo","organisationUri":"` + orgPlain + `","type":"fork"}`},
		{name: "repository bijwerken type MIRROR", method: "PUT", path: "/v1/repositories/repo-2", headers: jsonCT, body: `{"url":"https://github.com/org/bravo","organisationUri":"` + orgPlain + `","type":"MIRROR"}`},
		{name: "repository bijwerken type onbekend", method: "PUT", path: "/v1/repositories/repo-2", headers: jsonCT, body: `{"url":"https://github.com/org/bravo","organisationUri":"` + orgPlain + `","type":"KOPIE"}`},
		{name: "repository bijwerken onbekend", method: "PUT", path: "/v1/repositories/bestaat-niet", headers: jsonCT, body: `{"url":"https://github.com/org/x","organisationUri":"` + orgPlain + `"}`},
		{name: "repository bijwerken organisatie onbekend", method: "PUT", path: "/v1/repositories/repo-2", headers: jsonCT, body: `{"url":"https://github.com/org/bravo","organisationUri":"https://onbekend.example"}`},
		{name: "repository bijwerken zonder organisatie", method: "PUT", path: "/v1/repositories/repo-2", headers: jsonCT, body: `{"url":"https://github.com/org/bravo"}`},
		{name: "repository bijwerken zonder url", method: "PUT", path: "/v1/repositories/repo-2", headers: jsonCT, body: `{"organisationUri":"` + orgPlain + `"}`},
		{name: "repository bijwerken url geen url", method: "PUT", path: "/v1/repositories/repo-2", headers: jsonCT, body: `{"url":"geen-url","organisationUri":"` + orgPlain + `"}`},
		{name: "repository bijwerken publicCodeUrl geen url", method: "PUT", path: "/v1/repositories/repo-2", headers: jsonCT, body: `{"url":"https://github.com/org/bravo","organisationUri":"` + orgPlain + `","publicCodeUrl":"geen-url"}`},
		{name: "repository bijwerken leeg object", method: "PUT", path: "/v1/repositories/repo-2", headers: jsonCT, body: `{}`},
		{name: "repository bijwerken lege body", method: "PUT", path: "/v1/repositories/repo-2", headers: jsonCT},
		{name: "repository bijwerken ongeldige json", method: "PUT", path: "/v1/repositories/repo-2", headers: jsonCT, body: `{"url":`},
		{name: "repository bijwerken verkeerd json-type", method: "PUT", path: "/v1/repositories/repo-2", headers: jsonCT, body: `{"url":5,"organisationUri":"` + orgPlain + `"}`},
		{name: "repository bijwerken json array", method: "PUT", path: "/v1/repositories/repo-2", headers: jsonCT, body: `[]`},
		{name: "repository bijwerken zonder content-type", method: "PUT", path: "/v1/repositories/repo-2", body: `{"url":"https://github.com/org/bravo","organisationUri":"` + orgPlain + `"}`},
		{name: "repository bijwerken met authorization", method: "PUT", path: "/v1/repositories/repo-2", headers: withCT(map[string]string{"Authorization": "Bearer abc"}),
			body: `{"url":"https://github.com/org/bravo","organisationUri":"` + orgPlain + `"}`},

		// POST /v1/repositories
		{name: "repository aanmaken", method: "POST", path: "/v1/repositories", headers: jsonCT, body: repoBody(`,"name":"Nieuw","shortDescription":"Nieuwe repository","lastActivityAt":"2025-03-01T10:00:00Z"`)},
		{name: "repository aanmaken minimaal", method: "POST", path: "/v1/repositories", headers: jsonCT, body: repoBody(``)},
		{name: "repository aanmaken met publiccode", method: "POST", path: "/v1/repositories", headers: jsonCT, body: repoBody(`,"publicCodeUrl":"{publiccode}/publiccode.yml"`)},
		{name: "repository aanmaken publiccode 404", method: "POST", path: "/v1/repositories", headers: jsonCT, body: repoBody(`,"publicCodeUrl":"{publiccode}/bestaat-niet.yml"`)},
		{name: "repository aanmaken type FORK", method: "POST", path: "/v1/repositories", headers: jsonCT, body: repoBody(`,"type":"FORK"`)},
		{name: "repository aanmaken type onbekend", method: "POST", path: "/v1/repositories", headers: jsonCT, body: repoBody(`,"type":"KOPIE"`)},
		{name: "repository aanmaken bestaande url", method: "POST", path: "/v1/repositories", headers: jsonCT, body: `{"url":"https://github.com/org/alpha","organisationUri":"` + orgPlain + `","name":"Alpha opnieuw"}`},
		{name: "repository aanmaken met id", method: "POST", path: "/v1/repositories", headers: jsonCT, body: repoBody(`,"id":"eigen-id"`)},
		{name: "repository aanmaken onbekende velden", method: "POST", path: "/v1/repositories", headers: jsonCT, body: repoBody(`,"foo":1`)},
		{name: "repository aanmaken zonder content-type", method: "POST", path: "/v1/repositories", body: repoBody(``)},
		{name: "repository aanmaken als yaml", method: "POST", path: "/v1/repositories", headers: map[string]string{"Content-Type": "application/x-yaml"},
			body: "url: https://github.com/org/nieuw\norganisationUri: " + orgTOOI + "\n"},
		{name: "repository aanmaken text/plain", method: "POST", path: "/v1/repositories", headers: map[string]string{"Content-Type": "text/plain"}, body: repoBody(``)},
		{name: "repository aanmaken organisatie onbekend", method: "POST", path: "/v1/repositories", headers: jsonCT, body: `{"url":"https://github.com/org/nieuw","organisationUri":"https://onbekend.example"}`},
		{name: "repository aanmaken zonder organisatie", method: "POST", path: "/v1/repositories", headers: jsonCT, body: `{"url":"https://github.com/org/nieuw"}`},
		{name: "repository aanmaken zonder url", method: "POST", path: "/v1/repositories", headers: jsonCT, body: `{"organisationUri":"` + orgTOOI + `"}`},
		{name: "repository aanmaken lege url", method: "POST", path: "/v1/repositories", headers: jsonCT, body: `{"url":"  ","organisationUri":"` + orgTOOI + `"}`},
		{name: "repository aanmaken url geen url", method: "POST", path: "/v1/repositories", headers: jsonCT, body: `{"url":"geen-url","organisationUri":"` + orgTOOI + `"}`},
		{name: "repository aanmaken organisationUri geen url", method: "POST", path: "/v1/repositories", headers: jsonCT, body: `{"url":"https://github.com/org/nieuw","organisationUri":"geen-url"}`},
		{name: "repository aanmaken publicCodeUrl geen url", method: "POST", path: "/v1/repositories", headers: jsonCT, body: repoBody(`,"publicCodeUrl":"geen-url"`)},
		{name: "repository aanmaken ongeldige datum", method: "POST", path: "/v1/repositories", headers: jsonCT, body: repoBody(`,"lastActivityAt":"gisteren"`)},
		{name: "repository aanmaken leeg object", method: "POST", path: "/v1/repositories", headers: jsonCT, body: `{}`},
		{name: "repository aanmaken lege body", method: "POST", path: "/v1/repositories", headers: jsonCT},
		{name: "repository aanmaken ongeldige json", method: "POST", path: "/v1/repositories", headers: jsonCT, body: `{"url":`},
		{name: "repository aanmaken verkeerd json-type", method: "POST", path: "/v1/repositories", headers: jsonCT, body: `{"url":true}`},
		{name: "repository aanmaken json array", method: "POST", path: "/v1/repositories", headers: jsonCT, body: `[]`},
		{name: "repository aanmaken json null", method: "POST", path: "/v1/repositories", headers: jsonCT, body: `null`},

		// /v1/organisations
		{name: "organisaties", method: "GET", path: "/v1/organisations"},
		{name: "organisaties paginering", method: "GET", path: "/v1/organisations?page=2&perPage=1"},
		{name: "organisaties perPage negatief", method: "GET", path: "/v1/organisations?perPage=-1"},
		{name: "organisaties page geen getal", method: "GET", path: "/v1/organisations?page=abc"},
		{name: "organisaties met api key", method: "GET", path: "/v1/organisations", headers: map[string]string{"X-Api-Key": "geheim"}},
		{name: "organisatie aanmaken tooi", method: "POST", path: "/v1/organisations", headers: jsonCT, body: `{"uri":"` + orgTOOINew + `"}`},
		{name: "organisatie aanmaken tooi met label", method: "POST", path: "/v1/organisations", headers: jsonCT, body: `{"uri":"` + orgTOOINew + `","label":"Eigen label"}`},
		{name: "organisatie aanmaken tooi onbekend met label", method: "POST", path: "/v1/organisations", headers: jsonCT, body: `{"uri":"` + orgTOOIOff + `","label":"Fallback"}`},
		{name: "organisatie aanmaken tooi onbekend zonder label", method: "POST", path: "/v1/organisations", headers: jsonCT, body: `{"uri":"` + orgTOOIOff + `"}`},
		{name: "organisatie aanmaken niet-tooi met label", method: "POST", path: "/v1/organisations", headers: jsonCT, body: `{"uri":" https://example.org/nieuw ","label":" Nieuw "}`},
		{name: "organisatie aanmaken niet-tooi zonder label", method: "POST", path: "/v1/organisations", headers: jsonCT, body: `{"uri":"https://example.org/nieuw"}`},
		{name: "organisatie dubbel", method: "POST", path: "/v1/organisations", headers: jsonCT, body: `{"uri":"` + orgTOOI + `"}`},
		{name: "organisatie geen url", method: "POST", path: "/v1/organisations", headers: jsonCT, body: `{"uri":"geen-url","label":"x"}`},
		{name: "organisatie leeg object", method: "POST", path: "/v1/organisations", headers: jsonCT, body: `{}`},
		{name: "organisatie lege body", method: "POST", path: "/v1/organisations", headers: jsonCT},
		{name: "organisatie ongeldige json", method: "POST", path: "/v1/organisations", headers: jsonCT, body: `{"uri":`},
		{name: "organisatie verkeerd json-type", method: "POST", path: "/v1/organisations", headers: jsonCT, body: `{"uri":1}`},
		{name: "organisatie zonder content-type", method: "POST", path: "/v1/organisations", body: `{"uri":"https://example.org/nieuw","label":"Nieuw"}`},

		// /v1/git-organisations
		{name: "git-organisaties", method: "GET", path: "/v1/git-organisations"},
		{name: "git-organisaties organisatie", method: "GET", path: "/v1/git-organisations?organisation=" + orgTOOIEnc},
		{name: "git-organisaties organisatie onbekend", method: "GET", path: "/v1/git-organisations?organisation=https%3A%2F%2Fonbekend.example"},
		{name: "git-organisaties paginering", method: "GET", path: "/v1/git-organisations?page=2&perPage=1"},
		{name: "git-organisaties perPage negatief", method: "GET", path: "/v1/git-organisations?perPage=-1"},
		{name: "git-organisaties perPage 101", method: "GET", path: "/v1/git-organisations?perPage=101"},
		{name: "git-organisaties page geen getal", method: "GET", path: "/v1/git-organisations?page=abc"},
		{name: "git-organisatie aanmaken", method: "POST", path: "/v1/git-organisations", headers: jsonCT, body: `{"url":"https://gitlab.com/nieuw","organisationUri":"` + orgPlain + `"}`},
		{name: "git-organisatie bestaand", method: "POST", path: "/v1/git-organisations", headers: jsonCT, body: `{"url":"https://github.com/org","organisationUri":"` + orgPlain + `"}`},
		{name: "git-organisatie organisatie onbekend", method: "POST", path: "/v1/git-organisations", headers: jsonCT, body: `{"url":"https://gitlab.com/nieuw","organisationUri":"https://onbekend.example"}`},
		{name: "git-organisatie url geen url", method: "POST", path: "/v1/git-organisations", headers: jsonCT, body: `{"url":"geen-url","organisationUri":"` + orgPlain + `"}`},
		{name: "git-organisatie zonder organisatie", method: "POST", path: "/v1/git-organisations", headers: jsonCT, body: `{"url":"https://gitlab.com/nieuw"}`},
		{name: "git-organisatie leeg object", method: "POST", path: "/v1/git-organisations", headers: jsonCT, body: `{}`},
		{name: "git-organisatie lege body", method: "POST", path: "/v1/git-organisations", headers: jsonCT},
		{name: "git-organisatie ongeldige json", method: "POST", path: "/v1/git-organisations", headers: jsonCT, body: `{"url":`},

		// POST /v1/scans
		{name: "scan", method: "POST", path: "/v1/scans", headers: withCT(map[string]string{"Idempotency-Key": "ort:nieuw"}), body: scanBody("repo-2")},
		{name: "scan zonder idempotency-key", method: "POST", path: "/v1/scans", headers: jsonCT, body: scanBody("repo-2")},
		{name: "scan herhaalde idempotency-key", method: "POST", path: "/v1/scans", headers: withCT(map[string]string{"Idempotency-Key": "ort:seed"}), body: scanBody("repo-2")},
		{name: "scan mislukt", method: "POST", path: "/v1/scans", headers: jsonCT,
			body: `{"schemaVersion":1,"repositoryId":"repo-2","scan":{"schema_version":1,"status":"failed","error":"analyze: timeout","started_at":"2026-10-27T12:00:00Z","finished_at":"2026-10-27T12:30:00Z","stages":[{"name":"analyze","status":"failed"}]}}`},
		{name: "scan repository onbekend", method: "POST", path: "/v1/scans", headers: jsonCT, body: scanBody("bestaat-niet")},
		{name: "scan schemaVersion 2", method: "POST", path: "/v1/scans", headers: jsonCT, body: `{"schemaVersion":2,"repositoryId":"repo-2","scan":` + contractRunReport + `}`},
		{name: "scan zonder scan", method: "POST", path: "/v1/scans", headers: jsonCT, body: `{"schemaVersion":1,"repositoryId":"repo-2"}`},
		{name: "scan zonder repositoryId", method: "POST", path: "/v1/scans", headers: jsonCT, body: `{"schemaVersion":1,"scan":` + contractRunReport + `}`},
		{name: "scan onbekende status", method: "POST", path: "/v1/scans", headers: jsonCT, body: `{"schemaVersion":1,"repositoryId":"repo-2","scan":{"status":"running"}}`},
		{name: "scan geen object", method: "POST", path: "/v1/scans", headers: jsonCT, body: `{"schemaVersion":1,"repositoryId":"repo-2","scan":[1,2]}`},
		{name: "scan leeg object", method: "POST", path: "/v1/scans", headers: jsonCT, body: `{}`},
		{name: "scan lege body", method: "POST", path: "/v1/scans", headers: jsonCT},
		{name: "scan ongeldige json", method: "POST", path: "/v1/scans", headers: jsonCT, body: `{"scan":`},

		// OAS
		{name: "openapi.json", method: "GET", path: "/v1/openapi.json"},
		{name: "openapi.json HEAD", method: "HEAD", path: "/v1/openapi.json"},
		{name: "openapi.json POST", method: "POST", path: "/v1/openapi.json"},
		{name: "openapi.json slash", method: "GET", path: "/v1/openapi.json/"},
		{name: "openapi.json met origin", method: "GET", path: "/v1/openapi.json", headers: origin},
		{name: "openapi.json If-Modified-Since", method: "GET", path: "/v1/openapi.json", headers: map[string]string{"If-Modified-Since": "Fri, 01 Jan 2100 00:00:00 GMT"}},

		// Health: er is geen health-endpoint.
		{name: "health", method: "GET", path: "/health"},
		{name: "v1 health", method: "GET", path: "/v1/health"},

		// Routering: 404, 405 en trailing slashes
		{name: "root", method: "GET", path: "/"},
		{name: "v1", method: "GET", path: "/v1"},
		{name: "v1 slash", method: "GET", path: "/v1/"},
		{name: "onbekend pad", method: "GET", path: "/v1/onbekend"},
		{name: "onbekend pad met query", method: "GET", path: "/v1/onbekend?token=x"},
		{name: "hoofdletters", method: "GET", path: "/V1/repositories"},
		{name: "dubbele slash", method: "GET", path: "/v1//repositories"},
		{name: "repositories slash", method: "GET", path: "/v1/repositories/"},
		{name: "repositories slash met query", method: "GET", path: "/v1/repositories/?q=Alpha"},
		{name: "repository slash", method: "GET", path: "/v1/repositories/repo-1/"},
		{name: "repository subpad", method: "GET", path: "/v1/repositories/repo-1/scans"},
		{name: "filters slash", method: "GET", path: "/v1/repositories/filters/"},
		{name: "organisations slash", method: "GET", path: "/v1/organisations/"},
		{name: "organisatie op id", method: "GET", path: "/v1/organisations/x"},
		{name: "POST repositories slash", method: "POST", path: "/v1/repositories/", headers: jsonCT, body: `{}`},
		{name: "PATCH repositories", method: "PATCH", path: "/v1/repositories"},
		{name: "DELETE repositories", method: "DELETE", path: "/v1/repositories"},
		{name: "DELETE repository", method: "DELETE", path: "/v1/repositories/repo-1"},
		{name: "PATCH repository", method: "PATCH", path: "/v1/repositories/repo-1", headers: jsonCT, body: `{}`},
		{name: "POST repository", method: "POST", path: "/v1/repositories/repo-1", headers: jsonCT, body: `{}`},
		{name: "POST filters", method: "POST", path: "/v1/repositories/filters"},
		{name: "PUT filters", method: "PUT", path: "/v1/repositories/filters", headers: jsonCT, body: `{"url":"https://github.com/org/x","organisationUri":"` + orgPlain + `"}`},
		{name: "PUT _search", method: "PUT", path: "/v1/repositories/_search", headers: jsonCT, body: `{}`},
		{name: "GET scans", method: "GET", path: "/v1/scans"},
		{name: "PUT organisations", method: "PUT", path: "/v1/organisations"},
		{name: "DELETE git-organisations", method: "DELETE", path: "/v1/git-organisations"},
		{name: "HEAD repositories", method: "HEAD", path: "/v1/repositories"},
		{name: "HEAD repository", method: "HEAD", path: "/v1/repositories/repo-1"},
		{name: "PATCH onbekend pad", method: "PATCH", path: "/v1/onbekend"},
		{name: "TRACE repositories", method: "TRACE", path: "/v1/repositories"},

		// Authenticatie: de API controleert zelf niets; dat doet de gateway.
		{name: "auth bearer GET", method: "GET", path: "/v1/repositories?perPage=1", headers: map[string]string{"Authorization": "Bearer abc"}},
		{name: "auth ongeldige header GET", method: "GET", path: "/v1/organisations", headers: map[string]string{"Authorization": "Basic !!!", "X-Api-Key": ""}},
		{name: "auth POST zonder token", method: "POST", path: "/v1/organisations", headers: jsonCT, body: `{"uri":"https://example.org/zonder-token","label":"Zonder token"}`},
		{name: "auth POST met token", method: "POST", path: "/v1/git-organisations", headers: withCT(map[string]string{"Authorization": "Bearer abc", "X-Api-Key": "geheim"}),
			body: `{"url":"https://gitlab.com/met-token","organisationUri":"` + orgPlain + `"}`},

		// CORS
		{name: "cors GET", method: "GET", path: "/v1/repositories", headers: origin},
		{name: "cors GET same origin", method: "GET", path: "/v1/repositories?perPage=1", headers: map[string]string{"Origin": "http://{host}"}},
		{name: "cors GET null origin", method: "GET", path: "/v1/organisations", headers: map[string]string{"Origin": "null"}},
		{name: "cors 404", method: "GET", path: "/v1/onbekend", headers: origin},
		{name: "cors 405", method: "DELETE", path: "/v1/repositories", headers: origin},
		{name: "cors 400", method: "GET", path: "/v1/repositories?sortOrder=sideways", headers: origin},
		{name: "cors POST", method: "POST", path: "/v1/organisations", headers: withCT(origin), body: `{"uri":"https://example.org/cors","label":"Cors"}`},
		{name: "cors PUT", method: "PUT", path: "/v1/repositories/repo-2", headers: withCT(origin), body: `{"url":"https://github.com/org/bravo","organisationUri":"` + orgPlain + `"}`},
		{name: "cors preflight repositories", method: "OPTIONS", path: "/v1/repositories", headers: preflight("GET")},
		{name: "cors preflight repositories POST", method: "OPTIONS", path: "/v1/repositories", headers: preflight("POST")},
		{name: "cors preflight repository PUT", method: "OPTIONS", path: "/v1/repositories/repo-1", headers: preflight("PUT")},
		{name: "cors preflight filters", method: "OPTIONS", path: "/v1/repositories/filters", headers: preflight("GET")},
		{name: "cors preflight scans", method: "OPTIONS", path: "/v1/scans", headers: preflight("POST")},
		{name: "cors preflight organisations", method: "OPTIONS", path: "/v1/organisations", headers: preflight("POST")},
		{name: "cors preflight git-organisations", method: "OPTIONS", path: "/v1/git-organisations", headers: preflight("POST")},
		{name: "cors preflight openapi.json", method: "OPTIONS", path: "/v1/openapi.json", headers: preflight("GET")},
		{name: "cors preflight onbekend pad", method: "OPTIONS", path: "/v1/onbekend", headers: preflight("GET")},
		{name: "cors preflight onbekende methode", method: "OPTIONS", path: "/v1/repositories", headers: map[string]string{
			"Origin": "https://developer.overheid.nl", "Access-Control-Request-Method": "CONNECT"}},
		{name: "cors preflight niet toegestane header", method: "OPTIONS", path: "/v1/repositories", headers: map[string]string{
			"Origin": "https://developer.overheid.nl", "Access-Control-Request-Method": "GET", "Access-Control-Request-Headers": "x-onbekend"}},
		{name: "cors preflight idempotency-key", method: "OPTIONS", path: "/v1/scans", headers: map[string]string{
			"Origin": "https://developer.overheid.nl", "Access-Control-Request-Method": "POST", "Access-Control-Request-Headers": "content-type,idempotency-key"}},
		{name: "cors preflight api-key", method: "OPTIONS", path: "/v1/repositories/repo-1", headers: map[string]string{
			"Origin": "https://developer.overheid.nl", "Access-Control-Request-Method": "GET", "Access-Control-Request-Headers": "x-api-key"}},
		{name: "cors preflight alleen origin", method: "OPTIONS", path: "/v1/repositories", headers: origin},
		{name: "OPTIONS zonder origin", method: "OPTIONS", path: "/v1/repositories"},
		{name: "OPTIONS zonder origin onbekend pad", method: "OPTIONS", path: "/v1/onbekend"},

		// Fouten in de server
		{name: "panic", method: "GET", path: "/v1/repositories", server: "panic"},
		{name: "panic met origin", method: "GET", path: "/v1/repositories/repo-1", headers: origin, server: "panic"},
		{name: "panic POST", method: "POST", path: "/v1/organisations", headers: jsonCT, body: `{"uri":"https://example.org/x","label":"x"}`, server: "panic"},
		{name: "panic bindfout gaat voor", method: "POST", path: "/v1/organisations", headers: jsonCT, body: `{"uri":`, server: "panic"},
		{name: "panic openapi.json", method: "GET", path: "/v1/openapi.json", server: "panic"},
		{name: "database weg", method: "GET", path: "/v1/repositories", server: "dbdown"},
		{name: "database weg filters", method: "GET", path: "/v1/repositories/filters", server: "dbdown"},
		{name: "database weg repository", method: "GET", path: "/v1/repositories/repo-1", server: "dbdown"},
		{name: "database weg POST", method: "POST", path: "/v1/organisations", headers: jsonCT, body: `{"uri":"https://example.org/x","label":"x"}`, server: "dbdown"},
		{name: "database weg scan", method: "POST", path: "/v1/scans", headers: jsonCT, body: scanBody("repo-1"), server: "dbdown"},
	}
}

// TestContract legt per route het zichtbare gedrag van de API vast: status,
// headers en body, ook voor foutgevallen, CORS en routering. De verwachte
// responses staan in testdata/contract.golden.json.
func TestContract(t *testing.T) {
	golden := "cmd/" + contractGolden
	// De OAS wordt relatief aan de werkmap geserveerd, net als in de container.
	t.Chdir("..")

	want := map[string]contractResponse{}
	if !*updateContract {
		raw, err := os.ReadFile(golden)
		require.NoError(t, err)
		require.NoError(t, json.Unmarshal(raw, &want))
	}

	env := newContractEnv(t)
	got := map[string]contractResponse{}
	seen := map[string]bool{}
	for _, tc := range contractCases() {
		require.False(t, seen[tc.name], "dubbele case %q", tc.name)
		seen[tc.name] = true
		t.Run(tc.name, func(t *testing.T) {
			resp := env.run(t, tc)
			got[tc.name] = resp
			if *updateContract {
				return
			}
			exp, ok := want[tc.name]
			require.True(t, ok, "geen vastgelegde response voor %q", tc.name)
			assert.Equal(t, exp, resp)
		})
	}

	if *updateContract {
		var buf bytes.Buffer
		enc := json.NewEncoder(&buf)
		enc.SetEscapeHTML(false)
		enc.SetIndent("", "  ")
		require.NoError(t, enc.Encode(got))
		require.NoError(t, os.WriteFile(golden, buf.Bytes(), 0o600))
		return
	}
	assert.Len(t, got, len(want), "vastgelegde cases die niet meer bestaan")
}

// contractEnv bevat de nep-diensten buiten de API: TOOI en een server die
// publiccode.yml-bestanden serveert.
type contractEnv struct {
	start      time.Time
	publiccode string
}

func newContractEnv(t *testing.T) *contractEnv {
	t.Helper()
	for _, key := range []string{"TYPESENSE_ENDPOINT", "TYPESENSE_BASE_URL", "TYPESENSE_API_KEY"} {
		t.Setenv(key, "")
	}

	// TOOI kent één nieuwe organisatie; de rest geeft 404.
	orig := httpclient.HTTPClient
	httpclient.HTTPClient = &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
		rec := httptest.NewRecorder()
		if r.URL.String() != orgTOOINew {
			rec.WriteHeader(http.StatusNotFound)
			return rec.Result(), nil
		}
		rec.Header().Set("Content-Type", "application/ld+json")
		_, _ = fmt.Fprintf(rec, `[{"@graph":[{"@id":%q,"http://www.w3.org/2000/01/rdf-schema#label":[{"@value":"Ministerie van Testzaken","@language":"nl"}]}]}]`, orgTOOINew)
		return rec.Result(), nil
	})}
	t.Cleanup(func() { httpclient.HTTPClient = orig })

	// De echte validator controleert ook urls over het netwerk; voor het
	// contract volstaat dat geldige YAML wordt overgenomen.
	util.SetPublicCodeValidatorForTest(t, acceptPublicCode{})

	pc, err := os.ReadFile("publiccode.yml")
	require.NoError(t, err)
	pcServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/publiccode.yml" {
			http.NotFound(w, r)
			return
		}
		_, _ = w.Write(pc)
	}))
	t.Cleanup(pcServer.Close)

	return &contractEnv{start: time.Now(), publiccode: pcServer.URL}
}

type acceptPublicCode struct{}

func (acceptPublicCode) ValidatePublicCode(string) error { return nil }

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func (e *contractEnv) run(t *testing.T, tc contractCase) contractResponse {
	t.Helper()
	srv := httptest.NewServer(contractServer(t, tc.server))
	defer srv.Close()
	host := strings.TrimPrefix(srv.URL, "http://")
	pcHost := strings.TrimPrefix(e.publiccode, "http://")

	var body io.Reader
	if tc.body != "" {
		body = strings.NewReader(strings.ReplaceAll(tc.body, "{publiccode}", e.publiccode))
	}
	req, err := http.NewRequestWithContext(context.Background(), tc.method, srv.URL+tc.path, body)
	require.NoError(t, err)
	for k, v := range tc.headers {
		req.Header.Set(k, strings.ReplaceAll(v, "{host}", host))
	}
	client := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	res, err := client.Do(req)
	require.NoError(t, err)
	defer func() { _ = res.Body.Close() }()
	raw, err := io.ReadAll(res.Body)
	require.NoError(t, err)

	normalize := func(s string) string {
		s = strings.ReplaceAll(s, pcHost, "<publiccode-host>")
		s = strings.ReplaceAll(s, host, "<host>")
		s = uuidRe.ReplaceAllString(s, "<uuid>")
		return e.normalizeTimes(s)
	}

	headers := map[string][]string{}
	for k, vs := range res.Header {
		switch k {
		case "Date", "Last-Modified":
			// Last-Modified van openapi.json is de mtime van het bestand.
			vs = []string{"<time>"}
		case "Content-Length":
			// Varieert met de lengte van host en tijdstempels; de body zelf
			// wordt wel exact vergeleken.
			vs = []string{"<length>"}
		}
		out := make([]string, len(vs))
		for i, v := range vs {
			out[i] = normalize(v)
		}
		sort.Strings(out)
		headers[k] = out
	}

	b := normalize(string(raw))
	if strings.HasPrefix(tc.path, "/v1/openapi.json") && res.StatusCode == http.StatusOK && len(raw) > 0 {
		spec, err := os.ReadFile("api/openapi.json")
		require.NoError(t, err)
		require.Equal(t, string(spec), string(raw), "geserveerde OAS wijkt af van api/openapi.json")
		sum := sha256.Sum256(raw)
		b = "sha256:" + hex.EncodeToString(sum[:])
	}
	return contractResponse{Status: res.StatusCode, Headers: headers, Body: b}
}

var (
	uuidRe = regexp.MustCompile(`[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}`)
	timeRe = regexp.MustCompile(`\d{4}-\d\d-\d\dT\d\d:\d\d:\d\d(\.\d+)?(Z|[+-]\d\d:\d\d)`)
)

// normalizeTimes vervangt alleen tijdstempels die tijdens de test zijn
// gezet (aanmaakmomenten) door <now>; vaste tijden uit de testdata blijven
// staan.
func (e *contractEnv) normalizeTimes(s string) string {
	return timeRe.ReplaceAllStringFunc(s, func(v string) string {
		ts, err := time.Parse(time.RFC3339Nano, v)
		if err == nil && ts.After(e.start.Add(-time.Minute)) && ts.Before(time.Now().Add(time.Minute)) {
			return "<now>"
		}
		return v
	})
}

var contractDBSeq atomic.Int64

// contractServer bouwt de API met een gevulde database.
func contractServer(t *testing.T, kind string) http.Handler {
	t.Helper()
	if kind == "panic" {
		// Zonder service raakt elke handler een nil pointer.
		return api.NewRouter("1.2.0", handler.NewOSSController(nil))
	}

	dsn := fmt.Sprintf("file:contract-%d?mode=memory&cache=shared", contractDBSeq.Add(1))
	db, err := gorm.Open(sqlite.Open(dsn), &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
	require.NoError(t, err)
	sqlDB, err := db.DB()
	require.NoError(t, err)
	t.Cleanup(func() { _ = sqlDB.Close() })
	require.NoError(t, db.AutoMigrate(&models.Organisation{}, &models.Repository{}, &models.GitOrganisatie{}, &models.RepositoryScan{}))

	repo := repositories.NewRepositoriesRepository(db)
	svc := services.NewRepositoryService(repo).WithScans(repositories.NewScansRepository(db))
	seedContractData(t, repo, svc)
	router := api.NewRouter("1.2.0", handler.NewOSSController(svc))

	if kind == "dbdown" {
		require.NoError(t, sqlDB.Close())
	}
	return router
}

func seedContractData(t *testing.T, repo repositories.RepositoriesRepository, svc *services.RepositoryService) {
	t.Helper()
	ctx := context.Background()
	orgA := &models.Organisation{Uri: orgTOOI, Label: "Geonovum"}
	orgB := &models.Organisation{Uri: orgPlain, Label: "Organisatie B"}
	require.NoError(t, repo.SaveOrganisatie(orgA))
	require.NoError(t, repo.SaveOrganisatie(orgB))

	day := func(y int, m time.Month, d int) time.Time { return time.Date(y, m, d, 12, 0, 0, 0, time.UTC) }
	ready := true
	repos := []*models.Repository{
		{
			Id: "repo-1", Name: "Alpha", ShortDescription: "Alpha <&> repository", LongDescription: "Lange beschrijving",
			OrganisationID: &orgA.Uri, Url: "https://github.com/org/alpha", IsFork: true, ForkBasedOnURLs: []string{"https://github.com/upstream/alpha"},
			PublicCodeUrl: "https://github.com/org/alpha/raw/main/publiccode.yml",
			PublicCode: &models.PublicCode{
				PubliccodeYmlVersion: "0.4", Name: "Alpha", Url: "https://github.com/org/alpha", Platforms: []string{"web"},
				DevelopmentStatus: "stable", SoftwareType: "library", Legal: &models.PublicCodeLegal{License: "EUPL-1.2"},
				Maintenance:  &models.PublicCodeMaintenance{Type: "internal"},
				Localisation: &models.PublicCodeLocalisation{LocalisationReady: &ready, AvailableLanguages: []string{"nl", "en"}},
			},
			CreatedAt: day(2024, 1, 1), LastCrawledAt: day(2024, 6, 1), LastActivityAt: day(2024, 5, 10), Active: true,
		},
		{
			Id: "repo-2", Name: "Bravo", ShortDescription: "Zonder publiccode", OrganisationID: &orgB.Uri,
			Url: "https://github.com/org/bravo", CreatedAt: day(2024, 2, 1), LastCrawledAt: day(2025, 1, 2), LastActivityAt: day(2025, 1, 1), Active: true,
		},
		{
			Id: "repo-3", Name: "Charlie", OrganisationID: &orgA.Uri, Url: "https://gitlab.com/org/charlie",
			PublicCodeUrl: "https://gitlab.com/org/charlie/-/raw/main/publiccode.yml", IsMirror: true, MirrorURLs: []string{"https://github.com/mirror/charlie"},
			PublicCode: &models.PublicCode{SoftwareType: "standalone/web", DevelopmentStatus: "obsolete"},
			Archived:   true, CreatedAt: day(2023, 3, 1), LastCrawledAt: day(2024, 3, 1), LastActivityAt: day(2023, 3, 1), Active: true,
		},
		{
			Id: "repo-inactief", Name: "Delta", OrganisationID: &orgB.Uri, Url: "https://github.com/org/delta",
			CreatedAt: day(2022, 1, 1), LastCrawledAt: day(2022, 1, 1), LastActivityAt: day(2022, 1, 1), Active: false,
		},
	}
	for _, r := range repos {
		require.NoError(t, repo.SaveRepository(ctx, r))
	}
	require.NoError(t, repo.SaveGitOrganisatie(ctx, &models.GitOrganisatie{Id: "git-1", OrganisationID: &orgA.Uri, Url: "https://github.com/org"}))
	require.NoError(t, repo.SaveGitOrganisatie(ctx, &models.GitOrganisatie{Id: "git-2", OrganisationID: &orgB.Uri, Url: "https://gitlab.com/org-b"}))

	_, err := svc.SubmitScan(ctx, models.ScanSubmission{
		IdempotencyKey: "ort:seed", SchemaVersion: 1, RepositoryID: "repo-1", Scan: json.RawMessage(contractRunReport),
	})
	require.NoError(t, err)
}
