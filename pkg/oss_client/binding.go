package oss_client

import (
	"net/http"

	"github.com/developer-overheid-nl/don-oss-register/pkg/oss_client/models"
	"github.com/developer-overheid-nl/don-register-common/v2/httpserver"
)

// Binders per parametertype. De foutmeldingen zijn gelijk aan die van de
// vorige implementatie (gin + tonic + validator): query parameters worden
// in de volgorde van de struct-velden gelezen (de eerste fout wint) en
// daarna gevalideerd; een body wordt alleen gevalideerd als hij niet leeg is.

// maxBodyBytes is de maximale grootte van een JSON request body. Een scan
// bevat de volledige run.json van de ort-runner en kan groot zijn; gin had
// geen limiet.
const maxBodyBytes int64 = 32 << 20

func bindListRepositorysParams(r *http.Request, p *models.ListRepositorysParams) error {
	const typ = "ListRepositorysParams"
	q := httpserver.NewQuery(r, typ)
	q.Int("page", "Page", &p.Page)
	q.Int("perPage", "PerPage", &p.PerPage)
	q.Strings("organisation", &p.Organisation)
	q.String("q", "Query", &p.Query)
	q.BoolPtr("publiccode", "PublicCode", &p.PublicCode)
	q.BoolPtr("archived", "Archived", &p.Archived)
	q.BoolPtr("mirror", "Mirror", &p.Mirror)
	q.StringPtr("lastActivityAfter", "LastActivityAfter", &p.LastActivityAfter)
	q.Strings("softwareType", &p.SoftwareType)
	q.Strings("developmentStatus", &p.DevelopmentStatus)
	q.Strings("availableLanguages", &p.AvailableLanguages)
	q.Strings("maintenanceType", &p.MaintenanceType)
	q.Strings("license", &p.License)
	q.Strings("platforms", &p.Platforms)
	q.StringPtr("sortBy", "SortBy", &p.SortBy)
	q.StringPtr("sortOrder", "SortOrder", &p.SortOrder)
	if err := q.Err(); err != nil {
		return err
	}
	return httpserver.ValidationError(httpserver.QueryErrorPrefix, httpserver.ValidatePaging(typ, p.Page, p.PerPage))
}

func bindListRepositorysSearchParams(r *http.Request, p *models.ListRepositorysSearchParams) error {
	const typ = "ListRepositorysSearchParams"
	q := httpserver.NewQuery(r, typ)
	q.Int("page", "Page", &p.Page)
	q.Int("perPage", "PerPage", &p.PerPage)
	q.Strings("organisation", &p.Organisation)
	q.String("q", "Query", &p.Query)
	if err := q.Err(); err != nil {
		return err
	}
	return httpserver.ValidationError(httpserver.QueryErrorPrefix, httpserver.ValidatePaging(typ, p.Page, p.PerPage))
}

func bindRepositoryFiltersParams(r *http.Request, p *models.RepositoryFiltersParams) error {
	q := httpserver.NewQuery(r, "RepositoryFiltersParams")
	q.Strings("organisation", &p.Organisation)
	q.String("q", "Query", &p.Query)
	q.BoolPtr("publiccode", "PublicCode", &p.PublicCode)
	q.BoolPtr("archived", "Archived", &p.Archived)
	q.BoolPtr("mirror", "Mirror", &p.Mirror)
	q.StringPtr("lastActivityAfter", "LastActivityAfter", &p.LastActivityAfter)
	q.Strings("softwareType", &p.SoftwareType)
	q.Strings("developmentStatus", &p.DevelopmentStatus)
	q.Strings("availableLanguages", &p.AvailableLanguages)
	q.Strings("maintenanceType", &p.MaintenanceType)
	q.Strings("license", &p.License)
	q.Strings("platforms", &p.Platforms)
	return q.Err()
}

func bindListOrganisationsParams(r *http.Request, p *models.ListOrganisationsParams) error {
	const typ = "ListOrganisationsParams"
	q := httpserver.NewQuery(r, typ)
	q.Int("page", "Page", &p.Page)
	q.Int("perPage", "PerPage", &p.PerPage)
	q.StringPtr("organisation", "Organisation", &p.Organisation)
	if err := q.Err(); err != nil {
		return err
	}
	return httpserver.ValidationError(httpserver.QueryErrorPrefix, httpserver.ValidatePaging(typ, p.Page, p.PerPage))
}

func bindListGitOrganisationsParams(r *http.Request, p *models.ListGitOrganisationsParams) error {
	const typ = "ListGitOrganisationsParams"
	q := httpserver.NewQuery(r, typ)
	q.Int("page", "Page", &p.Page)
	q.Int("perPage", "PerPage", &p.PerPage)
	q.Strings("organisation", &p.Organisation)
	if err := q.Err(); err != nil {
		return err
	}
	return httpserver.ValidationError(httpserver.QueryErrorPrefix, httpserver.ValidatePaging(typ, p.Page, p.PerPage))
}

func bindRepositoryParams(r *http.Request, p *models.RepositoryParams) error {
	p.Id = r.PathValue("id")
	return nil
}

// validateRepositoryInput volgt de binding-tags van de vorige versie:
// url en organisationUri "required,url" (op een pointer: verplicht is niet
// nil, daarna moet de waarde een URL zijn) en publicCodeUrl "omitempty,url".
func validateRepositoryInput(typ string, in *models.RepositoryInput) []httpserver.FieldError {
	var errs []httpserver.FieldError
	errs = append(errs, requiredURLPtr(typ, "Url", in.Url)...)
	errs = append(errs, requiredURLPtr(typ, "OrganisationUri", in.OrganisationUri)...)
	if in.PublicCodeUrl != nil {
		errs = append(errs, httpserver.OptionalURL(typ, "PublicCodeUrl", *in.PublicCodeUrl)...)
	}
	return errs
}

func requiredURLPtr(typ, field string, v *string) []httpserver.FieldError {
	if v == nil {
		return []httpserver.FieldError{{Namespace: typ + "." + field, Field: field, Tag: "required"}}
	}
	if !httpserver.IsURL(*v) {
		return []httpserver.FieldError{{Namespace: typ + "." + field, Field: field, Tag: "url"}}
	}
	return nil
}

func bindRepositoryInput(w http.ResponseWriter, r *http.Request, p *models.RepositoryInput) error {
	ok, err := httpserver.DecodeJSONLimit(w, r, p, maxBodyBytes)
	if err != nil || !ok {
		return err
	}
	return httpserver.ValidationError(httpserver.BodyErrorPrefix, validateRepositoryInput("RepositoryInput", p))
}

func bindUpdateRepositoryRequest(w http.ResponseWriter, r *http.Request, p *models.UpdateRepositoryRequest) error {
	ok, err := httpserver.DecodeJSONLimit(w, r, p, maxBodyBytes)
	// Het pad gaat voor een eventueel "Id" in de body.
	p.Id = r.PathValue("id")
	if err != nil || !ok {
		return err
	}
	return httpserver.ValidationError(httpserver.BodyErrorPrefix,
		validateRepositoryInput("UpdateRepositoryRequest.RepositoryInput", &p.RepositoryInput))
}

func bindGitOrganisationInput(w http.ResponseWriter, r *http.Request, p *models.GitOrganisationInput) error {
	ok, err := httpserver.DecodeJSONLimit(w, r, p, maxBodyBytes)
	if err != nil || !ok {
		return err
	}
	const typ = "GitOrganisationInput"
	errs := httpserver.RequiredURL(typ, "Url", p.Url)
	errs = append(errs, httpserver.RequiredURL(typ, "OrganisationUri", p.OrganisationUri)...)
	return httpserver.ValidationError(httpserver.BodyErrorPrefix, errs)
}

func bindOrganisation(w http.ResponseWriter, r *http.Request, p *models.Organisation) error {
	_, err := httpserver.DecodeJSONLimit(w, r, p, maxBodyBytes)
	return err
}

func bindScanSubmission(w http.ResponseWriter, r *http.Request, p *models.ScanSubmission) error {
	ok, err := httpserver.DecodeJSONLimit(w, r, p, maxBodyBytes)
	if key := r.Header.Get("Idempotency-Key"); key != "" {
		p.IdempotencyKey = key
	}
	if err != nil || !ok {
		return err
	}
	const typ = "ScanSubmission"
	var errs []httpserver.FieldError
	if p.SchemaVersion == 0 {
		errs = append(errs, httpserver.FieldError{Namespace: typ + ".SchemaVersion", Field: "SchemaVersion", Tag: "required"})
	}
	errs = append(errs, httpserver.Required(typ, "RepositoryID", p.RepositoryID)...)
	if p.Scan == nil {
		errs = append(errs, httpserver.FieldError{Namespace: typ + ".Scan", Field: "Scan", Tag: "required"})
	}
	return httpserver.ValidationError(httpserver.BodyErrorPrefix, errs)
}
