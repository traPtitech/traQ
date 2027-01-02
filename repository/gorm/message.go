package gorm

import (
	"context"

	"errors"
	"time"

	"github.com/gofrs/uuid"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"github.com/traPtitech/traQ/model"
	"github.com/traPtitech/traQ/repository"
)

// CreateMessage implements MessageRepository interface.
func (repo *Repository) CreateMessage(ctx context.Context, userID, channelID uuid.UUID, text string) (*repository.CreatedMessage, error) {
	if userID == uuid.Nil || channelID == uuid.Nil {
		return nil, repository.ErrNilID
	}

	// Keep the first consistent read of a thread after its row lock.
	ch, err := repo.GetChannelForShare(ctx, channelID)
	if err != nil {
		return nil, err
	}

	m := &model.Message{
		ID:        uuid.Must(uuid.NewV7()),
		UserID:    userID,
		ChannelID: channelID,
		Text:      text,
		Stamps:    []model.MessageStamp{},
	}

	var thread *model.Thread
	var isFirstThreadMessage bool
	err = repo.withRequiredTx(ctx, func(tx *gorm.DB) error {
		if ch.IsThread() {
			thread = &model.Thread{}
			err := forUpdate(tx).
				Where("channel_id = ?", channelID).Take(thread).Error
			if err != nil {
				return err
			}
			thread.Channel = ch

			err = tx.Select("id").Where("channel_id = ?", channelID).Take(&model.Message{}).Error
			if errors.Is(err, gorm.ErrRecordNotFound) {
				isFirstThreadMessage = true
			} else if err != nil {
				return err
			}
		}

		if err := tx.Create(m).Error; err != nil {
			return err
		}

		clm := &model.ChannelLatestMessage{
			ChannelID: m.ChannelID,
			MessageID: m.ID,
			DateTime:  m.CreatedAt,
		}

		return tx.
			Clauses(clause.OnConflict{UpdateAll: true}).
			Create(clm).
			Error
	})
	if err != nil {
		return nil, err
	}

	return &repository.CreatedMessage{Message: m, Thread: thread, IsFirstThreadMessage: isFirstThreadMessage}, nil
}

// UpdateMessage implements MessageRepository interface.
func (repo *Repository) UpdateMessage(ctx context.Context, messageID uuid.UUID, text string) (*model.Message, error) {
	if messageID == uuid.Nil {
		return nil, repository.ErrNilID
	}

	var (
		oldMes model.Message
		newMes model.Message
	)
	err := repo.withRequiredTx(ctx, func(tx *gorm.DB) error {
		if err := forUpdate(tx).First(&oldMes, &model.Message{ID: messageID}).Error; err != nil {
			return convertError(err)
		}

		// archiving
		if err := tx.Create(&model.ArchivedMessage{
			ID:        uuid.Must(uuid.NewV7()),
			MessageID: oldMes.ID,
			UserID:    oldMes.UserID,
			Text:      oldMes.Text,
			DateTime:  oldMes.UpdatedAt,
		}).Error; err != nil {
			return err
		}

		// update
		if err := tx.Model(&oldMes).Update("text", text).Error; err != nil {
			return err
		}

		return tx.Preload("Thread").Where(&model.Message{ID: messageID}).First(&newMes).Error
	})
	if err != nil {
		return nil, err
	}
	repo.invalidateMessage(ctx, messageID)
	return &newMes, nil
}

// DeleteMessage implements MessageRepository interface.
func (repo *Repository) DeleteMessage(ctx context.Context, messageID uuid.UUID) (*repository.DeletedMessage, error) {
	if messageID == uuid.Nil {
		return nil, repository.ErrNilID
	}

	var (
		m       model.Message
		unreads []*model.Unread
	)
	err := repo.withRequiredTx(ctx, func(tx *gorm.DB) error {
		if err := forUpdate(tx).Where(&model.Message{ID: messageID}).First(&m).Error; err != nil {
			return convertError(err)
		}

		if err := forUpdate(tx).Find(&unreads, &model.Unread{MessageID: messageID}).Error; err != nil {
			return err
		}

		if err := tx.Delete(&m).Error; err != nil {
			return err
		}
		if err := tx.Delete(model.Unread{}, &model.Unread{MessageID: messageID}).Error; err != nil {
			return err
		}
		if err := tx.Delete(model.Pin{}, &model.Pin{MessageID: messageID}).Error; err != nil {
			return err
		}
		if err := tx.Delete(model.ClipFolderMessage{}, &model.ClipFolderMessage{MessageID: messageID}).Error; err != nil {
			return err
		}

		// REPEATABLE READ で直前の投稿・削除を反映するため、呼び出し元も含めて
		// このロックを取得するまでは通常の SELECT でスナップショットを確定させない。
		if err := forUpdate(tx).Where("channel_id = ?", m.ChannelID).Find(&model.ChannelLatestMessage{}).Error; err != nil {
			return err
		}
		var mes []model.Message
		if err := tx.
			Where(&model.Message{ChannelID: m.ChannelID}).
			Order(clause.OrderByColumn{Column: clause.Column{Name: "created_at"}, Desc: true}).
			Limit(1).
			Find(&mes).Error; err != nil {
			return err
		}
		if len(mes) == 0 {
			return tx.Delete(&model.ChannelLatestMessage{ChannelID: m.ChannelID}).Error
		}
		return tx.Clauses(clause.OnConflict{UpdateAll: true}).Create(&model.ChannelLatestMessage{
			ChannelID: mes[0].ChannelID,
			MessageID: mes[0].ID,
			DateTime:  mes[0].CreatedAt,
		}).Error
	})
	if err != nil {
		return nil, err
	}
	repo.invalidateMessage(ctx, messageID)
	return &repository.DeletedMessage{Message: &m, Unreads: unreads}, nil
}

func (repo *Repository) GetMessageForUpdate(ctx context.Context, messageID uuid.UUID) (*model.Message, error) {
	if messageID == uuid.Nil {
		return nil, repository.ErrNotFound
	}
	var msg model.Message
	err := repo.withRequiredTx(ctx, func(tx *gorm.DB) error {
		return forUpdate(tx).Where("id = ?", messageID).Take(&msg).Error
	})
	if err != nil {
		return nil, convertError(err)
	}
	return &msg, nil
}

func (repo *Repository) loadMessage(ctx context.Context, messageID uuid.UUID) (*model.Message, error) {
	if messageID == uuid.Nil {
		return nil, repository.ErrNotFound
	}
	message := &model.Message{}
	if err := repo.dbFor(ctx).Scopes(messagePreloads).Where(&model.Message{ID: messageID}).Take(message).Error; err != nil {
		return nil, convertError(err)
	}
	return message, nil
}

// GetMessages implements MessageRepository interface.
func (repo *Repository) GetMessages(ctx context.Context, query repository.MessagesQuery) (messages []*model.Message, more bool, err error) {
	messages = make([]*model.Message, 0)

	tx := repo.dbFor(ctx)
	if !query.DisablePreload {
		tx = tx.Scopes(messagePreloads)
	}

	if query.Asc {
		tx = tx.Order("messages.created_at")
	} else {
		tx = tx.Order("messages.created_at DESC")
	}

	if query.Offset > 0 {
		tx = tx.Offset(query.Offset)
	}

	if query.ChannelsSubscribedByUser != uuid.Nil || query.ExcludeDMs {
		// JOIN時にidx_messages_channel_id_deleted_at_created_atが使われてしまい、JOIN、WHERE後のレコード数が多い場合はfile sortで重くなる
		// NOTE: gorm.io/hints はJOINと同時に使うと順番が壊れる
		tx = tx.Joins("USE INDEX (`idx_messages_deleted_at_created_at`) INNER JOIN channels ON messages.channel_id = channels.id")
	}

	if query.IDIn.Valid {
		tx = tx.Where("messages.id IN ?", query.IDIn.V)
	}
	if query.AccessibleTo.Valid {
		tx = tx.Where(`EXISTS (
			SELECT 1 FROM channels c
			WHERE c.id = messages.channel_id AND c.deleted_at IS NULL
			AND (c.type IN ? OR (c.type = ? AND EXISTS (
				SELECT 1 FROM users_private_channels p
				WHERE p.channel_id = c.id AND p.user_id = ?
			)))
		)`, []model.ChannelType{model.ChannelTypePublic, model.ChannelTypeThread}, model.ChannelTypeDM, query.AccessibleTo.V)
	}
	if query.Channel != uuid.Nil {
		tx = tx.Where("messages.channel_id = ?", query.Channel)
	}
	if query.User != uuid.Nil {
		tx = tx.Where("messages.user_id = ?", query.User)
	}
	if query.ChannelsSubscribedByUser != uuid.Nil {
		tx = tx.Scopes(subscribedChannelsScope(query.ChannelsSubscribedByUser))
	}

	if query.Inclusive {
		if query.Since.Valid {
			tx = tx.Where("messages.created_at >= ?", query.Since.V.Truncate(time.Microsecond))
		}
		if query.Until.Valid {
			tx = tx.Where("messages.created_at <= ?", query.Until.V.Truncate(time.Microsecond))
		}
	} else {
		if query.Since.Valid {
			tx = tx.Where("messages.created_at > ?", query.Since.V.Truncate(time.Microsecond))
		}
		if query.Until.Valid {
			tx = tx.Where("messages.created_at < ?", query.Until.V.Truncate(time.Microsecond))
		}
	}

	if query.ExcludeDMs {
		tx = tx.Where("channels.type != ?", model.ChannelTypeDM)
	}

	if query.Limit > 0 {
		err = tx.Limit(query.Limit + 1).Find(&messages).Error
		if len(messages) > query.Limit {
			return messages[:len(messages)-1], true, err
		}
	} else {
		err = tx.Find(&messages).Error
	}
	return messages, false, err
}

// GetUpdatedMessagesAfter implements MessageRepository interface.
func (repo *Repository) GetUpdatedMessagesAfter(ctx context.Context, after time.Time, limit int) (messages []*model.Message, more bool, err error) {
	err = repo.dbFor(ctx).
		Raw("SELECT * FROM `messages` USE INDEX (idx_messages_deleted_at_updated_at) WHERE `messages`.`deleted_at` IS NULL AND `messages`.`updated_at` > ? ORDER BY `messages`.`updated_at` LIMIT ?", after, limit+1).
		Scan(&messages).
		Error

	if len(messages) > limit {
		more = true
		messages = messages[:limit]
	}
	return
}

// GetDeletedMessagesAfter implements MessageRepository interface.
func (repo *Repository) GetDeletedMessagesAfter(ctx context.Context, after time.Time, limit int) (messages []*model.Message, more bool, err error) {
	err = repo.dbFor(ctx).
		Raw("SELECT * FROM `messages` USE INDEX (idx_messages_deleted_at_updated_at) WHERE `messages`.`deleted_at` > ? ORDER BY `messages`.`deleted_at` LIMIT ?", after, limit+1).
		Scan(&messages).
		Error

	if len(messages) > limit {
		more = true
		messages = messages[:limit]
	}
	return
}

// SetMessageUnreads implements MessageRepository interface.
func (repo *Repository) SetMessageUnreads(ctx context.Context, userNoticeableMap map[uuid.UUID]bool, messageID uuid.UUID) ([]*model.Unread, error) {
	if messageID == uuid.Nil {
		return nil, repository.ErrNilID
	}
	if len(userNoticeableMap) == 0 {
		return nil, nil
	}

	userIDs := make([]uuid.UUID, 0, len(userNoticeableMap))
	for userID := range userNoticeableMap {
		if userID == uuid.Nil {
			return nil, repository.ErrNilID
		}
		userIDs = append(userIDs, userID)
	}

	unreadListToInsert := make([]*model.Unread, 0, len(userNoticeableMap))
	err := repo.withRequiredTx(ctx, func(tx *gorm.DB) error {
		var msg model.Message
		err := forUpdate(tx).First(&msg, &model.Message{ID: messageID}).Error
		if err != nil {
			return err
		}

		// ReadChannel による削除と競合する既存行をロックし、READ COMMITTED でギャップロックを避ける。
		var unreadList []model.Unread
		if err := forUpdate(tx).Where("user_id IN (?) AND channel_id = ? AND message_id = ?", userIDs, msg.ChannelID, messageID).Find(&unreadList).Error; err != nil {
			if !errors.Is(err, gorm.ErrRecordNotFound) {
				return err
			}
		}

		unreadRecordMap := make(map[uuid.UUID]model.Unread, len(unreadList))
		for _, u := range unreadList {
			unreadRecordMap[u.UserID] = u
		}

		userIDListToBeNoticeable := make([]uuid.UUID, 0, len(unreadList))
		userIDListToBeUnnoticeable := make([]uuid.UUID, 0, len(unreadList))

		for userID, noticeable := range userNoticeableMap {
			if u, ok := unreadRecordMap[userID]; ok {
				toBeNoticeable := userNoticeableMap[u.UserID]
				if toBeNoticeable == u.Noticeable {
					continue
				}

				if toBeNoticeable {
					userIDListToBeNoticeable = append(userIDListToBeNoticeable, u.UserID)
				} else {
					userIDListToBeUnnoticeable = append(userIDListToBeUnnoticeable, u.UserID)
				}
			} else {
				unreadListToInsert = append(unreadListToInsert, &model.Unread{
					UserID:           userID,
					ChannelID:        msg.ChannelID,
					MessageID:        messageID,
					Noticeable:       noticeable,
					MessageCreatedAt: msg.CreatedAt,
				})
			}
		}

		if len(unreadListToInsert) != 0 {
			if err := tx.Create(&unreadListToInsert).Error; err != nil {
				return err
			}
		}

		if len(userIDListToBeNoticeable) != 0 {
			if err := tx.Model(model.Unread{}).Where("channel_id = ? AND message_id = ? AND user_id IN ?", msg.ChannelID, messageID, userIDListToBeNoticeable).Update("noticeable", true).Error; err != nil {
				return err
			}
		}
		if len(userIDListToBeUnnoticeable) != 0 {
			if err := tx.Model(model.Unread{}).Where("channel_id = ? AND message_id = ? AND user_id IN ?", msg.ChannelID, messageID, userIDListToBeUnnoticeable).Update("noticeable", false).Error; err != nil {
				return err
			}
		}

		return nil
	})
	if err != nil {
		return nil, err
	}
	return unreadListToInsert, nil
}

// GetUnreadMessagesByUserID implements MessageRepository interface.
func (repo *Repository) GetUnreadMessagesByUserID(ctx context.Context, userID uuid.UUID) (unreads []*model.Message, err error) {
	unreads = make([]*model.Message, 0)
	if userID == uuid.Nil {
		return unreads, nil
	}
	err = repo.dbFor(ctx).
		Joins("INNER JOIN unreads ON unreads.message_id = messages.id AND unreads.user_id = ?", userID.String()).
		Order("messages.created_at").
		Find(&unreads).
		Error
	return unreads, err
}

// GetUserUnreadChannels implements MessageRepository interface.
func (repo *Repository) GetUserUnreadChannels(ctx context.Context, userID uuid.UUID) ([]*model.UserUnreadChannel, error) {
	res := make([]*model.UserUnreadChannel, 0)
	if userID == uuid.Nil {
		return res, nil
	}
	return res, repo.dbFor(ctx).Raw(`
		SELECT
			a.channel_id,
			c.parent_id AS parent_id,
			c.name AS name,
			a.count,
			a.noticeable,
			a.since,
			a.updated_at,
			a.oldest_message_id,
			a.latest_message_id
		FROM (
			SELECT
				u.channel_id,
				COUNT(u.message_id) AS count,
				MAX(u.noticeable) AS noticeable,
				MIN(u.message_created_at) AS since,
				MAX(u.message_created_at) AS updated_at,
				(
					SELECT oldest.message_id
					FROM unreads AS oldest
					WHERE oldest.user_id = MIN(u.user_id)
						AND oldest.channel_id = u.channel_id
						AND oldest.message_created_at = MIN(u.message_created_at)
					ORDER BY oldest.message_id ASC
					LIMIT 1
				) AS oldest_message_id,
				(
					SELECT latest.message_id
					FROM unreads AS latest
					WHERE latest.user_id = MIN(u.user_id)
						AND latest.channel_id = u.channel_id
						AND latest.message_created_at = MAX(u.message_created_at)
					ORDER BY latest.message_id DESC
					LIMIT 1
				) AS latest_message_id
			/*
				2023/04/26時点
				未読の両端の ID の取得部分はサブクエリがN+1で叩かれることになるが、
				これ以外の方法(2つのクエリに分けて取得など)では大規模なJOINが発生
				してしまいパフォーマンスが悪くなるため、この方法を使う。
			*/
			FROM unreads AS u
			WHERE u.user_id = ?
			GROUP BY u.channel_id
		) AS a
		INNER JOIN channels AS c ON c.id = a.channel_id
	`, userID).Scan(&res).Error
}

// ReadChannel implements MessageRepository interface.
func (repo *Repository) ReadChannel(ctx context.Context, query repository.ReadChannelQuery) (*repository.ReadChannelResult, error) {
	if query.ChannelID == uuid.Nil || query.UserID == uuid.Nil || (query.Until.Valid && query.Until.V == uuid.Nil) {
		return nil, repository.ErrNilID
	}

	db, err := repo.requireTx(ctx)
	if err != nil {
		return nil, err
	}
	unreads := db.Where("user_id = ? AND channel_id = ?", query.UserID, query.ChannelID)
	var boundary model.Message

	if query.Until.Valid {
		err := db.Unscoped().Model(&model.Message{}).
			Select("id", "created_at").
			Where("id = ? AND channel_id = ?", query.Until.V, query.ChannelID).
			Take(&boundary).Error
		if err != nil {
			return nil, convertError(err)
		}

		unreads = unreads.Where(
			"message_created_at < ? OR (message_created_at = ? AND message_id <= ?)",
			boundary.CreatedAt, boundary.CreatedAt, boundary.ID,
		)
	}

	result := unreads.Delete(&model.Unread{})
	if result.Error != nil {
		return nil, result.Error
	}

	return &repository.ReadChannelResult{Count: int(result.RowsAffected), UntilCreatedAt: boundary.CreatedAt}, nil
}

// GetChannelLatestMessages implements MessageRepository interface.
func (repo *Repository) GetChannelLatestMessages(ctx context.Context, query repository.ChannelLatestMessagesQuery) ([]*model.Message, error) {
	var messages []*model.Message

	tx := repo.dbFor(ctx).
		Unscoped().
		Select("m.id, m.user_id, m.channel_id, m.text, m.created_at, m.updated_at, m.deleted_at").
		Table("channel_latest_messages clm").
		Joins("INNER JOIN messages m ON clm.message_id = m.id").
		Joins("INNER JOIN channels ON clm.channel_id = channels.id").
		Where("channels.deleted_at IS NULL AND channels.type IN ? AND m.deleted_at IS NULL", []model.ChannelType{model.ChannelTypePublic, model.ChannelTypeThread}).
		Order("clm.date_time DESC")

	if query.SubscribedByUser.Valid {
		tx = tx.Scopes(subscribedChannelsScope(query.SubscribedByUser.V))
	}

	if query.Limit > 0 {
		tx = tx.Limit(query.Limit)
	}

	if query.Since.Valid {
		tx = tx.Where("clm.date_time >= ?", query.Since.V)
	}

	return messages, tx.Find(&messages).Error
}

// AddStampToMessage implements MessageRepository interface.
func (repo *Repository) AddStampToMessage(ctx context.Context, messageID, stampID, userID uuid.UUID, count int) (ms *model.MessageStamp, err error) {
	if messageID == uuid.Nil || stampID == uuid.Nil || userID == uuid.Nil {
		return nil, repository.ErrNilID
	}

	err = repo.db.
		WithContext(ctx).
		Clauses(clause.OnConflict{
			DoUpdates: clause.Assignments(map[string]interface{}{
				"count":      gorm.Expr(fmt.Sprintf("count + %d", count)),
				"updated_at": gorm.Expr("now()"),
			}),
		}).
		Create(&model.MessageStamp{MessageID: messageID, StampID: stampID, UserID: userID, Count: count}).
		Error
	if err != nil {
		return nil, err
	}

	// 楽観的に取得し直す。
	ms = &model.MessageStamp{}
	if err := repo.db.WithContext(ctx).Take(ms, &model.MessageStamp{MessageID: messageID, StampID: stampID, UserID: userID}).Error; err != nil {
		return nil, err
	}
	event.Publish(repo.hub, event.MessageStampedPayload{
		MessageID: messageID,
		StampID:   stampID,
		UserID:    userID,
		Count:     ms.Count,
		CreatedAt: ms.CreatedAt,
	})
	return ms, nil
}

// RemoveStampsFromMessage implements MessageRepository interface.
func (repo *Repository) RemoveStampsFromMessage(ctx context.Context, messageID, stampID uuid.UUID, userIDs []uuid.UUID) (err error) {
	if messageID == uuid.Nil || stampID == uuid.Nil || len(userIDs) == 0 {
		return repository.ErrNilID
	}
	for _, userID := range userIDs {
		if userID == uuid.Nil {
			return repository.ErrNilID
		}
	}
	var stamps []model.MessageStamp
	err = repo.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := forUpdate(tx).
			Where("message_id = ? AND stamp_id = ? AND user_id IN (?)", messageID, stampID, userIDs).
			Find(&stamps).
			Error; err != nil {
			return err
		}
		if len(stamps) == 0 {
			return nil
		}
		return tx.
			Where("message_id = ? AND stamp_id = ? AND user_id IN (?)", messageID, stampID, userIDs).
			Delete(&model.MessageStamp{}).
			Error
	})
	if err != nil {
		return err
	}

	for _, stamp := range stamps {
		event.Publish(repo.hub, event.MessageUnstampedPayload{
			MessageID: stamp.MessageID,
			StampID:   stamp.StampID,
			UserID:    stamp.UserID,
		})
	}
	return nil
}

func messagePreloads(db *gorm.DB) *gorm.DB {
	return db.
		Preload("Stamps").
		Preload("Pin").
		Preload("Thread")
}
