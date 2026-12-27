package gorm

import (
	"context"
	"time"

	"github.com/gofrs/uuid"

	"github.com/traPtitech/traQ/model"
	"github.com/traPtitech/traQ/repository"
)

// CreateImageEmbeddingJob implements ImageEmbeddingJobRepository interface.
func (repo *Repository) CreateImageEmbeddingJob(ctx context.Context, args repository.CreateImageEmbeddingJobArgs) error {
	if args.JobID == uuid.Nil || args.MessageID == uuid.Nil || args.FileID == uuid.Nil {
		return repository.ErrNilID
	}
	job := &model.ImageEmbeddingJob{
		JobID:     args.JobID,
		MessageID: args.MessageID,
		FileID:    args.FileID,
		Status:    model.ImageEmbeddingJobPending,
	}
	return repo.db.WithContext(ctx).Create(job).Error
}

// GetImageEmbeddingJob implements ImageEmbeddingJobRepository interface.
func (repo *Repository) GetImageEmbeddingJob(ctx context.Context, jobID uuid.UUID) (*model.ImageEmbeddingJob, error) {
	if jobID == uuid.Nil {
		return nil, repository.ErrNilID
	}
	job := &model.ImageEmbeddingJob{}
	if err := repo.db.WithContext(ctx).First(job, &model.ImageEmbeddingJob{JobID: jobID}).Error; err != nil {
		return nil, convertError(err)
	}
	return job, nil
}

// UpdateImageEmbeddingJobStatus implements ImageEmbeddingJobRepository interface.
func (repo *Repository) UpdateImageEmbeddingJobStatus(ctx context.Context, jobID uuid.UUID, status model.ImageEmbeddingJobStatus) error {
	if jobID == uuid.Nil {
		return repository.ErrNilID
	}
	db := repo.db.WithContext(ctx)
	result := db.
		Model(&model.ImageEmbeddingJob{}).
		Where("job_id = ?", jobID).
		Where("status NOT IN ?", []model.ImageEmbeddingJobStatus{
			model.ImageEmbeddingJobCompleted,
			model.ImageEmbeddingJobFailed,
		}).
		Update("status", status)
	if result.Error != nil {
		return result.Error
	}
	if result.RowsAffected > 0 {
		return nil
	}
	var count int64
	if err := db.Model(&model.ImageEmbeddingJob{}).Where("job_id = ?", jobID).Count(&count).Error; err != nil {
		return err
	}
	if count == 0 {
		return repository.ErrNotFound
	}
	return nil
}

// GetUnfinishedImageEmbeddingJobs implements ImageEmbeddingJobRepository interface.
func (repo *Repository) GetUnfinishedImageEmbeddingJobs(ctx context.Context, limit int) ([]*model.ImageEmbeddingJob, error) {
	jobs := make([]*model.ImageEmbeddingJob, 0)
	tx := repo.db.WithContext(ctx).
		Where("status IN ?", []model.ImageEmbeddingJobStatus{
			model.ImageEmbeddingJobPending,
			model.ImageEmbeddingJobProcessing,
		}).
		Order("created_at ASC")
	if limit > 0 {
		tx = tx.Limit(limit)
	}
	if err := tx.Find(&jobs).Error; err != nil {
		return nil, err
	}
	return jobs, nil
}

// CountUnfinishedImageEmbeddingJobs implements ImageEmbeddingJobRepository interface.
func (repo *Repository) CountUnfinishedImageEmbeddingJobs(ctx context.Context) (int64, error) {
	var count int64
	err := repo.db.WithContext(ctx).
		Model(&model.ImageEmbeddingJob{}).
		Where("status IN ?", []model.ImageEmbeddingJobStatus{
			model.ImageEmbeddingJobPending,
			model.ImageEmbeddingJobProcessing,
		}).
		Count(&count).
		Error
	return count, err
}

// GetImageEmbeddingJobsByMessageIDs implements ImageEmbeddingJobRepository interface.
func (repo *Repository) GetImageEmbeddingJobsByMessageIDs(ctx context.Context, messageIDs []uuid.UUID) ([]*model.ImageEmbeddingJob, error) {
	jobs := make([]*model.ImageEmbeddingJob, 0)
	if len(messageIDs) == 0 {
		return jobs, nil
	}
	if err := repo.db.WithContext(ctx).
		Where("message_id IN ?", messageIDs).
		Order("created_at ASC").
		Find(&jobs).
		Error; err != nil {
		return nil, err
	}
	return jobs, nil
}

// DeleteFinishedImageEmbeddingJobsBefore implements ImageEmbeddingJobRepository interface.
func (repo *Repository) DeleteFinishedImageEmbeddingJobsBefore(ctx context.Context, before time.Time) error {
	return repo.db.WithContext(ctx).
		Where("status IN ?", []model.ImageEmbeddingJobStatus{
			model.ImageEmbeddingJobCompleted,
			model.ImageEmbeddingJobFailed,
		}).
		Where("updated_at < ?", before).
		Delete(&model.ImageEmbeddingJob{}).
		Error
}

// DeleteAllImageEmbeddingJobs implements ImageEmbeddingJobRepository interface.
func (repo *Repository) DeleteAllImageEmbeddingJobs(ctx context.Context) error {
	return repo.db.WithContext(ctx).
		Where("1 = 1").
		Delete(&model.ImageEmbeddingJob{}).
		Error
}
