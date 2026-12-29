package message

import (
	"context"
	"testing"

	"github.com/gofrs/uuid"
	"github.com/stretchr/testify/assert"
)

type TestReplaceMapper struct {
	ChannelMap map[string]uuid.UUID
	Threads    map[uuid.UUID]map[string]uuid.UUID
	UserMap    map[string]uuid.UUID
	GroupMap   map[string]uuid.UUID
}

func (t *TestReplaceMapper) ThreadNames(_ context.Context, parentID uuid.UUID) map[string]uuid.UUID {
	return t.Threads[parentID]
}

func (t *TestReplaceMapper) Channel(_ context.Context, path string) (uuid.UUID, bool) {
	v, ok := t.ChannelMap[path]
	return v, ok
}

func (t *TestReplaceMapper) Group(_ context.Context, name string) (uuid.UUID, bool) {
	v, ok := t.GroupMap[name]
	return v, ok
}

func (t *TestReplaceMapper) User(_ context.Context, name string) (uuid.UUID, bool) {
	v, ok := t.UserMap[name]
	return v, ok
}

func TestReplacer_Replace(t *testing.T) {
	t.Parallel()

	re := NewReplacer(&TestReplaceMapper{
		ChannelMap: map[string]uuid.UUID{
			"a": uuid.Must(uuid.FromString("ea452867-553b-4808-a14f-a47ee0009ee6")),
		},
		UserMap: map[string]uuid.UUID{
			"a":                                uuid.Must(uuid.FromString("dfdff0c9-5de0-46ee-9721-2525e8bb3d44")),
			"takashi_trap":                     uuid.Must(uuid.FromString("dfdff0c9-5de0-46ee-9721-2525e8bb3d45")),
			"takashi_trape":                    uuid.Must(uuid.FromString("dfdff0c9-5de0-46ee-9721-2525e8bb3d46")),
			"very_long_long_long_long_lo_name": uuid.Must(uuid.FromString("dfdff0c9-5de0-46ee-9721-2525e8bb3d47")),
		},
		GroupMap: map[string]uuid.UUID{
			"okあok":         uuid.Must(uuid.FromString("dfabf0c9-5de0-46ee-9721-2525e8bb3d45")),
			"takashi_trapo": uuid.Must(uuid.FromString("dfabf0c9-5de0-46ee-9721-2525e8bb3d46")),
		},
	})

	tt := [][]string{
		{
			"aaaa#aeee `#a` @takashi_trapa @takashi_trap @#a\n```\n#a @takashi_trap\n```\n@okあok",
			"aaaa#aeee `#a` @takashi_trapa !{\"type\":\"user\",\"raw\":\"@takashi_trap\",\"id\":\"dfdff0c9-5de0-46ee-9721-2525e8bb3d45\"} @!{\"type\":\"channel\",\"raw\":\"#a\",\"id\":\"ea452867-553b-4808-a14f-a47ee0009ee6\"}\n```\n#a @takashi_trap\n```\n!{\"type\":\"group\",\"raw\":\"@okあok\",\"id\":\"dfabf0c9-5de0-46ee-9721-2525e8bb3d45\"}",
		},
		{
			"$$\\text{@takashi_trap}$$",
			"$$\\text{@takashi_trap}$$",
		},
		{
			"$$\n```\n@takashi_trap\n```\n$$",
			"$$\n```\n@takashi_trap\n```\n$$",
		},
		{
			"`$@takashi_trap$` @takashi_trap @very_long_long_long_long_lo_name",
			"`$@takashi_trap$` !{\"type\":\"user\",\"raw\":\"@takashi_trap\",\"id\":\"dfdff0c9-5de0-46ee-9721-2525e8bb3d45\"} !{\"type\":\"user\",\"raw\":\"@very_long_long_long_long_lo_name\",\"id\":\"dfdff0c9-5de0-46ee-9721-2525e8bb3d47\"}",
		},
		{
			"`@takashi_trap` $@takashi_trap$ $$ $ `$@takashi_trap$$@takashi_trap$`$@takashi_trap$`$`",
			"`@takashi_trap` $@takashi_trap$ $$ $ `$@takashi_trap$$@takashi_trap$`$@takashi_trap$`$`",
		},
		{
			"`$@takashi_trap$` $@takashi_trap$ `@takashi_trap`",
			"`$@takashi_trap$` $@takashi_trap$ `@takashi_trap`",
		},
		{
			"`okあok`",
			"`okあok`",
		},
		{
			"$okあok$",
			"$okあok$",
		},
		{
			"`$okあok$`",
			"`$okあok$`",
		},
		{
			"````\n```\n@takashi_trap\n```\n````\n\n```\n@takashi_trap\n```",
			"````\n```\n@takashi_trap\n```\n````\n\n```\n@takashi_trap\n```",
		},
		{
			"@takashi_trapああ a@takashi_trap",
			"!{\"type\":\"user\",\"raw\":\"@takashi_trap\",\"id\":\"dfdff0c9-5de0-46ee-9721-2525e8bb3d45\"}ああ a!{\"type\":\"user\",\"raw\":\"@takashi_trap\",\"id\":\"dfdff0c9-5de0-46ee-9721-2525e8bb3d45\"}",
		},
		{
			":@takashi_trap:ああ a@takashi_trap",
			":@takashi_trap:ああ a!{\"type\":\"user\",\"raw\":\"@takashi_trap\",\"id\":\"dfdff0c9-5de0-46ee-9721-2525e8bb3d45\"}",
		},
		{
			"@takashi_trapああ:",
			"!{\"type\":\"user\",\"raw\":\"@takashi_trap\",\"id\":\"dfdff0c9-5de0-46ee-9721-2525e8bb3d45\"}ああ:",
		},
		{
			"@takashi_trap:@takashi_trap: :@takashi_trap: :takashi_trap",
			"!{\"type\":\"user\",\"raw\":\"@takashi_trap\",\"id\":\"dfdff0c9-5de0-46ee-9721-2525e8bb3d45\"}:@takashi_trap: :@takashi_trap: :takashi_trap",
		},
		{
			"@takashi_trapo @takashi_trape",
			"!{\"type\":\"group\",\"raw\":\"@takashi_trapo\",\"id\":\"dfabf0c9-5de0-46ee-9721-2525e8bb3d46\"} !{\"type\":\"user\",\"raw\":\"@takashi_trape\",\"id\":\"dfdff0c9-5de0-46ee-9721-2525e8bb3d46\"}",
		},
		{
			"@)、(@takashi_trap @takashi_trap)",
			"@)、(!{\"type\":\"user\",\"raw\":\"@takashi_trap\",\"id\":\"dfdff0c9-5de0-46ee-9721-2525e8bb3d45\"} !{\"type\":\"user\",\"raw\":\"@takashi_trap\",\"id\":\"dfdff0c9-5de0-46ee-9721-2525e8bb3d45\"})",
		},
		{
			"@a",
			"!{\"type\":\"user\",\"raw\":\"@a\",\"id\":\"dfdff0c9-5de0-46ee-9721-2525e8bb3d44\"}",
		},
	}
	for _, v := range tt {
		assert.Equal(t, v[1], re.Replace(t.Context(), v[0]))
	}
}

func TestReplacer_ThreadLinks(t *testing.T) {
	root := uuid.NewV5(uuid.Nil, "root")
	child := uuid.NewV5(uuid.Nil, "child")
	public := uuid.NewV5(uuid.Nil, "public")
	short := uuid.NewV5(uuid.Nil, "short")
	long := uuid.NewV5(uuid.Nil, "long")
	user := uuid.NewV5(uuid.Nil, "user")
	special := " ＃／@u\t\"} \\😃`コード` $x$\x00"
	re := NewReplacer(&TestReplaceMapper{
		ChannelMap: map[string]uuid.UUID{"a": root, "a/b": child, "a/b/c": public},
		Threads: map[uuid.UUID]map[string]uuid.UUID{
			child: {"Wi-Fi": short, "Wi-Fiについて": long, "c 続き": long, "k": short, special: long},
		},
		UserMap: map[string]uuid.UUID{"u": user},
	})
	for _, tc := range []struct {
		name     string
		text     string
		channels []uuid.UUID
		mentions []uuid.UUID
	}{
		{"最長の名前と直後の本文", "＃A/B/wI-fIについて相談", []uuid.UUID{long}, nil},
		{"スレッド名の大小文字を区別しない", "#a/b/wi-fi", []uuid.UUID{short}, nil},
		{"小文字化でバイト長が変わる名前と直後のメンション", "#a/b/K@u", []uuid.UUID{short}, []uuid.UUID{user}},
		{"許可される記号と制御文字", "#a/b/" + special + "@u", []uuid.UUID{long}, []uuid.UUID{user}},
		{"通常チャンネルより長いスレッド名", "#a/b/c 続きです", []uuid.UUID{long}, nil},
		{"通常チャンネル", "#a/b/c", []uuid.UUID{public}, nil},
		{"次のメンション", "#a/b/Wi-Fi#a", []uuid.UUID{short, root}, nil},
		{"存在しない名前と後続のメンション", "#a/b/unknown @u", nil, []uuid.UUID{user}},
		{"コードと数式内は置換しない", "`#a/b/Wi-Fi` $#a/b/Wi-Fi$\n```\n#a/b/Wi-Fi\n```\n$$\n#a/b/Wi-Fi\n$$\n#a/b/Wi-Fi", []uuid.UUID{short}, nil},
		{"文中の4個のバッククォート", "例: ```` #a/b/c @u #a/b/Wi-Fi ```` #a", []uuid.UUID{root}, nil},
		{"同じ長さの区切りまでコード", "例: `` ` #a ``` @u `` #a/b/Wi-Fi", []uuid.UUID{short}, nil},
		{"閉じない区切りの後にもコードを書ける", "例: ```` #a `` @u `` #a/b/Wi-Fi", []uuid.UUID{root, short}, nil},
		{"4個のフェンスの内外", "````\n#a/b/c @u\n```\n#a/b/Wi-Fi\n````\n#a", []uuid.UUID{root}, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := Parse(re.Replace(t.Context(), tc.text))
			assert.Equal(t, tc.text, got.PlainText)
			assert.Equal(t, tc.channels, got.ChannelLink)
			assert.Equal(t, tc.mentions, got.Mentions)
			assert.Empty(t, got.Citation)
		})
	}
}
