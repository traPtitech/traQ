//go:generate mockgen -source=$GOFILE -destination=mock_$GOPACKAGE/mock_$GOFILE
package repository

import (
	"context"
	"time"

	"github.com/gofrs/uuid"

	"github.com/traPtitech/traQ/model"
)

// CreateImageEmbeddingJobArgs 画像埋め込みジョブ作成引数
type CreateImageEmbeddingJobArgs struct {
	JobID     uuid.UUID
	MessageID uuid.UUID
	FileID    uuid.UUID
}

// ImageEmbeddingJobRepository 画像埋め込みジョブリポジトリ
type ImageEmbeddingJobRepository interface {
	// CreateImageEmbeddingJob 画像埋め込みジョブを作成します
	//
	// 作成されるジョブの状態はpendingです。
	// JobID/MessageID/FileIDのいずれかがuuid.Nilの場合、ErrNilIDを返します。
	// DBによるエラーを返すことがあります。
	CreateImageEmbeddingJob(ctx context.Context, args CreateImageEmbeddingJobArgs) error

	// GetImageEmbeddingJob 指定した画像埋め込みジョブを取得します
	//
	// jobIDにuuid.Nilを指定した場合、ErrNilIDを返します。
	// 存在しなかった場合、ErrNotFoundを返します。
	// DBによるエラーを返すことがあります。
	GetImageEmbeddingJob(ctx context.Context, jobID uuid.UUID) (*model.ImageEmbeddingJob, error)

	// UpdateImageEmbeddingJobStatus 指定した画像埋め込みジョブの状態を更新します
	//
	// 既に終了状態(completed/failed)のジョブは上書きしません。
	// jobIDにuuid.Nilを指定した場合、ErrNilIDを返します。
	// 存在しなかった場合、ErrNotFoundを返します。
	// DBによるエラーを返すことがあります。
	UpdateImageEmbeddingJobStatus(ctx context.Context, jobID uuid.UUID, status model.ImageEmbeddingJobStatus) error

	// GetUnfinishedImageEmbeddingJobs 終了していない画像埋め込みジョブを取得します
	//
	// 作成日時が古い順に最大limit件返します。limitが0以下の場合は無視します。
	// DBによるエラーを返すことがあります。
	GetUnfinishedImageEmbeddingJobs(ctx context.Context, limit int) ([]*model.ImageEmbeddingJob, error)

	// CountUnfinishedImageEmbeddingJobs 終了していない画像埋め込みジョブの件数を取得します
	//
	// DBによるエラーを返すことがあります。
	CountUnfinishedImageEmbeddingJobs(ctx context.Context) (int64, error)

	// GetImageEmbeddingJobsByMessageIDs 指定したメッセージの画像埋め込みジョブを作成日時の昇順で取得します
	//
	// DBによるエラーを返すことがあります。
	GetImageEmbeddingJobsByMessageIDs(ctx context.Context, messageIDs []uuid.UUID) ([]*model.ImageEmbeddingJob, error)

	// DeleteFinishedImageEmbeddingJobsBefore 指定した時刻より前に更新され、終了したジョブを削除します
	//
	// DBによるエラーを返すことがあります。
	DeleteFinishedImageEmbeddingJobsBefore(ctx context.Context, before time.Time) error

	// DeleteAllImageEmbeddingJobs 全ての画像埋め込みジョブを削除します
	//
	// DBによるエラーを返すことがあります。
	DeleteAllImageEmbeddingJobs(ctx context.Context) error
}
