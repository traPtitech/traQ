package v3

import (
	"testing"

	"github.com/gofrs/uuid"
	"github.com/stretchr/testify/require"

	"github.com/traPtitech/traQ/model"
	"github.com/traPtitech/traQ/utils/jsonutil"
)

func TestMessageResponse(t *testing.T) {
	t.Parallel()
	threadID := uuid.Must(uuid.NewV7())
	m := &model.Message{Thread: &model.Thread{ChannelID: threadID}, Pin: &model.Pin{}}
	check := func(response any) map[string]any {
		t.Helper()
		data, err := jsonutil.Marshal(response)
		require.NoError(t, err)
		var obj map[string]any
		require.NoError(t, jsonutil.Unmarshal(data, &obj))
		return obj
	}
	full := check(formatMessages([]*model.Message{m})[0])
	require.Len(t, full, 9)
	require.Equal(t, threadID.String(), full["threadId"])
	require.Equal(t, true, full["pinned"])
	require.Equal(t, []any{}, full["stamps"])
	short := check(formatMessageSummary(m))
	require.Len(t, short, 6)
	for _, key := range []string{"pinned", "stamps", "threadId"} {
		require.NotContains(t, short, key)
	}
	empty := check(formatMessage(&model.Message{Stamps: []model.MessageStamp{}}))
	require.Contains(t, empty, "threadId")
	require.Nil(t, empty["threadId"])
	require.Equal(t, []any{}, empty["stamps"])
	require.Equal(t, false, empty["pinned"])
	require.NotNil(t, formatMessages(nil))
}
