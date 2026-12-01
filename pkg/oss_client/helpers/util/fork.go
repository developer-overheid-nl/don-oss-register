package util

import (
	"net/url"
	"slices"
	"strings"

	"github.com/developer-overheid-nl/don-oss-register/pkg/oss_client/models"
)

func DetectRepositoryForkType(repo *models.Repository) models.RepositoryForkType {
	if repo == nil {
		return ""
	}
	// The code hosting provider says the repository is a mirror, such as a
	// pull mirror on code.overheid.nl. That goes before every other rule.
	if repo.IsMirror {
		return models.RepositoryForkTypeMirror
	}

	publicCodeURL := ""
	if repo.PublicCode != nil {
		publicCodeURL = repo.PublicCode.Url
	}

	return classifyRepositoryForkType(repo.Url, repo.IsFork, publicCodeURL, repo.ForkBasedOnURLs, repo.MirrorURLs)
}

// mirrorHosts host repositories that are often a mirror of a repository
// elsewhere. A repository on such a host whose publiccode.yml url points to
// another host is classified as a mirror when x-mirrors does not say so.
var mirrorHosts = []string{"code.overheid.nl"}

func classifyRepositoryForkType(
	repoURL string, isFork bool, publicCodeURL string, basedOnURLs, mirrorURLs []string,
) models.RepositoryForkType {
	current := normalizeRepositoryReference(repoURL)
	normalizedPublicCodeURL := normalizeRepositoryReference(publicCodeURL)

	if isMirror(current, normalizedPublicCodeURL, mirrorURLs) {
		return models.RepositoryForkTypeMirror
	}

	hasBasedOn := false
	hasDifferentBasedOn := false
	hasSameBasedOn := false
	for _, candidate := range basedOnURLs {
		normalized := normalizeRepositoryReference(candidate)
		if normalized == "" {
			continue
		}

		hasBasedOn = true
		if normalized == current {
			hasSameBasedOn = true
			continue
		}

		hasDifferentBasedOn = true
	}

	if hasDifferentBasedOn {
		return models.RepositoryForkTypeVariantFork
	}
	if hasBasedOn && hasSameBasedOn {
		return models.RepositoryForkTypeURLMistake
	}

	if isFork {
		if normalizedPublicCodeURL == "" || normalizedPublicCodeURL == current {
			return models.RepositoryForkTypeGitFork
		}
		return models.RepositoryForkTypeTechnicalFork
	}

	if normalizedPublicCodeURL != "" && normalizedPublicCodeURL != current {
		return models.RepositoryForkTypeURLMistake
	}

	return ""
}

// isMirror reports whether the repository is a mirror of the repository at the
// publiccode.yml url. A mirror carries a copy of the canonical publiccode.yml,
// so x-mirrors in its own publiccode.yml lists the mirror itself.
func isMirror(current, publicCodeURL string, mirrorURLs []string) bool {
	if current == "" || publicCodeURL == "" || publicCodeURL == current {
		return false
	}

	for _, candidate := range mirrorURLs {
		if normalizeRepositoryReference(candidate) == current {
			return true
		}
	}

	return slices.Contains(mirrorHosts, repositoryHost(current)) && !slices.Contains(mirrorHosts, repositoryHost(publicCodeURL))
}

// repositoryHost returns the host of a normalized repository reference.
func repositoryHost(reference string) string {
	host, _, _ := strings.Cut(reference, "/")
	return host
}

func normalizeRepositoryReference(raw string) string {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return ""
	}

	parsed, err := url.Parse(trimmed)
	if err != nil || parsed.Host == "" {
		return ""
	}

	host := strings.ToLower(parsed.Hostname())
	if port := parsed.Port(); port != "" && !isDefaultPort(parsed.Scheme, port) {
		host += ":" + port
	}

	pathSegments := splitPathSegments(parsed.Path)
	pathSegments = truncateRepositorySegments(pathSegments)
	if len(pathSegments) == 0 {
		return host
	}

	pathSegments[len(pathSegments)-1] = strings.TrimSuffix(pathSegments[len(pathSegments)-1], ".git")
	for i := range pathSegments {
		pathSegments[i] = strings.ToLower(pathSegments[i])
	}

	return host + "/" + strings.Join(pathSegments, "/")
}

func splitPathSegments(path string) []string {
	rawSegments := strings.Split(path, "/")
	segments := make([]string, 0, len(rawSegments))
	for _, segment := range rawSegments {
		trimmed := strings.TrimSpace(segment)
		if trimmed == "" {
			continue
		}
		segments = append(segments, trimmed)
	}
	return segments
}

func truncateRepositorySegments(segments []string) []string {
	trimAt := len(segments)
	for i := 0; i < len(segments); i++ {
		if i < 2 {
			continue
		}

		segment := strings.ToLower(segments[i])
		switch segment {
		case "tree", "blob", "raw", "src", "archive":
			trimAt = i
		case "-":
			if i+1 >= len(segments) {
				continue
			}
			switch strings.ToLower(segments[i+1]) {
			case "tree", "blob", "raw", "archive":
				trimAt = i
			}
		}
		if trimAt != len(segments) {
			break
		}
	}

	return segments[:trimAt]
}

func isDefaultPort(scheme, port string) bool {
	return (scheme == "https" && port == "443") || (scheme == "http" && port == "80")
}
