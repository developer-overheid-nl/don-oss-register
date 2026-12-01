package util_test

import (
	"testing"

	"github.com/developer-overheid-nl/don-oss-register/pkg/oss_client/helpers/util"
	"github.com/developer-overheid-nl/don-oss-register/pkg/oss_client/models"
	"github.com/stretchr/testify/assert"
)

func TestDetectRepositoryForkType(t *testing.T) {
	testCases := map[string]struct {
		repo     models.Repository
		expected models.RepositoryForkType
	}{
		"mirror flag from the code hosting provider": {
			repo: models.Repository{
				Url:      "https://code.overheid.nl/Kiesraad/Abacus.git",
				IsMirror: true,
			},
			expected: models.RepositoryForkTypeMirror,
		},
		"mirror flag goes before the fork flag and isBasedOn": {
			repo: models.Repository{
				Url:             "https://git.example.org/team/mirror",
				IsFork:          true,
				IsMirror:        true,
				ForkBasedOnURLs: []string{"https://github.com/other/project"},
			},
			expected: models.RepositoryForkTypeMirror,
		},
		"variant fork when based on another repository": {
			repo: models.Repository{
				Url:             "https://git.example.org/variant/openzaak-brug",
				PublicCode:      &models.PublicCode{Url: "https://git.example.org/variant/openzaak-brug"},
				ForkBasedOnURLs: []string{"https://git.example.org/upstream/openzaak"},
			},
			expected: models.RepositoryForkTypeVariantFork,
		},
		"url mistake when based on itself": {
			repo: models.Repository{
				Url:             "https://git.example.org/team/zds-translator",
				PublicCode:      &models.PublicCode{Url: "https://git.example.org/team/zds-translator"},
				ForkBasedOnURLs: []string{"https://git.example.org/team/zds-translator"},
			},
			expected: models.RepositoryForkTypeURLMistake,
		},
		"technical fork for git fork with upstream publiccode url": {
			repo: models.Repository{
				Url:        "https://git.example.org/fork/don-infra",
				IsFork:     true,
				PublicCode: &models.PublicCode{Url: "https://git.example.org/upstream/don-infra"},
			},
			expected: models.RepositoryForkTypeTechnicalFork,
		},
		"url mistake for manual clone without git fork": {
			repo: models.Repository{
				Url:        "https://github.com/example/manual-clone",
				PublicCode: &models.PublicCode{Url: "https://github.com/example/upstream"},
			},
			expected: models.RepositoryForkTypeURLMistake,
		},
		"git fork without publiccode": {
			repo: models.Repository{
				Url:    "https://git.example.org/fork/git-fork",
				IsFork: true,
			},
			expected: models.RepositoryForkTypeGitFork,
		},
		"mirror listed in x-mirrors of its publiccode": {
			repo: models.Repository{
				Url:        "https://codeberg.org/kiesraad/abacus.git",
				PublicCode: &models.PublicCode{Url: "https://github.com/kiesraad/abacus"},
				MirrorURLs: []string{"https://codeberg.org/kiesraad/abacus"},
			},
			expected: models.RepositoryForkTypeMirror,
		},
		"canonical repository with x-mirrors is no fork": {
			repo: models.Repository{
				Url:        "https://github.com/kiesraad/abacus.git",
				PublicCode: &models.PublicCode{Url: "https://github.com/kiesraad/abacus"},
				MirrorURLs: []string{"https://code.overheid.nl/Kiesraad/Abacus"},
			},
			expected: "",
		},
		"x-mirrors is leading over isBasedOn": {
			repo: models.Repository{
				Url:             "https://code.overheid.nl/variant/openzaak-brug",
				PublicCode:      &models.PublicCode{Url: "https://github.com/variant/openzaak-brug"},
				ForkBasedOnURLs: []string{"https://github.com/upstream/openzaak"},
				MirrorURLs:      []string{"https://code.overheid.nl/variant/openzaak-brug"},
			},
			expected: models.RepositoryForkTypeMirror,
		},
		"code.overheid.nl repository with publiccode url elsewhere is a mirror": {
			repo: models.Repository{
				Url:        "https://code.overheid.nl/Kiesraad/Abacus.git",
				PublicCode: &models.PublicCode{Url: "https://github.com/kiesraad/abacus"},
			},
			expected: models.RepositoryForkTypeMirror,
		},
		"code.overheid.nl repository with its own publiccode url is no fork": {
			repo: models.Repository{
				Url:        "https://code.overheid.nl/Kiesraad/Abacus.git",
				PublicCode: &models.PublicCode{Url: "https://code.overheid.nl/Kiesraad/Abacus"},
			},
			expected: "",
		},
		"code.overheid.nl git fork of another code.overheid.nl repository": {
			repo: models.Repository{
				Url:        "https://code.overheid.nl/fork/abacus",
				IsFork:     true,
				PublicCode: &models.PublicCode{Url: "https://code.overheid.nl/Kiesraad/Abacus"},
			},
			expected: models.RepositoryForkTypeTechnicalFork,
		},
		"code.overheid.nl variant of another code.overheid.nl repository": {
			repo: models.Repository{
				Url:             "https://code.overheid.nl/variant/abacus",
				PublicCode:      &models.PublicCode{Url: "https://code.overheid.nl/variant/abacus"},
				ForkBasedOnURLs: []string{"https://code.overheid.nl/Kiesraad/Abacus"},
			},
			expected: models.RepositoryForkTypeVariantFork,
		},
		"code.overheid.nl repository without publiccode is no fork": {
			repo: models.Repository{
				Url: "https://code.overheid.nl/Kiesraad/Abacus.git",
			},
			expected: "",
		},
		"git hosting branch urls are normalized": {
			repo: models.Repository{
				Url:        "https://git.example.org/fork/don-infra/tree/digikluster",
				IsFork:     true,
				PublicCode: &models.PublicCode{Url: "https://git.example.org/fork/don-infra"},
			},
			expected: models.RepositoryForkTypeGitFork,
		},
	}

	for name, testCase := range testCases {
		t.Run(name, func(t *testing.T) {
			assert.Equal(t, testCase.expected, util.DetectRepositoryForkType(&testCase.repo))
		})
	}
}
