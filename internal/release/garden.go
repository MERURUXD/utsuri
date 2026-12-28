package release

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"strconv"
	"strings"
	"time"

	"utsuri/internal/domain"
)

const (
	gardenPageSize = 100
	gardenMaxPages = 5
)

type gardenResponse struct {
	Status     string           `json:"status"`
	Resources  []gardenResource `json:"resources"`
	Pagination struct {
		Page     int  `json:"page"`
		PageSize int  `json:"pageSize"`
		Complete bool `json:"complete"`
	} `json:"pagination"`
}

type gardenResource struct {
	Title     string `json:"title"`
	Href      string `json:"href"`
	Type      string `json:"type"`
	Magnet    string `json:"magnet"`
	Size      int64  `json:"size"` // already in bytes
	CreatedAt string `json:"createdAt"`
	Fansub    struct {
		Name string `json:"name"`
	} `json:"fansub"`
}

func (c *Client) findGarden(ctx context.Context, subject int) ([]domain.TorrentRelease, error) {
	return c.fetchGarden(ctx, "subject="+strconv.Itoa(subject))
}

func (c *Client) searchGarden(ctx context.Context, text string) ([]domain.TorrentRelease, error) {
	return c.fetchGarden(ctx, "search="+url.QueryEscape(text))
}

func (c *Client) fetchGarden(ctx context.Context, filter string) ([]domain.TorrentRelease, error) {
	var out []domain.TorrentRelease
	for page := 1; page <= gardenMaxPages; page++ {
		rawURL := fmt.Sprintf("%s/resources?%s&pageSize=%d", c.gardenBase(), filter, gardenPageSize)
		if page > 1 {
			rawURL += "&page=" + strconv.Itoa(page)
		}
		data, err := c.get(ctx, "anime garden", rawURL, feedLimit, nil)
		if err != nil {
			return nil, err
		}
		var resp gardenResponse
		if err := json.Unmarshal(data, &resp); err != nil {
			return nil, domain.E(domain.CodeUnavailable, "anime garden", errors.New("invalid JSON"))
		}
		if resp.Status != "" && resp.Status != "OK" {
			return nil, domain.E(domain.CodeUnavailable, "anime garden", errors.New("unexpected status"))
		}
		for _, r := range resp.Resources {
			if r.Type != "动画" && r.Type != "合集" {
				continue
			}
			hash, ok := magnetHash(r.Magnet)
			if !ok {
				continue
			}
			group := strings.TrimSpace(r.Fansub.Name)
			if group == unknownMikanGroup {
				group = ""
			}
			size := max(r.Size, 0)
			var pub time.Time
			if t, err := time.Parse(time.RFC3339Nano, strings.TrimSpace(r.CreatedAt)); err == nil {
				pub = t.UTC()
			}
			out = append(out, domain.TorrentRelease{
				Hash:      hash,
				Title:     strings.TrimSpace(r.Title),
				Group:     group,
				Size:      size,
				Published: pub,
				Magnet:    strings.TrimSpace(r.Magnet),
				Page:      strings.TrimSpace(r.Href),
			})
		}
		if resp.Pagination.Complete || len(resp.Resources) == 0 {
			break
		}
	}
	return out, nil
}
