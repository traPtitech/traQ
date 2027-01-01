package gorm

import (
	"bytes"
	"context"
	"slices"
	"time"

	"github.com/gofrs/uuid"
	"gorm.io/gorm"

	"github.com/traPtitech/traQ/event"
	"github.com/traPtitech/traQ/model"
	"github.com/traPtitech/traQ/repository"
	"github.com/traPtitech/traQ/utils/gormutil"
	"github.com/traPtitech/traQ/utils/set"
)

var dmChannelRootUUID = uuid.Must(uuid.FromString(model.DirectMessageChannelRootID))

// CreateChannel implements ChannelRepository interface.
func (repo *Repository) CreateChannel(ctx context.Context, ch model.Channel, privateMembers set.UUID, channelType model.ChannelType) (*model.Channel, error) {
	arr := []interface{}{&ch}

	ch.ID = uuid.Must(uuid.NewV7())
	ch.Type = model.ChannelTypePublic
	ch.DeletedAt = gorm.DeletedAt{}

	if len(privateMembers) > 0 {
		ch.Type = model.ChannelTypeDM
		ch.IsForced = false
		for uid := range privateMembers {
			arr = append(arr, &model.UsersPrivateChannel{
				UserID:    uid,
				ChannelID: ch.ID,
			})
		}
	}

	if channelType == model.ChannelTypeDM {
		ch.ParentID = dmChannelRootUUID
		ch.Type = model.ChannelTypeDM
		ch.IsForced = false

		m := &model.DMChannelMapping{
			ChannelID: ch.ID,
			User1:     uuid.UUID{},
			User2:     uuid.UUID{},
		}
		if l := len(privateMembers); l == 1 {
			users := privateMembers.Array()
			m.User1 = users[0]
			m.User2 = users[0]
		} else if l == 2 {
			users := privateMembers.Array()
			// user1 <= user2 になるように入れかえ
			if bytes.Compare(users[0].Bytes(), users[1].Bytes()) == 1 {
				t := users[0]
				users[0] = users[1]
				users[1] = t
			}

			m.User1 = users[0]
			m.User2 = users[1]
		} else {
			return nil, repository.ArgError("privateMembers", "length must be 1 or 2")
		}
		arr = append(arr, m)
	}

	err := repo.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		for _, v := range arr {
			if err := tx.Create(v).Error; err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		if gormutil.IsMySQLDuplicatedRecordErr(err) {
			return nil, repository.ErrAlreadyExists
		}
		return nil, err
	}
	event.Publish(repo.hub, event.ChannelCreatedPayload{
		ChannelID: ch.ID,
		Channel:   &ch,
		Private:   ch.IsDMChannel(),
	})
	return &ch, nil
}

// CreateThread implements ChannelRepository interface.
func (repo *Repository) CreateThread(ctx context.Context, ch model.Channel, th model.Thread) (*model.Thread, error) {
	arr := []interface{}{&ch, &th}
	var changed []uuid.UUID
	var oldMes, newMes model.Message

	ch.ID = uuid.Must(uuid.NewV7())
	th.ChannelID = ch.ID
	ch.Type = model.ChannelTypeThread
	ch.DeletedAt = gorm.DeletedAt{}

	err := repo.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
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

		users := set.UUID{}
		users.Add(ch.CreatorID, oldMes.UserID)
		users.Remove(uuid.Nil)
		for userID := range users {
			var defaults []model.UserThreadSubscriptionDefault
			if err := tx.Where("user_id = ? AND channel_id = ?", userID, parent.ID).Find(&defaults).Error; err != nil {
				return err
			}

			level := model.ChannelSubscribeLevel(-1)
			if len(defaults) > 0 {
				level = defaults[0].Level
			}

			if level == -1 {
				if parent.IsForced {
					continue
				}

				var subscriptions []model.UserSubscribeChannel
				if err := tx.Where("user_id = ? AND channel_id = ?", userID, parent.ID).Find(&subscriptions).Error; err != nil {
					return err
				}

				level = model.ChannelSubscribeLevelNone
				if len(subscriptions) > 0 {
					level = subscriptions[0].GetLevel()
				}
			}

			if level != model.ChannelSubscribeLevelNone {
				continue
			}

			if err := tx.Create(&model.UserThreadSubscription{
				UserID: userID, ChannelID: ch.ID, Level: model.ChannelSubscribeLevelMark,
			}).Error; err != nil {
				return err
			}
			changed = append(changed, userID)
		}
		return tx.Scopes(messagePreloads).First(&newMes, "id = ?", th.MessageID).Error
	})

	if err != nil {
		if gormutil.IsMySQLDuplicatedRecordErr(err) {
			return nil, repository.ErrAlreadyExists
		}
		return nil, err
	}

	th.Channel = &ch
	// 呼び出し元が戻り値の Message を設定するため、イベントにはコピーを渡す。
	created := th
	event.Publish(repo.hub, event.ThreadCreatedPayload{ChannelID: ch.ID, Thread: &created})
	event.Publish(repo.hub, event.MessageUpdatedPayload{
		MessageID:  th.MessageID,
		OldMessage: &oldMes,
		Message:    &newMes,
	})
	if len(changed) > 0 {
		event.Publish(repo.hub, event.ThreadSubscribersChangedPayload{
			ChannelID:     ch.ID,
			SubscriberIDs: changed,
		})
	}

	return &th, nil
}

// UpdateChannel implements ChannelRepository interface.
func (repo *Repository) UpdateChannel(ctx context.Context, channelID uuid.UUID, args repository.UpdateChannelArgs) (*model.Channel, error) {
	if channelID == uuid.Nil {
		return nil, repository.ErrNilID
	}

	var ch model.Channel
	err := repo.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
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

	event.Publish(repo.hub, event.ChannelUpdatedPayload{
		ChannelID: channelID,
		Private:   ch.IsDMChannel(),
	})
	if args.Topic.Valid {
		event.Publish(repo.hub, event.ChannelTopicUpdatedPayload{
			ChannelID: channelID,
			Topic:     args.Topic.V,
			UpdaterID: args.UpdaterID,
		})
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
func (repo *Repository) UpdateThread(ctx context.Context, channelID uuid.UUID, args repository.UpdateThreadArgs) (*model.Channel, error) {
	if channelID == uuid.Nil {
		return nil, repository.ErrNilID
	}

	var thread *model.Thread
	err := repo.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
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

	event.Publish(repo.hub, event.ThreadUpdatedPayload{ChannelID: channelID, Thread: thread})
	return thread.Channel, nil
}

// ArchiveChannels implements ChannelRepository interface.
func (repo *Repository) ArchiveChannels(ctx context.Context, ids []uuid.UUID) ([]*model.Channel, error) {
	var changed []*model.Channel
	var updates []event.Payload
	err := repo.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var threadIDs []uuid.UUID
		if err := forUpdate(tx).Model(&model.Channel{}).
			Where("type = ? AND is_visible = ? AND parent_id IN ?", model.ChannelTypeThread, true, ids).
			Pluck("id", &threadIDs).Error; err != nil {
			return err
		}
		ids = append(slices.Clone(ids), threadIDs...)

		// 対象が重なる一括更新でもロック順を揃え、結果は指定順で返す。
		var channels []*model.Channel
		if err := forUpdate(tx).Where("id IN ?", ids).Order("id").Find(&channels).Error; err != nil {
			return err
		}
		byID := make(map[uuid.UUID]*model.Channel, len(channels))
		for _, ch := range channels {
			byID[ch.ID] = ch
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
			if ch.IsThread() {
				thread, err := getThreadWithChannel(tx, ch.ID)
				if err != nil {
					return err
				}
				ch = thread.Channel
				updates = append(updates, event.ThreadUpdatedPayload{ChannelID: ch.ID, Thread: thread})
			} else {
				if err := tx.First(ch).Error; err != nil {
					return err
				}
				updates = append(updates, event.ChannelUpdatedPayload{ChannelID: ch.ID, Private: ch.IsDMChannel()})
			}
			changed = append(changed, ch)
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	for _, update := range updates {
		event.Publish(repo.hub, update)
	}
	return changed, nil
}

// GetChannel implements ChannelRepository interface.
func (repo *Repository) GetChannel(ctx context.Context, channelID uuid.UUID) (*model.Channel, error) {
	if channelID == uuid.Nil {
		return nil, repository.ErrNotFound
	}
	var ch model.Channel
	if err := repo.db.WithContext(ctx).First(&ch, &model.Channel{ID: channelID}).Error; err != nil {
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
	if err := repo.db.WithContext(ctx).First(&thread, &model.Thread{ChannelID: channelID}).Error; err != nil {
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
	err := repo.db.WithContext(ctx).Model(&model.Channel{}).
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
	tx := repo.db.WithContext(ctx).Model(&model.Thread{}).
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
	err := repo.db.WithContext(ctx).Model(&model.Channel{}).
		Where("parent_id = ? AND type = ?", parentID, model.ChannelTypeThread).
		Pluck("id", &ids).Error
	return ids, err
}

// GetPublicChannels implements ChannelRepository interface.
func (repo *Repository) GetPublicChannels(ctx context.Context) ([]*model.Channel, error) {
	db := repo.db.WithContext(ctx)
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
	// user1 <= user2 になるように入れかえ
	if bytes.Compare(user1.Bytes(), user2.Bytes()) == 1 {
		t := user1
		user1 = user2
		user2 = t
	}

	// チャンネル存在確認
	var ch model.Channel
	err := repo.db.
		WithContext(ctx).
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
	return mappings, repo.db.
		WithContext(ctx).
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
	return users, repo.db.
		WithContext(ctx).
		Model(&model.UsersPrivateChannel{}).
		Where(&model.UsersPrivateChannel{ChannelID: channelID}).
		Pluck("user_id", &users).
		Error
}

// 未登録の購読設定も含め、同じチャンネルの購読変更を親行で直列化する。
// GetChannelEvents implements ChannelRepository interface.
func (repo *Repository) GetChannelEvents(ctx context.Context, query repository.ChannelEventsQuery) (events []*model.ChannelEvent, more bool, err error) {
	events = make([]*model.ChannelEvent, 0)

	tx := repo.db.WithContext(ctx)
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

// RecordChannelEvent implements ChannelRepository interface.
func (repo *Repository) RecordChannelEvent(ctx context.Context, channelID uuid.UUID, eventType model.ChannelEventType, detail model.ChannelEventDetail, datetime time.Time) error {
	return repo.db.WithContext(ctx).Create(&model.ChannelEvent{
		EventID:   uuid.Must(uuid.NewV7()),
		ChannelID: channelID,
		EventType: eventType,
		Detail:    detail,
		DateTime:  datetime,
	}).Error
}

// GetChannelStats implements ChannelRepository interface.
func (repo *Repository) GetChannelStats(ctx context.Context, channelID uuid.UUID, excludeDeletedMessages bool) (*repository.ChannelStats, error) {
	if channelID == uuid.Nil {
		return nil, repository.ErrNilID
	}

	if ok, err := gormutil.RecordExists(repo.db.WithContext(ctx), &model.Channel{ID: channelID}); err != nil {
		return nil, err
	} else if !ok {
		return nil, repository.ErrNotFound
	}

	var stats repository.ChannelStats
	query := repo.db.WithContext(ctx).Unscoped().
		Model(&model.Message{}).
		Select("COUNT(channel_id) AS total_message_count").
		Where(&model.Message{ChannelID: channelID})

	if excludeDeletedMessages {
		query = query.Where("deleted_at IS NULL")
	}

	if err := query.Find(&stats.TotalMessageCount).Error; err != nil {
		return nil, err
	}

	query = repo.db.WithContext(ctx).Unscoped().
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

	query = repo.db.WithContext(ctx).Unscoped().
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
	err := repo.db.WithContext(ctx).
		Model(&model.Channel{}).
		Where("name_lower = LOWER(?) AND parent_id = ?", name, parent).
		Count(&count).
		Error
	return count > 0, err
}
