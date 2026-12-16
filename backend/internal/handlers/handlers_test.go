package handlers

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/robfig/cron/v3"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"

	"github.com/autoget-project/autoget/protocol"

	"github.com/autoget-project/autoget/backend/downloaders"
	"github.com/autoget-project/autoget/backend/indexers"
	"github.com/autoget-project/autoget/backend/internal/db"
	"github.com/autoget-project/autoget/backend/internal/db/dbtest"
	"github.com/autoget-project/autoget/backend/internal/errors"
	"github.com/autoget-project/autoget/backend/internal/helpers"
	"github.com/autoget-project/autoget/backend/organizer"
)

type indexerMock struct {
	mockName           string
	mockCategories     []indexers.Category
	mockCategoriesErr  *errors.HTTPStatusError
	mockListResult     *indexers.ListResult
	mockListErr        *errors.HTTPStatusError
	mockDetailResult   *indexers.ResourceDetail
	mockDetailErr      *errors.HTTPStatusError
	mockDownloadResult *indexers.DownloadResult
	mockDownloadErr    *errors.HTTPStatusError
	downloadFn         func(id string, beforePlace indexers.BeforePlaceFunc) (*indexers.DownloadResult, *errors.HTTPStatusError)
}

func (i *indexerMock) Name() string {
	return i.mockName
}

func (i *indexerMock) Categories() ([]indexers.Category, *errors.HTTPStatusError) {
	return i.mockCategories, i.mockCategoriesErr
}

func (i *indexerMock) List(req *indexers.ListRequest) (*indexers.ListResult, *errors.HTTPStatusError) {
	return i.mockListResult, i.mockListErr
}

func (i *indexerMock) Detail(id string, fileList bool) (*indexers.ResourceDetail, *errors.HTTPStatusError) {
	return i.mockDetailResult, i.mockDetailErr
}

func (i *indexerMock) Download(id string, beforePlace indexers.BeforePlaceFunc) (*indexers.DownloadResult, *errors.HTTPStatusError) {
	if i.downloadFn != nil {
		return i.downloadFn(id, beforePlace)
	}
	if i.mockDownloadErr == nil && i.mockDownloadResult != nil && beforePlace != nil {
		if err := beforePlace(i.mockDownloadResult.TorrentHash); err != nil {
			return nil, helpers.DownloadHTTPError(err)
		}
	}
	return i.mockDownloadResult, i.mockDownloadErr
}

func (i *indexerMock) RegisterRSSCronjob(cron *cron.Cron) {}

func (i *indexerMock) DownloaderName() string {
	return "mock-downloader"
}

type downloadersMock struct {
	mockTorrentsDir string
	mockDownloadDir string
}

func (d *downloadersMock) TorrentsDir() string {
	return d.mockTorrentsDir
}

func (d *downloadersMock) DownloadDir() string {
	return d.mockDownloadDir
}

func (d *downloadersMock) RegisterCronjobs(ctx context.Context, cron *cron.Cron) {}
func (d *downloadersMock) Shutdown(ctx context.Context) error                    { return nil }
func (d *downloadersMock) RegisterDailySeedingChecker(cron *cron.Cron)           {}
func (d *downloadersMock) ProgressChecker()                                      {}
func (d *downloadersMock) DeleteTorrent(hash string) error                       { return nil }

func testSetup(t *testing.T) (*Service, *gin.Engine, *indexerMock, *gorm.DB) {
	t.Helper()

	gin.SetMode(gin.TestMode)
	testDB, err := dbtest.SqliteForTest()
	require.NoError(t, err)

	m := &indexerMock{
		mockName: "mock",
	}

	serv := &Service{
		db: testDB,
		indexers: map[string]indexers.IIndexer{
			"mock": m,
		},
		downloaders: map[string]downloaders.IDownloader{
			"mock": &downloadersMock{
				mockTorrentsDir: "/torrents",
				mockDownloadDir: "/downloads",
			},
		},
	}

	router := gin.Default()
	serv.SetupRouter(router.Group("/"))

	return serv, router, m, testDB
}

func TestService_indexerCategories(t *testing.T) {

	t.Run("success", func(t *testing.T) {
		_, router, m, _ := testSetup(t)

		m.mockCategories = []indexers.Category{
			{ID: "1", Name: "Category 1"},
			{ID: "2", Name: "Category 2"},
		}

		w := httptest.NewRecorder()

		req := httptest.NewRequest("GET", "/indexers/mock/categories", nil)
		router.ServeHTTP(w, req)

		assert.Equal(t, http.StatusOK, w.Code)

		var categories []indexers.Category
		require.NoError(t, json.Unmarshal(w.Body.Bytes(), &categories))

		assert.Len(t, categories, 2)
		assert.Equal(t, "1", categories[0].ID)
		assert.Equal(t, "2", categories[1].ID)
	})

	t.Run("error", func(t *testing.T) {
		tests := []struct {
			name         string
			indexerName  string
			mockErr      *errors.HTTPStatusError
			expectedCode int
			expectedMsg  string
		}{
			{
				name:         "indexer not found",
				indexerName:  "nonexistent",
				mockErr:      nil,
				expectedCode: http.StatusNotFound,
				expectedMsg:  "Indexer not found",
			},
			{
				name:         "mock indexer returns error",
				indexerName:  "mock",
				mockErr:      errors.NewHTTPStatusError(http.StatusInternalServerError, "mock error"),
				expectedCode: http.StatusInternalServerError,
				expectedMsg:  "internal error",
			},
		}

		for _, tt := range tests {
			t.Run(tt.name, func(t *testing.T) {
				_, router, m, _ := testSetup(t)

				m.mockCategoriesErr = tt.mockErr

				w := httptest.NewRecorder()

				req := httptest.NewRequest("GET", "/indexers/"+tt.indexerName+"/categories", nil)
				router.ServeHTTP(w, req)

				assert.Equal(t, tt.expectedCode, w.Code)

				var resp map[string]string
				require.NoError(t, json.Unmarshal(w.Body.Bytes(), &resp))
				assert.Equal(t, tt.expectedMsg, resp["error"])
			})
		}
	})
}

func TestService_listIndexers(t *testing.T) {

	t.Run("success", func(t *testing.T) {
		_, router, _, _ := testSetup(t)

		w := httptest.NewRecorder()

		req := httptest.NewRequest("GET", "/indexers", nil)
		router.ServeHTTP(w, req)

		assert.Equal(t, http.StatusOK, w.Code)

		var indexers []string
		require.NoError(t, json.Unmarshal(w.Body.Bytes(), &indexers))

		assert.Len(t, indexers, 1)
		assert.Contains(t, indexers, "mock")
	})
}

func TestService_indexerResourceDetail(t *testing.T) {

	t.Run("success", func(t *testing.T) {
		_, router, m, _ := testSetup(t)

		m.mockDetailResult = &indexers.ResourceDetail{
			ListResourceItem: indexers.ListResourceItem{
				ID:         "res-detail-1",
				Title:      "Detailed Resource 1",
				DetailsURL: "https://example.com/view/res-detail-1",
			},
			Description: "This is a detailed description.",
		}

		w := httptest.NewRecorder()

		req := httptest.NewRequest("GET", "/indexers/mock/resources/res-detail-1", nil)
		router.ServeHTTP(w, req)

		assert.Equal(t, http.StatusOK, w.Code)

		var detailResult indexers.ResourceDetail
		require.NoError(t, json.Unmarshal(w.Body.Bytes(), &detailResult))

		assert.Equal(t, "res-detail-1", detailResult.ID)
		assert.Equal(t, "Detailed Resource 1", detailResult.Title)
		assert.Equal(t, "https://example.com/view/res-detail-1", detailResult.DetailsURL)
	})

	t.Run("error", func(t *testing.T) {
		tests := []struct {
			name         string
			indexerName  string
			resourceID   string
			mockErr      *errors.HTTPStatusError
			expectedCode int
			expectedMsg  string
		}{
			{
				name:         "indexer not found",
				indexerName:  "nonexistent",
				resourceID:   "any",
				mockErr:      nil,
				expectedCode: http.StatusNotFound,
				expectedMsg:  "Indexer not found",
			},
			{
				name:         "mock indexer returns error",
				indexerName:  "mock",
				resourceID:   "some-id",
				mockErr:      errors.NewHTTPStatusError(http.StatusInternalServerError, "mock detail error"),
				expectedCode: http.StatusInternalServerError,
				expectedMsg:  "internal error",
			},
			{
				name:         "indexer auth error becomes 502",
				indexerName:  "mock",
				resourceID:   "some-id",
				mockErr:      errors.NewHTTPStatusError(http.StatusForbidden, "bad key"),
				expectedCode: http.StatusBadGateway,
				expectedMsg:  "indexer upstream error",
			},
		}

		for _, tt := range tests {
			t.Run(tt.name, func(t *testing.T) {
				_, router, m, _ := testSetup(t)

				m.mockDetailErr = tt.mockErr

				w := httptest.NewRecorder()

				req := httptest.NewRequest("GET", "/indexers/"+tt.indexerName+"/resources/"+tt.resourceID, nil)
				router.ServeHTTP(w, req)

				assert.Equal(t, tt.expectedCode, w.Code)

				var resp map[string]string
				require.NoError(t, json.Unmarshal(w.Body.Bytes(), &resp))
				assert.Equal(t, tt.expectedMsg, resp["error"])
			})
		}
	})
}

func TestService_indexerListResources(t *testing.T) {
	t.Run("success", func(t *testing.T) {
		_, router, m, _ := testSetup(t)

		m.mockListResult = &indexers.ListResult{
			Pagination: indexers.Pagination{
				Page:       1,
				TotalPages: 1,
				PageSize:   10,
				Total:      1,
			},
			Resources: []indexers.ListResourceItem{
				{ID: "res1", Title: "Resource 1", DetailsURL: "https://example.com/view/res1"},
			},
		}

		w := httptest.NewRecorder()

		req := httptest.NewRequest("GET", "/indexers/mock/resources?category=test&keyword=foo", nil)
		router.ServeHTTP(w, req)

		assert.Equal(t, http.StatusOK, w.Code)

		var listResult indexers.ListResult
		require.NoError(t, json.Unmarshal(w.Body.Bytes(), &listResult))

		assert.Equal(t, uint32(1), listResult.Pagination.Total)
		assert.Len(t, listResult.Resources, 1)
		assert.Equal(t, "res1", listResult.Resources[0].ID)
		assert.Equal(t, "https://example.com/view/res1", listResult.Resources[0].DetailsURL)
	})

	t.Run("error", func(t *testing.T) {
		tests := []struct {
			name         string
			indexerName  string
			queryParams  string
			mockErr      *errors.HTTPStatusError
			expectedCode int
			expectedMsg  string
		}{
			{
				name:         "indexer not found",
				indexerName:  "nonexistent",
				queryParams:  "",
				mockErr:      nil,
				expectedCode: http.StatusNotFound,
				expectedMsg:  "Indexer not found",
			},
			{
				name:         "invalid query params",
				indexerName:  "mock",
				queryParams:  "page=abc", // Invalid page parameter
				mockErr:      nil,
				expectedCode: http.StatusBadRequest,
				expectedMsg:  "invalid request",
			},
			{
				name:         "mock indexer returns error",
				indexerName:  "mock",
				queryParams:  "",
				mockErr:      errors.NewHTTPStatusError(http.StatusInternalServerError, "mock list error"),
				expectedCode: http.StatusInternalServerError,
				expectedMsg:  "internal error",
			},
		}

		for _, tt := range tests {
			t.Run(tt.name, func(t *testing.T) {
				_, router, m, _ := testSetup(t)

				m.mockListErr = tt.mockErr

				w := httptest.NewRecorder()

				req := httptest.NewRequest("GET", "/indexers/"+tt.indexerName+"/resources?"+tt.queryParams, nil)
				router.ServeHTTP(w, req)

				assert.Equal(t, tt.expectedCode, w.Code)

				var resp map[string]string
				require.NoError(t, json.Unmarshal(w.Body.Bytes(), &resp))
				assert.Equal(t, tt.expectedMsg, resp["error"])
			})
		}
	})
}

func TestService_indexerRegisterSearch(t *testing.T) {
	t.Run("success - download action", func(t *testing.T) {
		_, router, _, testDB := testSetup(t)

		w := httptest.NewRecorder()
		reqBody := `{"text": "test search", "action": "download"}`
		req := httptest.NewRequest("POST", "/indexers/mock/registerSearch", strings.NewReader(reqBody))
		req.Header.Set("Content-Type", "application/json")
		router.ServeHTTP(w, req)

		assert.Equal(t, http.StatusOK, w.Code)

		var searches []db.RSSSearch
		err := testDB.Find(&searches).Error
		require.NoError(t, err)
		assert.Len(t, searches, 1)
		assert.Equal(t, "mock", searches[0].Indexer)
		assert.Equal(t, "test search", searches[0].Text)
		assert.Equal(t, "download", searches[0].Action)
	})

	t.Run("success - notification action", func(t *testing.T) {
		_, router, _, testDB := testSetup(t)

		w := httptest.NewRecorder()
		reqBody := `{"text": "another search", "action": "notification"}`
		req := httptest.NewRequest("POST", "/indexers/mock/registerSearch", strings.NewReader(reqBody))
		req.Header.Set("Content-Type", "application/json")
		router.ServeHTTP(w, req)

		assert.Equal(t, http.StatusOK, w.Code)

		var searches []db.RSSSearch
		err := testDB.Find(&searches).Error
		require.NoError(t, err)
		assert.Len(t, searches, 1)
		assert.Equal(t, "mock", searches[0].Indexer)
		assert.Equal(t, "another search", searches[0].Text)
		assert.Equal(t, "notification", searches[0].Action)
	})

	t.Run("error - indexer not found", func(t *testing.T) {
		_, router, _, _ := testSetup(t)

		w := httptest.NewRecorder()
		reqBody := `{"text": "test", "action": "download"}`
		req := httptest.NewRequest("POST", "/indexers/nonexistent/registerSearch", strings.NewReader(reqBody))
		req.Header.Set("Content-Type", "application/json")
		router.ServeHTTP(w, req)

		assert.Equal(t, http.StatusNotFound, w.Code)
		var resp map[string]string
		require.NoError(t, json.Unmarshal(w.Body.Bytes(), &resp))
		assert.Equal(t, "Indexer not found", resp["error"])
	})

	t.Run("error - invalid request body", func(t *testing.T) {
		tests := []struct {
			name        string
			reqBody     string
			expectedMsg string
		}{
			{
				name:        "missing text",
				reqBody:     `{"action": "download"}`,
				expectedMsg: "invalid request",
			},
			{
				name:        "missing action",
				reqBody:     `{"text": "test"}`,
				expectedMsg: "invalid request",
			},
			{
				name:        "empty body",
				reqBody:     `{}`,
				expectedMsg: "invalid request",
			},
			{
				name:        "invalid json",
				reqBody:     `invalid json`,
				expectedMsg: "invalid request",
			},
		}

		for _, tt := range tests {
			t.Run(tt.name, func(t *testing.T) {
				_, router, _, _ := testSetup(t)

				w := httptest.NewRecorder()
				req := httptest.NewRequest("POST", "/indexers/mock/registerSearch", strings.NewReader(tt.reqBody))
				req.Header.Set("Content-Type", "application/json")
				router.ServeHTTP(w, req)

				assert.Equal(t, http.StatusBadRequest, w.Code)
				var resp map[string]string
				require.NoError(t, json.Unmarshal(w.Body.Bytes(), &resp))
				assert.Contains(t, resp["error"], tt.expectedMsg)
			})
		}
	})

	t.Run("error - invalid action value", func(t *testing.T) {
		_, router, _, _ := testSetup(t)

		w := httptest.NewRecorder()
		reqBody := `{"text": "test", "action": "invalid_action"}`
		req := httptest.NewRequest("POST", "/indexers/mock/registerSearch", strings.NewReader(reqBody))
		req.Header.Set("Content-Type", "application/json")
		router.ServeHTTP(w, req)

		assert.Equal(t, http.StatusBadRequest, w.Code)
		var resp map[string]string
		require.NoError(t, json.Unmarshal(w.Body.Bytes(), &resp))
		assert.Equal(t, "Invalid action", resp["error"])
	})
}

func TestListDownloaders(t *testing.T) {
	_, router, _, _ := testSetup(t)

	w := httptest.NewRecorder()
	req := httptest.NewRequest("GET", "/downloaders", nil)
	router.ServeHTTP(w, req)

	assert.Equal(t, http.StatusOK, w.Code)

	var downloaders []DownloaderInfoResponse
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &downloaders))

	assert.Len(t, downloaders, 1)
	assert.Equal(t, "mock", downloaders[0].Name)
	assert.Equal(t, int64(0), downloaders[0].CountOfDownloading)
	assert.Equal(t, int64(0), downloaders[0].CountOfPlanned)
	assert.Equal(t, int64(0), downloaders[0].CountOfFailed)
}

func TestGetDownloaderStatuses(t *testing.T) {
	_, router, _, _ := testSetup(t)

	t.Run("non-existent downloader", func(t *testing.T) {
		w := httptest.NewRecorder()
		req := httptest.NewRequest("GET", "/downloaders/nonexistent", nil)
		router.ServeHTTP(w, req)

		assert.Equal(t, http.StatusNotFound, w.Code)
	})

	t.Run("valid downloader without state filter should return 400", func(t *testing.T) {
		w := httptest.NewRecorder()
		req := httptest.NewRequest("GET", "/downloaders/mock", nil)
		router.ServeHTTP(w, req)

		assert.Equal(t, http.StatusBadRequest, w.Code)

		var response map[string]string
		require.NoError(t, json.Unmarshal(w.Body.Bytes(), &response))
		assert.Equal(t, "State parameter is required. Valid states: downloading, seeding, stopped, planned, failed", response["error"])
	})

	t.Run("valid downloader with state filter", func(t *testing.T) {
		testCases := []struct {
			state string
		}{
			{"downloading"},
			{"seeding"},
			{"stopped"},
			{"planned"},
		}

		for _, tc := range testCases {
			t.Run(tc.state, func(t *testing.T) {
				w := httptest.NewRecorder()
				req := httptest.NewRequest("GET", "/downloaders/mock?state="+tc.state, nil)
				router.ServeHTTP(w, req)

				assert.Equal(t, http.StatusOK, w.Code)

				var response DownloaderStatusResponse
				require.NoError(t, json.Unmarshal(w.Body.Bytes(), &response))

				// Check state structure
				assert.Equal(t, int64(0), response.State.CountOfDownloading)
				assert.Equal(t, int64(0), response.State.CountOfPlanned)
				assert.Equal(t, int64(0), response.State.CountOfFailed)

				// Check resources structure
				assert.NotNil(t, response.Resources)
			})
		}
	})

	t.Run("failed state returns merged failed rows newest first", func(t *testing.T) {
		_, router, _, testDB := testSetup(t)
		base := time.Now().Add(-time.Hour)
		rows := []*db.DownloadStatus{
			{ID: "old-create", Downloader: "mock", MoveState: db.Moved, OrganizeState: db.CreatePlanFailed, CreatedAt: base},
			{ID: "new-exec", Downloader: "mock", MoveState: db.Moved, OrganizeState: db.ExecutePlanFailed, CreatedAt: base.Add(30 * time.Minute)},
			{ID: "mid-create", Downloader: "mock", MoveState: db.Moved, OrganizeState: db.CreatePlanFailed, CreatedAt: base.Add(10 * time.Minute)},
			{ID: "decoy-planned", Downloader: "mock", MoveState: db.Moved, OrganizeState: db.Planned, CreatedAt: base.Add(40 * time.Minute)},
		}
		for _, r := range rows {
			require.NoError(t, testDB.Create(r).Error)
		}

		w := httptest.NewRecorder()
		req := httptest.NewRequest("GET", "/downloaders/mock?state=failed", nil)
		router.ServeHTTP(w, req)
		require.Equal(t, http.StatusOK, w.Code)

		var response DownloaderStatusResponse
		require.NoError(t, json.Unmarshal(w.Body.Bytes(), &response))
		ids := []string{}
		for _, r := range response.Resources {
			ids = append(ids, r.ID)
		}
		assert.Equal(t, []string{"new-exec", "mid-create", "old-create"}, ids)
	})

	t.Run("paging", func(t *testing.T) {
		_, router, _, testDB := testSetup(t)
		base := time.Now().Add(-time.Hour)
		for i := 0; i < 5; i++ {
			require.NoError(t, testDB.Create(&db.DownloadStatus{
				ID: fmt.Sprintf("s%d", i), Downloader: "mock", State: db.DownloadSeeding, CreatedAt: base.Add(time.Duration(i) * time.Minute),
			}).Error)
		}
		get := func(q string) (int, DownloaderStatusResponse) {
			w := httptest.NewRecorder()
			router.ServeHTTP(w, httptest.NewRequest("GET", "/downloaders/mock?state=seeding"+q, nil))
			var r DownloaderStatusResponse
			if w.Code == http.StatusOK {
				require.NoError(t, json.Unmarshal(w.Body.Bytes(), &r))
			}
			return w.Code, r
		}
		ids := func(r DownloaderStatusResponse) []string {
			out := []string{}
			for _, x := range r.Resources {
				out = append(out, x.ID)
			}
			return out
		}

		code, r := get("&page=2&page_size=2")
		assert.Equal(t, http.StatusOK, code)
		assert.Equal(t, []string{"s2", "s1"}, ids(r))
		assert.Equal(t, int64(5), r.Total)
		assert.Equal(t, 2, r.Page)
		assert.Equal(t, 2, r.PageSize)

		code, r = get("&page=3&page_size=2")
		assert.Equal(t, http.StatusOK, code)
		assert.Equal(t, []string{"s0"}, ids(r))

		code, r = get("&page=9&page_size=2")
		assert.Equal(t, http.StatusOK, code)
		assert.Empty(t, r.Resources)
		assert.Equal(t, int64(5), r.Total)

		code, r = get("")
		assert.Equal(t, http.StatusOK, code)
		assert.Len(t, r.Resources, 5)
		assert.Equal(t, 1, r.Page)
		assert.Equal(t, defaultPageSize, r.PageSize)

		for _, q := range []string{"&page=0", "&page=x", "&page_size=0", "&page_size=201", "&page_size=x"} {
			code, _ = get(q)
			assert.Equal(t, http.StatusBadRequest, code, q)
		}
	})

	t.Run("invalid state filter", func(t *testing.T) {
		w := httptest.NewRecorder()
		req := httptest.NewRequest("GET", "/downloaders/mock?state=invalid", nil)
		router.ServeHTTP(w, req)

		assert.Equal(t, http.StatusBadRequest, w.Code)

		var response map[string]string
		require.NoError(t, json.Unmarshal(w.Body.Bytes(), &response))
		assert.Equal(t, "Invalid state. Valid states: downloading, seeding, stopped, planned, failed", response["error"])
	})
}

func TestService_organizeDownload_NotFound(t *testing.T) {
	_, router, _, _ := testSetup(t)

	w := httptest.NewRecorder()
	req := httptest.NewRequest("POST", "/download/nonexistent/organize?action=accept_plan", nil)
	router.ServeHTTP(w, req)

	assert.Equal(t, http.StatusNotFound, w.Code)

	var response map[string]interface{}
	err := json.Unmarshal(w.Body.Bytes(), &response)
	require.NoError(t, err)
	assert.Equal(t, "Download not found", response["error"])
}

func TestService_organizeDownload_InvalidAction(t *testing.T) {
	_, router, _, testDB := testSetup(t)

	// Create a test download status
	downloadStatus := &db.DownloadStatus{
		ID:         "test-hash",
		Downloader: "test-downloader",
		State:      db.DownloadStarted,
	}
	err := testDB.Create(downloadStatus).Error
	require.NoError(t, err)

	w := httptest.NewRecorder()
	req := httptest.NewRequest("POST", "/download/test-hash/organize?action=invalid_action", nil)
	router.ServeHTTP(w, req)

	assert.Equal(t, http.StatusBadRequest, w.Code)

	var response map[string]interface{}
	err = json.Unmarshal(w.Body.Bytes(), &response)
	require.NoError(t, err)
	assert.Contains(t, response["error"], "Invalid action")
}

func TestService_handleManualOrganized_Success(t *testing.T) {
	_, router, _, testDB := testSetup(t)

	// Create a test download status
	downloadStatus := &db.DownloadStatus{
		ID:            "test-hash",
		Downloader:    "test-downloader",
		State:         db.DownloadStarted,
		OrganizeState: db.Unplanned,
	}
	err := testDB.Create(downloadStatus).Error
	require.NoError(t, err)

	w := httptest.NewRecorder()
	req := httptest.NewRequest("POST", "/download/test-hash/organize?action=manual_organized", nil)
	router.ServeHTTP(w, req)

	assert.Equal(t, http.StatusOK, w.Code)

	var response map[string]interface{}
	err = json.Unmarshal(w.Body.Bytes(), &response)
	require.NoError(t, err)
	assert.Equal(t, "marked as manually organized", response["status"])

	// Verify the database was updated
	var updatedStatus db.DownloadStatus
	err = testDB.First(&updatedStatus, "id = ?", "test-hash").Error
	require.NoError(t, err)
	assert.Equal(t, db.Organized, updatedStatus.OrganizeState)
}

func TestService_handleAcceptPlan_NoPlan(t *testing.T) {
	_, router, _, testDB := testSetup(t)

	// Create a test download status without a plan
	downloadStatus := &db.DownloadStatus{
		ID:            "test-hash",
		Downloader:    "test-downloader",
		State:         db.DownloadStarted,
		OrganizePlans: nil,
	}
	err := testDB.Create(downloadStatus).Error
	require.NoError(t, err)

	w := httptest.NewRecorder()
	req := httptest.NewRequest("POST", "/download/test-hash/organize?action=accept_plan", nil)
	router.ServeHTTP(w, req)

	assert.Equal(t, http.StatusBadRequest, w.Code)

	var response map[string]interface{}
	err = json.Unmarshal(w.Body.Bytes(), &response)
	require.NoError(t, err)
	assert.Equal(t, "No organize plan available", response["error"])
}

func TestService_handleAcceptPlan_Success(t *testing.T) {
	serv, router, _, testDB := testSetup(t)

	// Mock organizer server
	mockOrganizerServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		assert.Equal(t, http.MethodPost, r.Method)
		assert.Equal(t, "/v1/execute", r.URL.Path)

		var req organizer.ExecuteRequest
		err := json.NewDecoder(r.Body).Decode(&req)
		require.NoError(t, err)
		assert.Equal(t, "test-hash", req.Dir)
		assert.Len(t, req.Plan, 1)

		w.WriteHeader(http.StatusOK)
	}))
	defer mockOrganizerServer.Close()

	// Create organizer client
	organizerClient, err := organizer.NewClient(mockOrganizerServer.URL, nil)
	require.NoError(t, err)
	serv.organizerClient = organizerClient

	// Create a test download status with a plan
	testPlan := []organizer.PlanAction{
		{File: "/path/to/file.txt", Action: organizer.ActionMove, Target: protocol.StringPtr("/new/path/file.txt")},
	}
	downloadStatus := &db.DownloadStatus{
		ID:            "test-hash",
		Downloader:    "test-downloader",
		State:         db.DownloadStarted,
		OrganizePlans: &organizer.PlanResponse{Plan: testPlan},
		OrganizeState: db.Planned,
	}
	err = testDB.Create(downloadStatus).Error
	require.NoError(t, err)

	w := httptest.NewRecorder()
	req := httptest.NewRequest("POST", "/download/test-hash/organize?action=accept_plan", nil)
	router.ServeHTTP(w, req)

	assert.Equal(t, http.StatusOK, w.Code)

	var response map[string]interface{}
	err = json.Unmarshal(w.Body.Bytes(), &response)
	require.NoError(t, err)
	assert.Equal(t, "organization completed successfully", response["status"])

	// Verify the database was updated
	var updatedStatus db.DownloadStatus
	err = testDB.First(&updatedStatus, "id = ?", "test-hash").Error
	require.NoError(t, err)
	assert.Equal(t, db.Organized, updatedStatus.OrganizeState)
}

func TestService_handleAcceptPlan_PartialFailure(t *testing.T) {
	serv, router, _, testDB := testSetup(t)

	// Mock organizer server that returns partial failure
	expectedFailures := []organizer.PlanFailed{
		{
			File:   "file.txt",
			Action: organizer.ActionMove,
			Target: protocol.StringPtr("new/file.txt"),
			Reason: "permission denied",
		},
	}

	mockOrganizerServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		assert.Equal(t, http.MethodPost, r.Method)
		assert.Equal(t, "/v1/execute", r.URL.Path)

		var req organizer.ExecuteRequest
		err := json.NewDecoder(r.Body).Decode(&req)
		require.NoError(t, err)
		assert.Equal(t, "test-hash", req.Dir)

		w.WriteHeader(http.StatusBadRequest)
		_ = json.NewEncoder(w).Encode(organizer.ExecuteResponse{FailedMove: expectedFailures})
	}))
	defer mockOrganizerServer.Close()

	// Create organizer client
	organizerClient, err := organizer.NewClient(mockOrganizerServer.URL, nil)
	require.NoError(t, err)
	serv.organizerClient = organizerClient

	// Create a test download status with a plan
	testPlan := []organizer.PlanAction{
		{File: "/path/to/file.txt", Action: organizer.ActionMove, Target: protocol.StringPtr("/new/path/file.txt")},
	}
	downloadStatus := &db.DownloadStatus{
		ID:            "test-hash",
		Downloader:    "test-downloader",
		State:         db.DownloadStarted,
		OrganizePlans: &organizer.PlanResponse{Plan: testPlan},
		OrganizeState: db.Planned,
	}
	err = testDB.Create(downloadStatus).Error
	require.NoError(t, err)

	w := httptest.NewRecorder()
	req := httptest.NewRequest("POST", "/download/test-hash/organize?action=accept_plan", nil)
	router.ServeHTTP(w, req)

	assert.Equal(t, http.StatusOK, w.Code)

	var response map[string]interface{}
	err = json.Unmarshal(w.Body.Bytes(), &response)
	require.NoError(t, err)
	assert.Equal(t, "organization partially completed", response["status"])
	assert.NotNil(t, response["failed"])

	// Verify the database was updated with Failed status
	var updatedStatus db.DownloadStatus
	err = testDB.First(&updatedStatus, "id = ?", "test-hash").Error
	require.NoError(t, err)
	assert.Equal(t, db.ExecutePlanFailed, updatedStatus.OrganizeState)
}

func TestService_handleRePlan_Success(t *testing.T) {
	serv, router, _, testDB := testSetup(t)

	// Mock organizer server
	expectedPlan := []organizer.PlanAction{
		{File: "file1.txt", Action: organizer.ActionMove, Target: protocol.StringPtr("/organized/file1.txt")},
		{File: "file2.txt", Action: organizer.ActionSkip},
	}

	mockOrganizerServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		assert.Equal(t, http.MethodPost, r.Method)
		assert.Equal(t, "/v1/replan", r.URL.Path)

		var req organizer.ReplanRequest
		err := json.NewDecoder(r.Body).Decode(&req)
		require.NoError(t, err)
		assert.Equal(t, "test-hash", req.Dir)
		assert.Nil(t, req.PreviousResult, "no previous plan yet")
		assert.Empty(t, req.UserHint, "plain replan carries no hint")
		assert.Contains(t, req.Files, "file1.txt")
		assert.Contains(t, req.Files, "file2.txt")

		w.WriteHeader(http.StatusOK)
		_ = json.NewEncoder(w).Encode(organizer.PlanResponse{Plan: expectedPlan})
	}))
	defer mockOrganizerServer.Close()

	// Create organizer client
	organizerClient, err := organizer.NewClient(mockOrganizerServer.URL, nil)
	require.NoError(t, err)
	serv.organizerClient = organizerClient

	// Create a test download status
	downloadStatus := &db.DownloadStatus{
		ID:            "test-hash",
		Downloader:    "test-downloader",
		State:         db.DownloadStarted,
		FileList:      []string{"file1.txt", "file2.txt"},
		OrganizeState: db.CreatePlanFailed,
	}
	err = testDB.Create(downloadStatus).Error
	require.NoError(t, err)

	w := httptest.NewRecorder()
	req := httptest.NewRequest("POST", "/download/test-hash/organize?action=re_plan", nil)
	router.ServeHTTP(w, req)

	assert.Equal(t, http.StatusOK, w.Code)

	var response map[string]interface{}
	err = json.Unmarshal(w.Body.Bytes(), &response)
	require.NoError(t, err)
	assert.Equal(t, "re_plan completed successfully", response["status"])
	assert.NotNil(t, response["plan"])

	// Verify the database was updated
	var updatedStatus db.DownloadStatus
	err = testDB.First(&updatedStatus, "id = ?", "test-hash").Error
	require.NoError(t, err)
	assert.Equal(t, db.Planned, updatedStatus.OrganizeState)
	assert.NotNil(t, updatedStatus.OrganizePlans)
}

func TestService_handleRePlan_OrganizerError(t *testing.T) {
	serv, router, _, testDB := testSetup(t)

	// Mock organizer server that returns an error
	mockOrganizerServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
		_ = json.NewEncoder(w).Encode(organizer.PlanResponse{Error: protocol.StringPtr("organizer service error")})
	}))
	defer mockOrganizerServer.Close()

	// Create organizer client
	organizerClient, err := organizer.NewClient(mockOrganizerServer.URL, nil)
	require.NoError(t, err)
	serv.organizerClient = organizerClient

	// Create a test download status
	downloadStatus := &db.DownloadStatus{
		ID:            "test-hash",
		Downloader:    "test-downloader",
		State:         db.DownloadStarted,
		FileList:      []string{"file1.txt"},
		OrganizeState: db.CreatePlanFailed,
	}
	err = testDB.Create(downloadStatus).Error
	require.NoError(t, err)

	w := httptest.NewRecorder()
	req := httptest.NewRequest("POST", "/download/test-hash/organize?action=re_plan", nil)
	router.ServeHTTP(w, req)

	assert.Equal(t, http.StatusInternalServerError, w.Code)

	var response map[string]string
	err = json.Unmarshal(w.Body.Bytes(), &response)
	require.NoError(t, err)
	assert.Equal(t, "failed to re-plan download", response["error"])
}

func TestService_handleRePlan_WithUserHint_Success(t *testing.T) {
	serv, router, _, testDB := testSetup(t)

	// Mock organizer server for Replan
	expectedPlan := []organizer.PlanAction{
		{File: "file1.txt", Action: organizer.ActionMove, Target: protocol.StringPtr("/organized/file1.txt")},
		{File: "file2.txt", Action: organizer.ActionSkip},
	}

	mockOrganizerServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		assert.Equal(t, http.MethodPost, r.Method)
		assert.Equal(t, "/v1/replan", r.URL.Path)

		var req organizer.ReplanRequest
		err := json.NewDecoder(r.Body).Decode(&req)
		require.NoError(t, err)
		assert.Equal(t, "move file1.txt to movies folder", req.UserHint)
		assert.Contains(t, req.Files, "file1.txt")
		assert.Contains(t, req.Files, "file2.txt")
		assert.NotNil(t, req.PreviousResult)

		w.WriteHeader(http.StatusOK)
		_ = json.NewEncoder(w).Encode(organizer.PlanResponse{Plan: expectedPlan})
	}))
	defer mockOrganizerServer.Close()

	// Create organizer client
	organizerClient, err := organizer.NewClient(mockOrganizerServer.URL, nil)
	require.NoError(t, err)
	serv.organizerClient = organizerClient

	// Create a test download status with existing plan
	testFiles := []string{"file1.txt", "file2.txt"}
	testMetadata := map[string]interface{}{"title": "Test Download"}
	existingPlan := &organizer.PlanResponse{
		Plan: []organizer.PlanAction{
			{File: "file1.txt", Action: organizer.ActionSkip},
		},
	}
	downloadStatus := &db.DownloadStatus{
		ID:            "test-hash",
		Downloader:    "test-downloader",
		State:         db.DownloadStarted,
		FileList:      testFiles,
		Metadata:      testMetadata,
		OrganizePlans: existingPlan,
		OrganizeState: db.CreatePlanFailed,
	}
	err = testDB.Create(downloadStatus).Error
	require.NoError(t, err)

	w := httptest.NewRecorder()
	req := httptest.NewRequest("POST", "/download/test-hash/organize?action=re_plan&user_hint=move+file1.txt+to+movies+folder", nil)
	router.ServeHTTP(w, req)

	assert.Equal(t, http.StatusOK, w.Code)

	var response map[string]interface{}
	err = json.Unmarshal(w.Body.Bytes(), &response)
	require.NoError(t, err)
	assert.Equal(t, "re_plan completed successfully", response["status"])
	assert.NotNil(t, response["plan"])

	// Verify the database was updated
	var updatedStatus db.DownloadStatus
	err = testDB.First(&updatedStatus, "id = ?", "test-hash").Error
	require.NoError(t, err)
	assert.Equal(t, db.Planned, updatedStatus.OrganizeState)
	assert.NotNil(t, updatedStatus.OrganizePlans)
}

func TestService_handleRePlan_WithUserHint_Error(t *testing.T) {
	serv, router, _, testDB := testSetup(t)

	// Mock organizer server that returns an error for Replan
	mockOrganizerServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		assert.Equal(t, http.MethodPost, r.Method)
		assert.Equal(t, "/v1/replan", r.URL.Path)

		var req organizer.ReplanRequest
		err := json.NewDecoder(r.Body).Decode(&req)
		require.NoError(t, err)
		assert.Equal(t, "invalid hint", req.UserHint)

		w.WriteHeader(http.StatusInternalServerError)
		_ = json.NewEncoder(w).Encode(organizer.PlanResponse{Error: protocol.StringPtr("replan with hint failed")})
	}))
	defer mockOrganizerServer.Close()

	// Create organizer client
	organizerClient, err := organizer.NewClient(mockOrganizerServer.URL, nil)
	require.NoError(t, err)
	serv.organizerClient = organizerClient

	// Create a test download status
	downloadStatus := &db.DownloadStatus{
		ID:            "test-hash",
		Downloader:    "test-downloader",
		State:         db.DownloadStarted,
		FileList:      []string{"file1.txt"},
		OrganizeState: db.CreatePlanFailed,
	}
	err = testDB.Create(downloadStatus).Error
	require.NoError(t, err)

	w := httptest.NewRecorder()
	req := httptest.NewRequest("POST", "/download/test-hash/organize?action=re_plan&user_hint=invalid+hint", nil)
	router.ServeHTTP(w, req)

	assert.Equal(t, http.StatusInternalServerError, w.Code)

	var response map[string]string
	err = json.Unmarshal(w.Body.Bytes(), &response)
	require.NoError(t, err)
	assert.Equal(t, "failed to re-plan download", response["error"])

	// Verify the database was updated with CreatePlanFailed status
	var updatedStatus db.DownloadStatus
	err = testDB.First(&updatedStatus, "id = ?", "test-hash").Error
	require.NoError(t, err)
	assert.Equal(t, db.CreatePlanFailed, updatedStatus.OrganizeState)
}

func TestService_handleRePlan_EmptyUserHint_UsesReplan(t *testing.T) {
	serv, router, _, testDB := testSetup(t)

	// Mock organizer server for the unified replan endpoint
	expectedPlan := []organizer.PlanAction{
		{File: "file1.txt", Action: organizer.ActionMove, Target: protocol.StringPtr("/organized/file1.txt")},
	}

	mockOrganizerServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		assert.Equal(t, http.MethodPost, r.Method)
		assert.Equal(t, "/v1/replan", r.URL.Path)

		var req organizer.ReplanRequest
		err := json.NewDecoder(r.Body).Decode(&req)
		require.NoError(t, err)
		assert.Empty(t, req.UserHint)
		assert.Contains(t, req.Files, "file1.txt")

		w.WriteHeader(http.StatusOK)
		_ = json.NewEncoder(w).Encode(organizer.PlanResponse{Plan: expectedPlan})
	}))
	defer mockOrganizerServer.Close()

	// Create organizer client
	organizerClient, err := organizer.NewClient(mockOrganizerServer.URL, nil)
	require.NoError(t, err)
	serv.organizerClient = organizerClient

	// Create a test download status
	testFiles := []string{"file1.txt"}
	testMetadata := map[string]interface{}{"title": "Test Download"}
	downloadStatus := &db.DownloadStatus{
		ID:            "test-hash",
		Downloader:    "test-downloader",
		State:         db.DownloadStarted,
		FileList:      testFiles,
		Metadata:      testMetadata,
		OrganizeState: db.CreatePlanFailed,
	}
	err = testDB.Create(downloadStatus).Error
	require.NoError(t, err)

	w := httptest.NewRecorder()
	req := httptest.NewRequest("POST", "/download/test-hash/organize?action=re_plan&user_hint=", nil)
	router.ServeHTTP(w, req)

	assert.Equal(t, http.StatusOK, w.Code)

	var response map[string]interface{}
	err = json.Unmarshal(w.Body.Bytes(), &response)
	require.NoError(t, err)
	assert.Equal(t, "re_plan completed successfully", response["status"])
	assert.NotNil(t, response["plan"])

	// Verify the database was updated
	var updatedStatus db.DownloadStatus
	err = testDB.First(&updatedStatus, "id = ?", "test-hash").Error
	require.NoError(t, err)
	assert.Equal(t, db.Planned, updatedStatus.OrganizeState)
	assert.NotNil(t, updatedStatus.OrganizePlans)
}

func TestService_indexerDownload(t *testing.T) {
	detail := &indexers.ResourceDetail{
		Title:    "t1",
		Category: "c",
		Files:    []indexers.File{{Name: "f1"}},
	}
	post := func(router *gin.Engine) *httptest.ResponseRecorder {
		w := httptest.NewRecorder()
		router.ServeHTTP(w, httptest.NewRequest("POST", "/indexers/mock/resources/1/download", nil))
		return w
	}
	count := func(t *testing.T, d *gorm.DB) int64 {
		var n int64
		require.NoError(t, d.Model(&db.DownloadStatus{}).Count(&n).Error)
		return n
	}

	t.Run("success", func(t *testing.T) {
		_, router, m, testDB := testSetup(t)
		m.mockDetailResult = detail
		m.mockDownloadResult = &indexers.DownloadResult{TorrentHash: "h1"}
		w := post(router)
		assert.Equal(t, http.StatusOK, w.Code)
		var ds db.DownloadStatus
		require.NoError(t, testDB.First(&ds, "id = ?", "h1").Error)
		assert.Equal(t, "t1", ds.ResTitle)
		assert.Equal(t, []string{"f1"}, []string(ds.FileList))
	})

	t.Run("GET not allowed", func(t *testing.T) {
		_, router, _, _ := testSetup(t)
		w := httptest.NewRecorder()
		router.ServeHTTP(w, httptest.NewRequest("GET", "/indexers/mock/resources/1/download", nil))
		assert.Equal(t, http.StatusNotFound, w.Code)
	})

	t.Run("detail error", func(t *testing.T) {
		_, router, m, testDB := testSetup(t)
		m.mockDetailErr = errors.NewHTTPStatusError(502, "bad")
		assert.Equal(t, 502, post(router).Code)
		assert.EqualValues(t, 0, count(t, testDB))
	})

	t.Run("download error", func(t *testing.T) {
		_, router, m, testDB := testSetup(t)
		m.mockDetailResult = detail
		m.mockDownloadErr = errors.NewHTTPStatusError(500, "bad")
		assert.Equal(t, 500, post(router).Code)
		assert.EqualValues(t, 0, count(t, testDB))
	})

	t.Run("duplicate row gives 409", func(t *testing.T) {
		_, router, m, testDB := testSetup(t)
		m.mockDetailResult = detail
		m.mockDownloadResult = &indexers.DownloadResult{TorrentHash: "h1"}
		require.NoError(t, testDB.Create(&db.DownloadStatus{ID: "h1"}).Error)
		assert.Equal(t, http.StatusConflict, post(router).Code)
		assert.EqualValues(t, 1, count(t, testDB))
	})

	t.Run("rename failure rolls back row", func(t *testing.T) {
		_, router, m, testDB := testSetup(t)
		m.mockDetailResult = detail
		m.downloadFn = func(id string, hook indexers.BeforePlaceFunc) (*indexers.DownloadResult, *errors.HTTPStatusError) {
			require.NoError(t, hook("h2"))
			return nil, errors.NewHTTPStatusError(500, "rename failed")
		}
		assert.Equal(t, 500, post(router).Code)
		assert.EqualValues(t, 0, count(t, testDB))
	})
}

func TestService_indexerRegisterSearch_GETNotAllowed(t *testing.T) {
	_, router, _, _ := testSetup(t)
	w := httptest.NewRecorder()
	router.ServeHTTP(w, httptest.NewRequest("GET", "/indexers/mock/registerSearch", nil))
	assert.Equal(t, http.StatusNotFound, w.Code)
}

func TestService_DBErrorDoesNotLeak(t *testing.T) {
	serv, router, _, testDB := testSetup(t)
	_ = serv
	sqlDB, err := testDB.DB()
	require.NoError(t, err)
	require.NoError(t, sqlDB.Close())

	w := httptest.NewRecorder()
	req := httptest.NewRequest("DELETE", "/download/some-id", nil)
	router.ServeHTTP(w, req)

	assert.Equal(t, http.StatusInternalServerError, w.Code)
	var resp map[string]string
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &resp))
	assert.Equal(t, "failed to load download", resp["error"])
	assert.NotContains(t, w.Body.String(), "closed")
}

func newOrganizerCounter(t *testing.T, serv *Service, executes *atomic.Int32) {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/v1/execute" {
			executes.Add(1)
			time.Sleep(20 * time.Millisecond)
		}
		w.WriteHeader(http.StatusOK)
	}))
	t.Cleanup(srv.Close)
	oc, err := organizer.NewClient(srv.URL, nil)
	require.NoError(t, err)
	serv.organizerClient = oc
}

func TestService_handleAcceptPlan_NotPlanned(t *testing.T) {
	serv, router, _, testDB := testSetup(t)
	var executes atomic.Int32
	newOrganizerCounter(t, serv, &executes)

	for _, st := range []db.OrganizeState{db.Unplanned, db.Organized, db.CreatePlanFailed, db.ExecutePlanFailed} {
		require.NoError(t, testDB.Where("id = ?", "h").Delete(&db.DownloadStatus{}).Error)
		require.NoError(t, testDB.Create(&db.DownloadStatus{ID: "h", Downloader: "d", OrganizeState: st,
			OrganizePlans: &organizer.PlanResponse{Plan: []organizer.PlanAction{{File: "a", Action: organizer.ActionSkip}}}}).Error)

		w := httptest.NewRecorder()
		router.ServeHTTP(w, httptest.NewRequest("POST", "/download/h/organize?action=accept_plan", nil))
		assert.Equal(t, http.StatusConflict, w.Code, "state %d", st)
	}
	assert.Equal(t, int32(0), executes.Load())
}

func TestService_handleAcceptPlan_ConcurrentExecutesOnce(t *testing.T) {
	serv, router, _, testDB := testSetup(t)
	var executes atomic.Int32
	newOrganizerCounter(t, serv, &executes)
	require.NoError(t, testDB.Create(&db.DownloadStatus{ID: "h", Downloader: "d", OrganizeState: db.Planned,
		OrganizePlans: &organizer.PlanResponse{Plan: []organizer.PlanAction{{File: "a", Action: organizer.ActionSkip}}}}).Error)

	codes := make(chan int, 2)
	for range 2 {
		go func() {
			w := httptest.NewRecorder()
			router.ServeHTTP(w, httptest.NewRequest("POST", "/download/h/organize?action=accept_plan", nil))
			codes <- w.Code
		}()
	}
	got := []int{<-codes, <-codes}
	assert.ElementsMatch(t, []int{http.StatusOK, http.StatusConflict}, got)
	assert.Equal(t, int32(1), executes.Load())
}

func TestService_handleRePlan_AlreadyOrganized(t *testing.T) {
	serv, router, _, testDB := testSetup(t)
	var executes atomic.Int32
	newOrganizerCounter(t, serv, &executes)
	require.NoError(t, testDB.Create(&db.DownloadStatus{ID: "h", Downloader: "d", OrganizeState: db.Organized}).Error)

	w := httptest.NewRecorder()
	router.ServeHTTP(w, httptest.NewRequest("POST", "/download/h/organize?action=re_plan", nil))
	assert.Equal(t, http.StatusConflict, w.Code)

	got, err := db.GetDownloadStatus(testDB, "h")
	require.NoError(t, err)
	assert.Equal(t, db.Organized, got.OrganizeState)
}

func TestListAndDeleteSearches(t *testing.T) {
	_, router, _, testDB := testSetup(t)
	do := func(method, path string) *httptest.ResponseRecorder {
		w := httptest.NewRecorder()
		router.ServeHTTP(w, httptest.NewRequest(method, path, nil))
		return w
	}
	s1 := &db.RSSSearch{Indexer: "mock", Text: "one", Action: "download"}
	s2 := &db.RSSSearch{Indexer: "mock", Text: "two", Action: "notification", ResID: "r1", Title: "T", URL: "http://u"}
	require.NoError(t, testDB.Create(s1).Error)
	require.NoError(t, testDB.Create(s2).Error)

	list := func() []rssSearchResponse {
		w := do("GET", "/searches")
		require.Equal(t, http.StatusOK, w.Code)
		var out []rssSearchResponse
		require.NoError(t, json.Unmarshal(w.Body.Bytes(), &out))
		return out
	}
	got := list()
	require.Len(t, got, 2)
	assert.Equal(t, "two", got[0].Text)
	assert.Equal(t, "r1", got[0].ResID)
	assert.Equal(t, "T", got[0].Title)

	assert.Equal(t, http.StatusBadRequest, do("DELETE", "/searches/abc").Code)
	assert.Equal(t, http.StatusNotFound, do("DELETE", "/searches/999").Code)

	w := do("DELETE", fmt.Sprintf("/searches/%d", s2.ID))
	assert.Equal(t, http.StatusOK, w.Code)
	assert.JSONEq(t, `{"status":"deleted"}`, w.Body.String())
	got = list()
	require.Len(t, got, 1)
	assert.Equal(t, "one", got[0].Text)

	assert.Equal(t, http.StatusNotFound, do("DELETE", fmt.Sprintf("/searches/%d", s2.ID)).Code)
}

func TestSavedSearchesCRUD(t *testing.T) {
	_, router, _, _ := testSetup(t)
	do := func(method, path, body string) *httptest.ResponseRecorder {
		var req *http.Request
		if body != "" {
			req = httptest.NewRequest(method, path, strings.NewReader(body))
			req.Header.Set("Content-Type", "application/json")
		} else {
			req = httptest.NewRequest(method, path, nil)
		}
		w := httptest.NewRecorder()
		router.ServeHTTP(w, req)
		return w
	}

	// Empty initially.
	w := do("GET", "/saved-searches", "")
	require.Equal(t, http.StatusOK, w.Code)
	assert.JSONEq(t, `[]`, w.Body.String())

	// Validation errors.
	assert.Equal(t, http.StatusBadRequest, do("POST", "/saved-searches", `{"name":"x"}`).Code)
	assert.Equal(t, http.StatusBadRequest, do("POST", "/saved-searches", `{"indexer":"   "}`).Code)
	assert.Equal(t, http.StatusNotFound, do("POST", "/saved-searches", `{"indexer":"unknown"}`).Code)

	// Explicit name.
	w = do("POST", "/saved-searches", `{"name":" 4K Movies ","indexer":"mock","category":"401","category_name":"Movies","keyword":" 2160p "}`)
	require.Equal(t, http.StatusCreated, w.Code)
	var first savedSearchResponse
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &first))
	assert.Equal(t, "4K Movies", first.Name)
	assert.Equal(t, "mock", first.Indexer)
	assert.Equal(t, "401", first.Category)
	assert.Equal(t, "Movies", first.CategoryName)
	assert.Equal(t, "2160p", first.Keyword)

	// Default name from keyword -> category_name -> indexer.
	w = do("POST", "/saved-searches", `{"indexer":"mock","keyword":"matrix"}`)
	require.Equal(t, http.StatusCreated, w.Code)
	var second savedSearchResponse
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &second))
	assert.Equal(t, "matrix", second.Name)

	w = do("POST", "/saved-searches", `{"indexer":"mock","category":"402","category_name":"TV"}`)
	require.Equal(t, http.StatusCreated, w.Code)
	var third savedSearchResponse
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &third))
	assert.Equal(t, "TV", third.Name)

	w = do("POST", "/saved-searches", `{"indexer":"mock","category_name":"ignored without category"}`)
	require.Equal(t, http.StatusCreated, w.Code)
	var fourth savedSearchResponse
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &fourth))
	assert.Equal(t, "mock", fourth.Name)
	assert.Empty(t, fourth.CategoryName)

	// Listed newest first.
	w = do("GET", "/saved-searches", "")
	require.Equal(t, http.StatusOK, w.Code)
	var listed []savedSearchResponse
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &listed))
	require.Len(t, listed, 4)
	assert.Equal(t, []uint{fourth.ID, third.ID, second.ID, first.ID}, []uint{listed[0].ID, listed[1].ID, listed[2].ID, listed[3].ID})

	// Delete error cases and success.
	assert.Equal(t, http.StatusBadRequest, do("DELETE", "/saved-searches/abc", "").Code)
	assert.Equal(t, http.StatusNotFound, do("DELETE", "/saved-searches/999", "").Code)

	w = do("DELETE", fmt.Sprintf("/saved-searches/%d", second.ID), "")
	require.Equal(t, http.StatusOK, w.Code)
	assert.JSONEq(t, `{"status":"deleted"}`, w.Body.String())
	assert.Equal(t, http.StatusNotFound, do("DELETE", fmt.Sprintf("/saved-searches/%d", second.ID), "").Code)
}

type subtitleIndexerMock struct {
	*indexerMock
	mockSubtitles        []indexers.Subtitle
	mockSubtitlesErr     *errors.HTTPStatusError
	mockSubtitleDownload *indexers.SubtitleDownload
	mockSubtitleDlErr    *errors.HTTPStatusError
}

func (s *subtitleIndexerMock) ListSubtitles(resourceID string) ([]indexers.Subtitle, *errors.HTTPStatusError) {
	return s.mockSubtitles, s.mockSubtitlesErr
}

func (s *subtitleIndexerMock) DownloadSubtitle(ctx context.Context, subtitleID string) (*indexers.SubtitleDownload, *errors.HTTPStatusError) {
	return s.mockSubtitleDownload, s.mockSubtitleDlErr
}

func TestResourceDetailWithSubtitles(t *testing.T) {
	serv, router, m, _ := testSetup(t)
	m.mockDetailResult = &indexers.ResourceDetail{
		ListResourceItem: indexers.ListResourceItem{ID: "123", Title: "Movie"},
	}
	subMock := &subtitleIndexerMock{
		indexerMock: m,
		mockSubtitles: []indexers.Subtitle{
			{ID: "71735", Name: "Sub 1", Filename: "sub1.srt", Size: 1024},
		},
	}
	serv.indexers["submock"] = subMock

	// Success: includes subtitles.
	w := httptest.NewRecorder()
	_ = router
	r := gin.New()
	serv.SetupRouter(r.Group("/api/v1"))

	req, _ := http.NewRequest("GET", "/api/v1/indexers/submock/resources/123", nil)
	r.ServeHTTP(w, req)
	require.Equal(t, http.StatusOK, w.Code)
	var got indexers.ResourceDetail
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &got))
	require.Len(t, got.Subtitles, 1)
	assert.Equal(t, "71735", got.Subtitles[0].ID)

	// Best-effort: subtitle list failure still returns detail without subtitles.
	m.mockDetailResult.Subtitles = nil
	subMock.mockSubtitles = nil
	subMock.mockSubtitlesErr = errors.NewHTTPStatusError(http.StatusBadGateway, "upstream")
	w = httptest.NewRecorder()
	req, _ = http.NewRequest("GET", "/api/v1/indexers/submock/resources/123", nil)
	r.ServeHTTP(w, req)
	require.Equal(t, http.StatusOK, w.Code)
	var gotNoSubs indexers.ResourceDetail
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &gotNoSubs))
	assert.Empty(t, gotNoSubs.Subtitles)
}

func TestDownloadSubtitle(t *testing.T) {
	serv, _, m, _ := testSetup(t)
	subMock := &subtitleIndexerMock{
		indexerMock: m,
	}
	serv.indexers["submock"] = subMock

	r := gin.New()
	serv.SetupRouter(r.Group("/api/v1"))

	// Unknown indexer -> 404.
	w := httptest.NewRecorder()
	req, _ := http.NewRequest("GET", "/api/v1/indexers/unknown/subtitles/1/download", nil)
	r.ServeHTTP(w, req)
	assert.Equal(t, http.StatusNotFound, w.Code)

	// Indexer without subtitle support -> 404.
	w = httptest.NewRecorder()
	req, _ = http.NewRequest("GET", "/api/v1/indexers/mock/subtitles/1/download", nil)
	r.ServeHTTP(w, req)
	assert.Equal(t, http.StatusNotFound, w.Code)

	// Error propagation -> 404 from provider.
	subMock.mockSubtitleDlErr = errors.NewHTTPStatusError(http.StatusNotFound, "subtitle not found")
	w = httptest.NewRecorder()
	req, _ = http.NewRequest("GET", "/api/v1/indexers/submock/subtitles/999/download", nil)
	r.ServeHTTP(w, req)
	assert.Equal(t, http.StatusNotFound, w.Code)
	assert.JSONEq(t, `{"error":"subtitle not found"}`, w.Body.String())

	// Success -> 200 attachment stream.
	subMock.mockSubtitleDlErr = nil
	content := "1\n00:00:01,000 --> 00:00:02,000\nHi\n"
	subMock.mockSubtitleDownload = &indexers.SubtitleDownload{
		Filename:      "movie.chs&eng.srt",
		ContentType:   "application/octet-stream",
		ContentLength: int64(len(content)),
		Body:          io.NopCloser(strings.NewReader(content)),
	}
	w = httptest.NewRecorder()
	req, _ = http.NewRequest("GET", "/api/v1/indexers/submock/subtitles/71735/download", nil)
	r.ServeHTTP(w, req)
	assert.Equal(t, http.StatusOK, w.Code)
	assert.Contains(t, w.Header().Get("Content-Disposition"), "attachment")
	assert.Contains(t, w.Header().Get("Content-Disposition"), "movie.chs&eng.srt")
	assert.Equal(t, "nosniff", w.Header().Get("X-Content-Type-Options"))
	assert.Equal(t, content, w.Body.String())
}
