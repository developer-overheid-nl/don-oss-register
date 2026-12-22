package util

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// These tests pin down how publiccode.yml is read outside the publiccode
// parser. The expected values were recorded with github.com/goccy/go-yaml and
// must stay the same with go.yaml.in/yaml/v3.

const fullPublicCodeDocument = `publiccodeYmlVersion: 0.8
name: Voorbeeld
url: https://example.org/voorbeeld.git
releaseDate: 2021-02-03
platforms: [web, linux]
usedBy:
  - Gemeente A
  - Gemeente B
isBasedOn: []
roadmap:
legal:
  license: EUPL-1.2
  date: 2020-01-01
  repoOwner: ~
maintenance:
  type: internal
  contacts:
    - name: Team
      phone: 0612345678
      affiliation: ''
localisation:
  localisationReady: true
  availableLanguages:
    - nl
description:
  nl:
    shortDescription: Kort
    longDescription: |
      Lang
      over meerdere regels
    features:
      - een
      - twee
x-mirrors:
  - url: https://mirror.example.org/a.git
  - url: ' https://mirror.example.org/b.git '
  - url: ''
  - {}
`

func TestPublicCodeStandardVersionYAMLValues(t *testing.T) {
	valid := map[string]string{
		fullPublicCodeDocument:            "0.8",
		"publiccodeYmlVersion: 0":         "0.5",
		"publiccodeYmlVersion: 0.2":       "0.5",
		"publiccodeYmlVersion: .5":        "0.5",
		"publiccodeYmlVersion: 0.50":      "0.5",
		"publiccodeYmlVersion: 0.70":      "0.7",
		"publiccodeYmlVersion: 0.8.0":     "0.8",
		"publiccodeYmlVersion: '0.8'":     "0.8",
		"{publiccodeYmlVersion: 0.8}":     "0.8",
		"publiccodeYmlVersion: !!str 0.8": "0.8",
	}
	for input, want := range valid {
		got, err := publicCodeStandardVersion(input)
		require.NoError(t, err, input)
		assert.Equal(t, want, got, input)
	}

	unsupported := map[string]string{
		"publiccodeYmlVersion: true":   `unsupported publiccodeYmlVersion "true"`,
		"publiccodeYmlVersion: yes":    `unsupported publiccodeYmlVersion "yes"`,
		"publiccodeYmlVersion: ''":     `unsupported publiccodeYmlVersion ""`,
		"publiccodeYmlVersion: -1":     `unsupported publiccodeYmlVersion "-1"`,
		"publiccodeYmlVersion: 0x10":   `unsupported publiccodeYmlVersion "16"`,
		"publiccodeYmlVersion: [0.8]":  `unsupported publiccodeYmlVersion "[0.8]"`,
		"publiccodeYmlVersion: {a: 1}": `unsupported publiccodeYmlVersion "map[a:1]"`,
		"publiccodeYmlVersion: .inf":   `unsupported publiccodeYmlVersion "+Inf"`,
		"publiccodeYmlVersion:":        "publiccodeYmlVersion is missing",
		"publiccodeYmlVersion: ~":      "publiccodeYmlVersion is missing",
		"":                             "publiccodeYmlVersion is missing",
		"# alleen commentaar":          "publiccodeYmlVersion is missing",
		"- a\n- b":                     "invalid YAML",
		"gewoon tekst":                 "invalid YAML",
		"a: 1\n\tb: 2":                 "invalid YAML",
		"a: 1\na: 2":                   "invalid YAML",
		"publiccodeYmlVersion: \"0.7\"\npubliccodeYmlVersion: \"0.8\"": "invalid YAML",
	}
	for input, want := range unsupported {
		_, err := publicCodeStandardVersion(input)
		require.Error(t, err, input)
		assert.Contains(t, err.Error(), want, input)
	}
}

func TestParseMirrorURLsYAMLValues(t *testing.T) {
	tests := map[string][]string{
		fullPublicCodeDocument:                           {"https://mirror.example.org/a.git", "https://mirror.example.org/b.git"},
		"\ufeffx-mirrors:\n  - url: https://a.example\n": {"https://a.example"},
		"x-mirrors:\n  - url: 123\n  - url: true\n  - url: 2020-01-01\n  - url: 1.5\n  - url: ~\n": {
			"123", "true", "2020-01-01", "1.5",
		},
		"x-mirrors:\n  - url: &a https://a.example\n  - url: *a\n":              {"https://a.example", "https://a.example"},
		"base: &b {url: https://a.example}\nx-mirrors:\n  - <<: *b\n":           {"https://a.example"},
		"x-mirrors:\n  - url: https://a\n---\nx-mirrors:\n  - url: https://b\n": {"https://a"},
		"x-mirrors:\n  - url: >\n      gevouwen\n      tekst\n  - url: |\n      letterlijk\n": {
			"gevouwen tekst", "letterlijk",
		},
		"x-mirrors:\n- url: https://a.example\n  extra: 1\n": {"https://a.example"},
		"x-mirrors: []\n":                     nil,
		"x-mirrors:\n":                        nil,
		"name: zonder mirrors\n":              nil,
		"":                                    nil,
		"x-mirrors: https://a.example\n":      nil,
		"x-mirrors:\n  url: https://a\n":      nil,
		"x-mirrors:\n  - https://a.example\n": nil,
		"x-mirrors:\n  - url: [a]\n":          nil,
		"a: 1\na: 2\nx-mirrors:\n  - url: https://a\n": nil,
		"x-mirrors: [": nil,
	}
	for input, want := range tests {
		assert.Equal(t, want, parseMirrorURLs(input), input)
	}
}
