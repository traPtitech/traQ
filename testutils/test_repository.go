package testutils

import (
	"context"
	"encoding/base64"
	"encoding/hex"
	"math"
	"sort"
	"sync"
	"time"
	"unicode/utf8"

	"gorm.io/gorm"

	random2 "github.com/traPtitech/traQ/utils/random"

	"github.com/gofrs/uuid"

	"github.com/traPtitech/traQ/model"
	"github.com/traPtitech/traQ/repository"
	"github.com/traPtitech/traQ/service/rbac/role"
	"github.com/traPtitech/traQ/utils"
	"github.com/traPtitech/traQ/utils/optional"
	"github.com/traPtitech/traQ/utils/set"
	"github.com/traPtitech/traQ/utils/validator"
)

type TestRepository struct {
	EmptyTestRepository
	Users                     map[uuid.UUID]model.User
	UsersLock                 sync.RWMutex
	UserGroups                map[uuid.UUID]model.UserGroup
	UserGroupsLock            sync.RWMutex
	UserGroupMembers          map[uuid.UUID]map[uuid.UUID]bool
	UserGroupMembersLock      sync.RWMutex
	UserGroupAdmins           map[uuid.UUID]map[uuid.UUID]bool
	UserGroupAdminsLock       sync.RWMutex
	Tags                      map[uuid.UUID]model.Tag
	TagsLock                  sync.RWMutex
	UserTags                  map[uuid.UUID]map[uuid.UUID]model.UsersTag
	UserTagsLock              sync.RWMutex
	Channels                  map[uuid.UUID]model.Channel
	ChannelsLock              sync.RWMutex
	ChannelSubscribes         map[uuid.UUID]map[uuid.UUID]model.ChannelSubscribeLevel
	ChannelSubscribesLock     sync.RWMutex
	PrivateChannelMembers     map[uuid.UUID]map[uuid.UUID]bool
	PrivateChannelMembersLock sync.RWMutex
	Messages                  map[uuid.UUID]model.Message
	deletedMessages           map[uuid.UUID]model.Message
	MessagesLock              sync.RWMutex
	MessageUnreads            map[uuid.UUID]map[uuid.UUID]bool
	MessageUnreadsLock        sync.RWMutex
	Stars                     map[uuid.UUID]map[uuid.UUID]bool
	StarsLock                 sync.RWMutex
	Files                     map[uuid.UUID]model.FileMeta
	FilesLock                 sync.RWMutex
	FilesACL                  map[uuid.UUID]map[uuid.UUID]bool
	FilesACLLock              sync.RWMutex
	Webhooks                  map[uuid.UUID]model.WebhookBot
	WebhooksLock              sync.RWMutex
	OgpCache                  map[int]model.OgpCache
	OgpCacheLock              sync.RWMutex
}

func (repo *TestRepository) GetPublicChannels(_ context.Context) ([]*model.Channel, error) {
	repo.ChannelsLock.RLock()
	defer repo.ChannelsLock.RUnlock()
	result := make([]*model.Channel, 0)
	for _, c := range repo.Channels {
		if c.IsPublic() {
			c := c
			result = append(result, &c)
		}
	}
	return result, nil
}

func NewTestRepository() *TestRepository {
	r := &TestRepository{
		Users:                 map[uuid.UUID]model.User{},
		UserGroups:            map[uuid.UUID]model.UserGroup{},
		UserGroupMembers:      map[uuid.UUID]map[uuid.UUID]bool{},
		UserGroupAdmins:       map[uuid.UUID]map[uuid.UUID]bool{},
		Tags:                  map[uuid.UUID]model.Tag{},
		UserTags:              map[uuid.UUID]map[uuid.UUID]model.UsersTag{},
		Channels:              map[uuid.UUID]model.Channel{},
		ChannelSubscribes:     map[uuid.UUID]map[uuid.UUID]model.ChannelSubscribeLevel{},
		PrivateChannelMembers: map[uuid.UUID]map[uuid.UUID]bool{},
		Messages:              map[uuid.UUID]model.Message{},
		deletedMessages:       map[uuid.UUID]model.Message{},
		MessageUnreads:        map[uuid.UUID]map[uuid.UUID]bool{},
		Stars:                 map[uuid.UUID]map[uuid.UUID]bool{},
		Files:                 map[uuid.UUID]model.FileMeta{},
		FilesACL:              map[uuid.UUID]map[uuid.UUID]bool{},
		Webhooks:              map[uuid.UUID]model.WebhookBot{},
		OgpCache:              map[int]model.OgpCache{},
	}
	_, _ = r.CreateUser(context.Background(), repository.CreateUserArgs{Name: "traq", Password: "traq", Role: role.Admin})
	return r
}

func (repo *TestRepository) CreateUser(_ context.Context, args repository.CreateUserArgs) (*model.User, error) {
	repo.UsersLock.Lock()
	defer repo.UsersLock.Unlock()

	uid := uuid.Must(uuid.NewV7())
	user := model.User{
		ID:          uid,
		Name:        args.Name,
		DisplayName: args.DisplayName,
		Icon:        args.IconFileID,
		Status:      model.UserAccountStatusActive,
		Bot:         false,
		Role:        args.Role,
		CreatedAt:   time.Now(),
		UpdatedAt:   time.Now(),
		Profile: &model.UserProfile{
			UserID:    uid,
			UpdatedAt: time.Now(),
		},
	}

	if len(args.Password) > 0 {
		salt := random2.Salt()
		user.Password = hex.EncodeToString(utils.HashPassword(args.Password, salt))
		user.Salt = hex.EncodeToString(salt)
	}

	if args.ExternalLogin != nil {
		panic("implement me")
	}

	for _, v := range repo.Users {
		if v.Name == user.Name {
			return nil, repository.ErrAlreadyExists
		}
	}

	repo.Users[user.ID] = user
	return &user, nil
}

func (repo *TestRepository) GetUser(_ context.Context, id uuid.UUID, _ bool) (model.UserInfo, error) {
	repo.UsersLock.RLock()
	u, ok := repo.Users[id]
	repo.UsersLock.RUnlock()
	if !ok {
		return nil, repository.ErrNotFound
	}
	return &u, nil
}

func (repo *TestRepository) GetUserByName(_ context.Context, name string, _ bool) (model.UserInfo, error) {
	repo.UsersLock.RLock()
	defer repo.UsersLock.RUnlock()
	for _, u := range repo.Users {
		u := u
		if u.Name == name {
			return &u, nil
		}
	}
	return nil, repository.ErrNotFound
}

func (repo *TestRepository) GetUsers(_ context.Context, query repository.UsersQuery) ([]model.UserInfo, error) {
	result := make([]model.UserInfo, 0, len(repo.Users))
	repo.UsersLock.RLock()
	repo.PrivateChannelMembersLock.RLock()
	repo.UserGroupMembersLock.RLock()
	for _, u := range repo.Users {
		if query.Name.Valid {
			if u.Name != query.Name.V {
				continue
			}
		}
		if query.IsBot.Valid {
			if u.Bot != query.IsBot.V {
				continue
			}
		}
		if query.IsActive.Valid {
			if query.IsActive.V {
				if u.Status != model.UserAccountStatusActive {
					continue
				}
			} else {
				if u.Status == model.UserAccountStatusActive {
					continue
				}
			}
		}
		if query.IsCMemberOf.Valid {
			arr, ok := repo.PrivateChannelMembers[query.IsCMemberOf.V]
			if !ok || !arr[u.ID] {
				continue
			}
		}
		if query.IsGMemberOf.Valid {
			arr, ok := repo.UserGroupMembers[query.IsGMemberOf.V]
			if !ok || !arr[u.ID] {
				continue
			}
		}
		u := u
		result = append(result, &u)
	}
	repo.UserGroupMembersLock.RUnlock()
	repo.PrivateChannelMembersLock.RUnlock()
	repo.UsersLock.RUnlock()
	return result, nil
}

func (repo *TestRepository) GetUserIDs(_ context.Context, query repository.UsersQuery) ([]uuid.UUID, error) {
	ids := make([]uuid.UUID, 0)
	repo.UsersLock.RLock()
	repo.PrivateChannelMembersLock.RLock()
	repo.UserGroupMembersLock.RLock()
	for _, v := range repo.Users {
		if query.Name.Valid {
			if v.Name != query.Name.V {
				continue
			}
		}
		if query.IsBot.Valid {
			if v.Bot != query.IsBot.V {
				continue
			}
		}
		if query.IsActive.Valid {
			if query.IsActive.V {
				if v.Status != model.UserAccountStatusActive {
					continue
				}
			} else {
				if v.Status == model.UserAccountStatusActive {
					continue
				}
			}
		}
		if query.IsCMemberOf.Valid {
			arr, ok := repo.PrivateChannelMembers[query.IsCMemberOf.V]
			if !ok || !arr[v.ID] {
				continue
			}
		}
		if query.IsGMemberOf.Valid {
			arr, ok := repo.UserGroupMembers[query.IsGMemberOf.V]
			if !ok || !arr[v.ID] {
				continue
			}
		}
		ids = append(ids, v.ID)
	}
	repo.UserGroupMembersLock.RUnlock()
	repo.PrivateChannelMembersLock.RUnlock()
	repo.UsersLock.RUnlock()
	return ids, nil
}

func (repo *TestRepository) UserExists(_ context.Context, id uuid.UUID) (bool, error) {
	repo.UsersLock.RLock()
	_, ok := repo.Users[id]
	repo.UsersLock.RUnlock()
	return ok, nil
}

func (repo *TestRepository) UpdateUser(_ context.Context, id uuid.UUID, args repository.UpdateUserArgs) (*model.User, error) {
	if id == uuid.Nil {
		return nil, repository.ErrNilID
	}
	repo.UsersLock.Lock()
	defer repo.UsersLock.Unlock()

	u, ok := repo.Users[id]
	if !ok {
		return nil, repository.ErrNotFound
	}

	if args.DisplayName.Valid {
		if utf8.RuneCountInString(args.DisplayName.V) > 64 {
			return nil, repository.ArgError("args.DisplayName", "DisplayName must be shorter than 64 characters")
		}
		u.DisplayName = args.DisplayName.V
		u.UpdatedAt = time.Now()
	}
	if args.Password.Valid {
		salt := random2.Salt()
		hashed := utils.HashPassword(args.Password.V, salt)
		u.Salt = hex.EncodeToString(salt)
		u.Password = hex.EncodeToString(hashed)
		u.UpdatedAt = time.Now()
	}
	if args.TwitterID.Valid {
		if len(args.TwitterID.V) > 0 && !validator.TwitterIDRegex.MatchString(args.TwitterID.V) {
			return nil, repository.ArgError("args.TwitterID", "invalid TwitterID")
		}
		u.Profile.TwitterID = args.TwitterID.V
		u.Profile.UpdatedAt = time.Now()
	}
	if args.Role.Valid {
		u.Role = args.Role.V
		u.UpdatedAt = time.Now()
	}
	if args.IconFileID.Valid {
		u.Icon = args.IconFileID.V
		u.UpdatedAt = time.Now()
	}
	if args.LastOnline.Valid {
		u.Profile.LastOnline = args.LastOnline
		u.Profile.UpdatedAt = time.Now()
	}

	repo.Users[id] = u
	return &u, nil
}

func (repo *TestRepository) InvalidateUserCache(uuid.UUID) {}

func (repo *TestRepository) CreateUserGroup(_ context.Context, name, description, gType string, adminID, iconFileID uuid.UUID) (*model.UserGroup, error) {
	g := model.UserGroup{
		ID:          uuid.Must(uuid.NewV7()),
		Name:        name,
		Description: description,
		Icon:        iconFileID,
		Type:        gType,
		CreatedAt:   time.Now(),
		UpdatedAt:   time.Now(),
	}

	repo.UserGroupsLock.Lock()
	repo.UserGroupAdminsLock.Lock()
	defer repo.UserGroupsLock.Unlock()
	defer repo.UserGroupAdminsLock.Unlock()

	// 名前チェック
	if len(g.Name) == 0 || utf8.RuneCountInString(g.Name) > 30 {
		return nil, repository.ArgError("name", "Name must be non-empty and shorter than 31 characters")
	}
	// タイプチェック
	if utf8.RuneCountInString(g.Type) > 30 {
		return nil, repository.ArgError("Type", "Type must be shorter than 31 characters")
	}

	for _, v := range repo.UserGroups {
		if v.Name == name {
			return nil, repository.ErrAlreadyExists
		}
	}
	repo.UserGroups[g.ID] = g
	repo.UserGroupAdmins[g.ID] = make(map[uuid.UUID]bool)
	repo.UserGroupAdmins[g.ID][adminID] = true
	g.Members = make([]*model.UserGroupMember, 0)
	g.Admins = []*model.UserGroupAdmin{{GroupID: g.ID, UserID: adminID}}
	return &g, nil
}

func (repo *TestRepository) UpdateUserGroup(_ context.Context, id uuid.UUID, args repository.UpdateUserGroupArgs) (bool, error) {
	if id == uuid.Nil {
		return false, repository.ErrNilID
	}

	repo.UserGroupsLock.Lock()
	repo.UsersLock.RLock()
	defer repo.UserGroupsLock.Unlock()
	defer repo.UsersLock.RUnlock()
	g, ok := repo.UserGroups[id]
	if !ok {
		return false, repository.ErrNotFound
	}
	changed := false
	if args.Name.Valid {
		if len(args.Name.V) == 0 || utf8.RuneCountInString(args.Name.V) > 30 {
			return false, repository.ArgError("args.Name", "Name must be non-empty and shorter than 31 characters")
		}

		for _, v := range repo.UserGroups {
			if v.ID != id && v.Name == args.Name.V {
				return false, repository.ErrAlreadyExists
			}
		}
		g.Name = args.Name.V
		changed = true
	}
	if args.Description.Valid {
		g.Description = args.Description.V
		changed = true
	}
	if args.Type.Valid {
		if utf8.RuneCountInString(args.Type.V) > 30 {
			return false, repository.ArgError("args.Type", "Type must be shorter than 31 characters")
		}
		g.Type = args.Type.V
		changed = true
	}

	if args.Icon.Valid {
		g.Icon = args.Icon.V
		changed = true
	}
	if changed {
		g.UpdatedAt = time.Now()
		repo.UserGroups[id] = g
	}
	return changed, nil
}

func (repo *TestRepository) DeleteUserGroup(_ context.Context, id uuid.UUID) error {
	if id == uuid.Nil {
		return repository.ErrNilID
	}
	repo.UserGroupsLock.Lock()
	defer repo.UserGroupsLock.Unlock()
	repo.UserGroupMembersLock.Lock()
	defer repo.UserGroupMembersLock.Unlock()
	repo.UserGroupAdminsLock.Lock()
	defer repo.UserGroupAdminsLock.Unlock()
	if _, ok := repo.UserGroups[id]; !ok {
		return repository.ErrNotFound
	}
	delete(repo.UserGroups, id)
	delete(repo.UserGroupMembers, id)
	delete(repo.UserGroupAdmins, id)
	return nil
}

func (repo *TestRepository) GetUserGroup(_ context.Context, id uuid.UUID) (*model.UserGroup, error) {
	if id == uuid.Nil {
		return nil, repository.ErrNotFound
	}
	repo.UserGroupsLock.RLock()
	repo.UserGroupAdminsLock.Lock()
	repo.UserGroupMembersLock.Lock()
	defer repo.UserGroupsLock.RUnlock()
	defer repo.UserGroupAdminsLock.Unlock()
	defer repo.UserGroupMembersLock.Unlock()
	g, ok := repo.UserGroups[id]
	if !ok {
		return nil, repository.ErrNotFound
	}
	members := repo.UserGroupMembers[id]
	for u := range members {
		g.Members = append(g.Members, &model.UserGroupMember{GroupID: g.ID, UserID: u})
	}
	admins := repo.UserGroupAdmins[id]
	for u := range admins {
		g.Admins = append(g.Admins, &model.UserGroupAdmin{GroupID: g.ID, UserID: u})
	}
	return &g, nil
}

func (repo *TestRepository) GetUserGroupMemberIDs(_ context.Context, groupIDs []uuid.UUID) (map[uuid.UUID][]uuid.UUID, error) {
	repo.UserGroupsLock.RLock()
	repo.UserGroupMembersLock.RLock()
	defer repo.UserGroupsLock.RUnlock()
	defer repo.UserGroupMembersLock.RUnlock()

	members := make(map[uuid.UUID][]uuid.UUID)
	for _, id := range groupIDs {
		group, ok := repo.UserGroups[id]
		if !ok {
			continue
		}
		ids := make([]uuid.UUID, 0, len(group.Members)+len(repo.UserGroupMembers[id]))
		for _, member := range group.Members {
			ids = append(ids, member.UserID)
		}
		for userID := range repo.UserGroupMembers[id] {
			ids = append(ids, userID)
		}
		members[id] = ids
	}
	return members, nil
}

func (repo *TestRepository) GetUserGroupByName(_ context.Context, name string) (*model.UserGroup, error) {
	if len(name) == 0 {
		return nil, repository.ErrNotFound
	}
	repo.UserGroupsLock.RLock()
	repo.UserGroupAdminsLock.Lock()
	repo.UserGroupMembersLock.Lock()
	defer repo.UserGroupsLock.RUnlock()
	defer repo.UserGroupAdminsLock.Unlock()
	defer repo.UserGroupMembersLock.Unlock()
	for _, v := range repo.UserGroups {
		if v.Name == name {
			members := repo.UserGroupMembers[v.ID]
			for u := range members {
				v.Members = append(v.Members, &model.UserGroupMember{GroupID: v.ID, UserID: u})
			}
			admins := repo.UserGroupAdmins[v.ID]
			for u := range admins {
				v.Admins = append(v.Admins, &model.UserGroupAdmin{GroupID: v.ID, UserID: u})
			}
			return &v, nil
		}
	}
	return nil, repository.ErrNotFound
}

func (repo *TestRepository) GetUserBelongingGroupIDs(_ context.Context, userID uuid.UUID) ([]uuid.UUID, error) {
	groups := make([]uuid.UUID, 0)
	if userID == uuid.Nil {
		return groups, nil
	}
	repo.UserGroupMembersLock.RLock()
	for gid, users := range repo.UserGroupMembers {
		for uid := range users {
			if uid == userID {
				groups = append(groups, gid)
				break
			}
		}
	}
	repo.UserGroupMembersLock.RUnlock()
	return groups, nil
}

func (repo *TestRepository) GetAllUserGroups(_ context.Context) ([]*model.UserGroup, error) {
	groups := make([]*model.UserGroup, 0)
	repo.UserGroupsLock.RLock()
	repo.UserGroupAdminsLock.Lock()
	repo.UserGroupMembersLock.Lock()
	for _, v := range repo.UserGroups {
		v := v
		members := repo.UserGroupMembers[v.ID]
		for u := range members {
			v.Members = append(v.Members, &model.UserGroupMember{GroupID: v.ID, UserID: u})
		}
		admins := repo.UserGroupAdmins[v.ID]
		for u := range admins {
			v.Admins = append(v.Admins, &model.UserGroupAdmin{GroupID: v.ID, UserID: u})
		}
		groups = append(groups, &v)
	}
	repo.UserGroupMembersLock.Unlock()
	repo.UserGroupAdminsLock.Unlock()
	repo.UserGroupsLock.RUnlock()
	return groups, nil
}

func (repo *TestRepository) GetUserGroupsWithoutIcon(_ context.Context) ([]*model.UserGroup, error) {
	repo.UserGroupsLock.RLock()
	defer repo.UserGroupsLock.RUnlock()
	var groups []*model.UserGroup
	for _, group := range repo.UserGroups {
		if group.Icon == uuid.Nil {
			groups = append(groups, &group)
		}
	}
	return groups, nil
}

func (repo *TestRepository) AddUserToGroup(_ context.Context, userID, groupID uuid.UUID, _ string) (bool, error) {
	if userID == uuid.Nil || groupID == uuid.Nil {
		return false, repository.ErrNilID
	}
	repo.UserGroupsLock.Lock()
	defer repo.UserGroupsLock.Unlock()
	repo.UserGroupMembersLock.Lock()
	defer repo.UserGroupMembersLock.Unlock()
	g, ok := repo.UserGroups[groupID]
	if !ok {
		return false, repository.ErrNotFound
	}
	users, ok := repo.UserGroupMembers[groupID]
	if !ok {
		users = make(map[uuid.UUID]bool)
		repo.UserGroupMembers[groupID] = users
	}
	if !users[userID] {
		users[userID] = true
		g.UpdatedAt = time.Now()
		repo.UserGroups[groupID] = g
		return true, nil
	}
	return false, nil
}

func (repo *TestRepository) AddUsersToGroup(ctx context.Context, users []model.UserGroupMember, groupID uuid.UUID) (*model.UserGroup, error) {
	before, err := repo.GetUserGroup(ctx, groupID)
	if err != nil {
		return nil, err
	}
	for _, user := range users {
		if _, err := repo.AddUserToGroup(ctx, user.UserID, groupID, user.Role); err != nil {
			return nil, err
		}
	}
	return before, nil
}

func (repo *TestRepository) RemoveUsersFromGroup(_ context.Context, groupID uuid.UUID) ([]model.UserGroupMember, error) {
	if groupID == uuid.Nil {
		return nil, repository.ErrNilID
	}
	repo.UserGroupMembersLock.Lock()
	defer repo.UserGroupMembersLock.Unlock()
	var removed []model.UserGroupMember
	for id := range repo.UserGroupMembers[groupID] {
		removed = append(removed, model.UserGroupMember{GroupID: groupID, UserID: id})
	}
	delete(repo.UserGroupMembers, groupID)
	return removed, nil
}

func (repo *TestRepository) RemoveUserFromGroup(_ context.Context, userID, groupID uuid.UUID) (bool, error) {
	if userID == uuid.Nil || groupID == uuid.Nil {
		return false, repository.ErrNilID
	}
	repo.UserGroupsLock.Lock()
	defer repo.UserGroupsLock.Unlock()
	repo.UserGroupMembersLock.Lock()
	defer repo.UserGroupMembersLock.Unlock()
	g, ok := repo.UserGroups[groupID]
	if !ok {
		return false, repository.ErrNotFound
	}

	users, ok := repo.UserGroupMembers[groupID]
	if ok && users[userID] {
		delete(users, userID)
		g.UpdatedAt = time.Now()
		repo.UserGroups[groupID] = g
		return true, nil
	}
	return false, nil
}

func (repo *TestRepository) AddUserToGroupAdmin(_ context.Context, userID, groupID uuid.UUID) (bool, error) {
	if userID == uuid.Nil || groupID == uuid.Nil {
		return false, repository.ErrNilID
	}
	repo.UserGroupsLock.Lock()
	defer repo.UserGroupsLock.Unlock()
	repo.UserGroupAdminsLock.Lock()
	defer repo.UserGroupAdminsLock.Unlock()
	g, ok := repo.UserGroups[groupID]
	if !ok {
		return false, repository.ErrNotFound
	}
	users := repo.UserGroupAdmins[groupID]
	if !users[userID] {
		users[userID] = true
		g.UpdatedAt = time.Now()
		repo.UserGroups[groupID] = g
		return true, nil
	}
	return false, nil
}

func (repo *TestRepository) RemoveUserFromGroupAdmin(_ context.Context, userID, groupID uuid.UUID) (bool, error) {
	if userID == uuid.Nil || groupID == uuid.Nil {
		return false, repository.ErrNilID
	}
	repo.UserGroupsLock.Lock()
	defer repo.UserGroupsLock.Unlock()
	repo.UserGroupAdminsLock.Lock()
	defer repo.UserGroupAdminsLock.Unlock()
	g, ok := repo.UserGroups[groupID]
	if !ok {
		return false, repository.ErrNotFound
	}

	users, ok := repo.UserGroupAdmins[groupID]
	if ok && users[userID] {
		if len(users) <= 1 {
			return false, repository.ErrForbidden
		}
		delete(users, userID)
		g.UpdatedAt = time.Now()
		repo.UserGroups[groupID] = g
		return true, nil
	}
	return false, nil
}

func (repo *TestRepository) GetTagByID(_ context.Context, id uuid.UUID) (*model.Tag, error) {
	repo.TagsLock.RLock()
	t, ok := repo.Tags[id]
	repo.TagsLock.RUnlock()
	if !ok {
		return nil, repository.ErrNotFound
	}
	return &t, nil
}

func (repo *TestRepository) GetOrCreateTag(_ context.Context, name string) (*model.Tag, error) {
	if len(name) == 0 {
		return nil, repository.ErrNotFound
	}
	if utf8.RuneCountInString(name) > 30 {
		return nil, repository.ArgError("name", "tag must be non-empty and shorter than 31 characters")
	}
	repo.TagsLock.Lock()
	defer repo.TagsLock.Unlock()
	for _, t := range repo.Tags {
		if t.Name == name {
			return &t, nil
		}
	}
	t := model.Tag{
		ID:        uuid.Must(uuid.NewV7()),
		Name:      name,
		CreatedAt: time.Now(),
		UpdatedAt: time.Now(),
	}
	repo.Tags[t.ID] = t
	return &t, nil
}

func (repo *TestRepository) AddUserTag(_ context.Context, userID, tagID uuid.UUID) error {
	if userID == uuid.Nil || tagID == uuid.Nil {
		return repository.ErrNilID
	}
	ut := model.UsersTag{
		UserID:    userID,
		TagID:     tagID,
		CreatedAt: time.Now(),
		UpdatedAt: time.Now(),
	}
	repo.UserTagsLock.Lock()
	defer repo.UserTagsLock.Unlock()
	tags, ok := repo.UserTags[userID]
	if !ok {
		tags = make(map[uuid.UUID]model.UsersTag)
		repo.UserTags[userID] = tags
	}
	if _, ok := tags[tagID]; ok {
		return repository.ErrAlreadyExists
	}
	tags[tagID] = ut
	return nil
}

func (repo *TestRepository) ChangeUserTagLock(_ context.Context, userID, tagID uuid.UUID, locked bool) error {
	if userID == uuid.Nil || tagID == uuid.Nil {
		return repository.ErrNilID
	}
	repo.UserTagsLock.Lock()
	defer repo.UserTagsLock.Unlock()
	for id, tag := range repo.UserTags[userID] {
		if id == tagID {
			tag.IsLocked = locked
			tag.UpdatedAt = time.Now()
			repo.UserTags[userID][tagID] = tag
			return nil
		}
	}
	return repository.ErrNotFound
}

func (repo *TestRepository) DeleteUserTag(_ context.Context, userID, tagID uuid.UUID) (bool, error) {
	if userID == uuid.Nil || tagID == uuid.Nil {
		return false, repository.ErrNilID
	}
	repo.UserTagsLock.Lock()
	defer repo.UserTagsLock.Unlock()
	tags := repo.UserTags[userID]
	_, ok := tags[tagID]
	delete(tags, tagID)
	return ok, nil
}

func (repo *TestRepository) GetUserTagForUpdate(ctx context.Context, userID, tagID uuid.UUID) (model.UserTag, error) {
	return repo.GetUserTag(ctx, userID, tagID)
}

func (repo *TestRepository) GetUserTag(_ context.Context, userID, tagID uuid.UUID) (model.UserTag, error) {
	repo.UserTagsLock.RLock()
	defer repo.UserTagsLock.RUnlock()
	tags, ok := repo.UserTags[userID]
	if !ok {
		return nil, repository.ErrNotFound
	}
	ut, ok := tags[tagID]
	if !ok {
		return nil, repository.ErrNotFound
	}
	repo.TagsLock.RLock()
	ut.Tag = repo.Tags[ut.TagID]
	repo.TagsLock.RUnlock()
	return &ut, nil
}

func (repo *TestRepository) GetUserTagsByUserID(_ context.Context, userID uuid.UUID) ([]model.UserTag, error) {
	tags := make([]model.UserTag, 0)
	repo.UserTagsLock.RLock()
	for tid, ut := range repo.UserTags[userID] {
		ut := ut
		repo.TagsLock.RLock()
		ut.Tag = repo.Tags[tid]
		repo.TagsLock.RUnlock()
		tags = append(tags, &ut)
	}
	repo.UserTagsLock.RUnlock()
	return tags, nil
}

func (repo *TestRepository) GetUserIDsByTagID(_ context.Context, tagID uuid.UUID) ([]uuid.UUID, error) {
	users := make([]uuid.UUID, 0)
	repo.UserTagsLock.RLock()
	for uid, tags := range repo.UserTags {
		if _, ok := tags[tagID]; ok {
			users = append(users, uid)
		}
	}
	repo.UserTagsLock.RUnlock()
	return users, nil
}

func (repo *TestRepository) CreateChannel(_ context.Context, ch model.Channel, _ set.UUID, channelType model.ChannelType) (*model.Channel, error) {
	ch.ID = uuid.Must(uuid.NewV7())
	ch.Type = channelType
	ch.CreatedAt = time.Now()
	ch.UpdatedAt = time.Now()
	ch.DeletedAt = gorm.DeletedAt{}
	repo.ChannelsLock.Lock()
	repo.Channels[ch.ID] = ch
	repo.ChannelsLock.Unlock()
	return &ch, nil
}

func (repo *TestRepository) UpdateChannel(_ context.Context, channelID uuid.UUID, args repository.UpdateChannelArgs) (*model.Channel, error) {
	if channelID == uuid.Nil {
		return nil, repository.ErrNilID
	}

	repo.ChannelsLock.Lock()
	defer repo.ChannelsLock.Unlock()
	ch, ok := repo.Channels[channelID]
	if !ok {
		return nil, repository.ErrNotFound
	}

	if args.Topic.Valid {
		ch.Topic = args.Topic.V
	}
	if args.Visibility.Valid {
		ch.IsVisible = args.Visibility.V
	}
	if args.ForcedNotification.Valid {
		ch.IsForced = args.ForcedNotification.V
	}
	if args.Name.Valid {
		ch.Name = args.Name.V
	}
	if args.Parent.Valid {
		ch.ParentID = args.Parent.V
	}

	ch.UpdatedAt = time.Now()
	ch.UpdaterID = args.UpdaterID
	repo.Channels[channelID] = ch
	return &ch, nil
}

func (repo *TestRepository) GetChannel(_ context.Context, channelID uuid.UUID) (*model.Channel, error) {
	repo.ChannelsLock.RLock()
	ch, ok := repo.Channels[channelID]
	repo.ChannelsLock.RUnlock()
	if !ok {
		return nil, repository.ErrNotFound
	}
	return &ch, nil
}

func (repo *TestRepository) GetPrivateChannelMemberIDs(_ context.Context, channelID uuid.UUID) ([]uuid.UUID, error) {
	result := make([]uuid.UUID, 0)
	repo.PrivateChannelMembersLock.RLock()
	for uid := range repo.PrivateChannelMembers[channelID] {
		result = append(result, uid)
	}
	repo.PrivateChannelMembersLock.RUnlock()
	return result, nil
}

func (repo *TestRepository) ChangeChannelSubscription(_ context.Context, channelID uuid.UUID, args repository.ChangeChannelSubscriptionArgs) (on []uuid.UUID, off []uuid.UUID, err error) {
	if channelID == uuid.Nil {
		return nil, nil, repository.ErrNilID
	}
	repo.ChannelSubscribesLock.Lock()
	current, ok := repo.ChannelSubscribes[channelID]
	if !ok {
		current = make(map[uuid.UUID]model.ChannelSubscribeLevel)
		repo.ChannelSubscribes[channelID] = current
	}

	on = make([]uuid.UUID, 0)
	off = make([]uuid.UUID, 0)
	for uid, level := range args.Subscription {
		if cl := current[uid]; cl == level {
			continue // 既に同じ設定がされているのでスキップ
		}

		switch level {
		case model.ChannelSubscribeLevelNone:
			if _, ok := current[uid]; !ok {
				continue // 既にオフ
			}

			if args.KeepOffLevel {
				if cl := current[uid]; cl == model.ChannelSubscribeLevelMark {
					continue // 未読管理のみをキープしたままにする
				}
			}

			delete(current, uid)
			if current[uid] == model.ChannelSubscribeLevelMarkAndNotify {
				off = append(off, uid)
			}

		case model.ChannelSubscribeLevelMark:
			repo.UsersLock.RLock()
			_, ok := repo.Users[uid]
			repo.UsersLock.RUnlock()
			if !ok {
				continue
			}

			current[uid] = model.ChannelSubscribeLevelMark

		case model.ChannelSubscribeLevelMarkAndNotify:
			repo.UsersLock.RLock()
			_, ok := repo.Users[uid]
			repo.UsersLock.RUnlock()
			if !ok {
				continue
			}

			current[uid] = model.ChannelSubscribeLevelMarkAndNotify
			on = append(on, uid)

		}
	}

	repo.ChannelSubscribesLock.Unlock()
	return on, off, nil
}

func (repo *TestRepository) GetChannelSubscriptions(_ context.Context, query repository.ChannelSubscriptionQuery) ([]*model.UserSubscribeChannel, error) {
	repo.ChannelSubscribesLock.Lock()
	result := make([]*model.UserSubscribeChannel, 0)

	for cid, users := range repo.ChannelSubscribes {
		if query.ChannelID.Valid && cid != query.ChannelID.V {
			continue
		}
		for uid, level := range users {
			if query.UserID.Valid && uid != query.UserID.V {
				continue
			}

			switch query.Level {
			case model.ChannelSubscribeLevelMark:
				if level != model.ChannelSubscribeLevelMark {
					continue
				}
			case model.ChannelSubscribeLevelMarkAndNotify:
				if level != model.ChannelSubscribeLevelMarkAndNotify {
					continue
				}
			default:
				if level != model.ChannelSubscribeLevelNone {
					continue
				}
			}

			result = append(result, &model.UserSubscribeChannel{
				ChannelID: cid,
				UserID:    uid,
				Mark:      level >= model.ChannelSubscribeLevelMark,
				Notify:    level >= model.ChannelSubscribeLevelMarkAndNotify,
			})
		}
	}

	repo.ChannelSubscribesLock.Unlock()
	return result, nil
}

func (repo *TestRepository) CreateMessage(_ context.Context, userID, channelID uuid.UUID, text string) (*model.Message, uuid.UUID, error) {
	if userID == uuid.Nil || channelID == uuid.Nil {
		return nil, uuid.Nil, repository.ErrNilID
	}

	m := &model.Message{
		ID:        uuid.Must(uuid.NewV7()),
		UserID:    userID,
		ChannelID: channelID,
		Text:      text,
		CreatedAt: time.Now(),
		UpdatedAt: time.Now(),
		Stamps:    make([]model.MessageStamp, 0),
	}

	repo.MessagesLock.Lock()
	repo.Messages[m.ID] = *m
	repo.MessagesLock.Unlock()
	return m, uuid.Nil, nil
}

func (repo *TestRepository) UpdateMessage(_ context.Context, messageID uuid.UUID, text string) (*model.Message, *model.Message, error) {
	if messageID == uuid.Nil {
		return nil, nil, repository.ErrNilID
	}

	repo.MessagesLock.Lock()
	defer repo.MessagesLock.Unlock()
	m, ok := repo.Messages[messageID]
	if !ok {
		return nil, nil, repository.ErrNotFound
	}
	before := m
	m.Text = text
	m.UpdatedAt = time.Now()
	repo.Messages[messageID] = m
	return &before, &m, nil
}

func (repo *TestRepository) DeleteMessage(_ context.Context, messageID uuid.UUID) (*model.Message, []*model.Unread, error) {
	if messageID == uuid.Nil {
		return nil, nil, repository.ErrNilID
	}

	repo.MessageUnreadsLock.Lock()
	defer repo.MessageUnreadsLock.Unlock()
	repo.MessagesLock.Lock()
	defer repo.MessagesLock.Unlock()
	msg, ok := repo.Messages[messageID]
	if !ok {
		return nil, nil, repository.ErrNotFound
	}

	var deleted []*model.Unread
	for userID, unreads := range repo.MessageUnreads {
		if noticeable, ok := unreads[messageID]; ok {
			deleted = append(deleted, &model.Unread{
				UserID: userID, ChannelID: msg.ChannelID, MessageID: messageID,
				Noticeable: noticeable, MessageCreatedAt: msg.CreatedAt,
			})
			delete(unreads, messageID)
		}
	}
	repo.deletedMessages[messageID] = msg
	delete(repo.Messages, messageID)
	return &msg, deleted, nil
}

func (repo *TestRepository) GetMessageByID(_ context.Context, messageID uuid.UUID) (*model.Message, error) {
	repo.MessagesLock.RLock()
	m, ok := repo.Messages[messageID]
	repo.MessagesLock.RUnlock()
	if !ok {
		return nil, repository.ErrNotFound
	}
	m.Stamps = make([]model.MessageStamp, 0)
	return &m, nil
}

func (repo *TestRepository) GetMessages(_ context.Context, query repository.MessagesQuery) (messages []*model.Message, more bool, err error) {
	tmp := make([]*model.Message, 0)

	repo.MessagesLock.RLock()
	if query.Channel != uuid.Nil {
		if query.User != uuid.Nil {
			for _, v := range repo.Messages {
				if v.ChannelID == query.Channel && v.UserID == query.User {
					v := v
					v.Stamps = make([]model.MessageStamp, 0)
					tmp = append(tmp, &v)
				}
			}
		} else {
			for _, v := range repo.Messages {
				if v.ChannelID == query.Channel {
					v := v
					v.Stamps = make([]model.MessageStamp, 0)
					tmp = append(tmp, &v)
				}
			}
		}
	} else if query.User != uuid.Nil {
		for _, v := range repo.Messages {
			if v.UserID == query.User {
				v := v
				v.Stamps = make([]model.MessageStamp, 0)
				tmp = append(tmp, &v)
			}
		}
	} else {
		for _, v := range repo.Messages {
			v := v
			v.Stamps = make([]model.MessageStamp, 0)
			tmp = append(tmp, &v)
		}
	}
	repo.MessagesLock.RUnlock()

	sort.Slice(tmp, func(i, j int) bool {
		return tmp[i].CreatedAt.After(tmp[j].CreatedAt)
	})

	if query.Since.Valid {
		var start int

		for start = 0; start < len(tmp); start++ {
			if query.Inclusive {
				if !tmp[start].CreatedAt.Before(query.Since.V) {
					break
				}
			} else {
				if tmp[start].CreatedAt.After(query.Since.V) {
					break
				}
			}
		}

		if start == len(tmp) {
			tmp = make([]*model.Message, 0)
		} else {
			tmp = tmp[start:]
		}
	}
	if query.Until.Valid {
		var end int

		for end = len(tmp) - 1; end >= 0; end-- {
			if query.Inclusive {
				if !tmp[end].CreatedAt.After(query.Until.V) {
					break
				}
			} else {
				if tmp[end].CreatedAt.Before(query.Until.V) {
					break
				}
			}
		}

		if end < 0 {
			tmp = make([]*model.Message, 0)
		} else {
			tmp = tmp[:end+1]
		}
	}

	if query.Offset < 0 {
		query.Offset = 0
	}

	if query.Limit <= 0 {
		query.Limit = math.MaxInt32
	}

	more = len(tmp) > query.Offset+query.Limit
	messages = make([]*model.Message, 0)
	for i := query.Offset; i < len(tmp) && i < query.Offset+query.Limit; i++ {
		messages = append(messages, tmp[i])
	}
	return
}

func (repo *TestRepository) GetUpdatedMessagesAfter(_ context.Context, after time.Time, limit int) (messages []*model.Message, more bool, err error) {
	tmp := make([]*model.Message, 0)

	repo.MessagesLock.RLock()
	for _, v := range repo.Messages {
		v := v
		if v.UpdatedAt.After(after) && !v.DeletedAt.Valid {
			tmp = append(tmp, &v)
		}
	}
	repo.MessagesLock.RUnlock()

	sort.Slice(tmp, func(i, j int) bool {
		return tmp[i].UpdatedAt.Before(tmp[j].UpdatedAt)
	})

	if len(tmp) > limit {
		more = true
		tmp = tmp[:limit]
	}

	messages = make([]*model.Message, 0, len(tmp))
	messages = append(messages, tmp...)
	return
}

func (repo *TestRepository) GetDeletedMessagesAfter(_ context.Context, after time.Time, limit int) (messages []*model.Message, more bool, err error) {
	tmp := make([]*model.Message, 0)

	repo.MessagesLock.RLock()
	for _, v := range repo.Messages {
		v := v
		if v.DeletedAt.Valid && v.DeletedAt.Time.After(after) {
			tmp = append(tmp, &v)
		}
	}
	repo.MessagesLock.RUnlock()

	sort.Slice(tmp, func(i, j int) bool {
		return tmp[i].DeletedAt.Time.Before(tmp[j].DeletedAt.Time)
	})

	if len(tmp) > limit {
		more = true
		tmp = tmp[:limit]
	}

	messages = make([]*model.Message, 0, len(tmp))
	messages = append(messages, tmp...)
	return
}

func (repo *TestRepository) SetMessageUnreads(_ context.Context, userNoticeableMap map[uuid.UUID]bool, messageID uuid.UUID) ([]*model.Unread, error) {
	if len(userNoticeableMap) == 0 {
		return nil, nil
	}
	if messageID == uuid.Nil {
		return nil, repository.ErrNilID
	}
	for userID := range userNoticeableMap {
		if userID == uuid.Nil {
			return nil, repository.ErrNilID
		}
	}

	repo.MessageUnreadsLock.Lock()
	defer repo.MessageUnreadsLock.Unlock()
	repo.MessagesLock.RLock()
	defer repo.MessagesLock.RUnlock()
	msg, ok := repo.Messages[messageID]
	if !ok {
		return nil, repository.ErrNotFound
	}
	var inserted []*model.Unread
	for userID, noticeable := range userNoticeableMap {
		mMap, ok := repo.MessageUnreads[userID]
		if !ok {
			mMap = make(map[uuid.UUID]bool)
		}
		if _, exists := mMap[messageID]; !exists {
			inserted = append(inserted, &model.Unread{
				UserID: userID, ChannelID: msg.ChannelID, MessageID: messageID,
				Noticeable: noticeable, MessageCreatedAt: msg.CreatedAt,
			})
		}
		mMap[messageID] = noticeable
		repo.MessageUnreads[userID] = mMap
	}
	return inserted, nil
}

func (repo *TestRepository) GetUnreadMessagesByUserID(_ context.Context, userID uuid.UUID) ([]*model.Message, error) {
	result := make([]*model.Message, 0)
	repo.MessageUnreadsLock.RLock()
	repo.MessagesLock.RLock()
	for uid, mMap := range repo.MessageUnreads {
		if uid != userID {
			continue
		}
		for mid := range mMap {
			m, ok := repo.Messages[mid]
			if ok {
				result = append(result, &m)
			}
		}
	}
	repo.MessagesLock.RUnlock()
	repo.MessageUnreadsLock.RUnlock()
	sort.Slice(result, func(i, j int) bool {
		return result[j].CreatedAt.After(result[i].CreatedAt)
	})
	return result, nil
}

func (repo *TestRepository) ReadChannel(_ context.Context, query repository.ReadChannelQuery) (count int, boundary optional.Of[repository.ReadBoundary], err error) {
	if query.ChannelID == uuid.Nil || query.UserID == uuid.Nil || (query.Until.Valid && query.Until.V == uuid.Nil) {
		return 0, boundary, repository.ErrNilID
	}

	repo.MessageUnreadsLock.Lock()
	defer repo.MessageUnreadsLock.Unlock()

	repo.MessagesLock.RLock()
	defer repo.MessagesLock.RUnlock()

	var until model.Message
	if query.Until.Valid {
		var ok bool
		until, ok = repo.Messages[query.Until.V]
		if !ok {
			until, ok = repo.deletedMessages[query.Until.V]
		}

		if !ok || until.ChannelID != query.ChannelID {
			return 0, boundary, repository.ErrNotFound
		}
		boundary = optional.From(repository.ReadBoundary{ID: until.ID, CreatedAt: until.CreatedAt})
	}

	unreads := repo.MessageUnreads[query.UserID]
	for id := range unreads {
		m, ok := repo.Messages[id]
		if !ok || m.ChannelID != query.ChannelID {
			continue
		}

		if !query.Until.Valid || m.CreatedAt.Before(until.CreatedAt) ||
			(m.CreatedAt.Equal(until.CreatedAt) && id.String() <= until.ID.String()) {
			delete(unreads, id)
			count++
		}
	}

	return count, boundary, nil
}

func (repo *TestRepository) AddStar(_ context.Context, userID, channelID uuid.UUID) error {
	if userID == uuid.Nil || channelID == uuid.Nil {
		return repository.ErrNilID
	}
	repo.StarsLock.Lock()
	chMap, ok := repo.Stars[userID]
	if !ok {
		chMap = make(map[uuid.UUID]bool)
	}
	chMap[channelID] = true
	repo.Stars[userID] = chMap
	repo.StarsLock.Unlock()
	return nil
}

func (repo *TestRepository) RemoveStar(_ context.Context, userID, channelID uuid.UUID) (bool, error) {
	if userID == uuid.Nil || channelID == uuid.Nil {
		return false, repository.ErrNilID
	}
	repo.StarsLock.Lock()
	defer repo.StarsLock.Unlock()
	chMap := repo.Stars[userID]
	_, removed := chMap[channelID]
	delete(chMap, channelID)
	return removed, nil
}

func (repo *TestRepository) GetStaredChannels(_ context.Context, userID uuid.UUID) ([]uuid.UUID, error) {
	repo.StarsLock.RLock()
	result := make([]uuid.UUID, 0)
	chMap, ok := repo.Stars[userID]
	if ok {
		for id := range chMap {
			result = append(result, id)
		}
	}
	repo.StarsLock.RUnlock()
	return result, nil
}

func (repo *TestRepository) GetFileMeta(_ context.Context, fileID uuid.UUID) (*model.FileMeta, error) {
	if fileID == uuid.Nil {
		return nil, repository.ErrNotFound
	}
	repo.FilesLock.RLock()
	meta, ok := repo.Files[fileID]
	repo.FilesLock.RUnlock()
	if !ok {
		return nil, repository.ErrNotFound
	}
	return &meta, nil
}

func (repo *TestRepository) DeleteFileMeta(_ context.Context, fileID uuid.UUID) error {
	if fileID == uuid.Nil {
		return repository.ErrNilID
	}
	repo.FilesLock.Lock()
	defer repo.FilesLock.Unlock()
	delete(repo.Files, fileID)
	return nil
}

func (repo *TestRepository) SaveFileMeta(_ context.Context, meta *model.FileMeta, acl []*model.FileACLEntry) error {
	repo.FilesLock.Lock()
	repo.FilesACLLock.Lock()
	meta.CreatedAt = time.Now()
	repo.Files[meta.ID] = *meta
	acls := repo.FilesACL[meta.ID]
	if acls == nil {
		acls = map[uuid.UUID]bool{}
		repo.FilesACL[meta.ID] = acls
	}
	for _, entry := range acl {
		acls[entry.UserID] = entry.Allow
	}
	repo.FilesACLLock.Unlock()
	repo.FilesLock.Unlock()
	return nil
}

func (repo *TestRepository) IsFileAccessible(_ context.Context, fileID, userID uuid.UUID) (bool, error) {
	var allow bool
	repo.FilesACLLock.RLock()
	defer repo.FilesACLLock.RUnlock()
	for uid, a := range repo.FilesACL[fileID] {
		if uid == uuid.Nil || uid == userID {
			if a {
				allow = true
			} else {
				return false, nil
			}
		}
	}
	return allow, nil
}

func (repo *TestRepository) CreateWebhook(_ context.Context, name, description string, channelID, iconFileID, creatorID uuid.UUID, secret string) (*model.WebhookBot, error) {
	if len(name) == 0 || utf8.RuneCountInString(name) > 32 {
		return nil, repository.ArgError("name", "Name must be non-empty and shorter than 33 characters")
	}
	uid := uuid.Must(uuid.NewV7())
	bid := uuid.Must(uuid.NewV7())
	u := model.User{
		ID:          uid,
		Name:        "Webhook#" + base64.RawStdEncoding.EncodeToString(uid.Bytes()),
		DisplayName: name,
		Icon:        iconFileID,
		Bot:         true,
		Status:      model.UserAccountStatusActive,
		Role:        role.Bot,
		CreatedAt:   time.Now(),
		UpdatedAt:   time.Now(),
		Profile: &model.UserProfile{
			UserID:    uid,
			UpdatedAt: time.Now(),
		},
	}
	wb := model.WebhookBot{
		ID:          bid,
		BotUserID:   uid,
		Description: description,
		Secret:      secret,
		ChannelID:   channelID,
		CreatorID:   creatorID,
		CreatedAt:   time.Now(),
		UpdatedAt:   time.Now(),
	}

	repo.WebhooksLock.Lock()
	repo.UsersLock.Lock()
	repo.ChannelsLock.RLock()
	defer repo.UsersLock.Unlock()
	defer repo.WebhooksLock.Unlock()
	defer repo.ChannelsLock.RUnlock()

	ch, ok := repo.Channels[channelID]
	if !ok {
		return nil, repository.ArgError("channelID", "the Channel is not found")
	}
	if !ch.CanReceiveWebhookMessage() {
		return nil, repository.ArgError("channelID", "private channels are not allowed")
	}

	repo.Users[uid] = u
	repo.Webhooks[bid] = wb

	wb.BotUser = u
	return &wb, nil
}

func (repo *TestRepository) UpdateWebhook(_ context.Context, id uuid.UUID, args repository.UpdateWebhookArgs) (repository.WebhookUpdateResult, error) {
	if id == uuid.Nil {
		return repository.WebhookUpdateResult{}, repository.ErrNilID
	}

	repo.WebhooksLock.Lock()
	repo.UsersLock.Lock()
	repo.ChannelsLock.RLock()
	defer repo.WebhooksLock.Unlock()
	defer repo.UsersLock.Unlock()
	defer repo.ChannelsLock.RUnlock()

	wb, ok := repo.Webhooks[id]
	if !ok {
		return repository.WebhookUpdateResult{}, repository.ErrNotFound
	}
	u := repo.Users[wb.GetBotUserID()]

	if args.Description.Valid {
		wb.Description = args.Description.V
		wb.UpdatedAt = time.Now()
	}
	if args.ChannelID.Valid {
		ch, ok := repo.Channels[args.ChannelID.V]
		if !ok {
			return repository.WebhookUpdateResult{}, repository.ArgError("args.ChannelID", "the Channel is not found")
		}
		if !ch.CanReceiveWebhookMessage() {
			return repository.WebhookUpdateResult{}, repository.ArgError("args.ChannelID", "private channels are not allowed")
		}
		wb.ChannelID = args.ChannelID.V
		wb.UpdatedAt = time.Now()
	}
	if args.Secret.Valid {
		wb.Secret = args.Secret.V
		wb.UpdatedAt = time.Now()
	}
	if args.CreatorID.Valid {
		creator, ok := repo.Users[args.CreatorID.V]
		if !ok {
			return repository.WebhookUpdateResult{}, repository.ArgError("args.CreatorID", "the Creator is not found")
		}
		if !creator.IsActive() || creator.IsBot() {
			return repository.WebhookUpdateResult{}, repository.ArgError("args.CreatorID", "invalid User")
		}
		wb.CreatorID = args.CreatorID.V
		wb.UpdatedAt = time.Now()
	}
	if args.Name.Valid {
		if len(args.Name.V) == 0 || utf8.RuneCountInString(args.Name.V) > 32 {
			return repository.WebhookUpdateResult{}, repository.ArgError("args.Name", "Name must be non-empty and shorter than 33 characters")
		}
		u.DisplayName = args.Name.V
		u.UpdatedAt = time.Now()
	}

	repo.Webhooks[id] = wb
	repo.Users[u.ID] = u
	return repository.WebhookUpdateResult{
		BotUserID:      wb.BotUserID,
		WebhookUpdated: args.Description.Valid || args.ChannelID.Valid || args.Secret.Valid || args.CreatorID.Valid,
		UserUpdated:    args.Name.Valid,
	}, nil
}

func (repo *TestRepository) DeleteWebhook(_ context.Context, id uuid.UUID) error {
	if id == uuid.Nil {
		return repository.ErrNilID
	}
	repo.WebhooksLock.Lock()
	repo.UsersLock.Lock()
	defer repo.WebhooksLock.Unlock()
	defer repo.UsersLock.Unlock()
	wb, ok := repo.Webhooks[id]
	if !ok {
		return repository.ErrNotFound
	}
	delete(repo.Webhooks, id)
	u := repo.Users[wb.BotUserID]
	u.Status = model.UserAccountStatusDeactivated
	u.UpdatedAt = time.Now()
	repo.Users[wb.BotUserID] = u
	return nil
}

func (repo *TestRepository) GetWebhook(_ context.Context, id uuid.UUID) (model.Webhook, error) {
	if id == uuid.Nil {
		return nil, repository.ErrNotFound
	}
	repo.WebhooksLock.RLock()
	repo.UsersLock.RLock()
	defer repo.WebhooksLock.RUnlock()
	defer repo.UsersLock.RUnlock()
	w, ok := repo.Webhooks[id]
	if !ok {
		return nil, repository.ErrNotFound
	}
	w.BotUser = repo.Users[w.BotUserID]
	return &w, nil
}

func (repo *TestRepository) GetWebhookByBotUserID(_ context.Context, id uuid.UUID) (model.Webhook, error) {
	if id == uuid.Nil {
		return nil, repository.ErrNotFound
	}
	repo.WebhooksLock.RLock()
	repo.UsersLock.RLock()
	defer repo.WebhooksLock.RUnlock()
	defer repo.UsersLock.RUnlock()
	var (
		w  model.WebhookBot
		ok bool
	)
	for _, v := range repo.Webhooks {
		if v.BotUserID == id {
			w = v
			ok = true
			break
		}
	}
	if !ok {
		return nil, repository.ErrNotFound
	}
	w.BotUser = repo.Users[w.BotUserID]
	return &w, nil
}

func (repo *TestRepository) GetAllWebhooks(_ context.Context) ([]model.Webhook, error) {
	arr := make([]model.Webhook, 0)
	repo.WebhooksLock.RLock()
	repo.UsersLock.RLock()
	for _, v := range repo.Webhooks {
		v := v
		v.BotUser = repo.Users[v.BotUserID]
		arr = append(arr, &v)
	}
	repo.UsersLock.RUnlock()
	repo.WebhooksLock.RUnlock()
	return arr, nil
}

func (repo *TestRepository) GetWebhooksByCreator(_ context.Context, creatorID uuid.UUID) ([]model.Webhook, error) {
	arr := make([]model.Webhook, 0)
	if creatorID == uuid.Nil {
		return arr, nil
	}
	repo.WebhooksLock.RLock()
	repo.UsersLock.RLock()
	for _, v := range repo.Webhooks {
		if v.CreatorID == creatorID {
			v := v
			v.BotUser = repo.Users[v.BotUserID]
			arr = append(arr, &v)
		}
	}
	repo.UsersLock.RUnlock()
	repo.WebhooksLock.RUnlock()
	return arr, nil
}

func (repo *TestRepository) RecordChannelEvent(_ context.Context, _ uuid.UUID, _ model.ChannelEventType, _ model.ChannelEventDetail, _ time.Time) error {
	return nil
}
