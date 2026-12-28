package v3

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/traPtitech/traQ/service/channel"
	"github.com/traPtitech/traQ/utils/optional"
)

func TestGetThreadChannelQueryConvert(t *testing.T) {
	t.Parallel()
	for _, tt := range []struct {
		name  string
		query getThreadChannelQuery
		want  channel.ThreadQuery
	}{
		{"default", getThreadChannelQuery{}, channel.ThreadQuery{Limit: 20, Sort: channel.ThreadSortCreatedAtDesc}},
		{"descending", getThreadChannelQuery{Sort: "-createdAt"}, channel.ThreadQuery{Limit: 20, Sort: channel.ThreadSortCreatedAtDesc}},
		{
			"ascending with archived threads",
			getThreadChannelQuery{Archived: true, Sort: "createdAt", Limit: 10, Offset: 5},
			channel.ThreadQuery{IncludeArchived: true, Sort: channel.ThreadSortCreatedAtAsc, Limit: 10, Offset: 5},
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			require.NoError(t, tt.query.Validate())
			got, err := tt.query.convert()
			require.NoError(t, err)
			assert.Equal(t, tt.want, got)
		})
	}

	q := getThreadChannelQuery{Sort: "unknown"}
	_, err := q.convert()
	assert.EqualError(t, err, "invalid sort parameter")
}

func TestChannelEventsQueryConvert(t *testing.T) {
	t.Parallel()
	q := channelEventsQuery{}
	require.NoError(t, q.Validate())
	assert.Equal(t, channel.EventsQuery{Limit: 20}, q.convert())

	now := time.Now()
	since, until := optional.From(now.Add(-time.Hour)), optional.From(now)
	q = channelEventsQuery{Since: since, Until: until, Inclusive: true, Order: "ASC", Limit: 5, Offset: 10}
	require.NoError(t, q.Validate())
	assert.Equal(t, channel.EventsQuery{
		Since: since, Until: until, Inclusive: true, Asc: true, Limit: 5, Offset: 10,
	}, q.convert())
}
