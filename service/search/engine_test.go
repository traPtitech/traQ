package search

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/traPtitech/traQ/utils/optional"
)

func TestQueryValidateWordLength(t *testing.T) {
	t.Parallel()

	q := Query{}
	assert.NoError(t, q.Validate())

	q.Word = optional.From(strings.Repeat("あ", 1000))
	assert.NoError(t, q.Validate())

	q.Word = optional.From(strings.Repeat("あ", 1001))
	assert.Error(t, q.Validate())
}
