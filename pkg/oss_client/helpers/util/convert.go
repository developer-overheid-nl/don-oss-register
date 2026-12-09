package util

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"regexp"
	"sort"
	"strings"

	"github.com/developer-overheid-nl/don-oss-register/pkg/oss_client/models"
	"github.com/goccy/go-yaml"
	"github.com/google/uuid"
	publiccode "github.com/publiccodeyml/libpubliccode/v5"
)

// PublicCodeValidator validates publiccode.yml input before it is parsed.
type PublicCodeValidator interface {
	ValidatePublicCode(input string) error
}

var publicCodeValidator PublicCodeValidator = donCheckerPublicCodeValidator{}

type cleanupT interface {
	Helper()
	Cleanup(func())
}

// SetPublicCodeValidatorForTest replaces the publiccode validator for a single test.
func SetPublicCodeValidatorForTest(t cleanupT, validator PublicCodeValidator) {
	t.Helper()

	previous := publicCodeValidator
	publicCodeValidator = validator
	t.Cleanup(func() {
		publicCodeValidator = previous
	})
}

type donCheckerPublicCodeValidator struct{}

func (donCheckerPublicCodeValidator) ValidatePublicCode(input string) error {
	trimmed := strings.TrimSpace(strings.TrimPrefix(input, "\ufeff"))
	if trimmed == "" {
		return nil
	}

	inputArg := trimmed
	standardVersion := ""
	var cleanup func()
	if !isLikelyURL(trimmed) {
		version, err := publicCodeStandardVersion(trimmed)
		if err != nil {
			return err
		}
		standardVersion = version

		file, err := os.CreateTemp("", "publiccode-*.yml")
		if err != nil {
			return fmt.Errorf("create temporary publiccode file: %w", err)
		}
		cleanup = func() {
			if err := os.Remove(file.Name()); err != nil {
				_ = err
			}
		}

		if _, err := file.WriteString(trimmed); err != nil {
			_ = file.Close()
			cleanup()
			return fmt.Errorf("write temporary publiccode file: %w", err)
		}
		if err := file.Close(); err != nil {
			cleanup()
			return fmt.Errorf("close temporary publiccode file: %w", err)
		}
		inputArg = file.Name()
	}
	if cleanup != nil {
		defer cleanup()
	}

	args := publicCodeValidationArgs(inputArg, standardVersion)
	stdout, stderr, err := runDonChecker("don-checker", args)
	if isExecutableNotFound(err) {
		stdout, stderr, err = runDonChecker("npx", append([]string{"--yes", "@developer-overheid-nl/don-checker@latest"}, args...))
	}

	return publicCodeValidationResult(standardVersion, stdout, stderr, err)
}

func runDonChecker(name string, args []string) ([]byte, []byte, error) {
	var stdout, stderr bytes.Buffer
	cmd := exec.Command(name, args...)
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	err := cmd.Run()
	return stdout.Bytes(), stderr.Bytes(), err
}

// PublicCodeDiagnostic is a single finding reported by don-checker.
type PublicCodeDiagnostic struct {
	Severity string   `json:"severity"`
	Code     string   `json:"code"`
	Message  string   `json:"message"`
	Path     []string `json:"path"`
}

func (d PublicCodeDiagnostic) String() string {
	location := strings.Join(d.Path, ".")
	if location == "" {
		location = "(document)"
	}
	return fmt.Sprintf("%s: %s [%s]", location, d.Message, d.Code)
}

// PublicCodeValidationError means don-checker rejected the publiccode.yml.
type PublicCodeValidationError struct {
	// Version is the publiccode.yml standard version that was validated against.
	Version     string
	Diagnostics []PublicCodeDiagnostic
}

func (e *PublicCodeValidationError) Error() string {
	messages := make([]string, 0, len(e.Diagnostics))
	for _, diagnostic := range e.Diagnostics {
		messages = append(messages, diagnostic.String())
	}
	return fmt.Sprintf("don-checker publiccode validation failed (version %s, %d errors): %s", e.Version, len(e.Diagnostics), strings.Join(messages, "; "))
}

const unrecognizedFormatCode = "unrecognized-format"

func publicCodeValidationResult(version string, stdout, stderr []byte, runErr error) error {
	var report struct {
		Diagnostics []PublicCodeDiagnostic `json:"diagnostics"`
	}
	if jsonErr := json.Unmarshal(stdout, &report); jsonErr != nil {
		if runErr == nil {
			return fmt.Errorf("don-checker publiccode validation failed: unreadable output: %w", jsonErr)
		}
		message := strings.TrimSpace(strings.TrimSpace(string(stderr)) + " " + strings.TrimSpace(string(stdout)))
		if message == "" {
			return fmt.Errorf("don-checker publiccode validation failed: %w", runErr)
		}
		return fmt.Errorf("don-checker publiccode validation failed: %w: %s", runErr, message)
	}

	// don-checker reports a document that does not match the selected version
	// only as a warning. Without treating it as an error such a file is not
	// validated at all.
	failures := make([]PublicCodeDiagnostic, 0, len(report.Diagnostics))
	for _, diagnostic := range report.Diagnostics {
		if diagnostic.Severity == "error" || diagnostic.Code == unrecognizedFormatCode {
			failures = append(failures, diagnostic)
		}
	}
	if len(failures) > 0 {
		return &PublicCodeValidationError{Version: version, Diagnostics: failures}
	}
	if runErr != nil {
		return fmt.Errorf("don-checker publiccode validation failed: %w", runErr)
	}
	return nil
}

func publicCodeValidationArgs(input, version string) []string {
	args := []string{
		"validate",
		"--standard",
		"publiccode",
	}
	if version != "" {
		args = append(args, "--version", version)
	}
	return append(args, "--format", "json", "--input", input)
}

// don-checker groups the publiccode.yml versions into the standard versions
// 0.5 (0 up to 0.5), 0.7 and 0.8; these patterns follow its formats.
var publicCodeStandardVersions = []struct {
	id      string
	pattern *regexp.Regexp
}{
	{id: "0.5", pattern: regexp.MustCompile(`^(?:0|0\.2(?:\.[0-2])?|0\.3(?:\.0)?|0\.4(?:\.0)?|0\.5(?:\.0)?)$`)},
	{id: "0.7", pattern: regexp.MustCompile(`^0\.7(?:\.0)?$`)},
	{id: "0.8", pattern: regexp.MustCompile(`^0\.8(?:\.0)?$`)},
}

// publicCodeStandardVersion returns the don-checker version id that matches
// the publiccodeYmlVersion of the document.
func publicCodeStandardVersion(raw string) (string, error) {
	var document struct {
		Version any `yaml:"publiccodeYmlVersion"`
	}
	if err := yaml.Unmarshal([]byte(raw), &document); err != nil {
		return "", fmt.Errorf("don-checker publiccode validation failed: invalid YAML: %w", err)
	}
	if document.Version == nil {
		return "", errors.New("don-checker publiccode validation failed: publiccodeYmlVersion is missing")
	}

	version := strings.TrimSpace(fmt.Sprint(document.Version))
	for _, candidate := range publicCodeStandardVersions {
		if candidate.pattern.MatchString(version) {
			return candidate.id, nil
		}
	}
	return "", fmt.Errorf("don-checker publiccode validation failed: unsupported publiccodeYmlVersion %q", version)
}

func isExecutableNotFound(err error) bool {
	if err == nil {
		return false
	}

	var execErr *exec.Error
	return errors.As(err, &execErr) && errors.Is(execErr.Err, exec.ErrNotFound)
}

func ToRepositorySummary(repo *models.Repository) models.RepositorySummary {
	var orgSummary *models.OrganisationSummary
	if repo.Organisation != nil {
		orgSummary = &models.OrganisationSummary{
			Uri:   repo.Organisation.Uri,
			Label: repo.Organisation.Label,
		}
	}
	return models.RepositorySummary{
		Id:               repo.Id,
		Url:              repo.Url,
		ForkType:         DetectRepositoryForkType(repo),
		Name:             repo.Name,
		ShortDescription: repo.ShortDescription,
		PublicCodeUrl:    repo.PublicCodeUrl,
		CreatedAt:        repo.CreatedAt,
		LastCrawledAt:    repo.LastCrawledAt,
		LastActivityAt:   repo.LastActivityAt,
		Archived:         repo.Archived,
		Organisation:     orgSummary,
	}
}

func ToRepositoryDetail(repo *models.Repository) *models.RepositoryDetail {
	detail := &models.RepositoryDetail{
		RepositorySummary: ToRepositorySummary(repo),
		PublicCode:        repo.PublicCode,
		LongDescription:   repo.LongDescription,
	}
	return detail
}

func ToGitOrganisatieSummary(gitOrg *models.GitOrganisatie) models.GitOrganisatieSummary {
	return models.GitOrganisatieSummary{
		Id:           gitOrg.Id,
		Organisation: gitOrg.Organisation,
		Url:          gitOrg.Url,
	}
}

func ApplyRepositoryInput(target *models.Repository, input *models.RepositoryInput) *models.Repository {
	if target == nil {
		target = &models.Repository{
			Id: uuid.NewString(),
		}
	}

	if input == nil {
		return target
	}

	if input.Url != nil {
		target.Url = strings.TrimSpace(*input.Url)
	}
	if !input.CreatedAt.IsZero() {
		target.CreatedAt = input.CreatedAt
	}
	if !input.LastCrawledAt.IsZero() {
		target.LastCrawledAt = input.LastCrawledAt
	}
	if !input.LastActivityAt.IsZero() {
		target.LastActivityAt = input.LastActivityAt
	}
	if input.PublicCodeUrl != nil {
		target.PublicCodeUrl = strings.TrimSpace(*input.PublicCodeUrl)
	}
	applyRepositoryType(target, input)
	if input.Archived != nil {
		target.Archived = *input.Archived
	}
	if input.Name != nil {
		target.Name = strings.TrimSpace(*input.Name)
	}
	if input.ShortDescription != nil {
		target.ShortDescription = strings.TrimSpace(*input.ShortDescription)
		target.LongDescription = target.ShortDescription
	}

	publicCodeRaw := ""
	if input.PublicCodeUrl != nil {
		publicCodeRaw = strings.TrimSpace(*input.PublicCodeUrl)
		target.PublicCodeUrl = publicCodeRaw
		target.PublicCode = nil
		target.ForkBasedOnURLs = nil
		target.MirrorURLs = nil
	}

	if publicCodeRaw != "" {
		content := publicCodeRaw
		if isLikelyURL(publicCodeRaw) {
			publicCodeURL := urlWithoutQuery(publicCodeRaw)
			resp, err := http.Get(publicCodeRaw)
			if err != nil {
				slog.Warn(
					"failed to fetch publiccode document",
					"component", "publiccode",
					"operation", "fetch",
					"publiccode_url", publicCodeURL,
					"error", errorWithoutURL(err),
				)
				if strings.TrimSpace(target.Name) == "" {
					target.Name = repositoryNameFromURL(target.Url)
				}
				return target
			}
			defer func() {
				if err := resp.Body.Close(); err != nil {
					slog.Warn(
						"failed to close publiccode response",
						"component", "publiccode",
						"operation", "close_response",
						"publiccode_url", publicCodeURL,
						"error", err,
					)
				}
			}()
			if resp.StatusCode < http.StatusOK || resp.StatusCode >= http.StatusMultipleChoices {
				slog.Warn(
					"publiccode fetch returned non-success status",
					"component", "publiccode",
					"operation", "fetch",
					"publiccode_url", publicCodeURL,
					"status_code", resp.StatusCode,
				)
				if strings.TrimSpace(target.Name) == "" {
					target.Name = repositoryNameFromURL(target.Url)
				}
				return target
			}
			body, err := io.ReadAll(resp.Body)
			if err != nil {
				slog.Warn(
					"failed to read publiccode response",
					"component", "publiccode",
					"operation", "read_response",
					"publiccode_url", publicCodeURL,
					"error", err,
				)
				if strings.TrimSpace(target.Name) == "" {
					target.Name = repositoryNameFromURL(target.Url)
				}
				return target
			}
			content = string(body)
		}

		sourceAttrs := []any{}
		if repositoryURL := urlWithoutQuery(target.Url); repositoryURL != "" {
			sourceAttrs = append(sourceAttrs, "repository_url", repositoryURL)
		}
		if isLikelyURL(publicCodeRaw) {
			sourceAttrs = append(sourceAttrs, "publiccode_url", urlWithoutQuery(publicCodeRaw))
		}

		publicCodeValid := true
		if err := publicCodeValidator.ValidatePublicCode(content); err != nil {
			publicCodeValid = false
			attrs := append([]any{
				"component", "publiccode",
				"operation", "validate",
				"result", "publiccode_ignored",
			}, sourceAttrs...)
			attrs = append(attrs, publicCodeValidationErrorAttrs(err)...)
			slog.Warn("publiccode validation failed", attrs...)
		}

		parsedPublicCode := parsePublicCodeYAML(content, sourceAttrs...)
		if !publicCodeValid {
			if strings.TrimSpace(target.Name) == "" && parsedPublicCode.Name != "" {
				target.Name = parsedPublicCode.Name
			}
			if strings.TrimSpace(target.Name) == "" {
				target.Name = repositoryNameFromURL(target.Url)
			}
			return target
		}

		if parsedPublicCode.Name != "" {
			target.Name = parsedPublicCode.Name
		}
		if parsedPublicCode.ShortDescription != "" {
			target.ShortDescription = parsedPublicCode.ShortDescription
			target.LongDescription = parsedPublicCode.ShortDescription
		}
		if parsedPublicCode.LongDescription != "" {
			target.LongDescription = parsedPublicCode.LongDescription
		}
		if parsedPublicCode.PublicCode != nil {
			target.PublicCode = parsedPublicCode.PublicCode
		}
		target.ForkBasedOnURLs = append([]string(nil), parsedPublicCode.BasedOnURLs...)
		target.MirrorURLs = append([]string(nil), parsedPublicCode.MirrorURLs...)
	}

	if strings.TrimSpace(target.Name) == "" {
		target.Name = repositoryNameFromURL(target.Url)
	}

	return target
}

func repositoryNameFromURL(rawURL string) string {
	parsed, err := url.Parse(strings.TrimSpace(rawURL))
	if err != nil {
		return ""
	}

	path := strings.Trim(parsed.Path, "/")
	if path == "" {
		return ""
	}

	parts := strings.Split(path, "/")
	name := strings.TrimSpace(parts[len(parts)-1])
	name = strings.TrimSuffix(name, ".git")

	return strings.TrimSpace(name)
}

// urlWithoutQuery removes credentials, query parameters, and fragments before
// a URL is written to a log event.
func urlWithoutQuery(rawURL string) string {
	parsed, err := url.Parse(strings.TrimSpace(rawURL))
	if err != nil {
		return ""
	}
	parsed.User = nil
	parsed.RawQuery = ""
	parsed.ForceQuery = false
	parsed.Fragment = ""
	return parsed.String()
}

func errorWithoutURL(err error) error {
	var urlErr *url.Error
	if errors.As(err, &urlErr) {
		return urlErr.Err
	}

	return err
}

// maxLoggedPublicCodeErrors limits the number of don-checker findings in one log line.
const maxLoggedPublicCodeErrors = 20

func publicCodeValidationErrorAttrs(err error) []any {
	var validationErr *PublicCodeValidationError
	if !errors.As(err, &validationErr) {
		return []any{"error", summarizePublicCodeValidationError(err)}
	}

	messages := make([]string, 0, min(len(validationErr.Diagnostics), maxLoggedPublicCodeErrors)+1)
	for i, diagnostic := range validationErr.Diagnostics {
		if i == maxLoggedPublicCodeErrors {
			messages = append(messages, fmt.Sprintf("... and %d more", len(validationErr.Diagnostics)-i))
			break
		}
		messages = append(messages, diagnostic.String())
	}
	return []any{
		"publiccode_version", validationErr.Version,
		"error_count", len(validationErr.Diagnostics),
		"errors", strings.Join(messages, " | "),
	}
}

func summarizePublicCodeValidationError(err error) string {
	if err == nil {
		return ""
	}

	lines := strings.Split(err.Error(), "\n")
	parts := make([]string, 0, 2)
	for _, line := range lines {
		trimmed := strings.TrimSpace(line)
		if trimmed == "" {
			continue
		}

		if strings.HasPrefix(trimmed, "Diagnostics:") {
			parts = append(parts, trimmed)
			continue
		}

		if strings.HasPrefix(trimmed, "message:") {
			parts = append(parts, trimmed)
			break
		}
	}

	if len(parts) > 0 {
		return strings.Join(parts, "; ")
	}

	for _, line := range lines {
		trimmed := strings.TrimSpace(line)
		if trimmed != "" {
			return trimmed
		}
	}

	return err.Error()
}

type parsedPublicCodeYAML struct {
	URL              string
	Name             string
	ShortDescription string
	LongDescription  string
	PublicCode       *models.PublicCode
	BasedOnURLs      []string
	MirrorURLs       []string
}

// parsePublicCodeYAML parses raw publiccode.yml content. logAttrs identify the
// source (repository and publiccode URL) in log lines.
func parsePublicCodeYAML(raw string, logAttrs ...any) parsedPublicCodeYAML {
	logger := slog.With(logAttrs...)
	parser, err := publiccode.NewParser(publiccode.ParserConfig{
		DisableExternalChecks: true,
	})
	if err != nil {
		logger.Error(
			"publiccode parser initialization failed",
			"component", "publiccode",
			"operation", "initialize_parser",
			"error", err,
		)
		return parsedPublicCodeYAML{}
	}

	parsed, parseErr := parser.ParseStream(strings.NewReader(strings.TrimPrefix(raw, "\ufeff")))
	if parsed == nil {
		if parseErr != nil {
			logger.Warn(
				"publiccode parse failed",
				"component", "publiccode",
				"operation", "parse",
				"error", parseErr,
			)
		} else {
			logger.Warn(
				"publiccode parse returned no result",
				"component", "publiccode",
				"operation", "parse",
				"reason", "empty_result",
			)
		}
		return parsedPublicCodeYAML{}
	}
	if parseErr != nil {
		// Only continue if error is ValidationResults (validation warnings/errors)
		// Non-validation errors (e.g., YAML parse errors) are fatal
		if _, ok := parseErr.(publiccode.ValidationResults); !ok {
			logger.Warn(
				"publiccode parse failed",
				"component", "publiccode",
				"operation", "parse",
				"error", parseErr,
			)
			return parsedPublicCodeYAML{}
		}
		// libpubliccode leest elk bestand als 0.8. Of een bestand geldig is,
		// bepaalt don-checker met de eigen versie van het bestand, en die logt
		// een afkeuring al als warning. Dit is daarom alleen debug-informatie.
		if hasValidationErrors(parseErr) {
			logger.Debug(
				"publiccode parse validation issues ignored",
				"component", "publiccode",
				"operation", "parse_validation",
				"error", parseErr,
			)
		}
	}

	v0, ok := asPublicCodeV0(parsed)
	if !ok {
		logger.Warn(
			"unsupported publiccode parse result",
			"component", "publiccode",
			"operation", "parse_version",
			"result_type", fmt.Sprintf("%T", parsed),
		)
		return parsedPublicCodeYAML{}
	}
	result := parsedPublicCodeYAML{
		PublicCode:  mapPublicCodeMandatoryFields(v0),
		BasedOnURLs: mapBasedOnURLs(v0.IsBasedOn),
		MirrorURLs:  parseMirrorURLs(raw),
	}

	if v0.URL != nil {
		result.URL = strings.TrimSpace(v0.URL.String())
	}

	result.Name = strings.TrimSpace(v0.Name)

	desc := selectDescription(v0.Description, v0.Localisation.AvailableLanguages)
	if result.Name == "" && desc.LocalisedName != nil {
		result.Name = strings.TrimSpace(*desc.LocalisedName)
	}

	result.ShortDescription = strings.TrimSpace(desc.ShortDescription)
	result.LongDescription = strings.TrimSpace(desc.LongDescription)
	if result.ShortDescription == "" {
		logger.Warn(
			"publiccode description has no short description",
			"component", "publiccode",
			"operation", "select_description",
			"description", "short",
			"repository_url", urlWithoutQuery(result.URL),
		)
	}
	if result.LongDescription == "" {
		logger.Warn(
			"publiccode description has no long description",
			"component", "publiccode",
			"operation", "select_description",
			"description", "long",
			"repository_url", urlWithoutQuery(result.URL),
		)
	}

	return result
}

func mapPublicCodeMandatoryFields(v0 publiccode.PublicCodeV0) *models.PublicCode {
	name := strings.TrimSpace(v0.Name)
	if name == "" {
		desc := selectDescription(v0.Description, v0.Localisation.AvailableLanguages)
		if desc.LocalisedName != nil {
			name = strings.TrimSpace(*desc.LocalisedName)
		}
	}

	result := &models.PublicCode{
		PubliccodeYmlVersion: strings.TrimSpace(v0.PubliccodeYamlVersion),
		Name:                 name,
		Platforms:            trimNonEmpty(v0.Platforms),
		DevelopmentStatus:    strings.TrimSpace(v0.DevelopmentStatus),
		SoftwareType:         strings.TrimSpace(v0.SoftwareType),
	}

	if v0.URL != nil {
		result.Url = strings.TrimSpace(v0.URL.String())
	}
	if v0.LandingURL != nil {
		result.LandingUrl = strings.TrimSpace(v0.LandingURL.String())
	}

	if license := strings.TrimSpace(v0.Legal.License); license != "" {
		result.Legal = &models.PublicCodeLegal{
			License: license,
		}
	}

	if descriptions := mapMandatoryDescriptions(v0.Description); len(descriptions) > 0 {
		result.Description = descriptions
	}

	if maintenance := mapMandatoryMaintenance(v0); maintenance != nil {
		result.Maintenance = maintenance
	}

	if localisation := mapMandatoryLocalisation(v0); localisation != nil {
		result.Localisation = localisation
	}

	if v0.Organisation != nil {
		if uri := strings.TrimSpace(v0.Organisation.URI); uri != "" {
			result.Organisation = &models.PublicCodeOrganisation{
				Uri: uri,
			}
		}
	}

	if v0.DependsOn != nil {
		if dependsOn := mapMandatoryDependsOn(v0.DependsOn.Open, v0.DependsOn.Proprietary, v0.DependsOn.Hardware); dependsOn != nil {
			result.DependsOn = dependsOn
		}
	}

	if fundedBy := mapMandatoryFundedBy(v0.FundedBy); len(fundedBy) > 0 {
		result.FundedBy = fundedBy
	}

	if isEmptyPublicCode(result) {
		return nil
	}

	return result
}

func mapMandatoryDescriptions(descriptions map[string]publiccode.DescV0) map[string]models.PublicCodeDescription {
	if len(descriptions) == 0 {
		return nil
	}

	mapped := make(map[string]models.PublicCodeDescription, len(descriptions))
	for lang, desc := range descriptions {
		item := models.PublicCodeDescription{
			ShortDescription: strings.TrimSpace(desc.ShortDescription),
			LongDescription:  strings.TrimSpace(desc.LongDescription),
			Features:         trimNonEmpty(derefStrings(desc.Features)),
		}
		if item.ShortDescription == "" && item.LongDescription == "" && len(item.Features) == 0 {
			continue
		}
		mapped[lang] = item
	}

	if len(mapped) == 0 {
		return nil
	}

	return mapped
}

func mapMandatoryMaintenance(v0 publiccode.PublicCodeV0) *models.PublicCodeMaintenance {
	maintenance := &models.PublicCodeMaintenance{
		Type: strings.TrimSpace(v0.Maintenance.Type),
	}

	if v0.Maintenance.Contractors != nil {
		maintenance.Contractors = mapMandatoryContractors(*v0.Maintenance.Contractors)
	}
	if v0.Maintenance.Contacts != nil {
		maintenance.Contacts = mapMandatoryContacts(*v0.Maintenance.Contacts)
	}

	if maintenance.Type == "" && len(maintenance.Contractors) == 0 && len(maintenance.Contacts) == 0 {
		return nil
	}

	return maintenance
}

func mapMandatoryContractors(input []publiccode.ContractorV0) []models.PublicCodeContractor {
	if len(input) == 0 {
		return nil
	}

	result := make([]models.PublicCodeContractor, 0, len(input))
	for _, contractor := range input {
		item := models.PublicCodeContractor{
			Name:  strings.TrimSpace(contractor.Name),
			Until: strings.TrimSpace(contractor.Until),
		}
		if item.Name == "" && item.Until == "" {
			continue
		}
		result = append(result, item)
	}

	if len(result) == 0 {
		return nil
	}

	return result
}

func mapMandatoryContacts(input []publiccode.ContactV0) []models.PublicCodeContact {
	if len(input) == 0 {
		return nil
	}

	result := make([]models.PublicCodeContact, 0, len(input))
	for _, contact := range input {
		name := strings.TrimSpace(contact.Name)
		if name == "" {
			continue
		}
		result = append(result, models.PublicCodeContact{Name: name})
	}

	if len(result) == 0 {
		return nil
	}

	return result
}

func mapMandatoryLocalisation(v0 publiccode.PublicCodeV0) *models.PublicCodeLocalisation {
	languages := trimNonEmpty(v0.Localisation.AvailableLanguages)
	if v0.Localisation.LocalisationReady == nil && len(languages) == 0 {
		return nil
	}

	return &models.PublicCodeLocalisation{
		LocalisationReady:  v0.Localisation.LocalisationReady,
		AvailableLanguages: languages,
	}
}

func mapMandatoryDependsOn(
	open *[]publiccode.DependencyV0,
	proprietary *[]publiccode.DependencyV0,
	hardware *[]publiccode.DependencyV0,
) *models.PublicCodeDependsOn {
	result := &models.PublicCodeDependsOn{
		Open:        mapMandatoryDependencies(open),
		Proprietary: mapMandatoryDependencies(proprietary),
		Hardware:    mapMandatoryDependencies(hardware),
	}

	if len(result.Open) == 0 && len(result.Proprietary) == 0 && len(result.Hardware) == 0 {
		return nil
	}

	return result
}

func mapMandatoryDependencies(input *[]publiccode.DependencyV0) []models.PublicCodeDependency {
	if input == nil || len(*input) == 0 {
		return nil
	}

	result := make([]models.PublicCodeDependency, 0, len(*input))
	for _, dependency := range *input {
		name := strings.TrimSpace(dependency.Name)
		if name == "" {
			continue
		}
		result = append(result, models.PublicCodeDependency{Name: name})
	}

	if len(result) == 0 {
		return nil
	}

	return result
}

func mapMandatoryFundedBy(input *[]publiccode.OrganisationV0) []models.PublicCodeOrganisationReference {
	if input == nil || len(*input) == 0 {
		return nil
	}

	result := make([]models.PublicCodeOrganisationReference, 0, len(*input))
	for _, organisation := range *input {
		if organisation.Name == nil {
			continue
		}
		name := strings.TrimSpace(*organisation.Name)
		if name == "" {
			continue
		}
		result = append(result, models.PublicCodeOrganisationReference{Name: name})
	}

	if len(result) == 0 {
		return nil
	}

	return result
}

// publicCodeExtensions holds the x- keys the register reads from publiccode.yml.
// x-mirrors follows the proposal in
// https://github.com/publiccodeyml/publiccode.yml/issues/293: the publiccode.yml
// at the canonical url lists its mirrors. The publiccode parser does not know
// these keys and reports them as unknown fields, so they are read separately.
type publicCodeExtensions struct {
	Mirrors []struct {
		URL string `yaml:"url"`
	} `yaml:"x-mirrors"`
}

func parseMirrorURLs(raw string) []string {
	var extensions publicCodeExtensions
	if err := yaml.Unmarshal([]byte(strings.TrimPrefix(raw, "\ufeff")), &extensions); err != nil {
		slog.Warn(
			"publiccode x-mirrors ignored",
			"component", "publiccode",
			"operation", "parse_mirrors",
			"error", err,
		)
		return nil
	}

	urls := make([]string, 0, len(extensions.Mirrors))
	for _, mirror := range extensions.Mirrors {
		urls = append(urls, mirror.URL)
	}

	return trimNonEmpty(urls)
}

func mapBasedOnURLs(input publiccode.UrlOrUrlArray) []string {
	if len(input) == 0 {
		return nil
	}

	result := make([]string, 0, len(input))
	for _, item := range input {
		if item == nil {
			continue
		}

		value := strings.TrimSpace(item.String())
		if value == "" {
			continue
		}

		result = append(result, value)
	}

	if len(result) == 0 {
		return nil
	}

	return result
}

func derefStrings(items *[]string) []string {
	if items == nil {
		return nil
	}
	return *items
}

func trimNonEmpty(items []string) []string {
	if len(items) == 0 {
		return nil
	}

	result := make([]string, 0, len(items))
	for _, item := range items {
		trimmed := strings.TrimSpace(item)
		if trimmed == "" {
			continue
		}
		result = append(result, trimmed)
	}

	if len(result) == 0 {
		return nil
	}

	return result
}

func isEmptyPublicCode(data *models.PublicCode) bool {
	if data == nil {
		return true
	}

	return data.PubliccodeYmlVersion == "" &&
		data.Name == "" &&
		data.Url == "" &&
		len(data.Platforms) == 0 &&
		data.DevelopmentStatus == "" &&
		data.SoftwareType == "" &&
		data.Legal == nil &&
		len(data.Description) == 0 &&
		data.Maintenance == nil &&
		data.Localisation == nil &&
		data.Organisation == nil &&
		data.DependsOn == nil &&
		len(data.FundedBy) == 0
}

func hasValidationErrors(err error) bool {
	if err == nil {
		return false
	}

	results, ok := err.(publiccode.ValidationResults)
	if !ok {
		// Not a ValidationResults error, should be handled as fatal by caller
		return false
	}

	for _, item := range results {
		if _, isError := item.(publiccode.ValidationError); isError {
			return true
		}
	}

	return false
}

func asPublicCodeV0(pc publiccode.PublicCode) (publiccode.PublicCodeV0, bool) {
	switch typed := pc.(type) {
	case publiccode.PublicCodeV0:
		return typed, true
	case *publiccode.PublicCodeV0:
		if typed == nil {
			return publiccode.PublicCodeV0{}, false
		}
		return *typed, true
	default:
		return publiccode.PublicCodeV0{}, false
	}
}

func selectDescription(descriptions map[string]publiccode.DescV0, preferredLocales []string) publiccode.DescV0 {
	if len(descriptions) == 0 {
		return publiccode.DescV0{}
	}

	for _, key := range preferredLocaleKeys(descriptions, preferredLocales) {
		value := descriptions[key]
		if strings.TrimSpace(value.ShortDescription) != "" || strings.TrimSpace(value.LongDescription) != "" {
			return value
		}
	}

	return publiccode.DescV0{}
}

func preferredLocaleKeys(descriptions map[string]publiccode.DescV0, preferredLocales []string) []string {
	keys := make([]string, 0, len(descriptions))
	for key := range descriptions {
		keys = append(keys, key)
	}
	sort.Strings(keys)

	ordered := make([]string, 0, len(keys))
	seen := make(map[string]struct{}, len(keys))
	appendMatches := func(match func(key string) bool) {
		for _, key := range keys {
			lower := strings.ToLower(key)
			if !match(lower) {
				continue
			}
			if _, ok := seen[key]; ok {
				continue
			}
			seen[key] = struct{}{}
			ordered = append(ordered, key)
		}
	}

	for _, preferred := range preferredLocales {
		normalized := strings.ToLower(strings.TrimSpace(preferred))
		if normalized == "" {
			continue
		}

		appendMatches(func(key string) bool { return key == normalized })
		appendMatches(func(key string) bool { return strings.HasPrefix(key, normalized+"-") })

		if idx := strings.IndexRune(normalized, '-'); idx > 0 {
			base := normalized[:idx]
			appendMatches(func(key string) bool { return key == base })
			appendMatches(func(key string) bool { return strings.HasPrefix(key, base+"-") })
		}
	}

	appendMatches(func(_ string) bool { return true })

	return ordered
}

func isLikelyURL(val string) bool {
	return strings.HasPrefix(val, "http://") || strings.HasPrefix(val, "https://")
}

// applyRepositoryType sets the fork and mirror flags from the input. type is
// leading; isFork is the fallback for a crawler that does not send type yet.
// Such a crawler cannot say a repository is a mirror, so the mirror flag is
// cleared to keep it in line with what was sent.
func applyRepositoryType(target *models.Repository, input *models.RepositoryInput) {
	if input.Type != nil {
		repoType := strings.ToUpper(strings.TrimSpace(*input.Type))
		target.IsFork = repoType == models.RepositoryInputTypeFork
		target.IsMirror = repoType == models.RepositoryInputTypeMirror
		return
	}
	if input.IsFork != nil {
		target.IsFork = *input.IsFork
		target.IsMirror = false
	}
}

// ValidRepositoryInputType reports whether t is empty or a known repository type.
func ValidRepositoryInputType(t *string) bool {
	if t == nil {
		return true
	}
	switch strings.ToUpper(strings.TrimSpace(*t)) {
	case "", models.RepositoryInputTypeFork, models.RepositoryInputTypeMirror:
		return true
	default:
		return false
	}
}
