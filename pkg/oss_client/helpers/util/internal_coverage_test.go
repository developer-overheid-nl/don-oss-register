package util

import (
	"errors"
	"os/exec"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestDonCheckerPublicCodeValidatorAllowsEmptyInput(t *testing.T) {
	validator := donCheckerPublicCodeValidator{}

	require.NoError(t, validator.ValidatePublicCode(""))
	require.NoError(t, validator.ValidatePublicCode("\ufeff  \n\t"))
}

func TestPublicCodeValidationArgs(t *testing.T) {
	assert.Equal(t, []string{
		"validate",
		"--standard",
		"publiccode",
		"--format",
		"json",
		"--input",
		"publiccode.yml",
	}, publicCodeValidationArgs("publiccode.yml", ""))
	assert.Equal(t, []string{
		"validate",
		"--standard",
		"publiccode",
		"--version",
		"0.7",
		"--format",
		"json",
		"--input",
		"publiccode.yml",
	}, publicCodeValidationArgs("publiccode.yml", "0.7"))
}

func TestPublicCodeValidationResult(t *testing.T) {
	valid := []byte(`{"valid":true,"diagnostics":[{"severity":"warning","code":"some-warning","message":"just a warning","path":[]}]}`)
	require.NoError(t, publicCodeValidationResult("0.7", valid, nil, nil))

	invalid := []byte(`{"valid":false,"diagnostics":[
		{"severity":"error","code":"publiccode-categories-enum","message":"Invalid category \"x\".","path":["categories","0"]},
		{"severity":"warning","code":"some-warning","message":"ignored","path":[]}
	]}`)
	err := publicCodeValidationResult("0.5", invalid, nil, &exec.ExitError{})
	var validationErr *PublicCodeValidationError
	require.ErrorAs(t, err, &validationErr)
	assert.Equal(t, "0.5", validationErr.Version)
	require.Len(t, validationErr.Diagnostics, 1)
	assert.Equal(t, `categories.0: Invalid category "x". [publiccode-categories-enum]`, validationErr.Diagnostics[0].String())

	unrecognized := []byte(`{"valid":true,"diagnostics":[{"severity":"warning","code":"unrecognized-format","message":"does not match","path":[]}]}`)
	err = publicCodeValidationResult("0.8", unrecognized, nil, nil)
	require.ErrorAs(t, err, &validationErr)
	assert.Equal(t, "(document): does not match [unrecognized-format]", validationErr.Diagnostics[0].String())

	err = publicCodeValidationResult("0.8", []byte("boom"), []byte("npm error"), errors.New("exit status 1"))
	require.EqualError(t, err, "don-checker publiccode validation failed: exit status 1: npm error boom")

	err = publicCodeValidationResult("0.8", []byte("not json"), nil, nil)
	require.ErrorContains(t, err, "unreadable output")
}

func TestPublicCodeValidationErrorAttrs(t *testing.T) {
	diagnostics := make([]PublicCodeDiagnostic, maxLoggedPublicCodeErrors+3)
	for i := range diagnostics {
		diagnostics[i] = PublicCodeDiagnostic{Severity: "error", Code: "c", Message: "m", Path: []string{"p"}}
	}
	attrs := publicCodeValidationErrorAttrs(&PublicCodeValidationError{Version: "0.7", Diagnostics: diagnostics})
	require.Len(t, attrs, 6)
	assert.Equal(t, []any{"publiccode_version", "0.7", "error_count", maxLoggedPublicCodeErrors + 3}, attrs[:4])
	assert.Equal(t, "errors", attrs[4])
	assert.Contains(t, attrs[5], "p: m [c] | ")
	assert.True(t, strings.HasSuffix(attrs[5].(string), "... and 3 more"))

	assert.Equal(t, []any{"error", "plain"}, publicCodeValidationErrorAttrs(errors.New("plain")))
}

func TestPublicCodeStandardVersion(t *testing.T) {
	tests := map[string]string{
		"publiccodeYmlVersion: \"0\"":     "0.5",
		"publiccodeYmlVersion: \"0.2.1\"": "0.5",
		"publiccodeYmlVersion: \"0.4\"":   "0.5",
		"publiccodeYmlVersion: \"0.5\"":   "0.5",
		"publiccodeYmlVersion: 0.5":       "0.5",
		"publiccodeYmlVersion: \"0.7\"":   "0.7",
		"publiccodeYmlVersion: 0.7":       "0.7",
		"publiccodeYmlVersion: \"0.7.0\"": "0.7",
		"publiccodeYmlVersion: \"0.8\"":   "0.8",
		"publiccodeYmlVersion: 0.8":       "0.8",
		"publiccodeYmlVersion: \"0.8.0\"": "0.8",
	}
	for input, want := range tests {
		got, err := publicCodeStandardVersion(input + "\nname: test\n")
		require.NoError(t, err, input)
		assert.Equal(t, want, got, input)
	}

	for _, input := range []string{
		"name: test",
		"publiccodeYmlVersion: \"0.6\"",
		"publiccodeYmlVersion: \"1.0\"",
		"publiccodeYmlVersion: [",
	} {
		_, err := publicCodeStandardVersion(input)
		assert.Error(t, err, input)
	}
}

func TestIsExecutableNotFound(t *testing.T) {
	assert.False(t, isExecutableNotFound(nil))
	assert.False(t, isExecutableNotFound(errors.New("plain error")))
	assert.True(t, isExecutableNotFound(&exec.Error{Name: "don-checker", Err: exec.ErrNotFound}))
}

func TestNormalizeRepositoryReferenceVariants(t *testing.T) {
	tests := map[string]string{
		" https://Git.Example.Org:443/Team/Repo.git ":                   "git.example.org/team/repo",
		"http://git.example.org:80/team/repo":                           "git.example.org/team/repo",
		"https://git.example.org:8443/team/repo/blob/main/file.go":      "git.example.org:8443/team/repo",
		"https://git.example.org/group/project/-/tree/main/subfolder":   "git.example.org/group/project",
		"https://git.example.org/group/project/src/branch/main/file.go": "git.example.org/group/project",
		"https://git.example.org":                                       "git.example.org",
		"not a url":                                                     "",
		"":                                                              "",
	}

	for raw, expected := range tests {
		t.Run(raw, func(t *testing.T) {
			assert.Equal(t, expected, normalizeRepositoryReference(raw))
		})
	}
}

func TestTruncateRepositorySegmentsKeepsShortOrTrailingDashPaths(t *testing.T) {
	assert.Equal(t, []string{"team", "repo"}, truncateRepositorySegments([]string{"team", "repo"}))
	assert.Equal(t, []string{"team", "repo", "-"}, truncateRepositorySegments([]string{"team", "repo", "-"}))
}

func TestIsDefaultPort(t *testing.T) {
	assert.True(t, isDefaultPort("https", "443"))
	assert.True(t, isDefaultPort("http", "80"))
	assert.False(t, isDefaultPort("https", "8443"))
	assert.False(t, isDefaultPort("ssh", "22"))
}
