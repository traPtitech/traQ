package search

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/elastic/go-elasticsearch/v8/esutil"
	"github.com/gofrs/uuid"
	"go.uber.org/zap"

	"github.com/traPtitech/traQ/model"
	"github.com/traPtitech/traQ/repository"
	"github.com/traPtitech/traQ/utils/jsonutil"
	"github.com/traPtitech/traQ/utils/message"
)

const (
	syncInterval    = 1 * time.Minute
	syncMessageBulk = 250
)

var embeddableImageMIMETypes = map[string]struct{}{
	"image/png":  {},
	"image/jpeg": {},
	"image/webp": {},
}

type attributes struct {
	To             []uuid.UUID
	Citation       []uuid.UUID
	HasURL         bool
	HasAttachments bool
	HasImage       bool
	HasVideo       bool
	HasAudio       bool
	// ImageFileIDs embedding-serverに送信できる画像の添付ファイルIDリスト（重複除外済み）
	ImageFileIDs []uuid.UUID
}

// ユーザーがbotかどうかのcache
type userCache map[uuid.UUID]bool

// convertMessageCreated 新規メッセージをesへ入れる型に変換する
func (e *esEngine) convertMessageCreated(ctx context.Context, m *model.Message, parseResult *message.ParseResult, userCache userCache) (*esMessageDoc, *attributes, error) {
	var isBot, ok bool
	if isBot, ok = userCache[m.UserID]; !ok {
		// 新規ユーザー or キャッシュが存在しない
		user, err := e.repo.GetUser(ctx, m.UserID, false)
		if err != nil {
			return nil, nil, err
		}
		isBot = user.IsBot()
	}

	attr := e.getAttributes(ctx, m, parseResult)

	return &esMessageDoc{
		UserID:         m.UserID,
		ChannelID:      m.ChannelID,
		IsPublic:       e.cm.IsPublicChannel(ctx, m.ChannelID),
		Bot:            isBot,
		Text:           m.Text,
		CreatedAt:      m.CreatedAt,
		UpdatedAt:      m.UpdatedAt,
		To:             attr.To,
		Citation:       attr.Citation,
		HasURL:         attr.HasURL,
		HasAttachments: attr.HasAttachments,
		HasImage:       attr.HasImage,
		HasVideo:       attr.HasVideo,
		HasAudio:       attr.HasAudio,
	}, attr, nil
}

// convertMessageUpdated 既存メッセージの更新情報をesへ入れる型に変換する
func (e *esEngine) convertMessageUpdated(ctx context.Context, m *model.Message, parseResult *message.ParseResult) *esMessageDocUpdate {
	attr := e.getAttributes(ctx, m, parseResult)
	// Updateする項目のみ
	doc := &esMessageDocUpdate{
		Text:           m.Text,
		UpdatedAt:      m.UpdatedAt,
		Citation:       attr.Citation,
		HasURL:         attr.HasURL,
		HasAttachments: attr.HasAttachments,
		HasImage:       attr.HasImage,
		HasVideo:       attr.HasVideo,
		HasAudio:       attr.HasAudio,
	}
	if !attr.HasImage {
		empty := []esImageVector{}
		doc.ImageVectors = &empty
	}
	return doc
}

func (e *esEngine) getAttributes(ctx context.Context, m *model.Message, parseResult *message.ParseResult) *attributes {
	return collectAttributes(ctx, e.repo, e.l, m, parseResult)
}

func collectAttributes(ctx context.Context, repo repository.Repository, logger *zap.Logger, m *model.Message, parseResult *message.ParseResult) *attributes {
	attr := &attributes{
		To:             append(parseResult.Mentions, parseResult.GroupMentions...),
		Citation:       parseResult.Citation,
		HasURL:         strings.Contains(m.Text, "http://") || strings.Contains(m.Text, "https://"),
		HasAttachments: len(parseResult.Attachments) != 0,
	}

	seenImages := make(map[uuid.UUID]struct{})
	for _, attachmentID := range parseResult.Attachments {
		if ctx.Err() != nil {
			break
		}
		meta, err := repo.GetFileMeta(ctx, attachmentID)
		if err != nil {
			if ctx.Err() != nil {
				break
			}
			logger.Warn(err.Error(), zap.Error(err))
			continue
		}
		mimeType := strings.ToLower(meta.Mime)
		switch {
		case strings.HasPrefix(mimeType, "image/"):
			attr.HasImage = true
			if isEmbeddableImage(meta) {
				if _, ok := seenImages[attachmentID]; !ok {
					seenImages[attachmentID] = struct{}{}
					attr.ImageFileIDs = append(attr.ImageFileIDs, attachmentID)
				}
			}
		case strings.HasPrefix(mimeType, "video/"):
			attr.HasVideo = true
		case strings.HasPrefix(mimeType, "audio/"):
			attr.HasAudio = true
		}
	}

	return attr
}

func collectEmbeddableImageFileIDs(ctx context.Context, repo repository.Repository, logger *zap.Logger, msg *model.Message) []uuid.UUID {
	return collectAttributes(ctx, repo, logger, msg, message.Parse(msg.Text)).ImageFileIDs
}

func isEmbeddableImage(meta *model.FileMeta) bool {
	if meta.IsAnimatedImage {
		return false
	}
	if meta.Size > maxEmbeddingImageSize {
		return false
	}
	_, ok := embeddableImageMIMETypes[strings.ToLower(meta.Mime)]
	return ok
}

func (e *esEngine) syncLoop(ctx context.Context) {
	t := time.NewTicker(syncInterval)
	defer t.Stop()
	for {
		if err := e.sync(ctx); err != nil {
			if ctx.Err() != nil {
				return
			}
			e.l.Error(err.Error(), zap.Error(err))
		}

		select {
		case <-t.C:
		case <-ctx.Done():
			return
		}
	}
}

func (e *esEngine) newUserCache(ctx context.Context) (userCache, error) {
	users, err := e.repo.GetUsers(ctx, repository.UsersQuery{})
	if err != nil {
		return nil, err
	}
	e.l.Debug("making user cache of size", zap.Int("size", len(users)))

	cache := make(map[uuid.UUID]bool, len(users))
	for _, u := range users {
		cache[u.GetID()] = u.IsBot()
	}
	return cache, nil
}

// sync メッセージを repository.MessageRepository から読み取り、esへindexします
func (e *esEngine) sync(ctx context.Context) error {
	e.l.Debug("syncing messages with es")

	lastSynced, err := e.lastInsertedUpdated(ctx)
	if err != nil {
		return err
	}

	var userCache userCache
	lastInsert := lastSynced
	for {
		messages, more, err := e.repo.GetUpdatedMessagesAfter(ctx, lastInsert, syncMessageBulk)
		if err != nil {
			return err
		}
		if len(messages) == 0 {
			break
		}
		lastInsert = messages[len(messages)-1].UpdatedAt

		// NOTE: index時にBotかどうかを確認するN+1問題へのworkaround
		// ユーザーキャッシュサービスができたら書き換えても良い
		if userCache == nil && more {
			// 新規メッセージが2ページ以上の時のみデータが入ったキャッシュを作成
			userCache, err = e.newUserCache(ctx)
			if err != nil {
				return err
			}
		}

		if err := syncNewMessages(ctx, e, messages, lastInsert, lastSynced, userCache); err != nil {
			return err
		}

		if !more {
			break
		}
	}

	lastDelete := lastSynced
	for {
		messages, more, err := e.repo.GetDeletedMessagesAfter(ctx, lastDelete, syncMessageBulk)
		if err != nil {
			return err
		}
		if len(messages) == 0 {
			break
		}
		if !messages[len(messages)-1].DeletedAt.Valid {
			return errors.New("expected DeletedAt to exist, but found nil")
		}
		lastDelete = messages[len(messages)-1].DeletedAt.Time

		if err := syncDeletedMessages(ctx, e, messages, lastDelete, lastSynced); err != nil {
			return err
		}

		if !more {
			break
		}
	}

	return nil
}

func (e *esEngine) enqueueImageTasks(tasks []imageProcessTask) {
	if !e.imageSearchAvailable() {
		return
	}
	if e.imageTaskCh != nil {
		dropped := 0
		for _, task := range tasks {
			select {
			case e.imageTaskCh <- task:
			default:
				dropped++
			}
		}
		if dropped > 0 {
			e.l.Warn("image submission queue is full, dropping tasks (run 'traQ image-index create' to backfill)",
				zap.Int("dropped", dropped))
		}
		return
	}

	ctx := e.baseContext()
	e.wg.Add(1)
	go func() {
		defer e.wg.Done()
		e.images.submitImageTasks(ctx, tasks)
	}()
}

func syncNewMessages(ctx context.Context, e *esEngine, messages []*model.Message, lastInsert time.Time, lastSynced time.Time, userCache userCache) (err error) {
	bulkIndexer, err := esutil.NewBulkIndexer(esutil.BulkIndexerConfig{
		Client: e.client,
		Index:  getIndexName(esMessageIndex),
	})
	if err != nil {
		return err
	}

	var imageTasks []imageProcessTask

	defer func() {
		closeErr := bulkIndexer.Close(ctx)
		if err != nil && closeErr != nil { // エラーが発生してからdeferに来た時、エラーの上書きを防ぐ。
			err = fmt.Errorf("error in bulk index: %w.\nerror in closing bulk indexer: %w", err, closeErr)
			return
		}
		if err != nil {
			return
		}
		if closeErr != nil {
			err = closeErr
			return
		}

		e.l.Info(fmt.Sprintf("indexed %v message(s) to index, updated %v message(s) on index, failed %v message(s), last insert %v",
			bulkIndexer.Stats().NumIndexed, bulkIndexer.Stats().NumUpdated, bulkIndexer.Stats().NumFailed, lastInsert))

		// 非同期で画像ジョブを登録する
		if len(imageTasks) > 0 && e.imageSearchAvailable() {
			e.enqueueImageTasks(imageTasks)
		}
	}()

	for _, v := range messages {
		if v.CreatedAt.After(lastSynced) {
			parseResult := message.Parse(v.Text)
			doc, attr, err := e.convertMessageCreated(ctx, v, parseResult, userCache)
			if err != nil {
				return err
			}

			// 画像が含まれている場合、非同期処理タスクを作成
			for _, fileID := range attr.ImageFileIDs {
				imageTasks = append(imageTasks, imageProcessTask{
					MessageID: v.ID,
					FileID:    fileID,
				})
			}

			data, err := jsonutil.Marshal(*doc)
			if err != nil {
				return err
			}

			err = bulkIndexer.Add(ctx, esutil.BulkIndexerItem{
				Action:     "index",
				DocumentID: v.ID.String(),
				Body:       bytes.NewReader(data),
			})
			if err != nil {
				return err
			}
		} else {
			doc := e.convertMessageUpdated(ctx, v, message.Parse(v.Text))

			data, err := jsonutil.Marshal(map[string]any{"doc": *doc})
			if err != nil {
				return err
			}

			err = bulkIndexer.Add(ctx, esutil.BulkIndexerItem{
				Action:     "update",
				DocumentID: v.ID.String(),
				Body:       bytes.NewReader(data),
			})
			if err != nil {
				return err
			}
		}
	}

	return nil
}

func syncDeletedMessages(ctx context.Context, e *esEngine, messages []*model.Message, lastDelete time.Time, lastSynced time.Time) (err error) {
	bulkIndexer, err := esutil.NewBulkIndexer(esutil.BulkIndexerConfig{
		Client: e.client,
		Index:  getIndexName(esMessageIndex),
	})
	if err != nil {
		return err
	}

	defer func() {
		closeErr := bulkIndexer.Close(ctx)
		if err != nil && closeErr != nil { // エラーが発生してからdeferに来た時、エラーの上書きを防ぐ
			err = fmt.Errorf("error in bulk index: %w.\nerror in closing bulk indexer: %w", err, closeErr)
			return
		}
		if err != nil {
			return
		}
		if closeErr != nil {
			err = closeErr
			return
		}

		e.l.Info(fmt.Sprintf("deleted %v message(s) from index, failed %v message(s),  last delete %v",
			bulkIndexer.Stats().NumDeleted, bulkIndexer.Stats().NumFailed, lastDelete))
	}()

	for _, v := range messages {
		if v.CreatedAt.After(lastSynced) {
			continue
		}
		err = bulkIndexer.Add(ctx, esutil.BulkIndexerItem{
			Action:     "delete",
			DocumentID: v.ID.String(),
		})
		if err != nil {
			return err
		}
	}

	return nil
}

// lastInsertedUpdated esに存在している、updatedAtが一番新しいメッセージの値を取得します
func (e *esEngine) lastInsertedUpdated(ctx context.Context) (time.Time, error) {
	sr, err := e.client.Search(
		e.client.Search.WithContext(ctx),
		e.client.Search.WithIndex(getIndexName(esMessageIndex)),
		e.client.Search.WithSort("updatedAt:desc"),
		e.client.Search.WithSize(1),
		e.client.Search.WithSource("updatedAt"))
	if err != nil {
		return time.Time{}, err
	}
	defer sr.Body.Close()

	if sr.IsError() {
		return time.Time{}, fmt.Errorf("failed to search last updated message: [%d] %s", sr.StatusCode, readESErrorBody(sr.Body))
	}

	var res esSearchResponse
	if err := jsonutil.Decode(sr.Body, &res); err != nil {
		return time.Time{}, err
	}

	lastUpdatedDoc := res.Hits.Hits
	if len(lastUpdatedDoc) == 0 {
		return time.Time{}, nil
	}

	return lastUpdatedDoc[0].Source.UpdatedAt, nil
}
