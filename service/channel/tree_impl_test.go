package channel

import (
	"testing"

	"github.com/gofrs/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/traPtitech/traQ/model"
	"github.com/traPtitech/traQ/utils/optional"
)

var (
	cA        = uuid.Must(uuid.FromString("6fd36038-dd44-4ac1-bec6-a8a997be6969"))
	cAB       = uuid.Must(uuid.FromString("390ef0d6-8db2-46c6-afac-4592cab87973"))
	cABC      = uuid.Must(uuid.FromString("85f7bdb4-ba6b-4bfa-9115-b9dd8fc4c7d1"))
	cABCD     = uuid.Must(uuid.FromString("84a96808-1fd4-4c5c-aac2-dd8290959270"))
	cABCE     = uuid.Must(uuid.FromString("1907a97e-bb59-4fdf-bf12-a09ef2688be3"))
	cABF      = uuid.Must(uuid.FromString("0105dd78-5146-4788-8bdb-045d9e4d7ab3"))
	cABFA     = uuid.Must(uuid.FromString("ee6e2a55-1040-44e4-92c6-e8c1a8d0dd92"))
	cABB      = uuid.Must(uuid.FromString("c271de50-c0ac-4f06-898f-b1ab09891dd3"))
	cABBC     = uuid.Must(uuid.FromString("dbb63e83-288f-4ea0-959a-b7235bd17239"))
	cAD       = uuid.Must(uuid.FromString("25b3a90d-2b75-41d8-9bea-8c1c8b2af166"))
	cE        = uuid.Must(uuid.FromString("6301b259-2a3e-4a30-9ec8-78737c4b539d"))
	cEF       = uuid.Must(uuid.FromString("978afa3e-0913-4f52-94d1-c0536a95bb70"))
	cEFG      = uuid.Must(uuid.FromString("fe2477c0-0c44-4247-a556-ab92ac6d5395"))
	cEFGH     = uuid.Must(uuid.FromString("c115b6f5-36f7-428c-9432-580949529acb"))
	cEFGHI    = uuid.Must(uuid.FromString("55339fb1-c3c8-4c52-a053-8af0845c45e9"))
	cEFGJ     = uuid.Must(uuid.FromString("071eefb9-0a77-4cc4-8d38-5c214aca85f0"))
	cEK       = uuid.Must(uuid.FromString("2636a1e1-5356-4c5f-8822-c52eeb914689"))
	cEKL      = uuid.Must(uuid.FromString("d1c8e5b7-9a1c-4f0b-9c3e-2a1b2c3d4e5f"))
	cNotFound = uuid.Must(uuid.FromString("44bf0189-e3d5-4946-92e7-a196a2a94f98"))
)

/*
makeTestChannelTree

a : 6fd36038-dd44-4ac1-bec6-a8a997be6969
├ b : 390ef0d6-8db2-46c6-afac-4592cab87973
│ ├ c : 85f7bdb4-ba6b-4bfa-9115-b9dd8fc4c7d1
│ │ ├ d : 84a96808-1fd4-4c5c-aac2-dd8290959270
│ │ └ e : 1907a97e-bb59-4fdf-bf12-a09ef2688be3
│ ├ f : 0105dd78-5146-4788-8bdb-045d9e4d7ab3
│ │ └ a : ee6e2a55-1040-44e4-92c6-e8c1a8d0dd92
│ └ b : c271de50-c0ac-4f06-898f-b1ab09891dd3 archived
│ 　 └ c : dbb63e83-288f-4ea0-959a-b7235bd17239 archived
└ d : 25b3a90d-2b75-41d8-9bea-8c1c8b2af166
e : 6301b259-2a3e-4a30-9ec8-78737c4b539d force
├ f : 978afa3e-0913-4f52-94d1-c0536a95bb70
│ └ g : fe2477c0-0c44-4247-a556-ab92ac6d5395
│ 　 ├ h : c115b6f5-36f7-428c-9432-580949529acb
│ 　 │ └ i : 55339fb1-c3c8-4c52-a053-8af0845c45e9
│ 　 └ j : 071eefb9-0a77-4cc4-8d38-5c214aca85f0
└ k : 2636a1e1-5356-4c5f-8822-c52eeb914689
*/
func makeTestChannelTree(t *testing.T) *channelTree {
	t.Helper()
	tree, err := makeChannelTree([]*model.Channel{
		{ID: cA, Name: "a", ParentID: uuid.Nil, Topic: "", IsForced: false, Type: model.ChannelTypePublic, IsVisible: true},
		{ID: cAB, Name: "b", ParentID: cA, Topic: "", IsForced: false, Type: model.ChannelTypePublic, IsVisible: true},
		{ID: cABC, Name: "c", ParentID: cAB, Topic: "", IsForced: false, Type: model.ChannelTypePublic, IsVisible: true},
		{ID: cABCD, Name: "d", ParentID: cABC, Topic: "", IsForced: false, Type: model.ChannelTypePublic, IsVisible: true},
		{ID: cABCE, Name: "e", ParentID: cABC, Topic: "", IsForced: false, Type: model.ChannelTypePublic, IsVisible: true},
		{ID: cABF, Name: "f", ParentID: cAB, Topic: "", IsForced: false, Type: model.ChannelTypePublic, IsVisible: true},
		{ID: cABFA, Name: "a", ParentID: cABF, Topic: "", IsForced: false, Type: model.ChannelTypePublic, IsVisible: true},
		{ID: cABB, Name: "b", ParentID: cAB, Topic: "", IsForced: false, Type: model.ChannelTypePublic, IsVisible: false},
		{ID: cABBC, Name: "c", ParentID: cABB, Topic: "", IsForced: false, Type: model.ChannelTypePublic, IsVisible: false},
		{ID: cAD, Name: "d", ParentID: cA, Topic: "", IsForced: false, Type: model.ChannelTypePublic, IsVisible: true},
		{ID: cE, Name: "e", ParentID: uuid.Nil, Topic: "", IsForced: true, Type: model.ChannelTypePublic, IsVisible: true},
		{ID: cEF, Name: "f", ParentID: cE, Topic: "", IsForced: false, Type: model.ChannelTypePublic, IsVisible: true},
		{ID: cEFG, Name: "g", ParentID: cEF, Topic: "", IsForced: false, Type: model.ChannelTypePublic, IsVisible: true},
		{ID: cEFGH, Name: "h", ParentID: cEFG, Topic: "", IsForced: false, Type: model.ChannelTypePublic, IsVisible: true},
		{ID: cEFGHI, Name: "i", ParentID: cEFGH, Topic: "", IsForced: false, Type: model.ChannelTypePublic, IsVisible: true},
		{ID: cEFGJ, Name: "j", ParentID: cEFG, Topic: "", IsForced: false, Type: model.ChannelTypePublic, IsVisible: true},
		{ID: cEK, Name: "k", ParentID: cE, Topic: "", IsForced: false, Type: model.ChannelTypePublic, IsVisible: true},
	})
	assert.NoError(t, err)
	return tree
}

func TestMakeChannelTree(t *testing.T) {
	t.Parallel()

	t.Run("success", func(t *testing.T) {
		t.Parallel()
		makeTestChannelTree(t)
	})

	t.Run("success (thread counts)", func(t *testing.T) {
		t.Parallel()
		tree, err := makeChannelTree([]*model.Channel{
			{
				ID:                 cA,
				Name:               "a",
				Type:               model.ChannelTypePublic,
				IsVisible:          true,
				Topic:              "<a&b>",
				VisibleThreadCount: 2,
				TotalThreadCount:   3,
			},
		})
		if assert.NoError(t, err) {
			assertCachedThreadCounts(t, tree, cA, 2, 3)
			for _, all := range []bool{false, true} {
				assert.Contains(t, string(tree.cachedJSON(all)), `"topic":"<a&b>"`)
			}
			assert.Contains(t, string(tree.cachedJSON(false)), `"threadCount":2`)
			assert.Contains(t, string(tree.cachedJSON(true)), `"threadCount":3`)
		}
	})
}

func TestTreeImpl_threadJSONCache(t *testing.T) {
	t.Parallel()
	tree := makeTestChannelTree(t)
	tree.cachedJSON(false)
	tree.cachedJSON(true)

	tree.addThread(cA)
	assert.Nil(t, tree.visibleThreadsJSON)
	assert.Nil(t, tree.allThreadsJSON)
	assert.Contains(t, string(tree.cachedJSON(false)), `"threadCount":1`)
	assert.Nil(t, tree.allThreadsJSON)
	all := tree.cachedJSON(true)

	tree.updateThreadVisibility(cA, false)
	assert.Nil(t, tree.visibleThreadsJSON)
	assert.Equal(t, all, tree.allThreadsJSON)
	assert.NotContains(t, string(tree.cachedJSON(false)), `"threadCount":1`)
}

func TestTreeImpl_missingThreadParent(t *testing.T) {
	t.Parallel()
	tree := makeTestChannelTree(t)
	before := tree.cachedJSON(false)
	tree.addThread(uuid.Nil)
	tree.updateThreadVisibility(uuid.Nil, false)
	tree.archiveChannels([]*model.Channel{{Type: model.ChannelTypeThread, ParentID: uuid.Nil}})
	assert.Equal(t, before, tree.cachedJSON(false))
}

func TestTreeImpl_move(t *testing.T) {
	t.Parallel()
	original := makeTestChannelTree(t)
	tree := makeTestChannelTree(t)

	// (root)/e/kを(root)/kに移動
	tree.move(cEK, optional.From(uuid.Nil), optional.Of[string]{})
	assert.Len(t, tree.roots, len(original.roots)+1)
	assert.False(t, tree.isChildPresent("k", cE))
	assert.True(t, tree.isChildPresent("k", uuid.Nil))

	// (root)/kを(root)/e/f/g/kに移動
	tree.move(cEK, optional.From(cEFG), optional.Of[string]{})
	assert.Len(t, tree.roots, len(original.roots))
	assert.True(t, tree.isChildPresent("k", cEFG))
	assert.False(t, tree.isChildPresent("k", uuid.Nil))

	// (root)/e/f/g/kを(root)/kに移動
	tree.move(cEK, optional.From(uuid.Nil), optional.Of[string]{})
	assert.Len(t, tree.roots, len(original.roots)+1)
	assert.False(t, tree.isChildPresent("k", cEFG))
	assert.True(t, tree.isChildPresent("k", uuid.Nil))

}

func TestChannelTreeImpl_GetChildrenIDs(t *testing.T) {
	t.Parallel()
	tree := makeTestChannelTree(t)

	assert.Len(t, tree.roots, 2)
	assert.Contains(t, tree.roots, cA)
	assert.Contains(t, tree.roots, cE)
	for id, want := range map[uuid.UUID][]uuid.UUID{cA: {cAB, cAD}, cAB: {cABC, cABF, cABB}, cABCD: {}} {
		ch, err := tree.lookupModel(id)
		require.NoError(t, err)
		assert.ElementsMatch(t, want, ch.ChildrenID)
	}
	_, err := tree.lookupModel(cNotFound)
	assert.ErrorIs(t, err, ErrChannelNotFound)
}

func TestChannelTreeImpl_GetDescendantIDs(t *testing.T) {
	t.Parallel()
	tree := makeTestChannelTree(t)

	assert.ElementsMatch(t, tree.getDescendantIDs(uuid.Nil), []uuid.UUID{cA, cAB, cABC, cABCD, cABCE, cABF, cABFA, cABB, cABBC, cAD, cE, cEF, cEFG, cEFGH, cEFGHI, cEFGJ, cEK})
	assert.ElementsMatch(t, tree.getDescendantIDs(cA), []uuid.UUID{cAB, cABC, cABCD, cABCE, cABF, cABFA, cABB, cABBC, cAD})
	assert.ElementsMatch(t, tree.getDescendantIDs(cAB), []uuid.UUID{cABC, cABCD, cABCE, cABF, cABFA, cABB, cABBC})
	assert.ElementsMatch(t, tree.getDescendantIDs(cABCD), []uuid.UUID{})
	assert.ElementsMatch(t, tree.getDescendantIDs(cNotFound), []uuid.UUID{})
}

func TestChannelTreeImpl_GetAscendantIDs(t *testing.T) {
	t.Parallel()
	tree := makeTestChannelTree(t)

	assert.ElementsMatch(t, tree.getAscendantIDs(uuid.Nil), []uuid.UUID{})
	assert.ElementsMatch(t, tree.getAscendantIDs(cA), []uuid.UUID{})
	assert.ElementsMatch(t, tree.getAscendantIDs(cAB), []uuid.UUID{cA})
	assert.ElementsMatch(t, tree.getAscendantIDs(cABCD), []uuid.UUID{cA, cAB, cABC})
	assert.ElementsMatch(t, tree.getAscendantIDs(cNotFound), []uuid.UUID{})
}

func TestChannelTreeImpl_GetChannelDepth(t *testing.T) {
	t.Parallel()
	tree := makeTestChannelTree(t)

	assert.EqualValues(t, 0, tree.getChannelDepth(uuid.Nil))
	assert.EqualValues(t, 4, tree.getChannelDepth(cA))
	assert.EqualValues(t, 3, tree.getChannelDepth(cAB))
	assert.EqualValues(t, 1, tree.getChannelDepth(cABCD))
	assert.EqualValues(t, 0, tree.getChannelDepth(cNotFound))
}

func TestChannelTreeImpl_IsChannelPresent(t *testing.T) {
	t.Parallel()
	tree := makeTestChannelTree(t)

	assert.False(t, tree.contains(uuid.Nil))
	assert.True(t, tree.contains(cA))
	assert.True(t, tree.contains(cAB))
	assert.True(t, tree.contains(cABCD))
	assert.False(t, tree.contains(cNotFound))
}

func TestChannelTreeImpl_IsChildPresent(t *testing.T) {
	t.Parallel()
	tree := makeTestChannelTree(t)

	assert.False(t, tree.isChildPresent("x", uuid.Nil))
	assert.True(t, tree.isChildPresent("a", uuid.Nil))
	assert.True(t, tree.isChildPresent("b", cA))
	assert.False(t, tree.isChildPresent("c", cA))
	assert.True(t, tree.isChildPresent("c", cAB))
	assert.False(t, tree.isChildPresent("a", cNotFound))
}

func TestChannelTreeImpl_GetChannelPath(t *testing.T) {
	t.Parallel()
	tree := makeTestChannelTree(t)

	assert.EqualValues(t, "", tree.channelPath(uuid.Nil))
	assert.EqualValues(t, "a", tree.channelPath(cA))
	assert.EqualValues(t, "a/b", tree.channelPath(cAB))
	assert.EqualValues(t, "a/b/c/d", tree.channelPath(cABCD))
	assert.EqualValues(t, "a/b/f/a", tree.channelPath(cABFA))
	assert.EqualValues(t, "", tree.channelPath(cNotFound))
}

func TestChannelTreeImpl_GetChannelIDFromPath(t *testing.T) {
	t.Parallel()
	tree := makeTestChannelTree(t)

	assert.EqualValues(t, uuid.Nil, tree.getChannelIDFromPath(""))
	assert.EqualValues(t, cA, tree.getChannelIDFromPath("a"))
	assert.EqualValues(t, cAB, tree.getChannelIDFromPath("a/b"))
	assert.EqualValues(t, cABCD, tree.getChannelIDFromPath("a/b/c/d"))
	assert.EqualValues(t, cABFA, tree.getChannelIDFromPath("a/b/f/a"))
	assert.EqualValues(t, uuid.Nil, tree.getChannelIDFromPath("aaaa"))
}

func TestChannelTreeImpl_IsForceChannel(t *testing.T) {
	t.Parallel()
	tree := makeTestChannelTree(t)

	forced, err := tree.lookupModel(cE)
	require.NoError(t, err)
	assert.True(t, forced.IsForced)
	normal, err := tree.lookupModel(cA)
	require.NoError(t, err)
	assert.False(t, normal.IsForced)
	_, err = tree.lookupModel(uuid.Nil)
	assert.ErrorIs(t, err, ErrChannelNotFound)
}

func TestChannelTreeImpl_IsArchivedChannel(t *testing.T) {
	t.Parallel()
	tree := makeTestChannelTree(t)

	assert.True(t, tree.isArchivedChannel(cABB))
	assert.True(t, tree.isArchivedChannel(cABBC))
	assert.False(t, tree.isArchivedChannel(cA))
	assert.False(t, tree.isArchivedChannel(uuid.Nil))
}
