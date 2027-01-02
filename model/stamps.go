package model

import (
	"time"

	"github.com/gofrs/uuid"
	"gorm.io/gorm"
)

// Stamp スタンプ構造体
type Stamp struct {
	ID        uuid.UUID      `gorm:"type:char(36);not null;primaryKey"         json:"id"`
	Name      string         `gorm:"type:varchar(32);not null;unique"          json:"name"`
	CreatorID uuid.UUID      `gorm:"type:char(36);not null"                    json:"creatorId"`
	FileID    uuid.UUID      `gorm:"type:char(36);not null"                    json:"fileId"`
	IsUnicode bool           `gorm:"type:boolean;not null;default:false;index" json:"isUnicode"`
	CreatedAt time.Time      `gorm:"precision:6"                               json:"createdAt"`
	UpdatedAt time.Time      `gorm:"precision:6"                               json:"updatedAt"`
	DeletedAt gorm.DeletedAt `gorm:"precision:6"                               json:"-"`

	File *FileMeta `gorm:"constraint:stamps_file_id_files_id_foreign,OnUpdate:CASCADE,OnDelete:NO ACTION;foreignKey:FileID" json:"-"`
}

// StampWithThumbnail サムネイル情報を付与したスタンプ構造体
type StampWithThumbnail struct {
	*Stamp
	HasThumbnail bool `json:"hasThumbnail"`
}

// TableName スタンプテーブル名を取得します
func (*Stamp) TableName() string {
	return "stamps"
}

// IsSystemStamp システムが作成したスタンプかどうか
func (s *Stamp) IsSystemStamp() bool {
	return s.CreatorID == uuid.Nil && s.ID != uuid.Nil && len(s.Name) > 0
}

// UserStampHistory スタンプ履歴構造体
type UserStampHistory struct {
	StampID  uuid.UUID `json:"stampId"`
	Datetime time.Time `json:"datetime"`
}

// UserStampRecommendation スタンプレコメンデーション構造体
type UserStampRecommendation struct {
	StampID uuid.UUID `json:"stampId"`
	Score   float64   `json:"score"`
}

// StampStats スタンプ統計情報
type StampStats struct {
	Count      int64 `json:"count"`
	TotalCount int64 `json:"totalCount"`
}
