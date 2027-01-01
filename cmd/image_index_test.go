package cmd

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
)

func TestImageIndexCommand(t *testing.T) {
	t.Parallel()

	cmd := imageIndexCommand()
	assert.Equal(t, "image-index", cmd.Use)

	createCmd, _, err := cmd.Find([]string{"create"})
	if assert.NoError(t, err) {
		assert.Equal(t, "create", createCmd.Name())

		if clearFlag := createCmd.Flags().Lookup("clear"); assert.NotNil(t, clearFlag) {
			assert.Equal(t, "false", clearFlag.DefValue)
		}
		if retryFailedFlag := createCmd.Flags().Lookup("retry-failed"); assert.NotNil(t, retryFailedFlag) {
			assert.Equal(t, "false", retryFailedFlag.DefValue)
		}
		if maxPendingFlag := createCmd.Flags().Lookup("max-pending"); assert.NotNil(t, maxPendingFlag) {
			assert.Equal(t, "20", maxPendingFlag.DefValue)
		}
		if intervalFlag := createCmd.Flags().Lookup("interval"); assert.NotNil(t, intervalFlag) {
			assert.Equal(t, "0s", intervalFlag.DefValue)
		}
		if limitFlag := createCmd.Flags().Lookup("limit"); assert.NotNil(t, limitFlag) {
			assert.Equal(t, "0", limitFlag.DefValue)
		}
	}

	clearCmd, _, err := cmd.Find([]string{"clear"})
	if assert.NoError(t, err) {
		assert.Equal(t, "clear", clearCmd.Name())
	}
}

func TestValidateImageIndexCreateOptions(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name           string
		esURL          string
		imageSearchURL string
		maxPending     int
		interval       time.Duration
		limit          int
		wantErr        bool
	}{
		{
			name:           "valid defaults",
			esURL:          "http://es:9200",
			imageSearchURL: "https://embedding.example.com",
			maxPending:     20,
			interval:       0,
			limit:          0,
			wantErr:        false,
		},
		{
			name:           "valid positive options",
			esURL:          "http://es:9200",
			imageSearchURL: "https://embedding.example.com",
			maxPending:     0,
			interval:       500 * time.Millisecond,
			limit:          10,
			wantErr:        false,
		},
		{
			name:           "empty es.url",
			esURL:          "",
			imageSearchURL: "https://embedding.example.com",
			maxPending:     20,
			interval:       0,
			limit:          0,
			wantErr:        true,
		},
		{
			name:           "empty imageSearch.url",
			esURL:          "http://es:9200",
			imageSearchURL: "",
			maxPending:     20,
			interval:       0,
			limit:          0,
			wantErr:        true,
		},
		{
			name:           "negative maxPending",
			esURL:          "http://es:9200",
			imageSearchURL: "https://embedding.example.com",
			maxPending:     -1,
			interval:       0,
			limit:          0,
			wantErr:        true,
		},
		{
			name:           "negative interval",
			esURL:          "http://es:9200",
			imageSearchURL: "https://embedding.example.com",
			maxPending:     20,
			interval:       -time.Second,
			limit:          0,
			wantErr:        true,
		},
		{
			name:           "negative limit",
			esURL:          "http://es:9200",
			imageSearchURL: "https://embedding.example.com",
			maxPending:     20,
			interval:       0,
			limit:          -1,
			wantErr:        true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			err := validateImageIndexCreateOptions(tt.esURL, tt.imageSearchURL, tt.maxPending, tt.interval, tt.limit)
			if tt.wantErr {
				assert.Error(t, err)
			} else {
				assert.NoError(t, err)
			}
		})
	}
}

func TestValidateImageIndexClearConfig(t *testing.T) {
	t.Parallel()

	assert.Error(t, validateImageIndexClearConfig(""))
	assert.Error(t, validateImageIndexClearConfig("   "))
	assert.NoError(t, validateImageIndexClearConfig("http://es:9200"))
}
