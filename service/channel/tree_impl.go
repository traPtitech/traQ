package channel

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/gofrs/uuid"

	"github.com/traPtitech/traQ/model"
	"github.com/traPtitech/traQ/utils/jsonutil"
	"github.com/traPtitech/traQ/utils/optional"
)

type channelTree struct {
	// writer serializes changes from validation through publication.
	// Subscription changes share its read lock to keep IsForced stable.
	writer sync.RWMutex
	// mu protects readers from partial tree updates. Never hold it during DB I/O or publication.
	mu sync.RWMutex

	nodes              map[uuid.UUID]*channelNode
	roots              map[uuid.UUID]*channelNode
	paths              map[uuid.UUID]string
	visibleThreadsJSON json.RawMessage
	allThreadsJSON     json.RawMessage
}

type channelNode struct {
	id                 uuid.UUID                  // 不変
	creatorID          uuid.UUID                  // 不変
	createdAt          time.Time                  // 不変
	parent             *channelNode               // Treeでロック
	children           map[uuid.UUID]*channelNode // Treeでロック
	name               string                     // Treeでロック
	visibleThreadCount int64                      // Treeでロック
	totalThreadCount   int64                      // Treeでロック
	topic              string                     // Treeでロック
	archived           bool                       // Treeでロック
	force              bool                       // Treeでロック
	updaterID          uuid.UUID                  // Treeでロック
	updatedAt          time.Time                  // Treeでロック
}

type channelJSON struct {
	ID          uuid.UUID   `json:"id"`
	Name        string      `json:"name"`
	ParentID    *uuid.UUID  `json:"parentId"`
	Topic       string      `json:"topic"`
	Children    []uuid.UUID `json:"children"`
	Archived    bool        `json:"archived"`
	Force       bool        `json:"force"`
	ThreadCount int64       `json:"threadCount"`
}

func (n *channelNode) jsonEntry() channelJSON {
	entry := channelJSON{
		ID:          n.id,
		Name:        n.name,
		Topic:       n.topic,
		Children:    n.getChildrenIDs(),
		Archived:    n.archived,
		Force:       n.force,
		ThreadCount: n.visibleThreadCount,
	}
	if n.parent != nil {
		entry.ParentID = &n.parent.id
	}
	return entry
}

func (n *channelNode) getChildrenIDs() []uuid.UUID {
	res := make([]uuid.UUID, 0, len(n.children))
	for id := range n.children {
		res = append(res, id)
	}
	slices.SortFunc(res, compareChannelIDs)
	return res
}

func (n *channelNode) getChannelDepth() int {
	maxDepth := 0
	for _, c := range n.children {
		d := c.getChannelDepth()
		if maxDepth < d {
			maxDepth = d
		}
	}
	return maxDepth + 1
}

func (n *channelNode) getDescendantIDs() []uuid.UUID {
	var descendants []uuid.UUID
	descendants = append(descendants, n.getChildrenIDs()...)
	for _, c := range n.children {
		descendants = append(descendants, c.getDescendantIDs()...)
	}
	return descendants
}

func (n *channelNode) getAscendantIDs() []uuid.UUID {
	if n.parent == nil {
		return []uuid.UUID{}
	}
	var ascendants []uuid.UUID
	ascendants = append(ascendants, n.parent.id)
	ascendants = append(ascendants, n.parent.getAscendantIDs()...)
	return ascendants
}

func (n *channelNode) convertToModel() *model.Channel {
	ch := &model.Channel{
		ID:                 n.id,
		Name:               n.name,
		Topic:              n.topic,
		IsForced:           n.force,
		Type:               model.ChannelTypePublic,
		IsVisible:          !n.archived,
		CreatorID:          n.creatorID,
		UpdaterID:          n.updaterID,
		CreatedAt:          n.createdAt,
		UpdatedAt:          n.updatedAt,
		ChildrenID:         n.getChildrenIDs(),
		VisibleThreadCount: n.visibleThreadCount,
		TotalThreadCount:   n.totalThreadCount,
	}
	if n.parent != nil {
		ch.ParentID = n.parent.id
	} else {
		ch.ParentID = pubChannelRootUUID
	}
	return ch
}

func constructChannelNode(chMap map[uuid.UUID]*model.Channel, tree *channelTree, id uuid.UUID) (*channelNode, error) {
	n, ok := tree.nodes[id]
	if ok {
		return n, nil
	}

	ch, ok := chMap[id]
	if !ok {
		return nil, fmt.Errorf("channel %s was not found", id)
	}

	n = &channelNode{
		id:                 ch.ID,
		name:               ch.Name,
		topic:              ch.Topic,
		archived:           ch.IsArchived(),
		force:              ch.IsForced,
		children:           map[uuid.UUID]*channelNode{},
		creatorID:          ch.CreatorID,
		updaterID:          ch.UpdaterID,
		createdAt:          ch.CreatedAt,
		updatedAt:          ch.UpdatedAt,
		visibleThreadCount: ch.VisibleThreadCount,
		totalThreadCount:   ch.TotalThreadCount,
	}
	if ch.ParentID != uuid.Nil {
		p, err := constructChannelNode(chMap, tree, ch.ParentID)
		if err != nil {
			return nil, fmt.Errorf("inconsistent channel tree: the parent of %s was not found (%w)", n.id, err)
		}
		n.parent = p
		p.children[n.id] = n
		tree.paths[n.id] = tree.paths[p.id] + "/" + n.name
	} else {
		tree.paths[n.id] = n.name
	}

	tree.nodes[n.id] = n
	return n, nil
}

func makeChannelTree(channels []*model.Channel) (*channelTree, error) {
	var (
		chMap = map[uuid.UUID]*model.Channel{}
		ct    = &channelTree{
			nodes: map[uuid.UUID]*channelNode{},
			roots: map[uuid.UUID]*channelNode{},
			paths: map[uuid.UUID]string{},
		}
	)
	for _, ch := range channels {
		chMap[ch.ID] = ch
	}
	for cid := range chMap {
		n, err := constructChannelNode(chMap, ct, cid)
		if err != nil {
			return nil, err
		}
		if n.parent == nil {
			ct.roots[cid] = n
		}
	}
	return ct, nil
}

func (ct *channelTree) add(ch *model.Channel) {
	n := &channelNode{
		id:        ch.ID,
		name:      ch.Name,
		topic:     ch.Topic,
		archived:  ch.IsArchived(),
		force:     ch.IsForced,
		children:  map[uuid.UUID]*channelNode{},
		creatorID: ch.CreatorID,
		updaterID: ch.UpdaterID,
		createdAt: ch.CreatedAt,
		updatedAt: ch.UpdatedAt,
	}
	if ch.ParentID == uuid.Nil {
		// ルート
		ct.roots[n.id] = n
		ct.paths[n.id] = n.name
	} else {
		p, ok := ct.nodes[ch.ParentID]
		if !ok {
			panic("assert !ok = false")
		}
		n.parent = p
		p.children[n.id] = n
		ct.paths[n.id] = ct.paths[p.id] + "/" + n.name
	}
	ct.nodes[n.id] = n
	ct.invalidateJSON()
}

func (ct *channelTree) move(id uuid.UUID, newParent optional.Of[uuid.UUID], newName optional.Of[string]) {
	n, ok := ct.nodes[id]
	if !ok {
		panic("assert !ok = false")
	}

	if newName.Valid {
		n.name = newName.V
	}
	if newParent.Valid {
		if n.parent != nil {
			delete(n.parent.children, n.id)
		} else {
			delete(ct.roots, n.id)
		}
		if newParent.V == uuid.Nil {
			n.parent = nil
			ct.roots[n.id] = n
		} else {
			p, ok := ct.nodes[newParent.V]
			if !ok {
				panic("assert !ok = false")
			}
			n.parent = p
			p.children[n.id] = n
		}
	}
	ct.recalculatePath(n)
	ct.invalidateJSON()
}

func (ct *channelTree) updateSingle(id uuid.UUID, ch *model.Channel) {
	ct.update(id, ch)
	ct.invalidateJSON()
}

func (ct *channelTree) addThread(parentID uuid.UUID) {
	parent := ct.nodes[parentID]
	if parent == nil {
		return
	}
	parent.visibleThreadCount++
	parent.totalThreadCount++
	ct.invalidateJSON()
}

func (ct *channelTree) updateThreadVisibility(parentID uuid.UUID, visible bool) {
	parent := ct.nodes[parentID]
	if parent == nil {
		return
	}
	if visible {
		parent.visibleThreadCount++
	} else {
		parent.visibleThreadCount--
	}
	ct.visibleThreadsJSON = nil
}

func (ct *channelTree) archiveChannels(chs []*model.Channel) {
	for _, ch := range chs {
		if ch.IsPublic() {
			ct.update(ch.ID, ch)
		} else if ch.IsThread() {
			if parent := ct.nodes[ch.ParentID]; parent != nil {
				parent.visibleThreadCount--
			}
		}
	}
	ct.invalidateJSON()
}

func (ct *channelTree) update(id uuid.UUID, ch *model.Channel) {
	n, ok := ct.nodes[id]
	if !ok {
		panic("assert !ok = false")
	}

	n.topic = ch.Topic
	n.archived = !ch.IsVisible
	n.force = ch.IsForced
	n.updaterID = ch.UpdaterID
	n.updatedAt = ch.UpdatedAt
}

func (ct *channelTree) recalculatePath(n *channelNode) {
	if n.parent == nil {
		ct.paths[n.id] = n.name
	} else {
		ct.paths[n.id] = ct.paths[n.parent.id] + "/" + n.name
	}
	for _, c := range n.children {
		ct.recalculatePath(c)
	}
}

func (ct *channelTree) invalidateJSON() {
	ct.visibleThreadsJSON = nil
	ct.allThreadsJSON = nil
}

func (ct *channelTree) generateJSON(includeArchivedThreads bool) json.RawMessage {
	ids := make([]uuid.UUID, 0, len(ct.nodes))
	for id := range ct.nodes {
		ids = append(ids, id)
	}
	slices.SortFunc(ids, compareChannelIDs)

	entries := make([]channelJSON, len(ids))
	for i, id := range ids {
		entries[i] = ct.nodes[id].jsonEntry()
		if includeArchivedThreads {
			entries[i].ThreadCount = ct.nodes[id].totalThreadCount
		}
	}
	return marshalChannelEntries(entries)
}

func compareChannelIDs(a, b uuid.UUID) int {
	return slices.Compare(a[:], b[:])
}

func marshalChannelEntries(entries []channelJSON) json.RawMessage {
	data, err := jsonutil.Marshal(entries)
	if err != nil {
		panic(err)
	}
	return data
}

func (ct *channelTree) lookupModel(id uuid.UUID) (*model.Channel, error) {
	ct.mu.RLock()
	defer ct.mu.RUnlock()
	return ct.getModel(id)
}

func (ct *channelTree) getModel(id uuid.UUID) (*model.Channel, error) {
	n, ok := ct.nodes[id]
	if !ok {
		return nil, ErrChannelNotFound
	}
	return n.convertToModel(), nil
}

func (ct *channelTree) getDescendantIDs(id uuid.UUID) []uuid.UUID {
	if id == uuid.Nil {
		var res []uuid.UUID
		for cid, c := range ct.roots {
			res = append(res, cid)
			res = append(res, c.getDescendantIDs()...)
		}
		return res
	}
	if n, ok := ct.nodes[id]; ok {
		return n.getDescendantIDs()
	}
	return []uuid.UUID{}
}

func (ct *channelTree) getAscendantIDs(id uuid.UUID) []uuid.UUID {
	if n, ok := ct.nodes[id]; ok {
		return n.getAscendantIDs()
	}
	return []uuid.UUID{}
}

func (ct *channelTree) getChannelDepth(id uuid.UUID) int {
	if n, ok := ct.nodes[id]; ok {
		return n.getChannelDepth()
	}
	return 0
}

func (ct *channelTree) isChildPresent(name string, parent uuid.UUID) bool {
	name = strings.ToLower(name)
	if parent == uuid.Nil {
		for _, n := range ct.roots {
			if strings.ToLower(n.name) == name {
				return true
			}
		}
		return false
	}
	if n, ok := ct.nodes[parent]; ok {
		for _, n := range n.children {
			if strings.ToLower(n.name) == name {
				return true
			}
		}
	}
	return false
}

// channelPath 指定したチャンネルのパスを取得する
func (ct *channelTree) channelPath(id uuid.UUID) string {
	ct.mu.RLock()
	defer ct.mu.RUnlock()
	return ct.paths[id]
}

// contains 指定したIDのチャンネルが存在するかどうかを取得する
func (ct *channelTree) contains(id uuid.UUID) bool {
	ct.mu.RLock()
	defer ct.mu.RUnlock()
	return ct.isChannelPresent(id)
}

func (ct *channelTree) isChannelPresent(id uuid.UUID) bool {
	return ct.nodes[id] != nil
}

func (ct *channelTree) getChannelIDFromPath(path string) uuid.UUID {
	var (
		id       = uuid.Nil
		children = ct.roots
	)
LevelFor:
	for _, name := range strings.Split(strings.ToLower(path), "/") {
		for cid, n := range children {
			if strings.ToLower(n.name) == name {
				id = cid
				children = n.children
				continue LevelFor
			}
		}
		return uuid.Nil
	}
	return id
}

func (ct *channelTree) isArchivedChannel(id uuid.UUID) bool {
	n, ok := ct.nodes[id]
	if !ok {
		return false
	}
	return n.archived
}

func (ct *channelTree) cachedJSON(includeArchivedThreads bool) json.RawMessage {
	cached := &ct.visibleThreadsJSON
	if includeArchivedThreads {
		cached = &ct.allThreadsJSON
	}
	ct.mu.RLock()
	data := *cached
	ct.mu.RUnlock()
	if data != nil {
		return data
	}

	ct.mu.Lock()
	defer ct.mu.Unlock()
	if *cached == nil {
		*cached = ct.generateJSON(includeArchivedThreads)
	}
	return *cached
}
