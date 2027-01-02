package gorm

import (
	"errors"

	"gorm.io/gorm"

	"github.com/traPtitech/traQ/repository"
)

func convertError(err error) error {
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return repository.ErrNotFound
	}
	return err
}
