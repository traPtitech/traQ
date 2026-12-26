package gorm

import (
	"context"
	"testing"
	"time"

	"github.com/gofrs/uuid"

	"github.com/traPtitech/traQ/model"
	"github.com/traPtitech/traQ/repository"
)

func TestRepositoryImpl_ImageEmbeddingJob(t *testing.T) {
	t.Parallel()
	repo, _, require := setup(t, ex3)
	ctx := context.Background()

	jobID := uuid.Must(uuid.NewV4())
	messageID := uuid.Must(uuid.NewV4())
	fileID := uuid.Must(uuid.NewV4())

	t.Run("create nil job", func(t *testing.T) {
		assert, _ := assertAndRequire(t)
		assert.EqualError(repo.CreateImageEmbeddingJob(ctx, nil), repository.ErrNilID.Error())
	})

	t.Run("create without job id", func(t *testing.T) {
		assert, _ := assertAndRequire(t)
		assert.EqualError(repo.CreateImageEmbeddingJob(ctx, &model.ImageEmbeddingJob{MessageID: messageID, FileID: fileID}), repository.ErrNilID.Error())
	})

	t.Run("create without message id", func(t *testing.T) {
		assert, _ := assertAndRequire(t)
		assert.EqualError(repo.CreateImageEmbeddingJob(ctx, &model.ImageEmbeddingJob{JobID: jobID, FileID: fileID}), repository.ErrNilID.Error())
	})

	t.Run("create without file id", func(t *testing.T) {
		assert, _ := assertAndRequire(t)
		assert.EqualError(repo.CreateImageEmbeddingJob(ctx, &model.ImageEmbeddingJob{JobID: jobID, MessageID: messageID}), repository.ErrNilID.Error())
	})

	t.Run("get nil id", func(t *testing.T) {
		assert, _ := assertAndRequire(t)
		_, err := repo.GetImageEmbeddingJob(ctx, uuid.Nil)
		assert.EqualError(err, repository.ErrNilID.Error())
	})

	t.Run("update nil id", func(t *testing.T) {
		assert, _ := assertAndRequire(t)
		assert.EqualError(repo.UpdateImageEmbeddingJobStatus(ctx, uuid.Nil, model.ImageEmbeddingJobFailed), repository.ErrNilID.Error())
	})

	t.Run("get not found", func(t *testing.T) {
		assert, _ := assertAndRequire(t)
		_, err := repo.GetImageEmbeddingJob(ctx, uuid.Must(uuid.NewV4()))
		assert.EqualError(err, repository.ErrNotFound.Error())
	})

	t.Run("update not found", func(t *testing.T) {
		assert, _ := assertAndRequire(t)
		assert.EqualError(repo.UpdateImageEmbeddingJobStatus(ctx, uuid.Must(uuid.NewV4()), model.ImageEmbeddingJobFailed), repository.ErrNotFound.Error())
	})

	initialCount, err := repo.CountUnfinishedImageEmbeddingJobs(ctx)
	require.NoError(err)

	job := &model.ImageEmbeddingJob{
		JobID:     jobID,
		MessageID: messageID,
		FileID:    fileID,
		Status:    model.ImageEmbeddingJobPending,
		CreatedAt: time.Now().Add(-2 * time.Hour),
		UpdatedAt: time.Now().Add(-2 * time.Hour),
	}
	require.NoError(repo.CreateImageEmbeddingJob(ctx, job))

	t.Run("get created job", func(t *testing.T) {
		assert, require := assertAndRequire(t)
		got, err := repo.GetImageEmbeddingJob(ctx, jobID)
		require.NoError(err)
		assert.Equal(model.ImageEmbeddingJobPending, got.Status)

		count, err := repo.CountUnfinishedImageEmbeddingJobs(ctx)
		require.NoError(err)
		assert.Equal(initialCount+1, count)
	})

	t.Run("update status", func(t *testing.T) {
		assert, require := assertAndRequire(t)
		require.NoError(repo.UpdateImageEmbeddingJobStatus(ctx, jobID, model.ImageEmbeddingJobProcessing))
		got, err := repo.GetImageEmbeddingJob(ctx, jobID)
		require.NoError(err)
		assert.Equal(model.ImageEmbeddingJobProcessing, got.Status)

		count, err := repo.CountUnfinishedImageEmbeddingJobs(ctx)
		require.NoError(err)
		assert.Equal(initialCount+1, count)
	})

	t.Run("update status idempotency", func(t *testing.T) {
		assert, require := assertAndRequire(t)
		require.NoError(repo.UpdateImageEmbeddingJobStatus(ctx, jobID, model.ImageEmbeddingJobProcessing))
		got, err := repo.GetImageEmbeddingJob(ctx, jobID)
		require.NoError(err)
		assert.Equal(model.ImageEmbeddingJobProcessing, got.Status)
	})

	t.Run("get unfinished ignores non-positive limit", func(t *testing.T) {
		assert, require := assertAndRequire(t)
		for _, limit := range []int{1000, 0, -1} {
			jobs, err := repo.GetUnfinishedImageEmbeddingJobs(ctx, limit)
			require.NoError(err)
			found := false
			for _, j := range jobs {
				if j.JobID == jobID {
					found = true
					break
				}
			}
			assert.True(found, "limit=%d", limit)
		}
	})

	t.Run("get by message ids ordered by created_at asc", func(t *testing.T) {
		assert, require := assertAndRequire(t)
		msgID := uuid.Must(uuid.NewV4())
		olderJobID := uuid.Must(uuid.NewV4())
		newerJobID := uuid.Must(uuid.NewV4())
		base := time.Now().Add(-time.Hour)

		require.NoError(repo.CreateImageEmbeddingJob(ctx, &model.ImageEmbeddingJob{
			JobID:     newerJobID,
			MessageID: msgID,
			FileID:    uuid.Must(uuid.NewV4()),
			Status:    model.ImageEmbeddingJobPending,
			CreatedAt: base.Add(2 * time.Minute),
			UpdatedAt: base.Add(2 * time.Minute),
		}))
		require.NoError(repo.CreateImageEmbeddingJob(ctx, &model.ImageEmbeddingJob{
			JobID:     olderJobID,
			MessageID: msgID,
			FileID:    uuid.Must(uuid.NewV4()),
			Status:    model.ImageEmbeddingJobPending,
			CreatedAt: base.Add(time.Minute),
			UpdatedAt: base.Add(time.Minute),
		}))

		byMessage, err := repo.GetImageEmbeddingJobsByMessageIDs(ctx, []uuid.UUID{msgID})
		require.NoError(err)
		require.Len(byMessage, 2)
		assert.Equal(olderJobID, byMessage[0].JobID)
		assert.Equal(newerJobID, byMessage[1].JobID)

		require.NoError(repo.UpdateImageEmbeddingJobStatus(ctx, olderJobID, model.ImageEmbeddingJobCompleted))
		require.NoError(repo.UpdateImageEmbeddingJobStatus(ctx, newerJobID, model.ImageEmbeddingJobCompleted))
	})

	t.Run("get by empty message ids", func(t *testing.T) {
		assert, require := assertAndRequire(t)
		byMessage, err := repo.GetImageEmbeddingJobsByMessageIDs(ctx, nil)
		require.NoError(err)
		assert.Empty(byMessage)
	})

	t.Run("update status does not overwrite finished status", func(t *testing.T) {
		assert, require := assertAndRequire(t)
		completedJobID := uuid.Must(uuid.NewV4())
		require.NoError(repo.CreateImageEmbeddingJob(ctx, &model.ImageEmbeddingJob{
			JobID:     completedJobID,
			MessageID: uuid.Must(uuid.NewV4()),
			FileID:    uuid.Must(uuid.NewV4()),
			Status:    model.ImageEmbeddingJobCompleted,
		}))

		require.NoError(repo.UpdateImageEmbeddingJobStatus(ctx, completedJobID, model.ImageEmbeddingJobProcessing))
		got, err := repo.GetImageEmbeddingJob(ctx, completedJobID)
		require.NoError(err)
		assert.Equal(model.ImageEmbeddingJobCompleted, got.Status)

		require.NoError(repo.UpdateImageEmbeddingJobStatus(ctx, completedJobID, model.ImageEmbeddingJobFailed))
		got, err = repo.GetImageEmbeddingJob(ctx, completedJobID)
		require.NoError(err)
		assert.Equal(model.ImageEmbeddingJobCompleted, got.Status)

		failedJobID := uuid.Must(uuid.NewV4())
		require.NoError(repo.CreateImageEmbeddingJob(ctx, &model.ImageEmbeddingJob{
			JobID:     failedJobID,
			MessageID: uuid.Must(uuid.NewV4()),
			FileID:    uuid.Must(uuid.NewV4()),
			Status:    model.ImageEmbeddingJobFailed,
		}))

		require.NoError(repo.UpdateImageEmbeddingJobStatus(ctx, failedJobID, model.ImageEmbeddingJobCompleted))
		got, err = repo.GetImageEmbeddingJob(ctx, failedJobID)
		require.NoError(err)
		assert.Equal(model.ImageEmbeddingJobFailed, got.Status)
	})

	t.Run("delete finished", func(t *testing.T) {
		assert, require := assertAndRequire(t)
		require.NoError(repo.UpdateImageEmbeddingJobStatus(ctx, jobID, model.ImageEmbeddingJobFailed))
		got, err := repo.GetImageEmbeddingJob(ctx, jobID)
		require.NoError(err)
		assert.Equal(model.ImageEmbeddingJobFailed, got.Status)

		count, err := repo.CountUnfinishedImageEmbeddingJobs(ctx)
		require.NoError(err)
		assert.Equal(initialCount, count)

		require.NoError(repo.DeleteFinishedImageEmbeddingJobsBefore(ctx, time.Now().Add(time.Hour)))
		_, err = repo.GetImageEmbeddingJob(ctx, jobID)
		assert.EqualError(err, repository.ErrNotFound.Error())
	})

	t.Run("delete all", func(t *testing.T) {
		assert, require := assertAndRequire(t)
		job2 := &model.ImageEmbeddingJob{
			JobID:     uuid.Must(uuid.NewV4()),
			MessageID: uuid.Must(uuid.NewV4()),
			FileID:    uuid.Must(uuid.NewV4()),
			Status:    model.ImageEmbeddingJobCompleted,
		}
		require.NoError(repo.CreateImageEmbeddingJob(ctx, job2))
		require.NoError(repo.DeleteAllImageEmbeddingJobs(ctx))
		_, err := repo.GetImageEmbeddingJob(ctx, job2.JobID)
		assert.EqualError(err, repository.ErrNotFound.Error())
	})
}
