package gorm

import (
	"testing"
	"time"

	"github.com/gofrs/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/traPtitech/traQ/model"
	"github.com/traPtitech/traQ/repository"
)

func mustCreateImageEmbeddingJob(t *testing.T, repo repository.Repository, args repository.CreateImageEmbeddingJobArgs) {
	t.Helper()
	require.NoError(t, repo.CreateImageEmbeddingJob(t.Context(), args))
}

func TestRepositoryImpl_CreateImageEmbeddingJob(t *testing.T) {
	t.Parallel()
	repo, _, _ := setup(t, common)

	jobID := uuid.Must(uuid.NewV4())
	messageID := uuid.Must(uuid.NewV4())
	fileID := uuid.Must(uuid.NewV4())

	t.Run("nil job id", func(t *testing.T) {
		t.Parallel()
		err := repo.CreateImageEmbeddingJob(t.Context(), repository.CreateImageEmbeddingJobArgs{MessageID: messageID, FileID: fileID})
		assert.ErrorIs(t, err, repository.ErrNilID)
	})

	t.Run("nil message id", func(t *testing.T) {
		t.Parallel()
		err := repo.CreateImageEmbeddingJob(t.Context(), repository.CreateImageEmbeddingJobArgs{JobID: jobID, FileID: fileID})
		assert.ErrorIs(t, err, repository.ErrNilID)
	})

	t.Run("nil file id", func(t *testing.T) {
		t.Parallel()
		err := repo.CreateImageEmbeddingJob(t.Context(), repository.CreateImageEmbeddingJobArgs{JobID: jobID, MessageID: messageID})
		assert.ErrorIs(t, err, repository.ErrNilID)
	})

	t.Run("success", func(t *testing.T) {
		t.Parallel()
		ctx := t.Context()
		if assert.NoError(t, repo.CreateImageEmbeddingJob(ctx, repository.CreateImageEmbeddingJobArgs{
			JobID:     jobID,
			MessageID: messageID,
			FileID:    fileID,
		})) {
			got, err := repo.GetImageEmbeddingJob(ctx, jobID)
			require.NoError(t, err)
			assert.Equal(t, jobID, got.JobID)
			assert.Equal(t, messageID, got.MessageID)
			assert.Equal(t, fileID, got.FileID)
			assert.Equal(t, model.ImageEmbeddingJobPending, got.Status)
		}
	})
}

func TestRepositoryImpl_GetImageEmbeddingJob(t *testing.T) {
	t.Parallel()
	repo, _, _ := setup(t, common)

	t.Run("nil id", func(t *testing.T) {
		t.Parallel()
		_, err := repo.GetImageEmbeddingJob(t.Context(), uuid.Nil)
		assert.ErrorIs(t, err, repository.ErrNilID)
	})

	t.Run("not found", func(t *testing.T) {
		t.Parallel()
		_, err := repo.GetImageEmbeddingJob(t.Context(), uuid.Must(uuid.NewV4()))
		assert.ErrorIs(t, err, repository.ErrNotFound)
	})

	t.Run("found", func(t *testing.T) {
		t.Parallel()
		jobID := uuid.Must(uuid.NewV4())
		messageID := uuid.Must(uuid.NewV4())
		fileID := uuid.Must(uuid.NewV4())
		mustCreateImageEmbeddingJob(t, repo, repository.CreateImageEmbeddingJobArgs{
			JobID:     jobID,
			MessageID: messageID,
			FileID:    fileID,
		})

		got, err := repo.GetImageEmbeddingJob(t.Context(), jobID)
		if assert.NoError(t, err) {
			assert.Equal(t, jobID, got.JobID)
			assert.Equal(t, messageID, got.MessageID)
			assert.Equal(t, fileID, got.FileID)
			assert.Equal(t, model.ImageEmbeddingJobPending, got.Status)
		}
	})
}

func TestRepositoryImpl_UpdateImageEmbeddingJobStatus(t *testing.T) {
	t.Parallel()
	repo, _, _ := setup(t, common)

	t.Run("nil id", func(t *testing.T) {
		t.Parallel()
		err := repo.UpdateImageEmbeddingJobStatus(t.Context(), uuid.Nil, model.ImageEmbeddingJobFailed)
		assert.ErrorIs(t, err, repository.ErrNilID)
	})

	t.Run("not found", func(t *testing.T) {
		t.Parallel()
		err := repo.UpdateImageEmbeddingJobStatus(t.Context(), uuid.Must(uuid.NewV4()), model.ImageEmbeddingJobFailed)
		assert.ErrorIs(t, err, repository.ErrNotFound)
	})

	t.Run("pending to processing and idempotency", func(t *testing.T) {
		t.Parallel()
		ctx := t.Context()
		jobID := uuid.Must(uuid.NewV4())
		mustCreateImageEmbeddingJob(t, repo, repository.CreateImageEmbeddingJobArgs{
			JobID:     jobID,
			MessageID: uuid.Must(uuid.NewV4()),
			FileID:    uuid.Must(uuid.NewV4()),
		})

		assert.NoError(t, repo.UpdateImageEmbeddingJobStatus(ctx, jobID, model.ImageEmbeddingJobProcessing))
		got, err := repo.GetImageEmbeddingJob(ctx, jobID)
		require.NoError(t, err)
		assert.Equal(t, model.ImageEmbeddingJobProcessing, got.Status)

		assert.NoError(t, repo.UpdateImageEmbeddingJobStatus(ctx, jobID, model.ImageEmbeddingJobProcessing))
		got, err = repo.GetImageEmbeddingJob(ctx, jobID)
		require.NoError(t, err)
		assert.Equal(t, model.ImageEmbeddingJobProcessing, got.Status)

		assert.NoError(t, repo.UpdateImageEmbeddingJobStatus(ctx, jobID, model.ImageEmbeddingJobFailed))
		got, err = repo.GetImageEmbeddingJob(ctx, jobID)
		require.NoError(t, err)
		assert.Equal(t, model.ImageEmbeddingJobFailed, got.Status)
	})

	t.Run("does not overwrite completed", func(t *testing.T) {
		t.Parallel()
		ctx := t.Context()
		jobID := uuid.Must(uuid.NewV4())
		mustCreateImageEmbeddingJob(t, repo, repository.CreateImageEmbeddingJobArgs{
			JobID:     jobID,
			MessageID: uuid.Must(uuid.NewV4()),
			FileID:    uuid.Must(uuid.NewV4()),
		})
		require.NoError(t, repo.UpdateImageEmbeddingJobStatus(ctx, jobID, model.ImageEmbeddingJobCompleted))

		assert.NoError(t, repo.UpdateImageEmbeddingJobStatus(ctx, jobID, model.ImageEmbeddingJobProcessing))
		got, err := repo.GetImageEmbeddingJob(ctx, jobID)
		require.NoError(t, err)
		assert.Equal(t, model.ImageEmbeddingJobCompleted, got.Status)

		assert.NoError(t, repo.UpdateImageEmbeddingJobStatus(ctx, jobID, model.ImageEmbeddingJobFailed))
		got, err = repo.GetImageEmbeddingJob(ctx, jobID)
		require.NoError(t, err)
		assert.Equal(t, model.ImageEmbeddingJobCompleted, got.Status)
	})

	t.Run("does not overwrite failed", func(t *testing.T) {
		t.Parallel()
		ctx := t.Context()
		jobID := uuid.Must(uuid.NewV4())
		mustCreateImageEmbeddingJob(t, repo, repository.CreateImageEmbeddingJobArgs{
			JobID:     jobID,
			MessageID: uuid.Must(uuid.NewV4()),
			FileID:    uuid.Must(uuid.NewV4()),
		})
		require.NoError(t, repo.UpdateImageEmbeddingJobStatus(ctx, jobID, model.ImageEmbeddingJobFailed))

		assert.NoError(t, repo.UpdateImageEmbeddingJobStatus(ctx, jobID, model.ImageEmbeddingJobCompleted))
		got, err := repo.GetImageEmbeddingJob(ctx, jobID)
		require.NoError(t, err)
		assert.Equal(t, model.ImageEmbeddingJobFailed, got.Status)

		assert.NoError(t, repo.UpdateImageEmbeddingJobStatus(ctx, jobID, model.ImageEmbeddingJobProcessing))
		got, err = repo.GetImageEmbeddingJob(ctx, jobID)
		require.NoError(t, err)
		assert.Equal(t, model.ImageEmbeddingJobFailed, got.Status)
	})
}

func TestRepositoryImpl_GetImageEmbeddingJobsByMessageIDs(t *testing.T) {
	t.Parallel()
	repo, _, _ := setup(t, common)

	t.Run("empty message ids", func(t *testing.T) {
		t.Parallel()
		for _, ids := range [][]uuid.UUID{nil, {}} {
			got, err := repo.GetImageEmbeddingJobsByMessageIDs(t.Context(), ids)
			if assert.NoError(t, err) {
				assert.Empty(t, got)
			}
		}
	})

	t.Run("ordered by created_at asc", func(t *testing.T) {
		t.Parallel()
		ctx := t.Context()
		msgID := uuid.Must(uuid.NewV4())
		olderJobID := uuid.Must(uuid.NewV4())
		newerJobID := uuid.Must(uuid.NewV4())
		otherMsgID := uuid.Must(uuid.NewV4())
		otherJobID := uuid.Must(uuid.NewV4())
		base := time.Now().UTC().Add(-time.Hour)

		mustCreateImageEmbeddingJob(t, repo, repository.CreateImageEmbeddingJobArgs{
			JobID:     newerJobID,
			MessageID: msgID,
			FileID:    uuid.Must(uuid.NewV4()),
		})
		mustCreateImageEmbeddingJob(t, repo, repository.CreateImageEmbeddingJobArgs{
			JobID:     olderJobID,
			MessageID: msgID,
			FileID:    uuid.Must(uuid.NewV4()),
		})
		mustCreateImageEmbeddingJob(t, repo, repository.CreateImageEmbeddingJobArgs{
			JobID:     otherJobID,
			MessageID: otherMsgID,
			FileID:    uuid.Must(uuid.NewV4()),
		})
		require.NoError(t, getDB(repo).WithContext(ctx).Model(&model.ImageEmbeddingJob{}).
			Where("job_id = ?", newerJobID).
			UpdateColumn("created_at", base.Add(2*time.Minute)).Error)
		require.NoError(t, getDB(repo).WithContext(ctx).Model(&model.ImageEmbeddingJob{}).
			Where("job_id = ?", olderJobID).
			UpdateColumn("created_at", base.Add(time.Minute)).Error)

		got, err := repo.GetImageEmbeddingJobsByMessageIDs(ctx, []uuid.UUID{msgID})
		if assert.NoError(t, err) && assert.Len(t, got, 2) {
			assert.Equal(t, olderJobID, got[0].JobID)
			assert.Equal(t, newerJobID, got[1].JobID)
		}
	})
}

func TestRepositoryImpl_GetUnfinishedImageEmbeddingJobs(t *testing.T) {
	t.Parallel()
	repo, _, _ := setup(t, ex1)
	ctx := t.Context()

	base := time.Now().UTC()
	pendingJobID := uuid.Must(uuid.NewV4())
	processingJobID := uuid.Must(uuid.NewV4())
	completedJobID := uuid.Must(uuid.NewV4())
	failedJobID := uuid.Must(uuid.NewV4())

	for _, jobID := range []uuid.UUID{pendingJobID, processingJobID, completedJobID, failedJobID} {
		mustCreateImageEmbeddingJob(t, repo, repository.CreateImageEmbeddingJobArgs{
			JobID:     jobID,
			MessageID: uuid.Must(uuid.NewV4()),
			FileID:    uuid.Must(uuid.NewV4()),
		})
	}
	require.NoError(t, repo.UpdateImageEmbeddingJobStatus(ctx, processingJobID, model.ImageEmbeddingJobProcessing))
	require.NoError(t, repo.UpdateImageEmbeddingJobStatus(ctx, completedJobID, model.ImageEmbeddingJobCompleted))
	require.NoError(t, repo.UpdateImageEmbeddingJobStatus(ctx, failedJobID, model.ImageEmbeddingJobFailed))
	require.NoError(t, getDB(repo).WithContext(ctx).Model(&model.ImageEmbeddingJob{}).
		Where("job_id = ?", pendingJobID).
		UpdateColumn("created_at", base.Add(-time.Hour)).Error)
	require.NoError(t, getDB(repo).WithContext(ctx).Model(&model.ImageEmbeddingJob{}).
		Where("job_id = ?", processingJobID).
		UpdateColumn("created_at", base).Error)

	jobIDs := func(jobs []*model.ImageEmbeddingJob) []uuid.UUID {
		ids := make([]uuid.UUID, len(jobs))
		for i, j := range jobs {
			ids[i] = j.JobID
		}
		return ids
	}

	t.Run("limit positive", func(t *testing.T) {
		t.Parallel()
		ctx := t.Context()
		jobs, err := repo.GetUnfinishedImageEmbeddingJobs(ctx, 1)
		if assert.NoError(t, err) {
			assert.Equal(t, []uuid.UUID{pendingJobID}, jobIDs(jobs))
		}

		jobs, err = repo.GetUnfinishedImageEmbeddingJobs(ctx, 1000)
		if assert.NoError(t, err) {
			assert.Equal(t, []uuid.UUID{pendingJobID, processingJobID}, jobIDs(jobs))
		}
	})

	t.Run("non-positive limit ignored", func(t *testing.T) {
		t.Parallel()
		for _, limit := range []int{0, -1} {
			jobs, err := repo.GetUnfinishedImageEmbeddingJobs(t.Context(), limit)
			if assert.NoError(t, err) {
				assert.Equal(t, []uuid.UUID{pendingJobID, processingJobID}, jobIDs(jobs), "limit=%d", limit)
			}
		}
	})
}

func TestRepositoryImpl_CountUnfinishedImageEmbeddingJobs(t *testing.T) {
	t.Parallel()
	repo, _, _ := setup(t, ex2)
	ctx := t.Context()

	assertCount := func(expected int64) {
		t.Helper()
		c, err := repo.CountUnfinishedImageEmbeddingJobs(ctx)
		if assert.NoError(t, err) {
			assert.Equal(t, expected, c)
		}
	}

	assertCount(0)

	processingJobID := uuid.Must(uuid.NewV4())
	mustCreateImageEmbeddingJob(t, repo, repository.CreateImageEmbeddingJobArgs{
		JobID:     processingJobID,
		MessageID: uuid.Must(uuid.NewV4()),
		FileID:    uuid.Must(uuid.NewV4()),
	})
	assertCount(1)

	require.NoError(t, repo.UpdateImageEmbeddingJobStatus(ctx, processingJobID, model.ImageEmbeddingJobProcessing))
	assertCount(1)

	completedJobID := uuid.Must(uuid.NewV4())
	failedJobID := uuid.Must(uuid.NewV4())
	for _, jobID := range []uuid.UUID{uuid.Must(uuid.NewV4()), completedJobID, failedJobID} {
		mustCreateImageEmbeddingJob(t, repo, repository.CreateImageEmbeddingJobArgs{
			JobID:     jobID,
			MessageID: uuid.Must(uuid.NewV4()),
			FileID:    uuid.Must(uuid.NewV4()),
		})
	}
	require.NoError(t, repo.UpdateImageEmbeddingJobStatus(ctx, completedJobID, model.ImageEmbeddingJobCompleted))
	require.NoError(t, repo.UpdateImageEmbeddingJobStatus(ctx, failedJobID, model.ImageEmbeddingJobFailed))
	assertCount(2)

	require.NoError(t, repo.UpdateImageEmbeddingJobStatus(ctx, processingJobID, model.ImageEmbeddingJobFailed))
	assertCount(1)
}

func TestRepositoryImpl_DeleteFinishedImageEmbeddingJobsBefore(t *testing.T) {
	t.Parallel()
	repo, _, _ := setup(t, ex3)
	ctx := t.Context()

	cutoff := time.Now().UTC()
	oldCompletedID := uuid.Must(uuid.NewV4())
	oldFailedID := uuid.Must(uuid.NewV4())
	newCompletedID := uuid.Must(uuid.NewV4())
	oldPendingID := uuid.Must(uuid.NewV4())
	oldProcessingID := uuid.Must(uuid.NewV4())

	for _, jobID := range []uuid.UUID{oldCompletedID, oldFailedID, newCompletedID, oldPendingID, oldProcessingID} {
		mustCreateImageEmbeddingJob(t, repo, repository.CreateImageEmbeddingJobArgs{
			JobID:     jobID,
			MessageID: uuid.Must(uuid.NewV4()),
			FileID:    uuid.Must(uuid.NewV4()),
		})
	}
	require.NoError(t, repo.UpdateImageEmbeddingJobStatus(ctx, oldCompletedID, model.ImageEmbeddingJobCompleted))
	require.NoError(t, repo.UpdateImageEmbeddingJobStatus(ctx, oldFailedID, model.ImageEmbeddingJobFailed))
	require.NoError(t, repo.UpdateImageEmbeddingJobStatus(ctx, newCompletedID, model.ImageEmbeddingJobCompleted))
	require.NoError(t, repo.UpdateImageEmbeddingJobStatus(ctx, oldProcessingID, model.ImageEmbeddingJobProcessing))

	updatedAt := map[uuid.UUID]time.Time{
		oldCompletedID:  cutoff.Add(-2 * time.Hour),
		oldFailedID:     cutoff.Add(-2 * time.Hour),
		newCompletedID:  cutoff.Add(2 * time.Hour),
		oldPendingID:    cutoff.Add(-2 * time.Hour),
		oldProcessingID: cutoff.Add(-2 * time.Hour),
	}
	for jobID, at := range updatedAt {
		require.NoError(t, getDB(repo).WithContext(ctx).Model(&model.ImageEmbeddingJob{}).
			Where("job_id = ?", jobID).
			UpdateColumn("updated_at", at).Error)
	}

	assert.NoError(t, repo.DeleteFinishedImageEmbeddingJobsBefore(ctx, cutoff))

	for _, jobID := range []uuid.UUID{oldCompletedID, oldFailedID} {
		_, err := repo.GetImageEmbeddingJob(ctx, jobID)
		assert.ErrorIs(t, err, repository.ErrNotFound)
	}
	for _, jobID := range []uuid.UUID{newCompletedID, oldPendingID, oldProcessingID} {
		_, err := repo.GetImageEmbeddingJob(ctx, jobID)
		assert.NoError(t, err)
	}
}

func TestRepositoryImpl_DeleteAllImageEmbeddingJobs(t *testing.T) {
	t.Parallel()
	repo, _, _ := setup(t, ex4)
	ctx := t.Context()

	jobIDs := make([]uuid.UUID, 0, 5)
	for range 5 {
		jobID := uuid.Must(uuid.NewV4())
		mustCreateImageEmbeddingJob(t, repo, repository.CreateImageEmbeddingJobArgs{
			JobID:     jobID,
			MessageID: uuid.Must(uuid.NewV4()),
			FileID:    uuid.Must(uuid.NewV4()),
		})
		jobIDs = append(jobIDs, jobID)
	}
	require.NoError(t, repo.UpdateImageEmbeddingJobStatus(ctx, jobIDs[0], model.ImageEmbeddingJobCompleted))
	require.NoError(t, repo.UpdateImageEmbeddingJobStatus(ctx, jobIDs[1], model.ImageEmbeddingJobFailed))

	assert.NoError(t, repo.DeleteAllImageEmbeddingJobs(ctx))

	for _, jobID := range jobIDs {
		_, err := repo.GetImageEmbeddingJob(ctx, jobID)
		assert.ErrorIs(t, err, repository.ErrNotFound)
	}
	unfinished, err := repo.CountUnfinishedImageEmbeddingJobs(ctx)
	require.NoError(t, err)
	assert.Zero(t, unfinished)
	assert.Zero(t, count(t, getDB(repo).Model(&model.ImageEmbeddingJob{})))
}
