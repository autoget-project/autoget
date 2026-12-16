package indexers

import (
	"context"
	"io"

	"github.com/robfig/cron/v3"

	"github.com/autoget-project/autoget/backend/internal/errors"
)

type IIndexer interface {
	// Name of the indexer.
	Name() string

	// Categories returns indexer's resource categories.
	Categories() ([]Category, *errors.HTTPStatusError)

	// List resources in given category and keyword (optional).
	List(req *ListRequest) (*ListResult, *errors.HTTPStatusError)

	// Detail of a resource.
	Detail(id string, fileList bool) (*ResourceDetail, *errors.HTTPStatusError)

	// Download the torrent file to given dir or return the magnet link.
	// beforePlace (may be nil) is called with the torrent hash right before the file is placed.
	Download(id string, beforePlace BeforePlaceFunc) (*DownloadResult, *errors.HTTPStatusError)

	// RegisterRSSCronjob
	RegisterRSSCronjob(cron *cron.Cron)

	// DownloaderName
	DownloaderName() string
}

// ISubtitleProvider is an optional interface implemented by indexers that
// support listing and downloading subtitles for a resource.
type ISubtitleProvider interface {
	ListSubtitles(resourceID string) ([]Subtitle, *errors.HTTPStatusError)
	DownloadSubtitle(ctx context.Context, subtitleID string) (*SubtitleDownload, *errors.HTTPStatusError)
}

type IndexerBasicInfo struct {
	Name_           string
	DownloaderName_ string
	Private         bool
}

func NewIndexerBasicInfo(name string, downloaderName string, private bool) *IndexerBasicInfo {
	return &IndexerBasicInfo{
		Name_:           name,
		DownloaderName_: downloaderName,
		Private:         private,
	}
}

func (info *IndexerBasicInfo) Name() string {
	return info.Name_
}

func (info *IndexerBasicInfo) DownloaderName() string {
	return info.DownloaderName_
}

type Category struct {
	ID            string     `json:"id"`
	Name          string     `json:"name"`
	SubCategories []Category `json:"subCategories,omitempty"`
}

type Pagination struct {
	Page       uint32 `json:"page"`
	TotalPages uint32 `json:"totalPages"`
	PageSize   uint32 `json:"pageSize"`
	Total      uint32 `json:"total"`
}

type ListResult struct {
	Pagination Pagination         `json:"pagination"`
	Resources  []ListResourceItem `json:"resources"`
}

const (
	Resolution8K    = "8K"
	Resolution4K    = "4K"
	Resolution1080p = "1080p"
	Resolution1080i = "1080i"
	Resolution720p  = "720p"
	ResolutionSD    = "SD" // below 720
)

type OrganizerCategory string

const (
	OrganizerCategoryUnknown    OrganizerCategory = "unknown"
	OrganizerCategoryMovie      OrganizerCategory = "movie"
	OrganizerCategoryTVSeries   OrganizerCategory = "tv_series"
	OrganizerCategoryPhotobook  OrganizerCategory = "photobook"
	OrganizerCategoryPorn       OrganizerCategory = "porn"
	OrganizerCategoryBangoPorn  OrganizerCategory = "bango_porn" // Japanese and Taiwan Porn use bango (番号) system for naming
	OrganizerCategoryAudioBook  OrganizerCategory = "audio_book"
	OrganizerCategoryBook       OrganizerCategory = "book"
	OrganizerCategoryMusic      OrganizerCategory = "music"
	OrganizerCategoryMusicVideo OrganizerCategory = "music_video"
)

type VideoDB struct {
	DB     string `json:"db"`
	Link   string `json:"link"`
	Rating string `json:"rating,omitempty"`
}

type ListResourceItem struct {
	ID          string    `json:"id"`
	Title       string    `json:"title"`
	Title2      string    `json:"title2,omitempty"`
	CreatedDate int64     `json:"createdDate,omitempty"` // in unix timestamp
	Category    string    `json:"category"`
	Size        uint64    `json:"size"`
	Resolution  string    `json:"resolution,omitempty"`
	Seeders     uint32    `json:"seeders"`
	Leechers    uint32    `json:"leechers"`
	DBs         []VideoDB `json:"dbs,omitempty"`
	Images      []string  `json:"images,omitempty"`
	Free        bool      `json:"free,omitempty"`
	Labels      []string  `json:"labels,omitempty"`
	DetailsURL  string    `json:"detailsUrl,omitempty"`
}

type File struct {
	Name string `json:"name"`
	Size uint64 `json:"size"`
}

type Subtitle struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	Filename string `json:"filename"`
	Ext      string `json:"ext,omitempty"`
	Size     uint64 `json:"size"`
	Hits     uint32 `json:"hits,omitempty"`
}

type SubtitleDownload struct {
	Filename      string
	ContentType   string
	ContentLength int64
	Body          io.ReadCloser
}

type ResourceDetail struct {
	ListResourceItem

	Mediainfo   string                 `json:"mediainfo,omitempty"`
	Description string                 `json:"description,omitempty"`
	Files       []File                 `json:"files,omitempty"`
	Subtitles   []Subtitle             `json:"subtitles,omitempty"`
	Metadata    map[string]interface{} `json:"metadata,omitempty"`
}

type DownloadResult struct {
	TorrentFilePath string
	TorrentHash     string
}

type ListRequest struct {
	Category  string
	Keyword   string
	Page      uint32
	PageSize  uint32
	Free      bool
	Standards []string // See Resolution* for options
}

const (
	ActionDownload     string = "download"
	ActionNotification string = "notification"
)

type RSSSearch struct {
	Text   string `json:"text"`
	Action string `json:"action"`
}

type RSSItem struct {
	ResID     string `json:"res_id"`
	Title     string `json:"title"`
	Catergory string `json:"catergory"`
	URL       string `json:"url"`
}

// BeforePlaceFunc is called with the torrent hash after the torrent is fetched and validated,
// but before the torrent file becomes visible to the downloader.
type BeforePlaceFunc func(hash string) error
