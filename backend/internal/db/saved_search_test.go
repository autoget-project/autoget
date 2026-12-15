package db

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

func TestAddSavedSearch(t *testing.T) {
	d, err := SqliteForTest()
	require.NoError(t, err)

	s := &SavedSearch{
		Name:         "4K Movies",
		Indexer:      "mteam",
		Category:     "401",
		CategoryName: "Movies",
		Keyword:      "2160p",
	}

	require.NoError(t, AddSavedSearch(d, s))
	assert.NotZero(t, s.ID)

	var got SavedSearch
	require.NoError(t, d.First(&got, s.ID).Error)
	assert.Equal(t, "4K Movies", got.Name)
	assert.Equal(t, "mteam", got.Indexer)
	assert.Equal(t, "401", got.Category)
	assert.Equal(t, "Movies", got.CategoryName)
	assert.Equal(t, "2160p", got.Keyword)
}

func TestListSavedSearchesOrder(t *testing.T) {
	d, err := SqliteForTest()
	require.NoError(t, err)

	base := time.Now().Add(-time.Hour)
	for _, r := range []*SavedSearch{
		{Name: "oldest", Indexer: "mteam", CreatedAt: base},
		{Name: "middle", Indexer: "nyaa", CreatedAt: base.Add(time.Minute)},
		{Name: "newest", Indexer: "mteam", CreatedAt: base.Add(2 * time.Minute)},
	} {
		require.NoError(t, AddSavedSearch(d, r))
	}

	got, err := ListSavedSearches(d)
	require.NoError(t, err)
	names := make([]string, 0, len(got))
	for _, item := range got {
		names = append(names, item.Name)
	}
	assert.Equal(t, []string{"newest", "middle", "oldest"}, names)
}

func TestDeleteSavedSearch(t *testing.T) {
	d, err := SqliteForTest()
	require.NoError(t, err)

	s := &SavedSearch{Name: "test", Indexer: "mteam", Keyword: "matrix"}
	require.NoError(t, AddSavedSearch(d, s))

	require.NoError(t, DeleteSavedSearch(d, s.ID))
	assert.ErrorIs(t, d.First(&SavedSearch{}, s.ID).Error, gorm.ErrRecordNotFound)
	assert.ErrorIs(t, DeleteSavedSearch(d, s.ID), gorm.ErrRecordNotFound)
	assert.ErrorIs(t, DeleteSavedSearch(d, 999), gorm.ErrRecordNotFound)
}

func TestSavedSearch_IndexerIsIndexed(t *testing.T) {
	d, err := SqliteForTest()
	require.NoError(t, err)

	assert.True(t, d.Migrator().HasIndex(&SavedSearch{}, "Indexer"))
}
