package db

import (
	"gorm.io/gorm"
)

// SavedSearch stores a user-bookmarked search query for quick re-execution.
type SavedSearch struct {
	gorm.Model
	Name         string `gorm:"not null"`
	Indexer      string `gorm:"index;not null"`
	Category     string
	CategoryName string
	Keyword      string
}

func (s *SavedSearch) TableName() string {
	return "saved_searches"
}

// AddSavedSearch persists a new saved search.
func AddSavedSearch(db *gorm.DB, s *SavedSearch) error {
	return db.Create(s).Error
}

// ListSavedSearches returns all live saved searches ordered newest first.
func ListSavedSearches(db *gorm.DB) ([]*SavedSearch, error) {
	var items []*SavedSearch
	err := db.Order("created_at DESC, id DESC").Find(&items).Error
	return items, err
}

// DeleteSavedSearch soft-deletes a saved search. It returns gorm.ErrRecordNotFound
// when no live saved search has the id.
func DeleteSavedSearch(db *gorm.DB, id uint) error {
	res := db.Delete(&SavedSearch{}, id)
	if res.Error != nil {
		return res.Error
	}
	if res.RowsAffected == 0 {
		return gorm.ErrRecordNotFound
	}
	return nil
}
