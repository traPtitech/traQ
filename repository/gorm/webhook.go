package gorm

import (
	"context"
	"encoding/base64"
	"unicode/utf8"

	"github.com/gofrs/uuid"
	"gorm.io/gorm"

	"github.com/traPtitech/traQ/model"
	"github.com/traPtitech/traQ/repository"
	"github.com/traPtitech/traQ/service/rbac/role"
)

// CreateWebhook implements WebhookRepository interface.
func (repo *Repository) CreateWebhook(ctx context.Context, name, description string, channelID, iconFileID, creatorID uuid.UUID, secret string) (*model.WebhookBot, error) {
	if len(name) == 0 || utf8.RuneCountInString(name) > 32 {
		return nil, repository.ArgError("name", "Name must be non-empty and shorter than 33 characters")
	}

	tx, err := repo.requireTx(ctx)
	if err != nil {
		return nil, err
	}

	uid := uuid.Must(uuid.NewV7())
	bid := uuid.Must(uuid.NewV7())
	u := &model.User{
		ID:          uid,
		Name:        "Webhook#" + base64.RawURLEncoding.EncodeToString(uid.Bytes()),
		DisplayName: name,
		Icon:        iconFileID,
		Bot:         true,
		Status:      model.UserAccountStatusActive,
		Role:        role.Bot,
		Profile:     &model.UserProfile{UserID: uid},
	}
	wb := &model.WebhookBot{
		ID:          bid,
		BotUserID:   uid,
		Description: description,
		Secret:      secret,
		ChannelID:   channelID,
		CreatorID:   creatorID,
	}

	// チャンネル検証
	var ch model.Channel
	if err := forUpdate(tx).First(&ch, &model.Channel{ID: channelID}).Error; err != nil {
		if err == gorm.ErrRecordNotFound {
			return nil, repository.ArgError("channelID", "the Channel is not found")
		}
		return nil, err
	}
	if !ch.CanReceiveWebhookMessage() {
		return nil, repository.ArgError("channelID", "private channels are not allowed")
	}

	// Create user, user_profile
	if err := tx.Create(u).Error; err != nil {
		return nil, err
	}
	// Create webhook_bot
	if err := tx.Create(wb).Error; err != nil {
		return nil, err
	}
	wb.BotUser = *u
	return wb, nil
}

// UpdateWebhook implements WebhookRepository interface.
func (repo *Repository) UpdateWebhook(ctx context.Context, id uuid.UUID, args repository.UpdateWebhookArgs) (repository.WebhookUpdateResult, error) {
	if id == uuid.Nil {
		return repository.WebhookUpdateResult{}, repository.ErrNilID
	}
	tx, err := repo.requireTx(ctx)
	if err != nil {
		return repository.WebhookUpdateResult{}, err
	}
	var w model.WebhookBot
	if err := forUpdate(tx).Where(&model.WebhookBot{ID: id}).First(&w).Error; err != nil {
		return repository.WebhookUpdateResult{}, convertError(err)
	}

	changes := map[string]interface{}{}
	if args.Description.Valid {
		changes["description"] = args.Description.V
	}
	if args.ChannelID.Valid {
		// チャンネル検証
		var ch model.Channel
		if err := forUpdate(tx).First(&ch, &model.Channel{ID: args.ChannelID.V}).Error; err != nil {
			if err == gorm.ErrRecordNotFound {
				return repository.WebhookUpdateResult{}, repository.ArgError("args.ChannelID", "the Channel is not found")
			}
			return repository.WebhookUpdateResult{}, err
		}
		if !ch.CanReceiveWebhookMessage() {
			return repository.WebhookUpdateResult{}, repository.ArgError("args.ChannelID", "private channels are not allowed")
		}

		changes["channel_id"] = args.ChannelID.V
	}
	if args.Secret.Valid {
		changes["secret"] = args.Secret.V
	}
	if args.CreatorID.Valid {
		// 作成者検証
		var user model.User
		if err := forUpdate(tx).First(&user, "id = ?", args.CreatorID.V).Error; err != nil {
			if err == gorm.ErrRecordNotFound {
				return repository.WebhookUpdateResult{}, repository.ArgError("args.CreatorID", "the Creator is not found")
			}
			return repository.WebhookUpdateResult{}, err
		}
		if !user.IsActive() || user.IsBot() {
			return repository.WebhookUpdateResult{}, repository.ArgError("args.CreatorID", "invalid User")
		}

		changes["creator_id"] = args.CreatorID.V
	}
	if len(changes) > 0 {
		if err := tx.Model(&model.WebhookBot{ID: id}).Updates(changes).Error; err != nil {
			return repository.WebhookUpdateResult{}, err
		}
	}

	if args.Name.Valid {
		if len(args.Name.V) == 0 || utf8.RuneCountInString(args.Name.V) > 32 {
			return repository.WebhookUpdateResult{}, repository.ArgError("args.Name", "Name must be non-empty and shorter than 33 characters")
		}

		if err := tx.Model(&model.User{ID: w.BotUserID}).Update("display_name", args.Name.V).Error; err != nil {
			return repository.WebhookUpdateResult{}, err
		}
	}
	if args.Name.Valid {
		repo.invalidateUser(ctx, w.BotUserID)
	}
	return repository.WebhookUpdateResult{
		BotUserID:      w.BotUserID,
		WebhookUpdated: len(changes) > 0,
		UserUpdated:    args.Name.Valid,
	}, nil
}

// DeleteWebhook implements WebhookRepository interface.
func (repo *Repository) DeleteWebhook(ctx context.Context, id uuid.UUID) error {
	if id == uuid.Nil {
		return repository.ErrNilID
	}
	tx, err := repo.requireTx(ctx)
	if err != nil {
		return err
	}
	var b model.WebhookBot
	if err := forUpdate(tx).Take(&b, &model.WebhookBot{ID: id}).Error; err != nil {
		return convertError(err)
	}

	if err := tx.Delete(&model.WebhookBot{ID: id}).Error; err != nil {
		return err
	}
	repo.invalidateUser(ctx, b.BotUserID)
	return tx.Model(&model.User{}).Where(&model.User{ID: b.BotUserID}).Update("status", model.UserAccountStatusDeactivated).Error
}

// GetWebhook implements WebhookRepository interface.
func (repo *Repository) GetWebhook(ctx context.Context, id uuid.UUID) (model.Webhook, error) {
	if id == uuid.Nil {
		return nil, repository.ErrNotFound
	}
	b := &model.WebhookBot{}
	if err := repo.dbFor(ctx).Preload("BotUser").Where(&model.WebhookBot{ID: id}).Take(b).Error; err != nil {
		return nil, convertError(err)
	}
	return b, nil
}

// GetWebhookByBotUserID implements WebhookRepository interface.
func (repo *Repository) GetWebhookByBotUserID(ctx context.Context, id uuid.UUID) (model.Webhook, error) {
	if id == uuid.Nil {
		return nil, repository.ErrNotFound
	}
	b := &model.WebhookBot{}
	if err := repo.dbFor(ctx).Preload("BotUser").Where(&model.WebhookBot{BotUserID: id}).Take(b).Error; err != nil {
		return nil, convertError(err)
	}
	return b, nil
}

// GetAllWebhooks implements WebhookRepository interface.
func (repo *Repository) GetAllWebhooks(ctx context.Context) (arr []model.Webhook, err error) {
	var webhooks []*model.WebhookBot
	err = repo.dbFor(ctx).Preload("BotUser").Find(&webhooks).Error
	if err != nil {
		return nil, err
	}
	arr = make([]model.Webhook, 0, len(webhooks))
	for _, v := range webhooks {
		arr = append(arr, v)
	}
	return arr, nil
}

// GetWebhooksByCreator implements WebhookRepository interface.
func (repo *Repository) GetWebhooksByCreator(ctx context.Context, creatorID uuid.UUID) (arr []model.Webhook, err error) {
	arr = make([]model.Webhook, 0)
	if creatorID == uuid.Nil {
		return arr, nil
	}

	var webhooks []*model.WebhookBot
	err = repo.dbFor(ctx).Preload("BotUser").Where(&model.WebhookBot{CreatorID: creatorID}).Find(&webhooks).Error
	if err != nil {
		return nil, err
	}
	for _, v := range webhooks {
		arr = append(arr, v)
	}
	return arr, nil
}
