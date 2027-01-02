package gorm

import (
	"bytes"
	"context"
	"errors"
	"slices"
	"strings"
	"time"

	"github.com/gofrs/uuid"
	"gorm.io/gorm"

	"github.com/traPtitech/traQ/model"
	"github.com/traPtitech/traQ/repository"
	"github.com/traPtitech/traQ/utils/gormutil"
	"github.com/traPtitech/traQ/utils/random"
)

var dmChannelRootUUID = uuid.Must(uuid.FromString(model.DirectMessageChannelRootID))

// CreateChannel implements ChannelRepository interface.
func (repo *Repository) CreateChannel(ctx context.Context, ch model.Channel) (*model.Channel, error) {
	ch.ID = uuid.Must(uuid.NewV7())
	ch.Type = model.ChannelTypePublic
	ch.DeletedAt = gorm.DeletedAt{}
	err := repo.withRequiredTx(ctx, func(tx *gorm.DB) error { return tx.Create(&ch).Error })
	if gormutil.IsMySQLDuplicatedRecordErr(err) {
		return nil, repository.ErrAlreadyExists
	}
	if err != nil {
		return nil, err
	}
	return &ch, nil
}

func orderedPair(a, b uuid.UUID) (uuid.UUID, uuid.UUID) {
	if bytes.Compare(a[:], b[:]) > 0 {
		return b, a
	}
	return a, b
}

func (repo *Repository) GetOrCreateDMChannel(ctx context.Context, user1, user2 uuid.UUID) (*model.Channel, bool, error) {
	tx, err := repo.requireTx(ctx)
	if err != nil {
		return nil, false, err
	}
	if user1 == uuid.Nil || user2 == uuid.Nil {
		return nil, false, repository.ErrNilID
	}
	ch, err := repo.GetDirectMessageChannel(ctx, user1, user2)
	if !errors.Is(err, repository.ErrNotFound) {
		return ch, false, err
	}

	user1, user2 = orderedPair(user1, user2)
	ch = &model.Channel{
		ID: uuid.Must(uuid.NewV7()), Name: "dm_" + random.AlphaNumeric(17), ParentID: dmChannelRootUUID,
		Type: model.ChannelTypeDM, IsVisible: true, ChildrenID: []uuid.UUID{},
	}
	if err := tx.Create(ch).Error; err != nil {
		return nil, false, err
	}
	mapping := model.DMChannelMapping{ChannelID: ch.ID, User1: user1, User2: user2}
	if err := tx.Create(&mapping).Error; err != nil {
		// A competing request committed the pair after our snapshot. Abandon
		// this transaction (including the new channel) before looking it up again.
		if gormutil.IsMySQLDuplicatedRecordErr(err) && strings.Contains(err.Error(), "user1_user2") {
			return nil, false, repository.ErrDMPairConflict
		}
		return nil, false, err
	}
	members := []model.UsersPrivateChannel{{ChannelID: ch.ID, UserID: user1}}
	if user2 != user1 {
		members = append(members, model.UsersPrivateChannel{ChannelID: ch.ID, UserID: user2})
	}
	if err := tx.Create(&members).Error; err != nil {
		return nil, false, err
	}
	return ch, true, nil
}

// CreateThread implements ChannelRepository interface.
func (repo *Repository) CreateThread(ctx context.Context, ch model.Channel, th model.Thread) (*repository.CreatedThread, error) {
	arr := []interface{}{&ch, &th}
	var changed []uuid.UUID
	var oldMes, newMes model.Message

	ch.ID = uuid.Must(uuid.NewV7())
	th.ChannelID = ch.ID
	ch.Type = model.ChannelTypeThread
	ch.DeletedAt = gorm.DeletedAt{}

	err := repo.withRequiredTx(ctx, func(tx *gorm.DB) error {
		if err := tx.Scopes(messagePreloads).First(&oldMes, "id = ?", th.MessageID).Error; err != nil {
			return err
		}
		for _, v := range arr {
			if err := tx.Create(v).Error; err != nil {
				return err
			}
		}

		var parent model.Channel
		if err := tx.First(&parent, "id = ?", ch.ParentID).Error; err != nil {
			return err
		}

		var err error
		changed, err = initializeThreadSubscriptions(tx, ch.ID, ch.CreatorID, oldMes.UserID)
		if err != nil {
			return err
		}
		return tx.Scopes(messagePreloads).First(&newMes, "id = ?", th.MessageID).Error
	})

	if err != nil {
		if gormutil.IsMySQLDuplicatedRecordErr(err) {
			return nil, repository.ErrAlreadyExists
		}
		return nil, err
	}

	repo.invalidateMessage(ctx, th.MessageID)
	th.Channel = &ch
	return &repository.CreatedThread{Thread: &th, OldParent: &oldMes, Parent: &newMes, SubscriberIDs: changed}, nil
}

// UpdateChannel implements ChannelRepository interface.
func (repo *Repository) UpdateChannel(ctx context.Context, channelID uuid.UUID, args repository.UpdateChannelArgs) (*model.Channel, error) {
	if channelID == uuid.Nil {
		return nil, repository.ErrNilID
	}

	var ch model.Channel
	err := repo.withRequiredTx(ctx, func(tx *gorm.DB) error {
		if err := forUpdate(tx).First(&ch, &model.Channel{ID: channelID}).Error; err != nil {
			return convertError(err)
		}

		data := map[string]interface{}{"updater_id": args.UpdaterID}
		if args.Topic.Valid {
			data["topic"] = args.Topic.V
		}
		if args.Visibility.Valid {
			data["is_visible"] = args.Visibility.V
		}
		if args.ForcedNotification.Valid {
			data["is_forced"] = args.ForcedNotification.V
		}
		if args.Name.Valid {
			data["name"] = args.Name.V
		}
		if args.Parent.Valid {
			data["parent_id"] = args.Parent.V
		}

		if err := tx.Model(&ch).Updates(data).Error; err != nil {
			return err
		}
		return tx.First(&ch, &model.Channel{ID: channelID}).Error
	})
	if err != nil {
		if gormutil.IsMySQLDuplicatedRecordErr(err) {
			return nil, repository.ErrAlreadyExists
		}
		return nil, err
	}

	return &ch, nil
}

func getThreadWithChannel(tx *gorm.DB, channelID uuid.UUID) (*model.Thread, error) {
	var th model.Thread
	if err := tx.InnerJoins("Channel").First(&th, &model.Thread{ChannelID: channelID}).Error; err != nil {
		return nil, convertError(err)
	}
	return &th, nil
}

// UpdateThread implements ChannelRepository interface.
func (repo *Repository) UpdateThread(ctx context.Context, channelID uuid.UUID, args repository.UpdateThreadArgs) (*model.Thread, error) {
	if channelID == uuid.Nil {
		return nil, repository.ErrNilID
	}

	var thread *model.Thread
	err := repo.withRequiredTx(ctx, func(tx *gorm.DB) error {
		var ch model.Channel
		if err := tx.First(&ch, &model.Channel{ID: channelID}).Error; err != nil {
			return convertError(err)
		}

		data := map[string]interface{}{"updater_id": args.UpdaterID}
		if args.Visibility.Valid {
			data["is_visible"] = args.Visibility.V
		}
		if args.Name.Valid {
			data["name"] = args.Name.V
		}

		if err := tx.Model(&ch).Updates(data).Error; err != nil {
			return err
		}
		var err error
		thread, err = getThreadWithChannel(tx, channelID)
		return err
	})
	if err != nil {
		if gormutil.IsMySQLDuplicatedRecordErr(err) {
			return nil, repository.ErrAlreadyExists
		}
		return nil, err
	}

	return thread, nil
}

// ArchiveChannels implements ChannelRepository interface.
func (repo *Repository) ArchiveChannels(ctx context.Context, ids []uuid.UUID) ([]*model.Channel, error) {
	var changed []*model.Channel

	err := repo.withRequiredTx(ctx, func(tx *gorm.DB) error {
		// 親をID順にロックしてからスレッドを列挙する。先に子の範囲を
		// ロックすると、親の共有ロックを取得済みのスレッド作成と競合する。
		// 非表示のスレッドもロックして再公開と直列化する。
		var channels, threads []*model.Channel
		if err := forUpdate(tx).Where("id IN ?", ids).Order("id").Find(&channels).Error; err != nil {
			return err
		}
		if err := forUpdate(tx).
			Where("type = ? AND parent_id IN ?", model.ChannelTypeThread, ids).
			Find(&threads).Error; err != nil {
			return err
		}
		byID := make(map[uuid.UUID]*model.Channel, len(channels)+len(threads))
		for _, ch := range channels {
			byID[ch.ID] = ch
		}
		ids = slices.Clone(ids)
		for _, ch := range threads {
			byID[ch.ID] = ch
			ids = append(ids, ch.ID)
		}
		for _, id := range ids {
			if id == uuid.Nil {
				continue
			}
			ch := byID[id]
			if ch == nil {
				return gorm.ErrRecordNotFound
			}
			if !ch.IsVisible {
				continue
			}
			if err := tx.Model(ch).Update("is_visible", false).Error; err != nil {
				return err
			}
			if err := tx.First(ch).Error; err != nil {
				return err
			}
			changed = append(changed, ch)
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return changed, nil
}

// GetChannel implements ChannelRepository interface.
func (repo *Repository) GetChannel(ctx context.Context, channelID uuid.UUID) (*model.Channel, error) {
	return getChannel(repo.dbFor(ctx), channelID)
}

func (repo *Repository) GetChannelForShare(ctx context.Context, channelID uuid.UUID) (*model.Channel, error) {
	tx, err := repo.requireTx(ctx)
	if err != nil {
		return nil, err
	}
	return getChannel(forShare(tx), channelID)
}

func (repo *Repository) GetChannelForUpdate(ctx context.Context, channelID uuid.UUID) (*model.Channel, error) {
	tx, err := repo.requireTx(ctx)
	if err != nil {
		return nil, err
	}
	return getChannel(forUpdate(tx), channelID)
}

func getChannel(db *gorm.DB, channelID uuid.UUID) (*model.Channel, error) {
	if channelID == uuid.Nil {
		return nil, repository.ErrNotFound
	}
	var ch model.Channel
	if err := db.First(&ch, &model.Channel{ID: channelID}).Error; err != nil {
		return nil, convertError(err)
	}
	return &ch, nil
}

// GetThread implements ChannelRepository interface.
func (repo *Repository) GetThread(ctx context.Context, channelID uuid.UUID) (*model.Thread, error) {
	if channelID == uuid.Nil {
		return nil, repository.ErrNotFound
	}
	var thread model.Thread
	if err := repo.dbFor(ctx).First(&thread, &model.Thread{ChannelID: channelID}).Error; err != nil {
		return nil, convertError(err)
	}
	return &thread, nil
}

// GetThreadNames implements ChannelRepository interface.
func (repo *Repository) GetThreadNames(ctx context.Context, parentID uuid.UUID) (map[string]uuid.UUID, error) {
	var rows []struct {
		ID   uuid.UUID
		Name string
	}
	err := repo.dbFor(ctx).Model(&model.Channel{}).
		Select("id", "name").
		Where("parent_id = ? AND type = ?", parentID, model.ChannelTypeThread).
		Find(&rows).Error
	if err != nil {
		return nil, err
	}
	names := make(map[string]uuid.UUID, len(rows))
	for _, row := range rows {
		names[row.Name] = row.ID
	}
	return names, nil
}

// GetThreadChannels implements ChannelRepository interface.
func (repo *Repository) GetThreadChannels(ctx context.Context, query repository.ThreadChannelsQuery) ([]*model.Thread, error) {
	tx := repo.dbFor(ctx).Model(&model.Thread{}).
		InnerJoins("Channel").
		Where("Channel.parent_id = ?", query.ParentID)

	if !query.IncludeArchived {
		tx = tx.Where("Channel.is_visible = ?", true)
	}

	switch query.CreatedAtOrder {
	case repository.SortOrderDesc:
		tx = tx.Order("Channel.created_at DESC, Channel.id DESC")
	case repository.SortOrderAsc:
		tx = tx.Order("Channel.created_at ASC, Channel.id ASC")
	default:
		return nil, repository.ArgError("createdAtOrder", "invalid thread sort order")
	}

	var threads []*model.Thread
	err := tx.Limit(query.Limit).Offset(query.Offset).Find(&threads).Error
	return threads, err
}

// GetThreadIDs implements ChannelRepository interface.
func (repo *Repository) GetThreadIDs(ctx context.Context, parentID uuid.UUID) ([]uuid.UUID, error) {
	var ids []uuid.UUID
	err := repo.dbFor(ctx).Model(&model.Channel{}).
		Where("parent_id = ? AND type = ?", parentID, model.ChannelTypeThread).
		Pluck("id", &ids).Error
	return ids, err
}

// GetPublicChannels implements ChannelRepository interface.
func (repo *Repository) GetPublicChannels(ctx context.Context) ([]*model.Channel, error) {
	db := repo.dbFor(ctx)
	counts := db.Table("channels AS tc").
		Select(`tc.parent_id,
			COUNT(CASE WHEN tc.is_visible = TRUE THEN 1 END) AS visible_count,
			COUNT(*) AS total_count`).
		Joins("JOIN threads ON threads.channel_id = tc.id").
		Where("tc.type = ? AND tc.deleted_at IS NULL", model.ChannelTypeThread).
		Group("tc.parent_id")

	var rows []struct {
		Channel      model.Channel `gorm:"embedded"`
		VisibleCount int64
		TotalCount   int64
	}
	err := db.Model(&model.Channel{}).
		Select(`channels.*,
			COALESCE(thread_counts.visible_count, 0) AS visible_count,
			COALESCE(thread_counts.total_count, 0) AS total_count`).
		Joins("LEFT JOIN (?) AS thread_counts ON thread_counts.parent_id = channels.id", counts).
		Where("channels.type = ?", model.ChannelTypePublic).
		Scan(&rows).Error
	if err != nil {
		return nil, err
	}

	channels := make([]*model.Channel, 0, len(rows))
	for i := range rows {
		row := &rows[i]
		row.Channel.VisibleThreadCount = row.VisibleCount
		row.Channel.TotalThreadCount = row.TotalCount
		channels = append(channels, &row.Channel)
	}
	return channels, nil
}

// GetDirectMessageChannel implements ChannelRepository interface.
func (repo *Repository) GetDirectMessageChannel(ctx context.Context, user1, user2 uuid.UUID) (*model.Channel, error) {
	user1, user2 = orderedPair(user1, user2)
	// チャンネル存在確認
	var ch model.Channel
	err := repo.dbFor(ctx).
		Where("id = (SELECT channel_id FROM dm_channel_mappings WHERE user1 = ? AND user2 = ?)", user1, user2).
		First(&ch).
		Error
	if err != nil {
		return nil, convertError(err)
	}
	return &ch, nil
}

// GetDirectMessageChannelMapping implements ChannelRepository interface.
func (repo *Repository) GetDirectMessageChannelMapping(ctx context.Context, userID uuid.UUID) (mappings []*model.DMChannelMapping, err error) {
	mappings = make([]*model.DMChannelMapping, 0)
	if userID == uuid.Nil {
		return
	}
	return mappings, repo.dbFor(ctx).
		Where("user1 = ? OR user2 = ?", userID, userID).
		Find(&mappings).
		Error
}

// GetPrivateChannelMemberIDs implements ChannelRepository interface.
func (repo *Repository) GetPrivateChannelMemberIDs(ctx context.Context, channelID uuid.UUID) (users []uuid.UUID, err error) {
	users = make([]uuid.UUID, 0)
	if channelID == uuid.Nil {
		return users, nil
	}
	return users, repo.dbFor(ctx).
		Model(&model.UsersPrivateChannel{}).
		Where(&model.UsersPrivateChannel{ChannelID: channelID}).
		Pluck("user_id", &users).
		Error
}

// GetChannelEvents implements ChannelRepository interface.
func (repo *Repository) GetChannelEvents(ctx context.Context, query repository.ChannelEventsQuery) (events []*model.ChannelEvent, more bool, err error) {
	events = make([]*model.ChannelEvent, 0)

	tx := repo.dbFor(ctx)
	if query.Asc {
		tx = tx.Order("date_time")
	} else {
		tx = tx.Order("date_time DESC")
	}

	if query.Channel != uuid.Nil {
		tx = tx.Where("channel_id = ?", query.Channel)
	}

	if query.Inclusive {
		if query.Since.Valid {
			tx = tx.Where("date_time >= ?", query.Since.V)
		}
		if query.Until.Valid {
			tx = tx.Where("date_time <= ?", query.Until.V)
		}
	} else {
		if query.Since.Valid {
			tx = tx.Where("date_time > ?", query.Since.V)
		}
		if query.Until.Valid {
			tx = tx.Where("date_time < ?", query.Until.V)
		}
	}

	if query.Offset > 0 {
		tx = tx.Offset(query.Offset)
	}

	if query.Limit > 0 {
		err = tx.Limit(query.Limit + 1).Find(&events).Error
		if len(events) > query.Limit {
			return events[:len(events)-1], true, err
		}
	} else {
		err = tx.Find(&events).Error
	}
	return events, false, err
}

// RecordChannelEvents implements ChannelRepository interface.
func (repo *Repository) RecordChannelEvents(ctx context.Context, events []repository.ChannelEventInput) error {
	tx, err := repo.requireTx(ctx)
	if err != nil {
		return err
	}
	if len(events) == 0 {
		return nil
	}
	// 一括アーカイブを含む一度の変更には、更新ロックを保持している間に同じ時刻を付ける。
	now := tx.NowFunc()
	rows := make([]model.ChannelEvent, len(events))
	for i, event := range events {
		rows[i] = model.ChannelEvent{
			EventID:   uuid.Must(uuid.NewV7()),
			ChannelID: event.ChannelID,
			EventType: event.EventType,
			Detail:    event.Detail,
			DateTime:  now,
		}
	}
	return tx.CreateInBatches(rows, 500).Error
}

// GetChannelStats implements ChannelRepository interface.
func (repo *Repository) GetChannelStats(ctx context.Context, channelID uuid.UUID, excludeDeletedMessages bool) (*model.ChannelStats, error) {
	if channelID == uuid.Nil {
		return nil, repository.ErrNilID
	}

	if ok, err := gormutil.RecordExists(repo.dbFor(ctx), &model.Channel{ID: channelID}); err != nil {
		return nil, err
	} else if !ok {
		return nil, repository.ErrNotFound
	}

	var stats model.ChannelStats
	query := repo.dbFor(ctx).Unscoped().
		Model(&model.Message{}).
		Select("COUNT(channel_id) AS total_message_count").
		Where(&model.Message{ChannelID: channelID})

	if excludeDeletedMessages {
		query = query.Where("deleted_at IS NULL")
	}

	if err := query.Find(&stats.TotalMessageCount).Error; err != nil {
		return nil, err
	}

	query = repo.dbFor(ctx).Unscoped().
		Model(&model.Message{}).
		Select("stamp_id AS id", "COUNT(stamp_id) AS count", "SUM(count) As total").
		Joins("JOIN messages_stamps ON id = messages_stamps.message_id").
		Where(&model.Message{ChannelID: channelID})

	if excludeDeletedMessages {
		query = query.Where("deleted_at IS NULL")
	}

	if err := query.
		Group("stamp_id").
		Order("count DESC").
		Find(&stats.Stamps).
		Error; err != nil {
		return nil, err
	}

	query = repo.dbFor(ctx).Unscoped().
		Model(&model.Message{}).
		Select("user_id AS id", "COUNT(user_id) AS message_count").
		Where(&model.Message{ChannelID: channelID})

	if excludeDeletedMessages {
		query = query.Where("deleted_at IS NULL")
	}

	if err := query.
		Group("user_id").
		Order("message_count DESC").
		Find(&stats.Users).
		Error; err != nil {
		return nil, err
	}

	stats.DateTime = time.Now()
	return &stats, nil
}

func (repo *Repository) IsChildPresent(ctx context.Context, name string, parent uuid.UUID) (bool, error) {
	if parent == uuid.Nil {
		return false, repository.ArgError("parent", "cannot be nil")
	}
	var count int64
	err := repo.dbFor(ctx).
		Model(&model.Channel{}).
		Where("name_lower = LOWER(?) AND parent_id = ?", name, parent).
		Count(&count).
		Error
	return count > 0, err
}
