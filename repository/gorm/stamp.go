package gorm

import (
	"context"
	"errors"
	"sort"
	"time"

	vd "github.com/go-ozzo/ozzo-validation/v4"
	"github.com/gofrs/uuid"
	"github.com/motoki317/sc"
	"gorm.io/gorm"

	"github.com/traPtitech/traQ/model"
	"github.com/traPtitech/traQ/repository"
	"github.com/traPtitech/traQ/utils/etag"
	"github.com/traPtitech/traQ/utils/gormutil"
	"github.com/traPtitech/traQ/utils/validator"
)

var _ repository.StampRepository = (*stampRepository)(nil)

type stampRepository struct {
	repo    *Repository
	stamps  *sc.Cache[struct{}, map[uuid.UUID]*model.Stamp]
	perType *sc.Cache[repository.StampType, *etag.Entity[[]*model.StampWithThumbnail]]
}

func makeStampRepository(repo *Repository) *stampRepository {
	// Lazy load
	r := &stampRepository{repo: repo}
	r.stamps = sc.NewMust(r.loadStamps, 365*24*time.Hour, 365*24*time.Hour)
	r.perType = sc.NewMust(r.loadFilteredStamps, 365*24*time.Hour, 365*24*time.Hour)
	return r
}

func (r *stampRepository) loadStamps(ctx context.Context, _ struct{}) (map[uuid.UUID]*model.Stamp, error) {
	var stamps []*model.Stamp
	if err := r.repo.DB(ctx).Find(&stamps).Error; err != nil {
		return nil, err
	}
	stampsMap := make(map[uuid.UUID]*model.Stamp, len(stamps))
	for _, s := range stamps {
		stampsMap[s.ID] = s
	}
	return stampsMap, nil
}

func (r *stampRepository) stampMap(ctx context.Context) (map[uuid.UUID]*model.Stamp, error) {
	if state, err := transactionFromContext(ctx, r.repo.db); err != nil {
		return nil, err
	} else if state != nil {
		return r.loadStamps(ctx, struct{}{})
	}
	return r.stamps.Get(ctx, struct{}{})
}

func (r *stampRepository) loadFilteredStamps(ctx context.Context, stampType repository.StampType) (*etag.Entity[[]*model.StampWithThumbnail], error) {
	stamps, err := r.stampMap(ctx)
	if err != nil {
		return nil, err
	}
	arr := make([]*model.StampWithThumbnail, 0, len(stamps))

	IDs := make([]uuid.UUID, 0, len(stamps))
	stampsWithThumbnail := make([]*model.StampWithThumbnail, 0, len(stamps))
	for _, stamp := range stamps {
		IDs = append(IDs, stamp.FileID)
	}

	thumbnails := make([]uuid.UUID, 0, len(stamps))
	if err := r.repo.DB(ctx).
		Table("files_thumbnails").
		Select("file_id").
		Where("file_id IN (?)", IDs).
		Find(&thumbnails).
		Error; err != nil {
		return nil, err
	}
	thumbnailExists := make(map[uuid.UUID]struct{}, len(thumbnails))
	for _, v := range thumbnails {
		thumbnailExists[v] = struct{}{}
	}

	for _, stamp := range stamps {
		_, ok := thumbnailExists[stamp.FileID]
		stampsWithThumbnail = append(stampsWithThumbnail, &model.StampWithThumbnail{
			Stamp:        stamp,
			HasThumbnail: ok,
		})
	}

	switch stampType {
	case repository.StampTypeAll:
		arr = append(arr, stampsWithThumbnail...)
	case repository.StampTypeUnicode:
		for _, s := range stampsWithThumbnail {
			if s.IsUnicode {
				arr = append(arr, s)
			}
		}
	case repository.StampTypeOriginal:
		for _, s := range stampsWithThumbnail {
			if !s.IsUnicode {
				arr = append(arr, s)
			}
		}
	default:
		return nil, errors.New("unknown stamp type")
	}

	sort.Slice(arr, func(i, j int) bool { return arr[i].ID.String() < arr[j].ID.String() })

	stampsWithEtag, err := etag.NewEntity(arr)
	if err != nil {
		return nil, err
	}

	return stampsWithEtag, nil
}

func (r *stampRepository) InvalidateStampCache() {
	r.stamps.Purge()
	r.perType.Purge()
}

func (r *stampRepository) getStamp(ctx context.Context, id uuid.UUID) (s *model.Stamp, ok bool, err error) {
	if state, err := transactionFromContext(ctx, r.repo.db); err != nil {
		return nil, false, err
	} else if state != nil {
		var stamp model.Stamp
		err := r.repo.DB(ctx).Take(&stamp, &model.Stamp{ID: id}).Error
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, false, nil
		}
		if err != nil {
			return nil, false, err
		}
		return &stamp, true, nil
	}
	stamps, err := r.stamps.Get(ctx, struct{}{})
	if err != nil {
		return nil, false, err
	}
	s, ok = stamps[id]
	return
}

func (r *stampRepository) allStampsExist(ctx context.Context, ids []uuid.UUID) (ok bool, err error) {
	if state, err := transactionFromContext(ctx, r.repo.db); err != nil {
		return false, err
	} else if state != nil {
		// パレット内で同じスタンプを複数回指定できる。
		unique := make(map[uuid.UUID]struct{}, len(ids))
		for _, id := range ids {
			unique[id] = struct{}{}
		}
		var count int64
		err := r.repo.DB(ctx).Model(&model.Stamp{}).Where("id IN ?", ids).Count(&count).Error
		return count == int64(len(unique)), err
	}
	stamps, err := r.stamps.Get(ctx, struct{}{})
	if err != nil {
		return false, err
	}
	for _, id := range ids {
		if _, ok := stamps[id]; !ok {
			return false, nil
		}
	}
	return true, nil
}

// CreateStamp implements StampRepository interface.
func (r *stampRepository) CreateStamp(ctx context.Context, args repository.CreateStampArgs) (s *model.Stamp, err error) {
	stamp := &model.Stamp{
		ID:        uuid.Must(uuid.NewV7()),
		Name:      args.Name,
		FileID:    args.FileID,
		CreatorID: args.CreatorID, // uuid.Nilを許容する
		IsUnicode: args.IsUnicode,
	}

	tx, err := r.repo.RequireTx(ctx)
	if err != nil {
		return nil, err
	}
	// 名前チェック
	if err := vd.Validate(stamp.Name, validator.StampNameRuleRequired...); err != nil {
		return nil, repository.ArgError("name", err.Error())
	}
	// ファイル存在チェック
	if stamp.FileID == uuid.Nil {
		return nil, repository.ArgError("fileID", "FileID's file is not found")
	}
	if exists, err := gormutil.RecordExists(forUpdate(tx), &model.FileMeta{ID: stamp.FileID}); err != nil {
		return nil, err
	} else if !exists {
		return nil, repository.ArgError("fileID", "fileID's file is not found")
	}

	if err := tx.Create(stamp).Error; err != nil {
		if gormutil.IsMySQLDuplicatedRecordErr(err) {
			return nil, repository.ErrAlreadyExists
		}
		return nil, err
	}
	return stamp, nil
}

// UpdateStamp implements StampRepository interface.
func (r *stampRepository) UpdateStamp(ctx context.Context, id uuid.UUID, args repository.UpdateStampArgs) (*model.Stamp, error) {
	if id == uuid.Nil {
		return nil, repository.ErrNilID
	}

	var s model.Stamp
	changes := map[string]interface{}{}
	tx, err := r.repo.RequireTx(ctx)
	if err != nil {
		return nil, err
	}
	if err := forUpdate(tx).First(&s, &model.Stamp{ID: id}).Error; err != nil {
		return nil, convertError(err)
	}

	if args.Name.Valid && s.Name != args.Name.V {
		if err := vd.Validate(args.Name.V, validator.StampNameRuleRequired...); err != nil {
			return nil, repository.ArgError("args.Name", err.Error())
		}
		changes["name"] = args.Name.V
	}
	if args.FileID.Valid {
		// 存在チェック
		if args.FileID.V == uuid.Nil {
			return nil, repository.ArgError("args.FileID", "FileID's file is not found")
		}
		if exists, err := gormutil.RecordExists(forUpdate(tx), &model.FileMeta{ID: args.FileID.V}); err != nil {
			return nil, err
		} else if !exists {
			return nil, repository.ArgError("args.FileID", "FileID's file is not found")
		}
		changes["file_id"] = args.FileID.V
	}
	if args.CreatorID.Valid {
		// uuid.Nilを許容する
		changes["creator_id"] = args.CreatorID.V
	}

	if len(changes) == 0 {
		return nil, nil
	}
	if err := tx.Model(&s).Updates(changes).Error; err != nil {
		if gormutil.IsMySQLDuplicatedRecordErr(err) {
			return nil, repository.ErrAlreadyExists
		}
		return nil, err
	}
	return &s, nil
}

// GetStamp implements StampRepository interface.
func (r *stampRepository) GetStamp(ctx context.Context, id uuid.UUID) (s *model.Stamp, err error) {
	if id == uuid.Nil {
		return nil, repository.ErrNotFound
	}

	s, ok, err := r.getStamp(ctx, id)
	if err != nil {
		return nil, err
	}
	if ok {
		return s, nil
	}
	return nil, repository.ErrNotFound
}

// GetStampByName implements StampRepository interface.
func (r *stampRepository) GetStampByName(ctx context.Context, name string) (s *model.Stamp, err error) {
	if len(name) == 0 {
		return nil, repository.ErrNotFound
	}
	s = &model.Stamp{}
	if err := r.repo.DB(ctx).First(s, &model.Stamp{Name: name}).Error; err != nil {
		return nil, convertError(err)
	}
	return s, nil
}

// DeleteStamp implements StampRepository interface.
func (r *stampRepository) DeleteStamp(ctx context.Context, id uuid.UUID) (err error) {
	if id == uuid.Nil {
		return repository.ErrNilID
	}

	tx, err := r.repo.RequireTx(ctx)
	if err != nil {
		return err
	}
	result := tx.Delete(&model.Stamp{ID: id})
	if result.Error != nil {
		return result.Error
	}
	if result.RowsAffected == 0 {
		return repository.ErrNotFound
	}
	return nil
}

// GetAllStampsWithThumbnail implements StampRepository interface.
func (r *stampRepository) GetAllStampsWithThumbnail(ctx context.Context, stampType repository.StampType) (*etag.Entity[[]*model.StampWithThumbnail], error) {
	if state, err := transactionFromContext(ctx, r.repo.db); err != nil {
		return nil, err
	} else if state != nil {
		return r.loadFilteredStamps(ctx, stampType)
	}
	return r.perType.Get(ctx, stampType)
}

// StampExists implements StampRepository interface.
func (r *stampRepository) StampExists(ctx context.Context, id uuid.UUID) (bool, error) {
	if id == uuid.Nil {
		return false, nil
	}

	_, ok, err := r.getStamp(ctx, id)
	if err != nil {
		return false, err
	}
	return ok, nil
}

// ExistStamps implements StampRepository interface.
func (r *stampRepository) ExistStamps(ctx context.Context, stampIDs []uuid.UUID) (err error) {
	ok, err := r.allStampsExist(ctx, stampIDs)
	if err != nil {
		return err
	}
	if ok {
		return nil
	}
	return repository.ArgError("stamp", "stamp is not found")
}

// GetUserStampHistory implements StampRepository interface.
func (r *stampRepository) GetUserStampHistory(ctx context.Context, userID uuid.UUID, limit int) (h []*model.UserStampHistory, err error) {
	h = make([]*model.UserStampHistory, 0)
	if userID == uuid.Nil {
		return
	}

	err = r.repo.DB(ctx).
		Table("messages_stamps ms1").
		Select("ms1.stamp_id, ms1.updated_at AS datetime").
		Joins("LEFT JOIN messages_stamps ms2 ON (ms1.updated_at < ms2.updated_at AND ms1.stamp_id = ms2.stamp_id AND ms1.user_id = ms2.user_id)").
		Where("ms2.stamp_id IS NULL AND ms1.user_id = ?", userID).
		Order("datetime DESC").
		Limit(limit).
		Scan(&h).
		Error
	return
}

// GetUserStampRecommendations implements StampRepository interface.
//
// スコアリングアルゴリズム:
// 各スタンプの使用履歴に対して 1/(経過日数+1)^0.8 のスコアを計算し、合計値でランキングします。
// これにより、使用頻度が高く、かつ直近で使用されたスタンプほど高いスコアを得ます。
// 例: 今日使用 → 1.0, 7日前 → 0.19, 30日前 → 0.07
func (r *stampRepository) GetUserStampRecommendations(ctx context.Context, userID uuid.UUID, limit int) (recs []*model.UserStampRecommendation, err error) {
	recs = make([]*model.UserStampRecommendation, 0)
	if userID == uuid.Nil {
		return
	}

	// 最新のn件のみを対象に計算する (パフォーマンス対策)
	const historyLimit = 10000

	recentStamps := r.repo.DB(ctx).
		Table("messages_stamps USE INDEX (idx_messages_stamps_user_id_updated_at_stamp_id)").
		Select("stamp_id, updated_at").
		Where("user_id = ?", userID).
		Order("updated_at DESC").
		Limit(historyLimit)

	err = r.repo.DB(ctx).
		Table("(?) AS recent_stamps", recentStamps).
		Select("stamp_id, SUM(1 / POWER(GREATEST(DATEDIFF(NOW(), recent_stamps.updated_at), 0) + 1, 0.8)) AS score").
		Group("stamp_id").
		Joins("LEFT JOIN stamps ON stamps.id = recent_stamps.stamp_id").
		Where("stamps.id IS NOT NULL").
		Order("score DESC").
		Limit(limit).
		Scan(&recs).
		Error
	return
}

// GetStampStats implements StampRepository interface
func (r *stampRepository) GetStampStats(ctx context.Context, stampID uuid.UUID) (*model.StampStats, error) {
	if stampID == uuid.Nil {
		return nil, repository.ErrNilID
	}

	if ok, err := gormutil.
		RecordExists(r.repo.DB(ctx), &model.Stamp{ID: stampID}); err != nil {
		return nil, err
	} else if !ok {
		return nil, repository.ErrNotFound
	}
	var stats model.StampStats
	if err := r.repo.DB(ctx).
		Unscoped().
		Model(&model.MessageStamp{}).
		Select("COUNT(stamp_id) AS count", "COALESCE(SUM(count), 0) AS total_count").
		Where(&model.MessageStamp{StampID: stampID}).
		Find(&stats).
		Error; err != nil {
		return nil, err
	}
	return &stats, nil
}
