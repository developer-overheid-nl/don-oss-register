package main

import (
	"bytes"
	"encoding/json"
	"log/slog"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestNewApplicationLoggerAddsOSSRegisterIdentity(t *testing.T) {
	var output bytes.Buffer
	logger, err := newApplicationLogger(&output, "info")
	require.NoError(t, err)

	logger.Info("application event", "component", "test", "operation", "emit")

	var event map[string]any
	require.NoError(t, json.Unmarshal(output.Bytes(), &event))
	assert.Equal(t, "oss-register", event["app"])
	assert.Equal(t, "INFO", event["level"])
	assert.Equal(t, "application event", event["msg"])
	assert.True(t, logger.Enabled(t.Context(), slog.LevelInfo))
}
