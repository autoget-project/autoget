package mteam

import (
	"context"
	"encoding/json"
	"mime"
	"net/http"
	"net/url"
	"path"
	"strconv"
	"strings"

	"github.com/autoget-project/autoget/backend/indexers"
	"github.com/autoget-project/autoget/backend/internal/errors"
)

var _ indexers.ISubtitleProvider = (*MTeam)(nil)

const maxSubtitleSize = 50 << 20 // 50 MiB

type subtitleListResponse struct {
	Code    interface{} `json:"code"`
	Message string      `json:"message"`
	Data    []struct {
		ID       string `json:"id"`
		Name     string `json:"name"`
		Filename string `json:"filename"`
		Ext      string `json:"ext"`
		Size     string `json:"size"`
		Hits     string `json:"hits"`
	} `json:"data"`
}

func (m *MTeam) ListSubtitles(resourceID string) ([]indexers.Subtitle, *errors.HTTPStatusError) {
	if _, err := strconv.ParseUint(resourceID, 10, 64); err != nil {
		return nil, errors.NewHTTPStatusError(http.StatusBadRequest, "invalid id")
	}

	resp := &subtitleListResponse{}
	if er := makeMultipartAPICall(m.config.getBaseURL(), "/api/subtitle/list", m.config.APIKey, map[string]string{
		"id": resourceID,
	}, resp); er != nil {
		return nil, er
	}

	if resp.Code != "0" {
		logger.Error().Any("code", resp.Code).Str("message", resp.Message).Str("API", "/api/subtitle/list").Msg("API error")
		return nil, errors.NewHTTPStatusError(http.StatusInternalServerError, resp.Message)
	}

	subtitles := make([]indexers.Subtitle, 0, len(resp.Data))
	for _, item := range resp.Data {
		size, _ := strconv.ParseUint(item.Size, 10, 64)
		hits, _ := strconv.ParseUint(item.Hits, 10, 32)
		subtitles = append(subtitles, indexers.Subtitle{
			ID:       item.ID,
			Name:     item.Name,
			Filename: item.Filename,
			Ext:      item.Ext,
			Size:     size,
			Hits:     uint32(hits),
		})
	}
	return subtitles, nil
}

type subtitleErrorResponse struct {
	Code    interface{} `json:"code"`
	Message string      `json:"message"`
}

func parseSubtitleFilename(contentDisposition, fallback string) string {
	if contentDisposition == "" {
		return fallback
	}
	_, params, err := mime.ParseMediaType(contentDisposition)
	if err != nil {
		return fallback
	}
	raw := params["filename"]
	if raw == "" {
		return fallback
	}
	if unescaped, err := url.PathUnescape(raw); err == nil {
		raw = unescaped
	}
	raw = strings.Map(func(r rune) rune {
		if r == '\r' || r == '\n' || r == 0 {
			return -1
		}
		return r
	}, raw)
	base := path.Base(strings.ReplaceAll(raw, "\\", "/"))
	if base == "" || base == "." || base == "/" {
		return fallback
	}
	return base
}

func (m *MTeam) DownloadSubtitle(ctx context.Context, subtitleID string) (*indexers.SubtitleDownload, *errors.HTTPStatusError) {
	if _, err := strconv.ParseUint(subtitleID, 10, 64); err != nil {
		return nil, errors.NewHTTPStatusError(http.StatusBadRequest, "invalid id")
	}

	resp := &genDownloadLinkResponse{}
	if er := makeMultipartAPICall(m.config.getBaseURL(), "/api/subtitle/genlink", m.config.APIKey, map[string]string{
		"id": subtitleID,
	}, resp); er != nil {
		return nil, er
	}

	if resp.Code != "0" || resp.Data == "" {
		logger.Error().Any("code", resp.Code).Str("message", resp.Message).Str("API", "/api/subtitle/genlink").Msg("API error")
		return nil, errors.NewHTTPStatusError(http.StatusInternalServerError, resp.Message)
	}

	// resp.Data is already URL-encoded by M-Team (e.g. trailing %3D); do not double-encode.
	dlURL := m.config.getBaseURL() + "/api/subtitle/dlV2?credential=" + resp.Data
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, dlURL, nil)
	if err != nil {
		return nil, errors.NewHTTPStatusError(http.StatusInternalServerError, "failed to create request")
	}

	httpResp, err := downloadClient.Do(req)
	if err != nil {
		return nil, errors.NewHTTPStatusError(http.StatusBadGateway, "failed to download subtitle")
	}

	if httpResp.StatusCode == http.StatusNotFound {
		_ = httpResp.Body.Close()
		return nil, errors.NewHTTPStatusError(http.StatusNotFound, "subtitle not found")
	}
	if httpResp.StatusCode != http.StatusOK {
		_ = httpResp.Body.Close()
		return nil, errors.NewHTTPStatusError(http.StatusBadGateway, "indexer upstream error")
	}

	contentType := httpResp.Header.Get("Content-Type")
	if strings.HasPrefix(strings.ToLower(contentType), "application/json") {
		var errResp subtitleErrorResponse
		_ = json.NewDecoder(httpResp.Body).Decode(&errResp)
		_ = httpResp.Body.Close()
		msg := errResp.Message
		if msg == "" {
			msg = "subtitle not found"
		}
		return nil, errors.NewHTTPStatusError(http.StatusNotFound, msg)
	}

	if httpResp.ContentLength > maxSubtitleSize {
		_ = httpResp.Body.Close()
		return nil, errors.NewHTTPStatusError(http.StatusBadGateway, "upstream subtitle too large")
	}

	if contentType == "" {
		contentType = "application/octet-stream"
	}

	filename := parseSubtitleFilename(httpResp.Header.Get("Content-Disposition"), "subtitle-"+subtitleID)

	return &indexers.SubtitleDownload{
		Filename:      filename,
		ContentType:   contentType,
		ContentLength: httpResp.ContentLength,
		Body:          httpResp.Body,
	}, nil
}
