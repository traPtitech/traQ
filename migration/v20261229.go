package migration

import (
	"time"

	"github.com/go-gormigrate/gormigrate/v2"
	"github.com/gofrs/uuid"
	"gorm.io/gorm"
)

// v20261229 画像埋め込みジョブテーブルを追加
func v20261229() *gormigrate.Migration {
	return &gormigrate.Migration{
		ID: "20261229",
		Migrate: func(db *gorm.DB) error {
			return db.AutoMigrate(&v20261229ImageEmbeddingJob{})
		},
		Rollback: func(db *gorm.DB) error {
			return db.Migrator().DropTable(&v20261229ImageEmbeddingJob{})
		},
	}
}

type v20261229ImageEmbeddingJob struct {
	JobID     uuid.UUID `gorm:"type:char(36);not null;primaryKey"`
	MessageID uuid.UUID `gorm:"type:char(36);not null;index"`
	FileID    uuid.UUID `gorm:"type:char(36);not null;index"`
	Status    string    `gorm:"type:varchar(20);not null;index:idx_image_embedding_jobs_status_created_at,priority:1;index:idx_image_embedding_jobs_status_updated_at,priority:1"`
	CreatedAt time.Time `gorm:"precision:6;index:idx_image_embedding_jobs_status_created_at,priority:2"`
	UpdatedAt time.Time `gorm:"precision:6;index:idx_image_embedding_jobs_status_updated_at,priority:2"`
}

func (*v20261229ImageEmbeddingJob) TableName() string {
	return "image_embedding_jobs"
}
